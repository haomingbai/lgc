package configuration

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

func TestCoverageResolvePathError(t *testing.T) {
	_, err := NewReader(newFakeCatalog()).Read(context.Background(), arguments.Invocation{
		Command:       arguments.CommandLogin,
		ConfigPath:    "   ",
		ConfigPathSet: true,
	})
	if !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("error = %v, want usage", err)
	}
}

func TestCoverageLoadFileErrors(t *testing.T) {
	catalog := newFakeCatalog()
	if _, _, err := loadFile(t.TempDir(), false, catalog); !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("directory read error = %v", err)
	}
	for name, content := range map[string]string{
		"malformed": `{`,
		"trailing":  `{"profile":"default"} {}`,
	} {
		path := writeConfigurationFile(t, content)
		if _, _, err := loadFile(path, true, catalog); !errors.Is(err, domain.ErrUsage) {
			t.Fatalf("%s error = %v", name, err)
		}
	}

	path := writeConfigurationFile(t, `{"plugin_config":{"lgc.captcha.deepseek_ocr":null}}`)
	file, found, err := loadFile(path, true, catalog)
	if err != nil || !found {
		t.Fatalf("null provider: %v, %v", found, err)
	}
	if file.PluginConfig[DefaultCaptchaProviderID] != nil {
		t.Fatal("null provider config was not preserved as nil")
	}

	path = writeConfigurationFile(t, `{"plugin_config":{"lgc.captcha.deepseek_ocr":{"purpose":"rich_layout_recognition"}}}`)
	file, _, err = loadFile(path, true, catalog)
	if err != nil {
		t.Fatalf("partial provider: %v", err)
	}
	providerConfig := file.PluginConfig[DefaultCaptchaProviderID]
	if string(providerConfig["purpose"]) != `"rich_layout_recognition"` {
		t.Fatalf("purpose = %s", providerConfig["purpose"])
	}
	if _, present := providerConfig["endpoint"]; !present {
		t.Fatal("partial provider lost the default endpoint")
	}
}

func TestCoverageMergeDefaultProviderConfigs(t *testing.T) {
	catalog := newFakeCatalog()
	directory := &File{PluginConfig: nil}
	mergeDefaultProviderConfigs(
		[]byte(`{"plugin_config":{"lgc.captcha.deepseek_ocr":{"purpose":"rich_layout_recognition"}}}`),
		directory,
		catalog,
	)
	if directory.PluginConfig == nil {
		t.Fatal("nil plugin config map was not initialized")
	}
	nullTarget := &File{PluginConfig: nil}
	mergeDefaultProviderConfigs(
		[]byte(`{"plugin_config":{"lgc.captcha.deepseek_ocr":null}}`),
		nullTarget,
		catalog,
	)
	if nullTarget.PluginConfig == nil {
		t.Fatal("nil plugin config map was not initialized for null entry")
	}
	// Malformed top-level data is ignored because loadFile already parsed it.
	mergeDefaultProviderConfigs([]byte(`{`), &File{}, catalog)
	// A provider value that is valid JSON but not an object keeps its defaults.
	kept := DefaultFile(catalog)
	mergeDefaultProviderConfigs(
		[]byte(`{"plugin_config":{"lgc.captcha.deepseek_ocr":42}}`),
		&kept,
		catalog,
	)
	if _, present := kept.PluginConfig[DefaultCaptchaProviderID]["endpoint"]; !present {
		t.Fatal("non-object provider discarded the defaults")
	}
}

func TestCoverageApplyOverridesAllFields(t *testing.T) {
	file := DefaultFile(newFakeCatalog())
	file.PluginConfig[MultimodalCaptchaProviderID]["api_key"] = json.RawMessage(`"literal"`)
	invocation := arguments.Invocation{
		ProfileSet:          true,
		Profile:             "profile",
		RequestTimeoutSet:   true,
		RequestTimeout:      time.Second,
		JudgeTimeoutSet:     true,
		JudgeTimeout:        2 * time.Second,
		PollIntervalSet:     true,
		PollInterval:        3 * time.Second,
		AccountSet:          true,
		Account:             "account",
		LanguageSet:         true,
		Language:            "C++20",
		CaptchaRetriesSet:   true,
		CaptchaRetries:      4,
		CaptchaProviderSet:  true,
		CaptchaProvider:     MultimodalCaptchaProviderID,
		CaptchaEndpointSet:  true,
		CaptchaEndpoint:     "https://example.test/chat",
		CaptchaModelSet:     true,
		CaptchaModel:        "model",
		CaptchaAPIKeyEnvSet: true,
		CaptchaAPIKeyEnv:    "KEY",
		CaptchaThinkingSet:  true,
		CaptchaThinking:     true,
	}
	if err := applyOverrides(&file, invocation); err != nil {
		t.Fatalf("applyOverrides: %v", err)
	}
	if file.Profile != "profile" || file.Account != "account" ||
		file.Language != "C++20" || file.CaptchaRetries != 4 ||
		file.RequestTimeout != "1s" || file.JudgeTimeout != "2s" ||
		file.PollInterval != "3s" {
		t.Fatalf("file = %+v", file)
	}
	providerConfig := file.PluginConfig[MultimodalCaptchaProviderID]
	if _, present := providerConfig["api_key"]; present {
		t.Fatal("--captcha-api-key-env did not delete the literal key")
	}
	if string(providerConfig["api_key_ref"]) != `"env:KEY"` {
		t.Fatalf("api_key_ref = %s", providerConfig["api_key_ref"])
	}
	var disableThinking bool
	if err := json.Unmarshal(providerConfig["disable_thinking"], &disableThinking); err != nil || disableThinking {
		t.Fatalf("disable_thinking = %v, %v", disableThinking, err)
	}
	var outputTokens int
	if err := json.Unmarshal(providerConfig["max_output_tokens"], &outputTokens); err != nil ||
		outputTokens != thinkingOutputTokens {
		t.Fatalf("max_output_tokens = %d, %v", outputTokens, err)
	}
}

func TestCoverageApplyOverridesThinkingDisabled(t *testing.T) {
	file := DefaultFile(newFakeCatalog())
	invocation := arguments.Invocation{
		CaptchaProviderSet: true,
		CaptchaProvider:    MultimodalCaptchaProviderID,
		CaptchaThinkingSet: true,
		CaptchaThinking:    false,
	}
	if err := applyOverrides(&file, invocation); err != nil {
		t.Fatalf("applyOverrides: %v", err)
	}
	providerConfig := file.PluginConfig[MultimodalCaptchaProviderID]
	var disableThinking bool
	if err := json.Unmarshal(providerConfig["disable_thinking"], &disableThinking); err != nil || !disableThinking {
		t.Fatalf("disable_thinking = %v, %v", disableThinking, err)
	}
	var outputTokens int
	if err := json.Unmarshal(providerConfig["max_output_tokens"], &outputTokens); err != nil || outputTokens != 128 {
		t.Fatalf("max_output_tokens = %d, %v", outputTokens, err)
	}
}

func TestCoverageApplyOverridesCommandProvider(t *testing.T) {
	catalog := newFakeCatalog()
	file := DefaultFile(catalog)
	file.Plugins.Captcha = CommandCaptchaProviderID
	file.PluginConfig[CommandCaptchaProviderID] = nil
	err := applyOverrides(&file, arguments.Invocation{
		CaptchaCommandSet: true,
		CaptchaCommand:    "/bin/true",
		CaptchaArgsSet:    true,
		CaptchaArgs:       []string{"{image}"},
	})
	if err != nil {
		t.Fatalf("applyOverrides: %v", err)
	}
	providerConfig := file.PluginConfig[CommandCaptchaProviderID]
	if string(providerConfig["executable"]) != `"/bin/true"` {
		t.Fatalf("executable = %s", providerConfig["executable"])
	}

	file = DefaultFile(catalog)
	file.PluginConfig = nil
	if err := applyOverrides(&file, arguments.Invocation{
		CaptchaEndpointSet: true,
		CaptchaEndpoint:    "https://example.test/chat",
	}); err != nil {
		t.Fatalf("nil plugin config: %v", err)
	}
	if file.PluginConfig == nil {
		t.Fatal("nil plugin config was not initialized")
	}
}

func TestCoverageSetFieldErrors(t *testing.T) {
	providerConfig := port.ProviderConfig{}
	if err := setJSONField(providerConfig, "key", "value"); err != nil {
		t.Fatalf("setJSONField: %v", err)
	}
	if string(providerConfig["key"]) != `"value"` {
		t.Fatalf("field = %s", providerConfig["key"])
	}
	if err := setJSONField(providerConfig, "bad", make(chan int)); err == nil {
		t.Fatal("setJSONField accepted an unmarshalable value")
	}
}

func TestCoverageFinalizeErrorsAndSessionDir(t *testing.T) {
	catalog := newFakeCatalog()
	file := DefaultFile(catalog)
	file.JudgeTimeout = "bad"
	if _, err := finalize(file, "", nil, catalog); err == nil {
		t.Fatal("invalid judge timeout was accepted")
	}
	file = DefaultFile(catalog)
	file.PollInterval = "0s"
	if _, err := finalize(file, "", nil, catalog); err == nil {
		t.Fatal("zero poll interval was accepted")
	}
	file = DefaultFile(catalog)
	file.SessionDir = "custom-directory"
	configurationValue, err := finalize(file, "path", nil, catalog)
	if err != nil {
		t.Fatalf("finalize: %v", err)
	}
	if configurationValue.SessionDir != "custom-directory" {
		t.Fatalf("session dir = %q", configurationValue.SessionDir)
	}
}

func TestCoverageDefaultDirectoryErrors(t *testing.T) {
	for _, name := range []string{
		"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME",
		"LOCALAPPDATA", "APPDATA", "USERPROFILE",
	} {
		t.Setenv(name, "")
	}
	if _, err := DefaultPath(); !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("DefaultPath error = %v", err)
	}
	if _, err := defaultSessionDir(); !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("defaultSessionDir error = %v", err)
	}
	if _, err := NewReader(newFakeCatalog()).Read(context.Background(), arguments.Invocation{
		Command: arguments.CommandLogin, ConfigPathSet: true,
		ConfigPath: filepath.Join(t.TempDir(), "missing.json"),
	}); !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("missing explicit config error = %v", err)
	}
}

func TestCoverageCloneProviderConfigs(t *testing.T) {
	if cloneProviderConfigs(nil) != nil {
		t.Fatal("nil provider configs were not preserved")
	}
	cloned := cloneProviderConfigs(map[string]port.ProviderConfig{
		"one": nil,
		"two": {"key": json.RawMessage(`"value"`)},
	})
	if cloned["one"] != nil {
		t.Fatal("nil provider entry was not preserved")
	}
	if string(cloned["two"]["key"]) != `"value"` {
		t.Fatalf("cloned value = %s", cloned["two"]["key"])
	}
}

func TestCoverageEncodeMarshalError(t *testing.T) {
	_, err := Encode(File{
		PluginConfig: map[string]port.ProviderConfig{
			"provider": {"bad": json.RawMessage(`{`)},
		},
	})
	if err == nil {
		t.Fatal("Encode accepted invalid raw JSON")
	}
}

func TestCoverageReadWithExplicitSessionDirAndNilCatalog(t *testing.T) {
	environment := isolateEnvironment(t)
	path := writeConfigurationFile(t, `{"session_dir":"`+environment.stateDirectory+`/custom"}`)
	configurationValue, err := readConfiguration(t, arguments.Invocation{
		Command:       arguments.CommandLogin,
		ConfigPath:    path,
		ConfigPathSet: true,
	})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if configurationValue.SessionDir != environment.stateDirectory+"/custom" {
		t.Fatalf("session dir = %q", configurationValue.SessionDir)
	}
	// A missing default file is not an error, and a nil catalog works cleanly.
	if _, err := NewReader(nil).Read(context.Background(), arguments.Invocation{
		Command: arguments.CommandLogin,
	}); err != nil {
		t.Fatalf("nil catalog read: %v", err)
	}
}
