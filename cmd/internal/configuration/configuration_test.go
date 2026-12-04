package configuration

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
	captchamultimodal "github.com/haomingbai/lgc/plugin/captcha/multimodal"
)

type isolatedEnvironment struct {
	configDirectory string
	stateDirectory  string
	homeDirectory   string
	roamingAppData  string
	localAppData    string
}

func isolateEnvironment(t *testing.T) isolatedEnvironment {
	t.Helper()
	environment := isolatedEnvironment{
		configDirectory: t.TempDir(),
		stateDirectory:  t.TempDir(),
		homeDirectory:   t.TempDir(),
		roamingAppData:  t.TempDir(),
		localAppData:    t.TempDir(),
	}
	t.Setenv("XDG_CONFIG_HOME", environment.configDirectory)
	t.Setenv("XDG_STATE_HOME", environment.stateDirectory)
	t.Setenv("HOME", environment.homeDirectory)
	t.Setenv("APPDATA", environment.roamingAppData)
	t.Setenv("LOCALAPPDATA", environment.localAppData)
	return environment
}

// expectedConfigDirectory mirrors the documented per-platform policy so the
// default-path assertions hold on every platform CI tests.
func (environment isolatedEnvironment) expectedConfigDirectory() string {
	switch runtime.GOOS {
	case "windows":
		return filepath.Join(environment.roamingAppData, "lgc")
	case "darwin":
		return filepath.Join(
			environment.homeDirectory,
			"Library",
			"Application Support",
			"lgc",
		)
	default:
		return filepath.Join(environment.configDirectory, "lgc")
	}
}

func (environment isolatedEnvironment) expectedSessionDirectory() string {
	switch runtime.GOOS {
	case "windows":
		return filepath.Join(environment.localAppData, "lgc", "sessions")
	case "darwin":
		return filepath.Join(
			environment.homeDirectory,
			"Library",
			"Application Support",
			"lgc",
			"sessions",
		)
	default:
		return filepath.Join(environment.stateDirectory, "lgc", "sessions")
	}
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
	wantSessionDirectory := environment.expectedSessionDirectory()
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
	want := filepath.Join(environment.expectedConfigDirectory(), "config.json")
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
