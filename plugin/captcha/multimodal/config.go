package multimodal

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"strings"

	"github.com/haomingbai/lgc/lib/port"
	"github.com/haomingbai/lgc/plugin/internal/pluginutil"
)

var secretReferencePattern = regexp.MustCompile(`^env:[A-Za-z_][A-Za-z0-9_]*$`)

type configWire struct {
	BaseURL             string               `json:"base_url"`
	Endpoint            string               `json:"endpoint"`
	API                 string               `json:"api"`
	Model               string               `json:"model"`
	APIKeyRef           *string              `json:"api_key_ref"`
	APIKey              *string              `json:"api_key"`
	Timeout             *pluginutil.Duration `json:"timeout"`
	MaxResponseBytes    *int64               `json:"max_response_bytes"`
	MaxAnswerBytes      *int                 `json:"max_answer_bytes"`
	MaxOutputTokens     *int                 `json:"max_output_tokens"`
	MaxTransportRetries *int                 `json:"max_transport_retries"`
	DisableThinking     *bool                `json:"disable_thinking"`
	JSONResponse        *bool                `json:"json_response"`
	Prompt              string               `json:"prompt"`
}

func resolveAPIKey(config Config) (string, error) {
	if strings.TrimSpace(config.APIKey) != "" {
		return config.APIKey, nil
	}
	reference := strings.TrimSpace(config.APIKeyRef)
	if reference == "" {
		return "", errors.New("api_key_ref is required when api_key is not provided")
	}
	const scheme = "env:"
	if !strings.HasPrefix(reference, scheme) {
		return "", errors.New("api_key_ref must use the env:NAME form")
	}
	name := strings.TrimPrefix(reference, scheme)
	if name == "" || strings.ContainsAny(name, "=\x00 \t\r\n") {
		return "", errors.New("api_key_ref must name a valid environment variable")
	}
	value, present := os.LookupEnv(name)
	if !present {
		return "", fmt.Errorf("environment variable %s is not set", name)
	}
	if strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("environment variable %s is empty", name)
	}
	return value, nil
}

func decodeConfig(providerConfig port.ProviderConfig) (Config, error) {
	config, _, err := decodeConfigDocument(providerConfig, true)
	return config, err
}

func validateConfig(providerConfig port.ProviderConfig) error {
	_, wire, err := decodeConfigDocument(providerConfig, false)
	if err != nil {
		return err
	}
	return validateCredentials(wire.APIKey, wire.APIKeyRef)
}

func decodeConfigDocument(
	providerConfig port.ProviderConfig,
	requireTimeout bool,
) (Config, configWire, error) {
	var wire configWire
	if err := pluginutil.DecodeStrict(providerConfig, &wire); err != nil {
		return Config{}, configWire{}, err
	}

	api := strings.TrimSpace(wire.API)
	if api == "" {
		api = defaultAPI
	}

	config := Config{
		BaseURL:         strings.TrimSpace(wire.BaseURL),
		Endpoint:        strings.TrimSpace(wire.Endpoint),
		API:             api,
		Model:           strings.TrimSpace(wire.Model),
		DisableThinking: true,
		JSONResponse:    true,
		Prompt:          wire.Prompt,
	}
	if wire.APIKeyRef != nil {
		config.APIKeyRef = *wire.APIKeyRef
	}
	if wire.APIKey != nil {
		config.APIKey = *wire.APIKey
	}
	if wire.DisableThinking != nil {
		config.DisableThinking = *wire.DisableThinking
	}
	if wire.JSONResponse != nil {
		config.JSONResponse = *wire.JSONResponse
	}
	if err := validateCoreFields(&config, wire.Timeout, requireTimeout); err != nil {
		return Config{}, configWire{}, err
	}
	if err := applyBounds(&config, wire); err != nil {
		return Config{}, configWire{}, err
	}
	return config, wire, nil
}

func validateCoreFields(
	config *Config,
	timeout *pluginutil.Duration,
	requireTimeout bool,
) error {
	switch config.API {
	case APIChatCompletions, APIResponses, APIAnthropics:
	default:
		return errors.New("api must be chat_completions, responses, or anthropics")
	}
	if config.Endpoint == "" {
		if config.BaseURL == "" {
			return errors.New("endpoint is required")
		}
		if err := validateEndpoint(config.BaseURL); err != nil {
			return err
		}
		config.Endpoint = resolveEndpoint(config.BaseURL, config.API)
	} else {
		if err := validateEndpoint(config.Endpoint); err != nil {
			return err
		}
		if config.BaseURL != "" {
			if err := validateEndpoint(config.BaseURL); err != nil {
				return err
			}
		}
	}
	if config.Model == "" {
		return errors.New("model is required")
	}
	if timeout == nil {
		if requireTimeout {
			return errors.New("timeout must be a positive duration")
		}
		config.Timeout = defaultTimeout
		return nil
	}
	if timeout.Duration <= 0 {
		return errors.New("timeout must be a positive duration")
	}
	config.Timeout = timeout.Duration
	return nil
}

func applyBounds(config *Config, wire configWire) error {
	var err error
	config.MaxResponseBytes, err = validateInt64Bound(
		wire.MaxResponseBytes,
		defaultResponseBytes,
		maxResponseBytesLimit,
		"max_response_bytes",
	)
	if err != nil {
		return err
	}
	config.MaxAnswerBytes, err = validateIntBound(
		wire.MaxAnswerBytes,
		defaultAnswerBytes,
		maxAnswerBytesLimit,
		"max_answer_bytes",
	)
	if err != nil {
		return err
	}
	config.MaxOutputTokens, err = validateIntBound(
		wire.MaxOutputTokens,
		defaultOutputTokens,
		maxOutputTokensLimit,
		"max_output_tokens",
	)
	if err != nil {
		return err
	}
	if wire.MaxTransportRetries != nil {
		if *wire.MaxTransportRetries < 0 {
			return errors.New("max_transport_retries must not be negative")
		}
		if *wire.MaxTransportRetries > maxTransportRetriesCap {
			return errors.New("max_transport_retries is unreasonably large")
		}
		config.MaxTransportRetries = *wire.MaxTransportRetries
	}
	return nil
}

func validateInt64Bound(value *int64, defaultValue, limit int64, field string) (int64, error) {
	if value == nil {
		return defaultValue, nil
	}
	if *value <= 0 {
		return 0, fmt.Errorf("%s must be positive", field)
	}
	if *value > limit {
		return 0, fmt.Errorf("%s is unreasonably large", field)
	}
	return *value, nil
}

func validateIntBound(value *int, defaultValue, limit int, field string) (int, error) {
	if value == nil {
		return defaultValue, nil
	}
	if *value <= 0 {
		return 0, fmt.Errorf("%s must be positive", field)
	}
	if *value > limit {
		return 0, fmt.Errorf("%s is unreasonably large", field)
	}
	return *value, nil
}

func validateCredentials(apiKey, apiKeyRef *string) error {
	if apiKey != nil && strings.TrimSpace(*apiKey) == "" {
		return errors.New("api_key must not be empty")
	}
	if apiKeyRef != nil && !secretReferencePattern.MatchString(*apiKeyRef) {
		return errors.New("api_key_ref must be a secret reference of the form env:NAME")
	}
	if apiKey == nil && apiKeyRef == nil {
		return errors.New("either api_key or api_key_ref is required")
	}
	return nil
}

func validateEndpoint(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return errors.New("endpoint is not a valid URL")
	}
	if parsed.Host == "" {
		return errors.New("endpoint must include a host")
	}
	if parsed.User != nil {
		return errors.New("endpoint must not embed credentials")
	}
	switch strings.ToLower(parsed.Scheme) {
	case "https":
		return nil
	case "http":
		if isLoopbackHost(parsed.Hostname()) {
			return nil
		}
		return errors.New("endpoint must use HTTPS")
	default:
		return errors.New("endpoint must use HTTPS")
	}
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	address := net.ParseIP(host)
	return address != nil && address.IsLoopback()
}

func resolveEndpoint(baseURL, api string) string {
	trimmed := strings.TrimRight(baseURL, "/")
	switch api {
	case APIResponses:
		return trimmed + defaultResponsesPath
	case APIAnthropics:
		if parsed, err := url.Parse(baseURL); err == nil &&
			strings.EqualFold(parsed.Hostname(), "api.deepseek.com") &&
			(parsed.Path == "" || parsed.Path == "/") {
			return trimmed + "/anthropic/v1/messages"
		}
		if strings.HasSuffix(trimmed, "/v1") {
			return trimmed + "/messages"
		}
		return trimmed + defaultAnthropicPath
	default:
		return trimmed + defaultChatPath
	}
}
