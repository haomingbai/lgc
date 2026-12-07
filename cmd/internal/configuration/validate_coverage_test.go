package configuration

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

func TestCoverageValidateFileMatrix(t *testing.T) {
	catalog := newFakeCatalog()
	valid := func() File { return DefaultFile(catalog) }

	tests := []struct {
		name   string
		mutate func(*File)
		want   bool
	}{
		{name: "default", mutate: func(*File) {}, want: true},
		{name: "bad profile", mutate: func(file *File) { file.Profile = "bad profile" }, want: false},
		{name: "dot profile", mutate: func(file *File) { file.Profile = "." }, want: false},
		{name: "dotdot profile", mutate: func(file *File) { file.Profile = ".." }, want: false},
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
			err := validateFile(file, catalog)
			if test.want && err != nil {
				t.Fatalf("validateFile: %v", err)
			}
			if !test.want && !errors.Is(err, domain.ErrUsage) {
				t.Fatalf("error = %v, want usage", err)
			}
		})
	}
}

func TestCoverageValidateFileWithNilCatalog(t *testing.T) {
	file := DefaultFile(nil)
	if err := validateFile(file, nil); err != nil {
		t.Fatalf("validateFile with nil catalog: %v", err)
	}
	file.Plugins.RecordUpdate = "custom.update"
	if err := validateFile(file, nil); !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("record_update with nil catalog error = %v, want usage", err)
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

func TestCoverageCatalogValidationDelegation(t *testing.T) {
	catalog := newFakeCatalog()
	catalog.validators[DefaultSessionStoreProviderID] = func(port.ProviderConfig) error {
		return errors.New("bad session store config")
	}
	file := DefaultFile(catalog)
	err := validateFile(file, catalog)
	if !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("session store validation error = %v, want usage", err)
	}
}

func TestCoverageValidateInactivePluginConfigs(t *testing.T) {
	t.Run("rejects invalid inactive multimodal config", func(t *testing.T) {
		catalog := newFakeCatalog()
		file := DefaultFile(catalog)
		file.Plugins.Captcha = DefaultCaptchaProviderID
		file.PluginConfig[MultimodalCaptchaProviderID]["api_key"] = json.RawMessage(`"   "`)

		err := validateFile(file, catalog)
		if !errors.Is(err, domain.ErrUsage) || !strings.Contains(err.Error(), "plugin_config."+MultimodalCaptchaProviderID) {
			t.Fatalf("error = %v, want usage error for %s", err, MultimodalCaptchaProviderID)
		}
	})

	t.Run("rejects invalid inactive command config", func(t *testing.T) {
		catalog := newFakeCatalog()
		file := DefaultFile(catalog)
		file.Plugins.Captcha = DefaultCaptchaProviderID
		file.PluginConfig[CommandCaptchaProviderID] = port.ProviderConfig{}

		err := validateFile(file, catalog)
		if !errors.Is(err, domain.ErrUsage) || !strings.Contains(err.Error(), "plugin_config."+CommandCaptchaProviderID) {
			t.Fatalf("error = %v, want usage error for %s", err, CommandCaptchaProviderID)
		}
	})

	t.Run("rejects null config on disabled captcha provider", func(t *testing.T) {
		catalog := newFakeCatalog()
		file := DefaultFile(catalog)
		file.Plugins.Captcha = ""
		file.PluginConfig[DefaultCaptchaProviderID] = nil

		err := validateFile(file, catalog)
		if !errors.Is(err, domain.ErrUsage) || !strings.Contains(err.Error(), "plugin_config."+DefaultCaptchaProviderID) {
			t.Fatalf("error = %v, want usage error for %s", err, DefaultCaptchaProviderID)
		}
	})

	t.Run("does not validate active provider twice", func(t *testing.T) {
		catalog := newFakeCatalog()
		calls := map[string]int{}
		for id, orig := range catalog.validators {
			providerID := id
			validator := orig
			catalog.validators[providerID] = func(cfg port.ProviderConfig) error {
				calls[providerID]++
				return validator(cfg)
			}
		}
		file := DefaultFile(catalog)
		file.CaptchaStrategy = CaptchaStrategyRoundRobin
		file.CaptchaProviders = []string{DefaultCaptchaProviderID, DefaultCaptchaProviderID}
		if err := validateFile(file, catalog); err != nil {
			t.Fatalf("validateFile: %v", err)
		}
		if calls[DefaultCaptchaProviderID] != 1 {
			t.Fatalf("validator calls for %s = %d, want 1", DefaultCaptchaProviderID, calls[DefaultCaptchaProviderID])
		}
		if calls[MultimodalCaptchaProviderID] != 1 {
			t.Fatalf("validator calls for %s = %d, want 1", MultimodalCaptchaProviderID, calls[MultimodalCaptchaProviderID])
		}
	})
}
