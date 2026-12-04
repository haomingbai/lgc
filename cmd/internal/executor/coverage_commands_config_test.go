package executor

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/cmd/internal/configuration"
	"github.com/haomingbai/lgc/cmd/internal/resources"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

// covExecutorSetConfigEnvironment points every platform directory policy at
// the supplied root so default-path tests are host independent.
func covExecutorSetConfigEnvironment(t *testing.T, root string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("XDG_STATE_HOME", root)
	t.Setenv("HOME", root)
	t.Setenv("LOCALAPPDATA", root)
	t.Setenv("APPDATA", root)
}

func TestCoverageConfigInitDefaultPath(t *testing.T) {
	root := t.TempDir()
	covExecutorSetConfigEnvironment(t, root)
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandConfigInit,
			OutputMode: arguments.OutputText,
		},
	}
	result, exitCode, stdout, stderr := executeBundle(t, bundle)
	if exitCode != ExitSuccess {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	data, ok := result.Data.(configInitData)
	if !ok || !data.Created || !filepath.IsAbs(data.Path) {
		t.Fatalf("config init data = %+v", result.Data)
	}
	info, err := os.Stat(data.Path)
	if err != nil {
		t.Fatalf("stat default configuration: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("configuration mode = %o", info.Mode().Perm())
	}
	if !strings.Contains(stdout, data.Path) {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestCoverageConfigInitDefaultPathFailure(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "relative-path-is-ignored")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "")
	t.Setenv("LOCALAPPDATA", "")
	t.Setenv("APPDATA", "")
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandConfigInit,
			OutputMode: arguments.OutputText,
		},
	}
	result, exitCode, _, _ := executeBundle(t, bundle)
	if exitCode != ExitUsage {
		t.Fatalf("exit = %d, want %d", exitCode, ExitUsage)
	}
	if result.Error == nil || result.Error.Category != "usage" {
		t.Fatalf("result error = %+v", result.Error)
	}
}

func TestCoverageConfigInitMkdirFailure(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandConfigInit,
			OutputMode: arguments.OutputText,
		},
		Configuration: configuration.Configuration{
			Path: filepath.Join(blocker, "config.json"),
		},
	}
	result, exitCode, _, stderr := executeBundle(t, bundle)
	if exitCode != ExitUsage {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	if result.Error == nil || result.Error.Category != "usage" {
		t.Fatalf("result error = %+v", result.Error)
	}
	if !strings.Contains(result.Error.Message, "create configuration directory") {
		t.Fatalf("message = %q", result.Error.Message)
	}
}

func TestCoverageConfigInitOpenFailure(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "existing-directory")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatalf("create directory: %v", err)
	}
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:     arguments.CommandConfigInit,
			OutputMode:  arguments.OutputText,
			ConfigForce: true,
		},
		Configuration: configuration.Configuration{Path: directory},
	}
	result, exitCode, _, stderr := executeBundle(t, bundle)
	if exitCode != ExitUsage {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	if result.Error == nil || result.Error.Category != "usage" {
		t.Fatalf("result error = %+v", result.Error)
	}
	if !strings.Contains(result.Error.Message, "write configuration") {
		t.Fatalf("message = %q", result.Error.Message)
	}
}

func TestCoverageConfigInitWriteFailure(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses the Linux /dev/full device")
	}
	if _, err := os.Stat("/dev/full"); err != nil {
		t.Skip("/dev/full is unavailable")
	}
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:     arguments.CommandConfigInit,
			OutputMode:  arguments.OutputText,
			ConfigForce: true,
		},
		Configuration: configuration.Configuration{Path: "/dev/full"},
	}
	result, exitCode, _, stderr := executeBundle(t, bundle)
	if exitCode != ExitUsage {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	if result.Error == nil || result.Error.Category != "usage" {
		t.Fatalf("result error = %+v", result.Error)
	}
	if !strings.Contains(result.Error.Message, "write configuration") {
		t.Fatalf("message = %q", result.Error.Message)
	}
}

func TestCoverageConfigPathDefault(t *testing.T) {
	root := t.TempDir()
	covExecutorSetConfigEnvironment(t, root)
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandConfigPath,
			OutputMode: arguments.OutputText,
		},
	}
	result, exitCode, stdout, stderr := executeBundle(t, bundle)
	if exitCode != ExitSuccess {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	data, ok := result.Data.(configPathData)
	if !ok || !filepath.IsAbs(data.Path) {
		t.Fatalf("config path data = %+v", result.Data)
	}
	if strings.TrimSpace(stdout) != data.Path {
		t.Fatalf("stdout = %q, path = %q", stdout, data.Path)
	}
}

func TestCoverageConfigPathDefaultFailure(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "relative-path-is-ignored")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "")
	t.Setenv("LOCALAPPDATA", "")
	t.Setenv("APPDATA", "")
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandConfigPath,
			OutputMode: arguments.OutputText,
		},
	}
	result, exitCode, _, _ := executeBundle(t, bundle)
	if exitCode != ExitUsage {
		t.Fatalf("exit = %d, want %d", exitCode, ExitUsage)
	}
	if result.Error == nil || result.Error.Category != "usage" {
		t.Fatalf("result error = %+v", result.Error)
	}
}

func TestCoverageConfigShowEncodeFailure(t *testing.T) {
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandConfigShow,
			OutputMode: arguments.OutputText,
		},
		Configuration: configuration.Configuration{
			Plugins: configuration.PluginSelection{Captcha: "x"},
			PluginConfig: map[string]port.ProviderConfig{
				"broken": {"value": json.RawMessage("{")},
			},
		},
	}
	result, exitCode, _, stderr := executeBundle(t, bundle)
	if exitCode != ExitInternal {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	if result.Error == nil || result.Error.Category != "internal" {
		t.Fatalf("result error = %+v", result.Error)
	}
	if data, ok := result.Data.(json.RawMessage); ok && data != nil {
		t.Fatalf("data = %s", data)
	}
}

func TestCoverageConfigShowJSONMode(t *testing.T) {
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandConfigShow,
			OutputMode: arguments.OutputJSON,
		},
		Configuration: configuration.Configuration{
			Profile:        "default",
			BaseURL:        "https://example.invalid",
			RequestTimeout: 1_000_000_000,
			JudgeTimeout:   2_000_000_000,
			PollInterval:   1_000_000_000,
			CaptchaRetries: 1,
		},
	}
	_, exitCode, stdout, stderr := executeBundle(t, bundle)
	if exitCode != ExitSuccess {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	if !bytes.Contains([]byte(stdout), []byte(`"command":"config show"`)) {
		t.Fatalf("stdout = %q", stdout)
	}
	if !bytes.Contains([]byte(stdout), []byte(`"profile":"default"`)) {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestCoverageHelpSpecificTopic(t *testing.T) {
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandHelp,
			OutputMode: arguments.OutputText,
			HelpTopic:  arguments.CommandSubmit,
		},
	}
	result, exitCode, stdout, stderr := executeBundle(t, bundle)
	if exitCode != ExitSuccess {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	data, ok := result.Data.(helpData)
	if !ok || data.Topic != "submit" {
		t.Fatalf("help data = %+v", result.Data)
	}
	if !strings.Contains(stdout, "Usage: lgc submit") {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestCoverageHelpJSONMode(t *testing.T) {
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandHelp,
			OutputMode: arguments.OutputJSON,
		},
	}
	result, exitCode, stdout, stderr := executeBundle(t, bundle)
	if exitCode != ExitSuccess {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	data, ok := result.Data.(helpData)
	if !ok || data.Text == "" {
		t.Fatalf("help data = %+v", result.Data)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(stdout), &decoded); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	if decoded["command"] != "help" {
		t.Fatalf("decoded command = %v", decoded["command"])
	}
}

func TestCoverageProblemFullText(t *testing.T) {
	loader := &covExecutorLoader{problem: domain.Problem{
		ID:              "P1000",
		Name:            "A+B Problem",
		Difficulty:      3,
		Tags:            []int{1, 2},
		TotalSubmit:     10,
		TotalAccepted:   4,
		AcceptLanguages: []domain.LanguageID{1, 2},
		Limits:          domain.ProblemLimits{TimeMS: []int{1000}, MemoryKB: []int{128}},
		Samples: []domain.ProblemSample{
			{Input: "1 2", Output: "3"},
		},
		Content: &domain.ProblemContent{
			Background:   "bg",
			Description:  "desc",
			InputFormat:  "in",
			OutputFormat: "out",
			Hint:         "hint",
		},
	}}
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandProblem,
			OutputMode: arguments.OutputText,
			ProblemID:  "P1000",
		},
		Configuration: configuration.Configuration{Profile: "default"},
		ProblemLoader: loader,
	}
	result, exitCode, stdout, stderr := executeBundle(t, bundle)
	if exitCode != ExitSuccess {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	if loader.calls != 1 {
		t.Fatalf("loader calls = %d", loader.calls)
	}
	data, ok := result.Data.(problemData)
	if !ok {
		t.Fatalf("data = %T", result.Data)
	}
	if data.ID != "P1000" || data.Name != "A+B Problem" || data.Difficulty != 3 {
		t.Fatalf("problem data = %+v", data)
	}
	if len(data.Tags) != 2 || len(data.Samples) != 1 ||
		data.Content == nil || data.Content.Hint != "hint" ||
		data.Limits == nil || len(data.Limits.TimeMS) != 1 {
		t.Fatalf("problem data = %+v", data)
	}
	if !strings.Contains(stdout, "P1000: A+B Problem") {
		t.Fatalf("stdout = %q", stdout)
	}
	if !strings.Contains(stderr, "fetching problem P1000") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestCoverageProblemRawTextModeUsesJSON(t *testing.T) {
	loader := &covExecutorLoader{problem: domain.Problem{ID: "P1000"}}
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandProblem,
			OutputMode: arguments.OutputText,
			ProblemID:  "P1000",
			RawProblem: true,
		},
		ProblemLoader: loader,
	}
	_, exitCode, stdout, stderr := executeBundle(t, bundle)
	if exitCode != ExitSuccess {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(stdout), &decoded); err != nil {
		t.Fatalf("raw output is not JSON: %v (%q)", err, stdout)
	}
	if decoded["command"] != "problem" || decoded["ok"] != true {
		t.Fatalf("decoded = %v", decoded)
	}
}

func TestCoverageProblemLoaderError(t *testing.T) {
	loader := &covExecutorLoader{
		err: domain.Wrap(domain.ErrMalformedUpstream, "load problem", nil),
	}
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandProblem,
			OutputMode: arguments.OutputText,
			ProblemID:  "P1000",
		},
		ProblemLoader: loader,
	}
	result, exitCode, _, _ := executeBundle(t, bundle)
	if exitCode != ExitSubmission {
		t.Fatalf("exit = %d, want %d", exitCode, ExitSubmission)
	}
	if result.Error == nil || result.Error.Category != "malformed_upstream" {
		t.Fatalf("result error = %+v", result.Error)
	}
}

func TestCoverageProblemMissingLoader(t *testing.T) {
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandProblem,
			OutputMode: arguments.OutputText,
			ProblemID:  "P1000",
		},
	}
	result, exitCode, _, _ := executeBundle(t, bundle)
	if exitCode != ExitInternal {
		t.Fatalf("exit = %d, want %d", exitCode, ExitInternal)
	}
	if result.Error == nil || result.Error.Category != "internal" {
		t.Fatalf("result error = %+v", result.Error)
	}
}
