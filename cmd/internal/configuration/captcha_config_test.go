package configuration

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

func TestCaptchaOverridesMergeIntoSelectedProvider(t *testing.T) {
	isolateEnvironment(t)
	configurationValue, err := readConfiguration(t, arguments.Invocation{
		Command:             arguments.CommandLogin,
		CaptchaEndpoint:     "https://example.test/v1/tools/ocr",
		CaptchaEndpointSet:  true,
		CaptchaAPIKeyEnv:    "LGC_CUSTOM_OCR_KEY",
		CaptchaAPIKeyEnvSet: true,
	})
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	if configurationValue.Plugins.Captcha != DefaultCaptchaProviderID {
		t.Fatalf("captcha provider = %q", configurationValue.Plugins.Captcha)
	}
	providerConfig := configurationValue.PluginConfig[DefaultCaptchaProviderID]
	if endpoint := decodeStringValue(t, providerConfig, "endpoint"); endpoint != "https://example.test/v1/tools/ocr" {
		t.Fatalf("endpoint = %q", endpoint)
	}
	if reference := decodeStringValue(t, providerConfig, "api_key_ref"); reference != "env:LGC_CUSTOM_OCR_KEY" {
		t.Fatalf("api_key_ref = %q", reference)
	}
	if purpose := decodeStringValue(t, providerConfig, "purpose"); purpose != "text_recognition" {
		t.Fatalf("purpose = %q", purpose)
	}
}

func TestMultimodalCaptchaOverridesMergeIntoSelectedProvider(t *testing.T) {
	isolateEnvironment(t)
	configurationValue, err := readConfiguration(t, arguments.Invocation{
		Command:            arguments.CommandLogin,
		CaptchaProvider:    MultimodalCaptchaProviderID,
		CaptchaProviderSet: true,
		CaptchaEndpoint:    "https://example.test/chat/completions",
		CaptchaEndpointSet: true,
		CaptchaModel:       "custom-model",
		CaptchaModelSet:    true,
		CaptchaThinking:    true,
		CaptchaThinkingSet: true,
	})
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	if configurationValue.Plugins.Captcha != MultimodalCaptchaProviderID {
		t.Fatalf("captcha provider = %q", configurationValue.Plugins.Captcha)
	}
	providerConfig := configurationValue.PluginConfig[MultimodalCaptchaProviderID]
	if endpoint := decodeStringValue(t, providerConfig, "endpoint"); endpoint != "https://example.test/chat/completions" {
		t.Fatalf("endpoint = %q", endpoint)
	}
	if model := decodeStringValue(t, providerConfig, "model"); model != "custom-model" {
		t.Fatalf("model = %q", model)
	}
	var disableThinking bool
	if err := json.Unmarshal(providerConfig["disable_thinking"], &disableThinking); err != nil {
		t.Fatalf("decode disable_thinking: %v", err)
	}
	if disableThinking {
		t.Fatal("--captcha-thinking should enable model thinking")
	}
	var outputTokens int
	if err := json.Unmarshal(providerConfig["max_output_tokens"], &outputTokens); err != nil {
		t.Fatalf("decode max_output_tokens: %v", err)
	}
	if outputTokens != thinkingOutputTokens {
		t.Fatalf("max_output_tokens = %d, want %d", outputTokens, thinkingOutputTokens)
	}
	// Unspecified fields keep their defaults.
	if reference := decodeStringValue(t, providerConfig, "api_key_ref"); reference == "" {
		t.Fatal("default api_key_ref was lost")
	}
}

func TestCommandCaptchaOverrides(t *testing.T) {
	isolateEnvironment(t)
	configurationValue, err := readConfiguration(t, arguments.Invocation{
		Command:            arguments.CommandLogin,
		CaptchaProvider:    CommandCaptchaProviderID,
		CaptchaProviderSet: true,
		CaptchaCommand:     "/bin/true",
		CaptchaCommandSet:  true,
		CaptchaArgs:        []string{"argument", "{image}"},
		CaptchaArgsSet:     true,
	})
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	if configurationValue.Plugins.Captcha != CommandCaptchaProviderID {
		t.Fatalf("captcha provider = %q", configurationValue.Plugins.Captcha)
	}
	providerConfig := configurationValue.PluginConfig[CommandCaptchaProviderID]
	if executable := decodeStringValue(t, providerConfig, "executable"); executable != "/bin/true" {
		t.Fatalf("executable = %q", executable)
	}
}

func TestCaptchaOverrideRejectedForOtherProvider(t *testing.T) {
	isolateEnvironment(t)
	_, err := readConfiguration(t, arguments.Invocation{
		Command:            arguments.CommandLogin,
		CaptchaProvider:    CommandCaptchaProviderID,
		CaptchaProviderSet: true,
		CaptchaEndpoint:    "https://example.test/chat",
		CaptchaEndpointSet: true,
	})
	if err == nil || !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("error = %v, want ErrUsage", err)
	}

	_, err = readConfiguration(t, arguments.Invocation{
		Command:           arguments.CommandLogin,
		CaptchaCommand:    "/bin/true",
		CaptchaCommandSet: true,
	})
	if err == nil || !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("command override on ocr error = %v, want ErrUsage", err)
	}

	_, err = readConfiguration(t, arguments.Invocation{
		Command:         arguments.CommandLogin,
		CaptchaModel:    "custom-model",
		CaptchaModelSet: true,
	})
	if err == nil || !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("model override on ocr error = %v, want ErrUsage", err)
	}
}

func TestCaptchaArgumentPlaceholderValidation(t *testing.T) {
	isolateEnvironment(t)
	_, err := readConfiguration(t, arguments.Invocation{
		Command:            arguments.CommandLogin,
		CaptchaProvider:    CommandCaptchaProviderID,
		CaptchaProviderSet: true,
		CaptchaCommand:     "/bin/true",
		CaptchaCommandSet:  true,
		CaptchaArgs:        []string{"no-placeholder"},
		CaptchaArgsSet:     true,
	})
	if err == nil || !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("error = %v, want ErrUsage", err)
	}
}

func TestPartialProviderConfigurationKeepsDefaults(t *testing.T) {
	isolateEnvironment(t)
	path := writeConfigurationFile(t, `{
		"plugin_config": {
			"lgc.captcha.deepseek_ocr": {"purpose": "rich_layout_recognition"}
		}
	}`)
	configurationValue, err := readConfiguration(t, arguments.Invocation{
		Command:       arguments.CommandLogin,
		ConfigPath:    path,
		ConfigPathSet: true,
	})
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	providerConfig := configurationValue.PluginConfig[DefaultCaptchaProviderID]
	if purpose := decodeStringValue(t, providerConfig, "purpose"); purpose != "rich_layout_recognition" {
		t.Fatalf("purpose = %q", purpose)
	}
	if endpoint := decodeStringValue(t, providerConfig, "endpoint"); endpoint == "" {
		t.Fatal("default endpoint was lost")
	}
}

func TestLiteralAPIKeyIsAccepted(t *testing.T) {
	isolateEnvironment(t)
	path := writeConfigurationFile(t, `{
		"plugin_config": {
			"lgc.captcha.deepseek_ocr": {"api_key": "secret-value"}
		}
	}`)
	configurationValue, err := readConfiguration(t, arguments.Invocation{
		Command:       arguments.CommandLogin,
		ConfigPath:    path,
		ConfigPathSet: true,
	})
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	providerConfig := configurationValue.PluginConfig[DefaultCaptchaProviderID]
	if key := decodeStringValue(t, providerConfig, "api_key"); key != "secret-value" {
		t.Fatalf("api_key = %q", key)
	}
}

func TestLiteralAPIKeyTypeIsValidated(t *testing.T) {
	isolateEnvironment(t)
	path := writeConfigurationFile(t, `{
		"plugin_config": {
			"lgc.captcha.deepseek_ocr": {"api_key": 42}
		}
	}`)
	_, err := readConfiguration(t, arguments.Invocation{
		Command:       arguments.CommandLogin,
		ConfigPath:    path,
		ConfigPathSet: true,
	})
	if err == nil || !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("error = %v, want ErrUsage", err)
	}
}

func TestCaptchaAPIKeyEnvOverridesLiteralKey(t *testing.T) {
	isolateEnvironment(t)
	path := writeConfigurationFile(t, `{
		"plugin_config": {
			"lgc.captcha.deepseek_ocr": {"api_key": "literal-secret"}
		}
	}`)
	configurationValue, err := readConfiguration(t, arguments.Invocation{
		Command:             arguments.CommandLogin,
		ConfigPath:          path,
		ConfigPathSet:       true,
		CaptchaAPIKeyEnv:    "LGC_OVERRIDE_KEY",
		CaptchaAPIKeyEnvSet: true,
	})
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	providerConfig := configurationValue.PluginConfig[DefaultCaptchaProviderID]
	if _, present := providerConfig["api_key"]; present {
		t.Fatal("--captcha-api-key-env should supersede a literal api_key")
	}
	if reference := decodeStringValue(t, providerConfig, "api_key_ref"); reference != "env:LGC_OVERRIDE_KEY" {
		t.Fatalf("api_key_ref = %q", reference)
	}
}

func TestMultimodalCaptchaRequiresCredential(t *testing.T) {
	isolateEnvironment(t)
	catalog := newFakeCatalog()
	file := DefaultFile(catalog)
	file.PluginConfig[DefaultCaptchaProviderID] = port.ProviderConfig{
		"endpoint": json.RawMessage(`"https://example.test/chat/completions"`),
		"model":    json.RawMessage(`"model-name"`),
	}
	if err := validateFile(file, catalog); err == nil || !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("error = %v, want ErrUsage", err)
	}
}

func TestRoundRobinStrategyWithDistinctProviderOverrides(t *testing.T) {
	isolateEnvironment(t)
	cfg, err := readConfiguration(t, arguments.Invocation{
		Command:                        arguments.CommandLogin,
		CaptchaStrategy:                CaptchaStrategyRoundRobin,
		CaptchaStrategySet:             true,
		CaptchaProviders:               []string{DefaultCaptchaProviderID, MultimodalCaptchaProviderID},
		CaptchaProvidersSet:            true,
		CaptchaDeepSeekOCRBaseURL:      "https://ocr.example.test",
		CaptchaDeepSeekOCRBaseURLSet:   true,
		CaptchaDeepSeekOCRPurpose:      "rich_layout_recognition",
		CaptchaDeepSeekOCRPurposeSet:   true,
		CaptchaDeepSeekOCRAPIKeyEnv:    "LGC_OCR_KEY",
		CaptchaDeepSeekOCRAPIKeyEnvSet: true,
		CaptchaDeepSeekOCRRetries:      2,
		CaptchaDeepSeekOCRRetriesSet:   true,
		CaptchaMultimodalBaseURL:       "https://llm.example.test",
		CaptchaMultimodalBaseURLSet:    true,
		CaptchaModel:                   "custom-vl",
		CaptchaModelSet:                true,
		CaptchaMultimodalRetries:       3,
		CaptchaMultimodalRetriesSet:    true,
	})
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	if cfg.CaptchaStrategy != CaptchaStrategyRoundRobin {
		t.Fatalf("strategy = %q", cfg.CaptchaStrategy)
	}
	if len(cfg.CaptchaProviders) != 2 {
		t.Fatalf("providers = %v", cfg.CaptchaProviders)
	}
	ocrCfg := cfg.PluginConfig[DefaultCaptchaProviderID]
	if got := decodeStringValue(t, ocrCfg, "base_url"); got != "https://ocr.example.test" {
		t.Fatalf("ocr base_url = %q", got)
	}
	if got := decodeStringValue(t, ocrCfg, "purpose"); got != "rich_layout_recognition" {
		t.Fatalf("ocr purpose = %q", got)
	}
	if got := decodeStringValue(t, ocrCfg, "api_key_ref"); got != "env:LGC_OCR_KEY" {
		t.Fatalf("ocr api_key_ref = %q", got)
	}
	mmCfg := cfg.PluginConfig[MultimodalCaptchaProviderID]
	if got := decodeStringValue(t, mmCfg, "base_url"); got != "https://llm.example.test" {
		t.Fatalf("multimodal base_url = %q", got)
	}
	if got := decodeStringValue(t, mmCfg, "model"); got != "custom-vl" {
		t.Fatalf("multimodal model = %q", got)
	}
}

func TestInvalidCaptchaStrategyAndMismatchRejected(t *testing.T) {
	isolateEnvironment(t)
	if _, err := readConfiguration(t, arguments.Invocation{
		Command:            arguments.CommandLogin,
		CaptchaStrategy:    "invalid",
		CaptchaStrategySet: true,
	}); !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("invalid strategy err = %v, want ErrUsage", err)
	}
	if _, err := readConfiguration(t, arguments.Invocation{
		Command:             arguments.CommandLogin,
		CaptchaProviders:    []string{"unknown.provider"},
		CaptchaProvidersSet: true,
	}); !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("unknown provider err = %v, want ErrUsage", err)
	}
	if _, err := readConfiguration(t, arguments.Invocation{
		Command:                      arguments.CommandLogin,
		CaptchaProvider:              MultimodalCaptchaProviderID,
		CaptchaProviderSet:           true,
		CaptchaDeepSeekOCRBaseURL:    "https://ocr.example.test",
		CaptchaDeepSeekOCRBaseURLSet: true,
	}); !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("ocr flag on multimodal err = %v, want ErrUsage", err)
	}
}

func TestMultimodalAPIAndRetryOverrides(t *testing.T) {
	isolateEnvironment(t)
	cfg, err := readConfiguration(t, arguments.Invocation{
		Command:                     arguments.CommandLogin,
		CaptchaProvider:             MultimodalCaptchaProviderID,
		CaptchaProviderSet:          true,
		CaptchaMultimodalAPI:        "anthropics",
		CaptchaMultimodalAPISet:     true,
		CaptchaThinking:             true,
		CaptchaThinkingSet:          true,
		CaptchaMultimodalRetries:    3,
		CaptchaMultimodalRetriesSet: true,
	})
	if err != nil {
		t.Fatalf("readConfiguration multimodal overrides: %v", err)
	}
	mmCfg := cfg.PluginConfig[MultimodalCaptchaProviderID]
	if got := decodeStringValue(t, mmCfg, "api"); got != "anthropics" {
		t.Fatalf("multimodal api = %q, want anthropics", got)
	}
	var retries int
	if err := json.Unmarshal(mmCfg["max_transport_retries"], &retries); err != nil {
		t.Fatalf("decode max_transport_retries: %v", err)
	}
	if retries != 3 {
		t.Fatalf("max_transport_retries = %d, want 3", retries)
	}
}
