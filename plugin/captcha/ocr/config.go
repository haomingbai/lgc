package ocr

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/haomingbai/lgc/lib/port"
	"github.com/haomingbai/lgc/plugin/internal/pluginutil"
)

type configWire struct {
	BaseURL             string               `json:"base_url"`
	Endpoint            string               `json:"endpoint"`
	API                 string               `json:"api"`
	Purpose             string               `json:"purpose"`
	APIKey              *string              `json:"api_key"`
	Timeout             *pluginutil.Duration `json:"timeout"`
	MaxResponseBytes    *int64               `json:"max_response_bytes"`
	MaxAnswerBytes      *int                 `json:"max_answer_bytes"`
	MaxTransportRetries *int                 `json:"max_transport_retries"`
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
	return validateAPIKey(wire.APIKey)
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
	purpose := strings.TrimSpace(wire.Purpose)
	if purpose == "" {
		purpose = defaultPurpose
	}

	config := Config{
		BaseURL:  strings.TrimSpace(wire.BaseURL),
		Endpoint: strings.TrimSpace(wire.Endpoint),
		API:      api,
		Purpose:  purpose,
	}
	if wire.APIKey != nil {
		config.APIKey = *wire.APIKey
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
	case APIDeepSeek:
	default:
		return errors.New("api must be deepseek")
	}
	if config.Endpoint == "" {
		if config.BaseURL == "" {
			return errors.New("base_url or endpoint is required")
		}
		if err := validateEndpoint(config.BaseURL); err != nil {
			return err
		}
		config.Endpoint = strings.TrimRight(config.BaseURL, "/") + defaultOCRPath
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
	switch config.Purpose {
	case "text_recognition", "rich_layout_recognition":
	default:
		return errors.New("purpose must be text_recognition or rich_layout_recognition")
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

func validateAPIKey(apiKey *string) error {
	if apiKey != nil && *apiKey != "" && strings.TrimSpace(*apiKey) == "" {
		return errors.New("api_key must not be whitespace-only")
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
