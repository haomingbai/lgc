package configuration

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
	captchacommand "github.com/haomingbai/lgc/plugin/captcha/command"
	captchamultimodal "github.com/haomingbai/lgc/plugin/captcha/multimodal"
)

func covConfigRaw(value any) json.RawMessage {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return encoded
}

func covConfigProvider(values map[string]any) port.ProviderConfig {
	config := make(port.ProviderConfig, len(values))
	for key, value := range values {
		config[key] = covConfigRaw(value)
	}
	return config
}

func TestCoverageValidateFileMatrix(t *testing.T) {
	valid := func() File { return DefaultFile() }

	tests := []struct {
		name   string
		mutate func(*File)
		want   bool
	}{
		{name: "default", mutate: func(*File) {}, want: true},
		{name: "bad profile", mutate: func(file *File) { file.Profile = "bad profile" }, want: false},
		{name: "negative retries", mutate: func(file *File) { file.CaptchaRetries = -1 }, want: false},
		{name: "unknown captcha", mutate: func(file *File) { file.Plugins.Captcha = "nope" }, want: false},
		{name: "unknown session store", mutate: func(file *File) { file.Plugins.SessionStore = "nope" }, want: false},
		{name: "unknown problem loader", mutate: func(file *File) { file.Plugins.ProblemLoader = "nope" }, want: false},
		{name: "record update", mutate: func(file *File) { file.Plugins.RecordUpdate = "x" }, want: false},
		{name: "unknown plugin config", mutate: func(file *File) {
			file.PluginConfig["unknown.provider"] = port.ProviderConfig{}
		}, want: false},
		{name: "empty captcha selection", mutate: func(file *File) {
			file.Plugins.Captcha = ""
		}, want: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			file := valid()
			test.mutate(&file)
			err := validateFile(file)
			if test.want && err != nil {
				t.Fatalf("validateFile: %v", err)
			}
			if !test.want && !errors.Is(err, domain.ErrUsage) {
				t.Fatalf("error = %v, want usage", err)
			}
		})
	}
}

func TestCoverageValidateBaseURL(t *testing.T) {
	valid := []string{"https://example.com", "http://localhost:8080", "http://127.0.0.1", "http://[::1]:80"}
	for _, value := range valid {
		if err := validateBaseURL(value); err != nil {
			t.Fatalf("validateBaseURL(%q): %v", value, err)
		}
	}
	invalid := []string{
		"://bad", "ftp://example.com", "https://", "https://user:pass@example.com",
		"https://example.com/?q=1", "https://example.com/#f", "http://example.com",
	}
	for _, value := range invalid {
		if err := validateBaseURL(value); !errors.Is(err, domain.ErrUsage) {
			t.Fatalf("validateBaseURL(%q) = %v, want usage", value, err)
		}
	}
}

func TestCoverageKnownProviderAndSelection(t *testing.T) {
	for _, providerID := range []string{
		captchacommand.ProviderID,
		captchamultimodal.ProviderID,
		"lgc.sessionstore.file",
		"lgc.problem.http",
	} {
		if !knownProviderID(providerID) {
			t.Fatalf("knownProviderID(%q) = false", providerID)
		}
	}
	if knownProviderID("unknown") {
		t.Fatal("knownProviderID accepted an unknown provider")
	}
	if err := validatePluginSelection(PluginSelection{
		Captcha:       captchacommand.ProviderID,
		SessionStore:  "lgc.sessionstore.file",
		ProblemLoader: "lgc.problem.http",
	}); err != nil {
		t.Fatalf("valid selection: %v", err)
	}
}

func TestCoverageCommandCaptchaValidation(t *testing.T) {
	valid := covConfigProvider(map[string]any{
		"executable":       "/bin/true",
		"args":             []string{"{image}"},
		"timeout":          "5s",
		"max_stdout_bytes": 1024,
		"max_stderr_bytes": 1024,
		"working_dir":      "/tmp",
		"env_allowlist":    []string{"PATH"},
	})
	if err := validateCommandCaptchaConfig(valid); err != nil {
		t.Fatalf("valid config: %v", err)
	}
	if err := validateCommandCaptchaConfig(covConfigProvider(map[string]any{
		"executable": "/bin/true", "args": []string{"{image}"},
	})); err != nil {
		t.Fatalf("minimal config: %v", err)
	}

	tests := []struct {
		name   string
		config port.ProviderConfig
	}{
		{name: "nil", config: nil},
		{name: "missing executable", config: covConfigProvider(map[string]any{"args": []string{"{image}"}})},
		{name: "executable type", config: covConfigProvider(map[string]any{"executable": 1, "args": []string{"{image}"}})},
		{name: "missing args", config: covConfigProvider(map[string]any{"executable": "/bin/true"})},
		{name: "args type", config: covConfigProvider(map[string]any{"executable": "/bin/true", "args": "x"})},
		{name: "no placeholder", config: covConfigProvider(map[string]any{"executable": "/bin/true", "args": []string{"x"}})},
		{name: "two placeholders", config: covConfigProvider(map[string]any{"executable": "/bin/true", "args": []string{"{image}", "{image}"}})},
		{name: "timeout", config: covConfigProvider(map[string]any{"executable": "/bin/true", "args": []string{"{image}"}, "timeout": "soon"})},
		{name: "zero timeout", config: covConfigProvider(map[string]any{"executable": "/bin/true", "args": []string{"{image}"}, "timeout": "0s"})},
		{name: "stdout", config: covConfigProvider(map[string]any{"executable": "/bin/true", "args": []string{"{image}"}, "max_stdout_bytes": 0})},
		{name: "stderr", config: covConfigProvider(map[string]any{"executable": "/bin/true", "args": []string{"{image}"}, "max_stderr_bytes": "x"})},
		{name: "working dir", config: covConfigProvider(map[string]any{"executable": "/bin/true", "args": []string{"{image}"}, "working_dir": 1})},
		{name: "env allowlist", config: covConfigProvider(map[string]any{"executable": "/bin/true", "args": []string{"{image}"}, "env_allowlist": "x"})},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := validateCommandCaptchaConfig(test.config); !errors.Is(err, domain.ErrUsage) {
				t.Fatalf("error = %v, want usage", err)
			}
		})
	}
}

func TestCoverageMultimodalCaptchaValidation(t *testing.T) {
	valid := covConfigProvider(map[string]any{
		"endpoint":              "https://example.com/chat",
		"model":                 "model",
		"api_key":               "literal",
		"timeout":               "5s",
		"max_response_bytes":    1024,
		"max_answer_bytes":      10,
		"max_output_tokens":     10,
		"max_transport_retries": 0,
		"disable_thinking":      true,
		"prompt":                "answer",
	})
	if err := validateMultimodalCaptchaConfig(valid); err != nil {
		t.Fatalf("valid config: %v", err)
	}
	if err := validateMultimodalCaptchaConfig(covConfigProvider(map[string]any{
		"endpoint":    "http://localhost:8080/chat",
		"model":       "model",
		"api_key_ref": "env:KEY",
	})); err != nil {
		t.Fatalf("localhost config: %v", err)
	}

	tests := []struct {
		name   string
		config port.ProviderConfig
	}{
		{name: "nil", config: nil},
		{name: "missing endpoint", config: covConfigProvider(map[string]any{"model": "m", "api_key": "k"})},
		{name: "endpoint type", config: covConfigProvider(map[string]any{"endpoint": 1, "model": "m", "api_key": "k"})},
		{name: "endpoint scheme", config: covConfigProvider(map[string]any{"endpoint": "http://example.com", "model": "m", "api_key": "k"})},
		{name: "endpoint host", config: covConfigProvider(map[string]any{"endpoint": "https://", "model": "m", "api_key": "k"})},
		{name: "endpoint credentials", config: covConfigProvider(map[string]any{"endpoint": "https://u:p@example.com", "model": "m", "api_key": "k"})},
		{name: "missing model", config: covConfigProvider(map[string]any{"endpoint": "https://example.com", "api_key": "k"})},
		{name: "empty model", config: covConfigProvider(map[string]any{"endpoint": "https://example.com", "model": " ", "api_key": "k"})},
		{name: "model type", config: covConfigProvider(map[string]any{"endpoint": "https://example.com", "model": 1, "api_key": "k"})},
		{name: "key type", config: covConfigProvider(map[string]any{"endpoint": "https://example.com", "model": "m", "api_key": 1})},
		{name: "empty key", config: covConfigProvider(map[string]any{"endpoint": "https://example.com", "model": "m", "api_key": " "})},
		{name: "ref type", config: covConfigProvider(map[string]any{"endpoint": "https://example.com", "model": "m", "api_key_ref": 1})},
		{name: "ref format", config: covConfigProvider(map[string]any{"endpoint": "https://example.com", "model": "m", "api_key_ref": "KEY"})},
		{name: "no credential", config: covConfigProvider(map[string]any{"endpoint": "https://example.com", "model": "m"})},
		{name: "bad timeout", config: covConfigProvider(map[string]any{"endpoint": "https://example.com", "model": "m", "api_key": "k", "timeout": "soon"})},
		{name: "bad response bound", config: covConfigProvider(map[string]any{"endpoint": "https://example.com", "model": "m", "api_key": "k", "max_response_bytes": 0})},
		{name: "bad answer bound", config: covConfigProvider(map[string]any{"endpoint": "https://example.com", "model": "m", "api_key": "k", "max_answer_bytes": "x"})},
		{name: "bad output tokens", config: covConfigProvider(map[string]any{"endpoint": "https://example.com", "model": "m", "api_key": "k", "max_output_tokens": -1})},
		{name: "bad retries", config: covConfigProvider(map[string]any{"endpoint": "https://example.com", "model": "m", "api_key": "k", "max_transport_retries": -1})},
		{name: "bad thinking", config: covConfigProvider(map[string]any{"endpoint": "https://example.com", "model": "m", "api_key": "k", "disable_thinking": 1})},
		{name: "bad prompt", config: covConfigProvider(map[string]any{"endpoint": "https://example.com", "model": "m", "api_key": "k", "prompt": 1})},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := validateMultimodalCaptchaConfig(test.config); !errors.Is(err, domain.ErrUsage) {
				t.Fatalf("error = %v, want usage", err)
			}
		})
	}
}

func TestCoverageValidateEndpoint(t *testing.T) {
	for _, value := range []string{
		"https://example.com/chat",
		"http://localhost/chat",
		"http://127.0.0.1/chat",
		"http://[::1]/chat",
	} {
		if err := validateEndpoint(value); err != nil {
			t.Fatalf("validateEndpoint(%q): %v", value, err)
		}
	}
	for _, value := range []string{
		"://bad", "ftp://example.com", "https://", "https://user:pass@example.com",
		"http://example.com",
	} {
		if err := validateEndpoint(value); !errors.Is(err, domain.ErrUsage) {
			t.Fatalf("validateEndpoint(%q) = %v, want usage", value, err)
		}
	}
}

func TestCoverageDecodeConfigurationHelpers(t *testing.T) {
	config := covConfigProvider(map[string]any{
		"string":   "value",
		"strings":  []string{"a", "b"},
		"bool":     true,
		"duration": "5s",
		"positive": 3,
		"zero":     0,
	})
	if value, present, err := decodeConfigString(config, "p", "string"); err != nil || !present || value != "value" {
		t.Fatalf("decodeConfigString = %q, %v, %v", value, present, err)
	}
	if _, present, err := decodeConfigString(config, "p", "missing"); err != nil || present {
		t.Fatalf("missing string = %v, %v", present, err)
	}
	if values, present, err := decodeConfigStrings(config, "p", "strings"); err != nil || !present || len(values) != 2 {
		t.Fatalf("decodeConfigStrings = %v, %v, %v", values, present, err)
	}
	if value, present, err := decodeConfigBool(config, "p", "bool"); err != nil || !present || !value {
		t.Fatalf("decodeConfigBool = %v, %v, %v", value, present, err)
	}
	if err := validateOptionalDuration(config, "p", "duration"); err != nil {
		t.Fatalf("validateOptionalDuration: %v", err)
	}
	if err := validateOptionalPositiveInteger(config, "p", "positive"); err != nil {
		t.Fatalf("validateOptionalPositiveInteger: %v", err)
	}
	if err := validateOptionalPositiveInteger(config, "p", "missing"); err != nil {
		t.Fatalf("missing positive: %v", err)
	}
	if err := validateOptionalNonNegativeInteger(config, "p", "zero"); err != nil {
		t.Fatalf("validateOptionalNonNegativeInteger: %v", err)
	}
}
