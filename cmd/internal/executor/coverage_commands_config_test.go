package executor

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/cmd/internal/resources"
	"github.com/haomingbai/lgc/lib/domain"
)

func TestCoverageConfigInitIncompletePlan(t *testing.T) {
	bundle := &resources.ExecutionResources{
		Command: resources.CommandConfigInit,
	}
	result, exitCode, _, _ := executeBundle(t, bundle)
	if exitCode != ExitInternal {
		t.Fatalf("exit = %d, want %d", exitCode, ExitInternal)
	}
	if result.Error == nil || result.Error.Category != "internal" {
		t.Fatalf("result error = %+v", result.Error)
	}
}

func TestCoverageConfigInitMkdirFailure(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	bundle := &resources.ExecutionResources{
		Command: resources.CommandConfigInit,
		ConfigInit: &resources.ConfigInitPlan{
			Path:    filepath.Join(blocker, "config.json"),
			Content: []byte("{}\n"),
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

func TestCoverageConfigInitRejectsExistingDirectory(t *testing.T) {
	parent := t.TempDir()
	directory := filepath.Join(parent, "existing-directory")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatalf("create directory: %v", err)
	}
	for _, force := range []bool{false, true} {
		mode := "without_force"
		if force {
			mode = "with_force"
		}
		t.Run(mode, func(t *testing.T) {
			bundle := &resources.ExecutionResources{
				Command: resources.CommandConfigInit,
				ConfigInit: &resources.ConfigInitPlan{
					Path:    directory,
					Force:   force,
					Content: []byte("{}\n"),
				},
			}
			result, exitCode, _, stderr := executeBundle(t, bundle)
			if exitCode != ExitUsage {
				t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
			}
			if result.Error == nil || result.Error.Category != "usage" {
				t.Fatalf("result error = %+v", result.Error)
			}
			if !strings.Contains(result.Error.Message, "configuration path is a directory") {
				t.Fatalf("message = %q", result.Error.Message)
			}
			entries, err := os.ReadDir(parent)
			if err != nil {
				t.Fatalf("read parent dir: %v", err)
			}
			if len(entries) != 1 || entries[0].Name() != "existing-directory" {
				t.Fatalf("unexpected entries in parent dir: %+v", entries)
			}
		})
	}
}

func TestCoverageConfigInitExclusiveOpenFailure(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses Linux /proc read-only path")
	}
	bundle := &resources.ExecutionResources{
		Command: resources.CommandConfigInit,
		ConfigInit: &resources.ConfigInitPlan{
			Path:    "/proc/self/nonexistent-lgc-config.json",
			Force:   false,
			Content: []byte("{}\n"),
		},
	}
	result, exitCode, _, _ := executeBundle(t, bundle)
	if exitCode != ExitUsage {
		t.Fatalf("exit = %d, want usage", exitCode)
	}
	if result.Error == nil || result.Error.Category != "usage" {
		t.Fatalf("result error = %+v", result.Error)
	}
}

func TestCoverageConfigPathIncompletePlan(t *testing.T) {
	bundle := &resources.ExecutionResources{
		Command: resources.CommandConfigPath,
	}
	result, exitCode, _, _ := executeBundle(t, bundle)
	if exitCode != ExitInternal {
		t.Fatalf("exit = %d, want %d", exitCode, ExitInternal)
	}
	if result.Error == nil || result.Error.Category != "internal" {
		t.Fatalf("result error = %+v", result.Error)
	}
}

func TestCoverageConfigShowIncompletePlan(t *testing.T) {
	bundle := &resources.ExecutionResources{
		Command: resources.CommandConfigShow,
	}
	result, exitCode, _, stderr := executeBundle(t, bundle)
	if exitCode != ExitInternal {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	if result.Error == nil || result.Error.Category != "internal" {
		t.Fatalf("result error = %+v", result.Error)
	}
}

func TestCoverageConfigShowJSONMode(t *testing.T) {
	bundle := &resources.ExecutionResources{
		Command:    resources.CommandConfigShow,
		OutputJSON: true,
		ConfigShow: &resources.ConfigShowPlan{
			Content: []byte(`{"profile":"default","base_url":"https://example.invalid"}`),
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

func TestCoverageHelpSpecificTopicAndIncomplete(t *testing.T) {
	bundle := &resources.ExecutionResources{
		Command: resources.CommandHelp,
		Help: &resources.HelpPlan{
			Topic: "submit",
			Text:  "Usage: lgc submit [options] <problem-id>\n",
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

	_, exitCode, _, _ = executeBundle(t, &resources.ExecutionResources{
		Command: resources.CommandHelp,
	})
	if exitCode != ExitInternal {
		t.Fatalf("missing help plan exit = %d, want internal", exitCode)
	}
}

func TestCoverageHelpJSONMode(t *testing.T) {
	bundle := &resources.ExecutionResources{
		Command:    resources.CommandHelp,
		OutputJSON: true,
		Help: &resources.HelpPlan{
			Text: "Usage: lgc <command>\n",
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
		Command: resources.CommandProblem,
		Profile: "default",
		Problem: &resources.ProblemPlan{
			ProblemID: "P1000",
			Loader:    loader,
		},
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

func TestCoverageProblemJSONOutput(t *testing.T) {
	loader := &covExecutorLoader{problem: domain.Problem{ID: "P1000"}}
	bundle := &resources.ExecutionResources{
		Command:    resources.CommandProblem,
		OutputJSON: true,
		Problem: &resources.ProblemPlan{
			ProblemID: "P1000",
			Loader:    loader,
		},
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
		Command: resources.CommandProblem,
		Problem: &resources.ProblemPlan{
			ProblemID: "P1000",
			Loader:    loader,
		},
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
		Command: resources.CommandProblem,
	}
	result, exitCode, _, _ := executeBundle(t, bundle)
	if exitCode != ExitInternal {
		t.Fatalf("exit = %d, want %d", exitCode, ExitInternal)
	}
	if result.Error == nil || result.Error.Category != "internal" {
		t.Fatalf("result error = %+v", result.Error)
	}
}
