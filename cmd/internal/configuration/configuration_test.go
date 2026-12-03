package configuration

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
	captchacommand "github.com/haomingbai/lgc/plugin/captcha/command"
	captchamultimodal "github.com/haomingbai/lgc/plugin/captcha/multimodal"
)

type isolatedEnvironment struct {
	configDirectory string
	stateDirectory  string
	homeDirectory   string
}

func isolateEnvironment(t *testing.T) isolatedEnvironment {
	t.Helper()
	environment := isolatedEnvironment{
		configDirectory: t.TempDir(),
		stateDirectory:  t.TempDir(),
		homeDirectory:   t.TempDir(),
	}
	t.Setenv("XDG_CONFIG_HOME", environment.configDirectory)
	t.Setenv("XDG_STATE_HOME", environment.stateDirectory)
	t.Setenv("HOME", environment.homeDirectory)
	return environment
}

func writeConfigurationFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write configuration file: %v", err)
	}
	return path
}

func readConfiguration(t *testing.T, invocation arguments.Invocation) (Configuration, error) {
	t.Helper()
	return NewReader().Read(context.Background(), invocation)
}

func TestReadUsesDefaultsWhenDefaultFileIsMissing(t *testing.T) {
	environment := isolateEnvironment(t)
	configurationValue, err := readConfiguration(t, arguments.Invocation{
		Command: arguments.CommandLogin,
	})
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	if configurationValue.Profile != defaultProfile {
		t.Fatalf("profile = %q", configurationValue.Profile)
	}
	if configurationValue.BaseURL != defaultBaseURL {
		t.Fatalf("base URL = %q", configurationValue.BaseURL)
	}
	if configurationValue.RequestTimeout != 30*time.Second {
		t.Fatalf("request timeout = %v", configurationValue.RequestTimeout)
	}
	if configurationValue.JudgeTimeout != 180*time.Second {
		t.Fatalf("judge timeout = %v", configurationValue.JudgeTimeout)
	}
	if configurationValue.PollInterval != time.Second {
		t.Fatalf("poll interval = %v", configurationValue.PollInterval)
	}
	if configurationValue.CaptchaRetries != 2 {
		t.Fatalf("captcha retries = %d", configurationValue.CaptchaRetries)
	}
	wantSessionDirectory := filepath.Join(environment.stateDirectory, "lgc", "sessions")
	if configurationValue.SessionDir != wantSessionDirectory {
		t.Fatalf("session directory = %q, want %q", configurationValue.SessionDir, wantSessionDirectory)
	}
	if configurationValue.Plugins.Captcha != captchamultimodal.ProviderID {
		t.Fatalf("captcha provider = %q", configurationValue.Plugins.Captcha)
	}
	if configurationValue.Raw == nil {
		t.Fatal("Raw configuration is nil")
	}
}

func TestStaticCommandsDoNotNeedConfigurationEnvironment(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")
	for _, command := range []arguments.Command{
		arguments.CommandHelp,
		arguments.CommandVersion,
	} {
		configurationValue, err := readConfiguration(t, arguments.Invocation{
			Command: command,
		})
		if err != nil {
			t.Fatalf("%s returned error without a configuration environment: %v", command, err)
		}
		if configurationValue.Profile != defaultProfile {
			t.Fatalf("%s profile = %q", command, configurationValue.Profile)
		}
	}
}

func TestDefaultPath(t *testing.T) {
	environment := isolateEnvironment(t)
	path, err := DefaultPath()
	if err != nil {
		t.Fatalf("DefaultPath returned error: %v", err)
	}
	want := filepath.Join(environment.configDirectory, "lgc", "config.json")
	if path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
}

func TestReadExplicitMissingFileIsAnError(t *testing.T) {
	isolateEnvironment(t)
	path := filepath.Join(t.TempDir(), "absent.json")
	_, err := readConfiguration(t, arguments.Invocation{
		Command:       arguments.CommandLogin,
		ConfigPath:    path,
		ConfigPathSet: true,
	})
	if err == nil || !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("error = %v, want ErrUsage", err)
	}
}

func TestReadRejectsUnknownFields(t *testing.T) {
	isolateEnvironment(t)
	path := writeConfigurationFile(t, `{"unknown_field": true}`)
	_, err := readConfiguration(t, arguments.Invocation{
		Command:       arguments.CommandLogin,
		ConfigPath:    path,
		ConfigPathSet: true,
	})
	if err == nil || !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("error = %v, want ErrUsage", err)
	}
}

func TestCommandLineOverridesFile(t *testing.T) {
	isolateEnvironment(t)
	path := writeConfigurationFile(t, `{
		"profile": "file-profile",
		"request_timeout": "45s",
		"language": "C++20",
		"captcha_retries": 7
	}`)

	configurationValue, err := readConfiguration(t, arguments.Invocation{
		Command:           arguments.CommandSubmit,
		ConfigPath:        path,
		ConfigPathSet:     true,
		Profile:           "cli-profile",
		ProfileSet:        true,
		RequestTimeout:    20 * time.Second,
		RequestTimeoutSet: true,
	})
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	if configurationValue.Profile != "cli-profile" {
		t.Fatalf("profile = %q, want cli-profile", configurationValue.Profile)
	}
	if configurationValue.RequestTimeout != 20*time.Second {
		t.Fatalf("request timeout = %v", configurationValue.RequestTimeout)
	}
	if configurationValue.DefaultLanguage != "C++20" {
		t.Fatalf("language = %q", configurationValue.DefaultLanguage)
	}
	if configurationValue.CaptchaRetries != 7 {
		t.Fatalf("captcha retries = %d", configurationValue.CaptchaRetries)
	}

	fileConfiguration, err := readConfiguration(t, arguments.Invocation{
		Command:       arguments.CommandSubmit,
		ConfigPath:    path,
		ConfigPathSet: true,
	})
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	if fileConfiguration.Profile != "file-profile" {
		t.Fatalf("file profile = %q", fileConfiguration.Profile)
	}
	if fileConfiguration.RequestTimeout != 45*time.Second {
		t.Fatalf("file request timeout = %v", fileConfiguration.RequestTimeout)
	}
}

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
	if configurationValue.Plugins.Captcha != captchamultimodal.ProviderID {
		t.Fatalf("captcha provider = %q", configurationValue.Plugins.Captcha)
	}
	providerConfig := configurationValue.PluginConfig[captchamultimodal.ProviderID]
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
		CaptchaProvider:    captchacommand.ProviderID,
		CaptchaProviderSet: true,
		CaptchaCommand:     "/bin/true",
		CaptchaCommandSet:  true,
		CaptchaArgs:        []string{"argument", "{image}"},
		CaptchaArgsSet:     true,
	})
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	if configurationValue.Plugins.Captcha != captchacommand.ProviderID {
		t.Fatalf("captcha provider = %q", configurationValue.Plugins.Captcha)
	}
	providerConfig := configurationValue.PluginConfig[captchacommand.ProviderID]
	if executable := decodeStringValue(t, providerConfig, "executable"); executable != "/bin/true" {
		t.Fatalf("executable = %q", executable)
	}
}

func TestCaptchaOverrideRejectedForOtherProvider(t *testing.T) {
	isolateEnvironment(t)
	_, err := readConfiguration(t, arguments.Invocation{
		Command:            arguments.CommandLogin,
		CaptchaProvider:    captchacommand.ProviderID,
		CaptchaProviderSet: true,
		CaptchaEndpoint:    "https://example.test/chat",
		CaptchaEndpointSet: true,
	})
	if err == nil || !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("error = %v, want ErrUsage", err)
	}
}

func TestCaptchaArgumentPlaceholderValidation(t *testing.T) {
	isolateEnvironment(t)
	_, err := readConfiguration(t, arguments.Invocation{
		Command:            arguments.CommandLogin,
		CaptchaProvider:    captchacommand.ProviderID,
		CaptchaProviderSet: true,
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
	providerConfig := configurationValue.PluginConfig[captchamultimodal.ProviderID]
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
	providerConfig := configurationValue.PluginConfig[captchamultimodal.ProviderID]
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
	providerConfig := configurationValue.PluginConfig[captchamultimodal.ProviderID]
	if _, present := providerConfig["api_key"]; present {
		t.Fatal("--captcha-api-key-env should supersede a literal api_key")
	}
	if reference := decodeStringValue(t, providerConfig, "api_key_ref"); reference != "env:LGC_OVERRIDE_KEY" {
		t.Fatalf("api_key_ref = %q", reference)
	}
}

func TestMultimodalCaptchaRequiresCredential(t *testing.T) {
	isolateEnvironment(t)
	file := DefaultFile()
	file.PluginConfig[captchamultimodal.ProviderID] = port.ProviderConfig{
		"endpoint": json.RawMessage(`"https://example.test/chat/completions"`),
		"model":    json.RawMessage(`"model-name"`),
	}
	if err := validateFile(file); err == nil || !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("error = %v, want ErrUsage", err)
	}
}

func TestPluginSelectionValidation(t *testing.T) {
	isolateEnvironment(t)
	path := writeConfigurationFile(t, `{"plugins": {"captcha": "unknown.provider"}}`)
	_, err := readConfiguration(t, arguments.Invocation{
		Command:       arguments.CommandLogin,
		ConfigPath:    path,
		ConfigPathSet: true,
	})
	if err == nil || !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("error = %v, want ErrUsage", err)
	}
}

func TestBaseURLValidation(t *testing.T) {
	isolateEnvironment(t)
	path := writeConfigurationFile(t, `{"base_url": "http://example.com"}`)
	if _, err := readConfiguration(t, arguments.Invocation{
		Command:       arguments.CommandLogin,
		ConfigPath:    path,
		ConfigPathSet: true,
	}); err == nil || !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("http base URL outside localhost should fail, got %v", err)
	}

	path = writeConfigurationFile(t, `{"base_url": "http://127.0.0.1:8080"}`)
	if _, err := readConfiguration(t, arguments.Invocation{
		Command:       arguments.CommandLogin,
		ConfigPath:    path,
		ConfigPathSet: true,
	}); err != nil {
		t.Fatalf("localhost http base URL should be accepted: %v", err)
	}
}

func TestInvalidDurationIsRejected(t *testing.T) {
	isolateEnvironment(t)
	path := writeConfigurationFile(t, `{"request_timeout": "soon"}`)
	_, err := readConfiguration(t, arguments.Invocation{
		Command:       arguments.CommandLogin,
		ConfigPath:    path,
		ConfigPathSet: true,
	})
	if err == nil || !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("error = %v, want ErrUsage", err)
	}
}

func TestConfigInitAndPathDoNotReadExistingFile(t *testing.T) {
	isolateEnvironment(t)
	path := writeConfigurationFile(t, `not json`)
	for _, command := range []arguments.Command{
		arguments.CommandConfigInit,
		arguments.CommandConfigPath,
	} {
		configurationValue, err := readConfiguration(t, arguments.Invocation{
			Command:       command,
			ConfigPath:    path,
			ConfigPathSet: true,
		})
		if err != nil {
			t.Fatalf("%s returned error: %v", command, err)
		}
		if configurationValue.Path != path {
			t.Fatalf("%s path = %q", command, configurationValue.Path)
		}
	}
}

func TestEncodeDefaultFile(t *testing.T) {
	encoded, err := Encode(DefaultFile())
	if err != nil {
		t.Fatalf("Encode returned error: %v", err)
	}
	text := string(encoded)
	for _, fragment := range []string{
		captchamultimodal.ProviderID,
		`"session_store"`,
		`"profile": "default"`,
	} {
		if !strings.Contains(text, fragment) {
			t.Fatalf("encoded configuration is missing %q:\n%s", fragment, text)
		}
	}
	var decoded File
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decoded); err != nil {
		t.Fatalf("decode encoded configuration: %v", err)
	}
	if decoded.BaseURL != defaultBaseURL {
		t.Fatalf("decoded base URL = %q", decoded.BaseURL)
	}
}

func TestEffectiveFileRedactsAPIKey(t *testing.T) {
	configurationValue := Configuration{
		Profile:        "default",
		BaseURL:        defaultBaseURL,
		RequestTimeout: 30 * time.Second,
		JudgeTimeout:   180 * time.Second,
		PollInterval:   time.Second,
		CaptchaRetries: 2,
		PluginConfig: map[string]port.ProviderConfig{
			captchamultimodal.ProviderID: {
				"api_key": json.RawMessage(`"secret-value"`),
				"model":   json.RawMessage(`"model-name"`),
			},
		},
	}
	file := EffectiveFile(configurationValue)
	if _, present := file.PluginConfig[captchamultimodal.ProviderID]["api_key"]; present {
		t.Fatal("EffectiveFile exposed a resolved api_key")
	}
	if file.PluginConfig[captchamultimodal.ProviderID]["model"] == nil {
		t.Fatal("EffectiveFile dropped a non-secret field")
	}
}

func decodeStringValue(t *testing.T, providerConfig port.ProviderConfig, key string) string {
	t.Helper()
	raw, present := providerConfig[key]
	if !present {
		return ""
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("decode %s: %v", key, err)
	}
	return value
}
