package configuration

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
	captchamultimodal "github.com/haomingbai/lgc/plugin/captcha/multimodal"
)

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
