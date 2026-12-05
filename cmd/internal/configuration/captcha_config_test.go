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
	if configurationValue.Plugins.Captcha != DefaultCaptchaProviderID {
		t.Fatalf("captcha provider = %q", configurationValue.Plugins.Captcha)
	}
	providerConfig := configurationValue.PluginConfig[DefaultCaptchaProviderID]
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
		t.Fatalf("command override on multimodal error = %v, want ErrUsage", err)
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
			"lgc.captcha.multimodal": {"model": "custom-model"}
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
	if model := decodeStringValue(t, providerConfig, "model"); model != "custom-model" {
		t.Fatalf("model = %q", model)
	}
	if endpoint := decodeStringValue(t, providerConfig, "endpoint"); endpoint == "" {
		t.Fatal("default endpoint was lost")
	}
}

func TestLiteralAPIKeyIsAccepted(t *testing.T) {
	isolateEnvironment(t)
	path := writeConfigurationFile(t, `{
		"plugin_config": {
			"lgc.captcha.multimodal": {"api_key": "secret-value"}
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
			"lgc.captcha.multimodal": {"api_key": 42}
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
			"lgc.captcha.multimodal": {"api_key": "literal-secret"}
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
