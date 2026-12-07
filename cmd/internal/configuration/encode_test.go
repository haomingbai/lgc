package configuration

import (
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
	reader := NewReader(newFakeCatalog())
	encoded, err := Encode(reader.DefaultFile())
	if err != nil {
		t.Fatalf("Encode returned error: %v", err)
	}
	text := string(encoded)
	for _, fragment := range []string{
		DefaultCaptchaProviderID,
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
			DefaultCaptchaProviderID: {
				"api_key": json.RawMessage(`"secret-value"`),
				"model":   json.RawMessage(`"model-name"`),
			},
		},
	}
	file := EffectiveFile(configurationValue)
	if _, present := file.PluginConfig[DefaultCaptchaProviderID]["api_key"]; present {
		t.Fatal("EffectiveFile exposed a resolved api_key")
	}
	if file.PluginConfig[DefaultCaptchaProviderID]["model"] == nil {
		t.Fatal("EffectiveFile dropped a non-secret field")
	}
}

func TestEncodeEffectivePreservesZeroValuesAndRoundTrips(t *testing.T) {
	isolateEnvironment(t)
	configurationValue := Configuration{
		Profile:         "default",
		BaseURL:         defaultBaseURL,
		RequestTimeout:  30 * time.Second,
		JudgeTimeout:    180 * time.Second,
		PollInterval:    time.Second,
		CaptchaRetries:  0,
		CaptchaStrategy: CaptchaStrategySingle,
		SessionDir:      filepath.Join(t.TempDir(), "sessions"),
		Plugins: PluginSelection{
			Captcha:       "",
			SessionStore:  DefaultSessionStoreProviderID,
			ProblemLoader: DefaultProblemLoaderProviderID,
		},
		PluginConfig: map[string]port.ProviderConfig{
			DefaultCaptchaProviderID: {
				"endpoint": json.RawMessage(`"https://example.test/ocr"`),
				"api_key":  json.RawMessage(`"secret-value"`),
				"model":    json.RawMessage(`"model-name"`),
			},
			MultimodalCaptchaProviderID: {
				"endpoint": json.RawMessage(`"https://example.test/chat"`),
				"model":    json.RawMessage(`"vl-model"`),
				"api_key":  json.RawMessage(`""`),
			},
		},
	}

	encoded, err := EncodeEffective(configurationValue)
	if err != nil {
		t.Fatalf("EncodeEffective returned error: %v", err)
	}
	text := string(encoded)
	for _, fragment := range []string{
		`"captcha_retries": 0`,
		`"captcha": ""`,
	} {
		if !strings.Contains(text, fragment) {
			t.Fatalf("encoded configuration is missing %q:\n%s", fragment, text)
		}
	}
	if strings.Contains(text, "secret-value") || strings.Contains(text, `"api_key"`) {
		t.Fatalf("EncodeEffective exposed api_key:\n%s", text)
	}

	roundTripPath := filepath.Join(t.TempDir(), "roundtrip.json")
	if err := os.WriteFile(roundTripPath, encoded, 0o600); err != nil {
		t.Fatalf("write round-trip configuration: %v", err)
	}
	reloaded, err := readConfiguration(t, arguments.Invocation{
		Command:       arguments.CommandConfigShow,
		ConfigPath:    roundTripPath,
		ConfigPathSet: true,
	})
	if err != nil {
		t.Fatalf("read round-tripped configuration: %v", err)
	}
	if reloaded.CaptchaRetries != 0 {
		t.Fatalf("reloaded captcha_retries = %d, want 0", reloaded.CaptchaRetries)
	}
	if reloaded.Plugins.Captcha != "" {
		t.Fatalf("reloaded plugins.captcha = %q, want empty", reloaded.Plugins.Captcha)
	}
}

func TestEncodeEffectiveMarshalError(t *testing.T) {
	_, err := EncodeEffective(Configuration{
		PluginConfig: map[string]port.ProviderConfig{
			"provider": {"bad": json.RawMessage(`{`)},
		},
	})
	if err == nil {
		t.Fatal("EncodeEffective accepted invalid raw JSON")
	}
}

func TestFinalizeSyncsSessionDirWithFileSessionStoreRoot(t *testing.T) {
	isolateEnvironment(t)
	catalog := newFakeCatalog()

	t.Run("syncs unset session_dir with file store root", func(t *testing.T) {
		customRoot := filepath.Join(t.TempDir(), "store-root")
		path := writeConfigurationFile(t, `{
			"plugin_config": {
				"lgc.sessionstore.file": {"root": "`+customRoot+`"}
			}
		}`)
		cfg, err := readConfiguration(t, arguments.Invocation{
			Command:       arguments.CommandConfigShow,
			ConfigPath:    path,
			ConfigPathSet: true,
		})
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if cfg.SessionDir != customRoot {
			t.Fatalf("SessionDir = %q, want %q", cfg.SessionDir, customRoot)
		}
		encoded, err := EncodeEffective(cfg)
		if err != nil {
			t.Fatalf("EncodeEffective: %v", err)
		}
		if !strings.Contains(string(encoded), `"session_dir": "`+customRoot+`"`) {
			t.Fatalf("config show output did not include synced session_dir:\n%s", encoded)
		}
	})

	t.Run("prefers file store root over mismatched session_dir", func(t *testing.T) {
		file := DefaultFile(catalog)
		file.SessionDir = filepath.Join(t.TempDir(), "ignored-session-dir")
		customRoot := filepath.Join(t.TempDir(), "effective-store-root")
		file.PluginConfig[DefaultSessionStoreProviderID]["root"] = json.RawMessage(`"` + customRoot + `"`)

		cfg, err := finalize(file, "path", nil, catalog)
		if err != nil {
			t.Fatalf("finalize: %v", err)
		}
		if cfg.SessionDir != customRoot {
			t.Fatalf("SessionDir = %q, want %q", cfg.SessionDir, customRoot)
		}
	})

	t.Run("ignores blank root and non-file session store", func(t *testing.T) {
		file := DefaultFile(catalog)
		topLevel := filepath.Join(t.TempDir(), "top-level")
		file.SessionDir = topLevel
		file.PluginConfig[DefaultSessionStoreProviderID]["root"] = json.RawMessage(`"   "`)

		cfg, err := finalize(file, "path", nil, catalog)
		if err != nil {
			t.Fatalf("finalize with blank root: %v", err)
		}
		if cfg.SessionDir != topLevel {
			t.Fatalf("SessionDir = %q, want %q", cfg.SessionDir, topLevel)
		}

		file.Plugins.SessionStore = "custom.store"
		file.PluginConfig[DefaultSessionStoreProviderID]["root"] = json.RawMessage(`"/tmp/unused-file-root"`)
		if err := validatePluginConfigs(file, catalog); err != nil {
			t.Fatalf("validatePluginConfigs: %v", err)
		}
		// Bypass selection validation on custom.store by checking configuredSessionRoot directly.
		if got := configuredSessionRoot(file); got != "" {
			t.Fatalf("configuredSessionRoot for non-file store = %q, want empty", got)
		}
	})
}
