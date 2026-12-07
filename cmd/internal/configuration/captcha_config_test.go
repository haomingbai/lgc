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
		Command:            arguments.CommandLogin,
		CaptchaEndpoint:    "https://example.test/v1/tools/ocr",
		CaptchaEndpointSet: true,
		CaptchaAPIKey:      "sk-custom-ocr-key",
		CaptchaAPIKeySet:   true,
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
	if key := decodeStringValue(t, providerConfig, "api_key"); key != "sk-custom-ocr-key" {
		t.Fatalf("api_key = %q", key)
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
	if _, present := providerConfig["api_key"]; !present {
		t.Fatal("default api_key field was lost")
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
			"lgc.captcha.ocr": {"purpose": "rich_layout_recognition"}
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
			"lgc.captcha.ocr": {"api_key": "secret-value"}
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
			"lgc.captcha.ocr": {"api_key": 42}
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

func TestCaptchaAPIKeyOverridesFileKey(t *testing.T) {
	isolateEnvironment(t)
	path := writeConfigurationFile(t, `{
		"plugin_config": {
			"lgc.captcha.ocr": {"api_key": "file-secret"}
		}
	}`)
	configurationValue, err := readConfiguration(t, arguments.Invocation{
		Command:          arguments.CommandLogin,
		ConfigPath:       path,
		ConfigPathSet:    true,
		CaptchaAPIKey:    "cli-override-secret",
		CaptchaAPIKeySet: true,
	})
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	providerConfig := configurationValue.PluginConfig[DefaultCaptchaProviderID]
	if key := decodeStringValue(t, providerConfig, "api_key"); key != "cli-override-secret" {
		t.Fatalf("api_key = %q, want cli-override-secret", key)
	}
}

func TestMultimodalCaptchaRejectsWhitespaceAPIKey(t *testing.T) {
	isolateEnvironment(t)
	catalog := newFakeCatalog()
	file := DefaultFile(catalog)
	file.PluginConfig[DefaultCaptchaProviderID] = port.ProviderConfig{
		"endpoint": json.RawMessage(`"https://example.test/chat/completions"`),
		"model":    json.RawMessage(`"model-name"`),
		"api_key":  json.RawMessage(`"   "`),
	}
	if err := validateFile(file, catalog); err == nil || !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("error = %v, want ErrUsage", err)
	}
}

func TestRoundRobinStrategyWithDistinctProviderOverrides(t *testing.T) {
	isolateEnvironment(t)
	cfg, err := readConfiguration(t, arguments.Invocation{
		Command:                     arguments.CommandLogin,
		CaptchaStrategy:             CaptchaStrategyRoundRobin,
		CaptchaStrategySet:          true,
		CaptchaProviders:            []string{DefaultCaptchaProviderID, MultimodalCaptchaProviderID},
		CaptchaProvidersSet:         true,
		CaptchaOCRBaseURL:           "https://ocr.example.test",
		CaptchaOCRBaseURLSet:        true,
		CaptchaOCRAPI:               "deepseek",
		CaptchaOCRAPISet:            true,
		CaptchaOCRPurpose:           "rich_layout_recognition",
		CaptchaOCRPurposeSet:        true,
		CaptchaOCRAPIKey:            "sk-ocr-key",
		CaptchaOCRAPIKeySet:         true,
		CaptchaOCRRetries:           2,
		CaptchaOCRRetriesSet:        true,
		CaptchaMultimodalBaseURL:    "https://llm.example.test",
		CaptchaMultimodalBaseURLSet: true,
		CaptchaModel:                "custom-vl",
		CaptchaModelSet:             true,
		CaptchaMultimodalAPIKey:     "sk-mm-key",
		CaptchaMultimodalAPIKeySet:  true,
		CaptchaMultimodalRetries:    3,
		CaptchaMultimodalRetriesSet: true,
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
	if got := decodeStringValue(t, ocrCfg, "api_key"); got != "sk-ocr-key" {
		t.Fatalf("ocr api_key = %q", got)
	}
	mmCfg := cfg.PluginConfig[MultimodalCaptchaProviderID]
	if got := decodeStringValue(t, mmCfg, "base_url"); got != "https://llm.example.test" {
		t.Fatalf("multimodal base_url = %q", got)
	}
	if got := decodeStringValue(t, mmCfg, "model"); got != "custom-vl" {
		t.Fatalf("multimodal model = %q", got)
	}
	if got := decodeStringValue(t, mmCfg, "api_key"); got != "sk-mm-key" {
		t.Fatalf("multimodal api_key = %q", got)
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
		Command:              arguments.CommandLogin,
		CaptchaProvider:      MultimodalCaptchaProviderID,
		CaptchaProviderSet:   true,
		CaptchaOCRBaseURL:    "https://ocr.example.test",
		CaptchaOCRBaseURLSet: true,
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

func TestRoundRobinSharedAPIKeyAppliesAcrossDefaultProviders(t *testing.T) {
	isolateEnvironment(t)
	cfg, err := readConfiguration(t, arguments.Invocation{
		Command:            arguments.CommandLogin,
		CaptchaStrategy:    CaptchaStrategyRoundRobin,
		CaptchaStrategySet: true,
		CaptchaAPIKey:      "sk-shared-key",
		CaptchaAPIKeySet:   true,
	})
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	if got := decodeStringValue(t, cfg.PluginConfig[DefaultCaptchaProviderID], "api_key"); got != "sk-shared-key" {
		t.Fatalf("ocr api_key = %q, want sk-shared-key", got)
	}
	if got := decodeStringValue(t, cfg.PluginConfig[MultimodalCaptchaProviderID], "api_key"); got != "sk-shared-key" {
		t.Fatalf("multimodal api_key = %q, want sk-shared-key", got)
	}
}

func TestRoundRobinSharedAPIKeyFromConfigFileWithSpecificOverride(t *testing.T) {
	isolateEnvironment(t)
	path := writeConfigurationFile(t, `{
		"captcha_strategy": "round_robin"
	}`)
	cfg, err := readConfiguration(t, arguments.Invocation{
		Command:                    arguments.CommandSubmit,
		ConfigPath:                 path,
		ConfigPathSet:              true,
		CaptchaAPIKey:              "sk-shared-key",
		CaptchaAPIKeySet:           true,
		CaptchaMultimodalAPIKey:    "sk-mm-override",
		CaptchaMultimodalAPIKeySet: true,
	})
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	if got := decodeStringValue(t, cfg.PluginConfig[DefaultCaptchaProviderID], "api_key"); got != "sk-shared-key" {
		t.Fatalf("ocr api_key = %q, want sk-shared-key", got)
	}
	if got := decodeStringValue(t, cfg.PluginConfig[MultimodalCaptchaProviderID], "api_key"); got != "sk-mm-override" {
		t.Fatalf("multimodal api_key = %q, want sk-mm-override", got)
	}
}

func TestRoundRobinSharedAPIKeyIgnoresSingleCommandProvider(t *testing.T) {
	isolateEnvironment(t)
	path := writeConfigurationFile(t, `{
		"plugins": {
			"captcha": "lgc.captcha.command"
		},
		"plugin_config": {
			"lgc.captcha.command": {
				"executable": "/bin/true",
				"args": ["{image}"]
			}
		}
	}`)
	cfg, err := readConfiguration(t, arguments.Invocation{
		Command:            arguments.CommandLogin,
		ConfigPath:         path,
		ConfigPathSet:      true,
		CaptchaStrategy:    CaptchaStrategyRoundRobin,
		CaptchaStrategySet: true,
		CaptchaAPIKey:      "sk-shared-key",
		CaptchaAPIKeySet:   true,
	})
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	if got := decodeStringValue(t, cfg.PluginConfig[DefaultCaptchaProviderID], "api_key"); got != "sk-shared-key" {
		t.Fatalf("ocr api_key = %q, want sk-shared-key", got)
	}
	if got := decodeStringValue(t, cfg.PluginConfig[MultimodalCaptchaProviderID], "api_key"); got != "sk-shared-key" {
		t.Fatalf("multimodal api_key = %q, want sk-shared-key", got)
	}
	if _, hasKey := cfg.PluginConfig[CommandCaptchaProviderID]["api_key"]; hasKey {
		t.Fatal("command provider unexpectedly received api_key")
	}
}

func TestRoundRobinSharedAPIKeyMixedAndCommandOnlyProviders(t *testing.T) {
	isolateEnvironment(t)
	path := writeConfigurationFile(t, `{
		"plugin_config": {
			"lgc.captcha.command": {
				"executable": "/bin/true",
				"args": ["{image}"]
			}
		}
	}`)

	cfg, err := readConfiguration(t, arguments.Invocation{
		Command:             arguments.CommandLogin,
		ConfigPath:          path,
		ConfigPathSet:       true,
		CaptchaStrategy:     CaptchaStrategyRoundRobin,
		CaptchaStrategySet:  true,
		CaptchaProviders:    []string{DefaultCaptchaProviderID, CommandCaptchaProviderID, DefaultCaptchaProviderID},
		CaptchaProvidersSet: true,
		CaptchaAPIKey:       "sk-ocr-only",
		CaptchaAPIKeySet:    true,
	})
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	if got := decodeStringValue(t, cfg.PluginConfig[DefaultCaptchaProviderID], "api_key"); got != "sk-ocr-only" {
		t.Fatalf("ocr api_key = %q, want sk-ocr-only", got)
	}
	if got := decodeStringValue(t, cfg.PluginConfig[MultimodalCaptchaProviderID], "api_key"); got != "" {
		t.Fatalf("multimodal api_key = %q, want empty", got)
	}

	_, err = readConfiguration(t, arguments.Invocation{
		Command:             arguments.CommandLogin,
		ConfigPath:          path,
		ConfigPathSet:       true,
		CaptchaStrategy:     CaptchaStrategyRoundRobin,
		CaptchaStrategySet:  true,
		CaptchaProviders:    []string{CommandCaptchaProviderID},
		CaptchaProvidersSet: true,
		CaptchaAPIKey:       "sk-rejected",
		CaptchaAPIKeySet:    true,
	})
	if !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("command-only round_robin api_key err = %v, want ErrUsage", err)
	}
}

func TestSingleCommandProviderAndRoundRobinEndpointRejected(t *testing.T) {
	isolateEnvironment(t)
	if _, err := readConfiguration(t, arguments.Invocation{
		Command:            arguments.CommandLogin,
		CaptchaProvider:    CommandCaptchaProviderID,
		CaptchaProviderSet: true,
		CaptchaCommand:     "/bin/true",
		CaptchaCommandSet:  true,
		CaptchaArgs:        []string{"{image}"},
		CaptchaArgsSet:     true,
		CaptchaAPIKey:      "sk-rejected",
		CaptchaAPIKeySet:   true,
	}); !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("single command api_key err = %v, want ErrUsage", err)
	}

	if _, err := readConfiguration(t, arguments.Invocation{
		Command:            arguments.CommandLogin,
		CaptchaStrategy:    CaptchaStrategyRoundRobin,
		CaptchaStrategySet: true,
		CaptchaEndpoint:    "https://example.test/v1/tools/ocr",
		CaptchaEndpointSet: true,
	}); !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("round_robin endpoint err = %v, want ErrUsage", err)
	}
}

func TestCLIProviderOverridesConfigRoundRobinAndCommandInRoundRobin(t *testing.T) {
	isolateEnvironment(t)
	path := writeConfigurationFile(t, `{
		"captcha_strategy": "round_robin",
		"captcha_providers": ["lgc.captcha.ocr", "lgc.captcha.multimodal"]
	}`)

	// Explicit --captcha-provider without --captcha-strategy switches back to single.
	cfg, err := readConfiguration(t, arguments.Invocation{
		Command:            arguments.CommandLogin,
		ConfigPath:         path,
		ConfigPathSet:      true,
		CaptchaProvider:    CommandCaptchaProviderID,
		CaptchaProviderSet: true,
		CaptchaCommand:     "/bin/true",
		CaptchaCommandSet:  true,
		CaptchaArgs:        []string{"{image}"},
		CaptchaArgsSet:     true,
	})
	if err != nil {
		t.Fatalf("Read with --captcha-provider override: %v", err)
	}
	if cfg.CaptchaStrategy != CaptchaStrategySingle {
		t.Fatalf("CaptchaStrategy = %q, want %q", cfg.CaptchaStrategy, CaptchaStrategySingle)
	}
	if cfg.Plugins.Captcha != CommandCaptchaProviderID {
		t.Fatalf("Plugins.Captcha = %q, want %q", cfg.Plugins.Captcha, CommandCaptchaProviderID)
	}

	// Command flags are allowed when round_robin includes lgc.captcha.command.
	rrPath := writeConfigurationFile(t, `{
		"captcha_strategy": "round_robin",
		"captcha_providers": ["lgc.captcha.command", "lgc.captcha.ocr"]
	}`)
	cfg, err = readConfiguration(t, arguments.Invocation{
		Command:           arguments.CommandLogin,
		ConfigPath:        rrPath,
		ConfigPathSet:     true,
		CaptchaCommand:    "/bin/true",
		CaptchaCommandSet: true,
		CaptchaArgs:       []string{"{image}"},
		CaptchaArgsSet:    true,
	})
	if err != nil {
		t.Fatalf("Read with command in round_robin: %v", err)
	}
	if got := decodeStringValue(t, cfg.PluginConfig[CommandCaptchaProviderID], "executable"); got != "/bin/true" {
		t.Fatalf("command executable = %q, want /bin/true", got)
	}

	// Command flags remain rejected when round_robin does not include lgc.captcha.command.
	if _, err := readConfiguration(t, arguments.Invocation{
		Command:           arguments.CommandLogin,
		ConfigPath:        path,
		ConfigPathSet:     true,
		CaptchaCommand:    "/bin/true",
		CaptchaCommandSet: true,
		CaptchaArgs:       []string{"{image}"},
		CaptchaArgsSet:    true,
	}); !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("command flag without command provider in round_robin err = %v, want ErrUsage", err)
	}
}
