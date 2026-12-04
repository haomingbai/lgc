package multimodal

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/haomingbai/lgc/lib/port"
)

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

type durationConfig struct {
	time.Duration
}

func (d *durationConfig) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return errors.New(`duration must be a string such as "60s"`)
	}
	parsed, err := time.ParseDuration(text)
	if err != nil {
		return fmt.Errorf("invalid duration: %w", err)
	}
	d.Duration = parsed
	return nil
}

func decodeConfig(providerConfig port.ProviderConfig) (Config, error) {
	var wire struct {
		Endpoint            string         `json:"endpoint"`
		Model               string         `json:"model"`
		APIKeyRef           string         `json:"api_key_ref"`
		APIKey              string         `json:"api_key"`
		Timeout             durationConfig `json:"timeout"`
		MaxResponseBytes    *int64         `json:"max_response_bytes"`
		MaxAnswerBytes      *int           `json:"max_answer_bytes"`
		MaxOutputTokens     *int           `json:"max_output_tokens"`
		MaxTransportRetries *int           `json:"max_transport_retries"`
		DisableThinking     *bool          `json:"disable_thinking"`
		JSONResponse        *bool          `json:"json_response"`
		Prompt              string         `json:"prompt"`
	}
	if len(providerConfig) > 0 {
		raw, err := json.Marshal(providerConfig)
		if err != nil {
			return Config{}, fmt.Errorf("encode provider configuration: %w", err)
		}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&wire); err != nil {
			return Config{}, fmt.Errorf("decode provider configuration: %w", err)
		}
	}

	config := Config{
		Endpoint:        wire.Endpoint,
		Model:           strings.TrimSpace(wire.Model),
		APIKeyRef:       wire.APIKeyRef,
		APIKey:          wire.APIKey,
		Timeout:         wire.Timeout.Duration,
		DisableThinking: true,
		JSONResponse:    true,
		Prompt:          wire.Prompt,
	}
	if wire.DisableThinking != nil {
		config.DisableThinking = *wire.DisableThinking
	}
	if wire.JSONResponse != nil {
		config.JSONResponse = *wire.JSONResponse
	}
	if strings.TrimSpace(config.Endpoint) == "" {
		return Config{}, errors.New("endpoint is required")
	}
	if err := validateEndpoint(config.Endpoint); err != nil {
		return Config{}, err
	}
	if config.Model == "" {
		return Config{}, errors.New("model is required")
	}
	if config.Timeout <= 0 {
		return Config{}, errors.New("timeout must be a positive duration")
	}

	config.MaxResponseBytes = defaultResponseBytes
	if wire.MaxResponseBytes != nil {
		if *wire.MaxResponseBytes <= 0 {
			return Config{}, errors.New("max_response_bytes must be positive")
		}
		if *wire.MaxResponseBytes > maxResponseBytesLimit {
			return Config{}, errors.New("max_response_bytes is unreasonably large")
		}
		config.MaxResponseBytes = *wire.MaxResponseBytes
	}
	config.MaxAnswerBytes = defaultAnswerBytes
	if wire.MaxAnswerBytes != nil {
		if *wire.MaxAnswerBytes <= 0 {
			return Config{}, errors.New("max_answer_bytes must be positive")
		}
		if *wire.MaxAnswerBytes > maxAnswerBytesLimit {
			return Config{}, errors.New("max_answer_bytes is unreasonably large")
		}
		config.MaxAnswerBytes = *wire.MaxAnswerBytes
	}
	config.MaxOutputTokens = defaultOutputTokens
	if wire.MaxOutputTokens != nil {
		if *wire.MaxOutputTokens <= 0 {
			return Config{}, errors.New("max_output_tokens must be positive")
		}
		if *wire.MaxOutputTokens > maxOutputTokensLimit {
			return Config{}, errors.New("max_output_tokens is unreasonably large")
		}
		config.MaxOutputTokens = *wire.MaxOutputTokens
	}
	if wire.MaxTransportRetries != nil {
		if *wire.MaxTransportRetries < 0 {
			return Config{}, errors.New("max_transport_retries must not be negative")
		}
		if *wire.MaxTransportRetries > maxTransportRetriesCap {
			return Config{}, errors.New("max_transport_retries is unreasonably large")
		}
		config.MaxTransportRetries = *wire.MaxTransportRetries
	}
	return config, nil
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
