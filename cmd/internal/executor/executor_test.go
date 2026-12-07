package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/cmd/internal/resources"
	"github.com/haomingbai/lgc/lib/domain"
)

func executeBundle(
	t *testing.T,
	bundle *resources.ExecutionResources,
) (Result, ExitCode, string, string) {
	t.Helper()
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	executor := NewExecutorWithStreams(&stdout, &stderr, strings.NewReader(""))
	result, exitCode := executor.Execute(context.Background(), bundle)
	return result, exitCode, stdout.String(), stderr.String()
}

func TestExecuteHelpWritesUsage(t *testing.T) {
	bundle := &resources.ExecutionResources{
		Command: resources.CommandHelp,
		Help: &resources.HelpPlan{
			Text: "lgc - a command-line client for Luogu\n\nUsage:\n  lgc <command> [options]\n",
		},
	}
	result, exitCode, stdout, stderr := executeBundle(t, bundle)
	if exitCode != ExitSuccess {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	if !result.OK {
		t.Fatal("help result is not OK")
	}
	if !strings.Contains(stdout, "Usage:") || !strings.Contains(stdout, "lgc") {
		t.Fatalf("help output = %q", stdout)
	}
}

func TestExecuteVersionJSON(t *testing.T) {
	bundle := &resources.ExecutionResources{
		Command:    resources.CommandVersion,
		OutputJSON: true,
	}
	_, exitCode, stdout, stderr := executeBundle(t, bundle)
	if exitCode != ExitSuccess {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	if lines := strings.Count(strings.TrimSuffix(stdout, "\n"), "\n"); lines != 0 {
		t.Fatalf("JSON output has more than one line: %q", stdout)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(stdout), &decoded); err != nil {
		t.Fatalf("decode JSON result: %v", err)
	}
	if decoded["command"] != "version" || decoded["ok"] != true {
		t.Fatalf("unexpected result: %v", decoded)
	}
	data, ok := decoded["data"].(map[string]any)
	if !ok || data["version"] == "" {
		t.Fatalf("missing version data: %v", decoded)
	}
}

func TestExecuteConfigPath(t *testing.T) {
	bundle := &resources.ExecutionResources{
		Command:    resources.CommandConfigPath,
		ConfigPath: &resources.ConfigPathPlan{Path: "/tmp/lgc/config.json"},
	}
	_, exitCode, stdout, stderr := executeBundle(t, bundle)
	if exitCode != ExitSuccess {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	if strings.TrimSpace(stdout) != "/tmp/lgc/config.json" {
		t.Fatalf("output = %q", stdout)
	}
}

func TestExecuteConfigShow(t *testing.T) {
	bundle := &resources.ExecutionResources{
		Command: resources.CommandConfigShow,
		ConfigShow: &resources.ConfigShowPlan{
			Content: []byte("{\n  \"profile\": \"default\"\n}\n"),
		},
	}
	_, exitCode, stdout, stderr := executeBundle(t, bundle)
	if exitCode != ExitSuccess {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	if !strings.Contains(stdout, `"profile": "default"`) {
		t.Fatalf("output = %q", stdout)
	}
}

func TestExecuteLoginRequiresAccount(t *testing.T) {
	bundle := &resources.ExecutionResources{
		Command: resources.CommandLogin,
		Login:   &resources.LoginPlan{},
	}
	result, exitCode, _, stderr := executeBundle(t, bundle)
	if exitCode != ExitUsage {
		t.Fatalf("exit = %d, want %d", exitCode, ExitUsage)
	}
	if result.Error == nil || result.Error.Category != "usage" {
		t.Fatalf("result error = %+v", result.Error)
	}
	if !strings.Contains(stderr, "account") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestExecuteUnknownCommand(t *testing.T) {
	bundle := &resources.ExecutionResources{
		Command: "nonsense",
	}
	result, exitCode, _, _ := executeBundle(t, bundle)
	if exitCode != ExitInternal {
		t.Fatalf("exit = %d, want %d", exitCode, ExitInternal)
	}
	if result.Error == nil || result.Error.Category != "internal" {
		t.Fatalf("result error = %+v", result.Error)
	}
}

func TestExitCodeForError(t *testing.T) {
	cases := []struct {
		err  error
		code ExitCode
	}{
		{nil, ExitSuccess},
		{domain.ErrUsage, ExitUsage},
		{domain.ErrUnauthenticated, ExitAuthentication},
		{domain.ErrPlugin, ExitAuthentication},
		{domain.ErrCaptchaRequired, ExitAuthentication},
		{domain.ErrInvalidLanguage, ExitSubmission},
		{domain.ErrO2Unsupported, ExitSubmission},
		{domain.ErrSubmissionRejected, ExitSubmission},
		{domain.ErrMalformedUpstream, ExitSubmission},
		{domain.ErrJudgeTimeout, ExitObservationTimeout},
		{errors.New("boom"), ExitInternal},
	}
	for _, testCase := range cases {
		if code := ExitCodeForError(testCase.err); code != testCase.code {
			t.Fatalf("ExitCodeForError(%v) = %d, want %d", testCase.err, code, testCase.code)
		}
	}
}
