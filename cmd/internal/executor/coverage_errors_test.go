package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/haomingbai/lgc/cmd/internal/resources"
	"github.com/haomingbai/lgc/lib/domain"
)

func TestCoverageErrorCategoryEverySentinel(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"usage", domain.Wrap(domain.ErrUsage, "op", errors.New("x")), "usage"},
		{"unauthenticated", domain.Wrap(domain.ErrUnauthenticated, "op", nil), "unauthenticated"},
		{"plugin", domain.Wrap(domain.ErrPlugin, "op", errors.New("x")), "plugin"},
		{"captcha", domain.Wrap(domain.ErrCaptchaRequired, "op", nil), "captcha_required"},
		{"language", domain.Wrap(domain.ErrInvalidLanguage, "op", nil), "invalid_language"},
		{"o2", domain.Wrap(domain.ErrO2Unsupported, "op", nil), "o2_unsupported"},
		{"rejected", domain.Wrap(domain.ErrSubmissionRejected, "op", nil), "submission_rejected"},
		{"malformed", domain.Wrap(domain.ErrMalformedUpstream, "op", nil), "malformed_upstream"},
		{"timeout", domain.Wrap(domain.ErrJudgeTimeout, "op", nil), "judge_timeout"},
		{"canceled", context.Canceled, "canceled"},
		{"canceled-wrapped", fmt.Errorf("wrapped: %w", context.Canceled), "canceled"},
		{"deadline", context.DeadlineExceeded, "deadline_exceeded"},
		{"deadline-wrapped", fmt.Errorf("wrapped: %w", context.DeadlineExceeded), "deadline_exceeded"},
		{"plain", errors.New("boom"), "internal"},
		{"nil-category", domain.Wrap(nil, "op", errors.New("boom")), "internal"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := errorCategory(testCase.err); got != testCase.want {
				t.Fatalf("errorCategory(%v) = %q, want %q", testCase.err, got, testCase.want)
			}
		})
	}
}

func TestCoverageErrorCategoryPrecedence(t *testing.T) {
	joined := errors.Join(domain.ErrUsage, domain.ErrUnauthenticated)
	if got := errorCategory(joined); got != "usage" {
		t.Fatalf("joined category = %q, want usage", got)
	}
	joined = errors.Join(errors.New("plain"), domain.ErrJudgeTimeout)
	if got := errorCategory(joined); got != "judge_timeout" {
		t.Fatalf("joined category = %q, want judge_timeout", got)
	}
}

func TestCoverageExitCodeForWrappedErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want ExitCode
	}{
		{"usage-wrapped", fmt.Errorf("context: %w", domain.ErrUsage), ExitUsage},
		{"auth-wrapped", domain.Wrap(domain.ErrUnauthenticated, "op", errors.New("x")), ExitAuthentication},
		{"plugin-wrapped", fmt.Errorf("context: %w", domain.ErrPlugin), ExitAuthentication},
		{"captcha-wrapped", fmt.Errorf("context: %w", domain.ErrCaptchaRequired), ExitAuthentication},
		{"rejected-wrapped", fmt.Errorf("context: %w", domain.ErrSubmissionRejected), ExitSubmission},
		{"malformed-wrapped", fmt.Errorf("context: %w", domain.ErrMalformedUpstream), ExitSubmission},
		{"language-wrapped", fmt.Errorf("context: %w", domain.ErrInvalidLanguage), ExitSubmission},
		{"o2-wrapped", fmt.Errorf("context: %w", domain.ErrO2Unsupported), ExitSubmission},
		{"timeout-wrapped", fmt.Errorf("context: %w", domain.ErrJudgeTimeout), ExitObservationTimeout},
		{"canceled", context.Canceled, ExitInternal},
		{"deadline", context.DeadlineExceeded, ExitInternal},
		{"nil", nil, ExitSuccess},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := ExitCodeForError(testCase.err); got != testCase.want {
				t.Fatalf("ExitCodeForError(%v) = %d, want %d", testCase.err, got, testCase.want)
			}
		})
	}
}

func TestCoverageWriteErrorModes(t *testing.T) {
	var stdout, stderr bytes.Buffer
	exec := NewExecutorWithStreams(&stdout, &stderr, nil)

	res, code := exec.WriteError("submit", true, nil)
	if code != ExitSuccess || !res.OK {
		t.Fatalf("nil WriteError = %+v, %d", res, code)
	}

	res, code = exec.WriteError("submit", true, domain.Wrap(domain.ErrUsage, "args", errors.New("bad")))
	if code != ExitUsage || res.OK || res.Error == nil || res.Error.Category != "usage" {
		t.Fatalf("JSON WriteError = %+v, %d", res, code)
	}
	if stderr.Len() != 0 {
		t.Fatalf("JSON WriteError wrote to stderr: %q", stderr.String())
	}
	var decoded Result
	if err := json.Unmarshal(stdout.Bytes(), &decoded); err != nil {
		t.Fatalf("decode WriteError JSON: %v", err)
	}
	if decoded.SchemaVersion != schemaVersion || decoded.Command != "submit" || decoded.OK {
		t.Fatalf("decoded envelope = %+v", decoded)
	}

	stdout.Reset()
	stderr.Reset()
	res, code = exec.WriteError("login", false, domain.Wrap(domain.ErrUnauthenticated, "auth", errors.New("expired")))
	if code != ExitAuthentication || res.OK {
		t.Fatalf("text WriteError = %+v, %d", res, code)
	}
	if stdout.Len() != 0 || !bytes.Contains(stderr.Bytes(), []byte("expired")) {
		t.Fatalf("text WriteError stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
}

func TestCoverageExecuteNilBundle(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	executor := NewExecutorWithStreams(&stdout, &stderr, nil)
	result, exitCode := executor.Execute(context.Background(), nil)
	if exitCode != ExitInternal {
		t.Fatalf("exit = %d, want %d", exitCode, ExitInternal)
	}
	if result.OK {
		t.Fatal("nil bundle result is OK")
	}
	if result.Error == nil || result.Error.Category != "internal" {
		t.Fatalf("result error = %+v", result.Error)
	}
	if result.SchemaVersion != schemaVersion {
		t.Fatalf("schema version = %d", result.SchemaVersion)
	}
	if !bytes.Contains(stdout.Bytes(), []byte(`"ok":false`)) {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestCoverageExecuteNullBundleWriteFailure(t *testing.T) {
	var stderr bytes.Buffer
	executor := NewExecutorWithStreams(
		covExecutorFailingWriter{err: errors.New("disk full")},
		&stderr,
		nil,
	)
	result, exitCode := executor.Execute(context.Background(), nil)
	if exitCode != ExitInternal {
		t.Fatalf("exit = %d, want %d", exitCode, ExitInternal)
	}
	if result.Error == nil || result.Error.Category != "internal" {
		t.Fatalf("result error = %+v", result.Error)
	}
	if !bytes.Contains(stderr.Bytes(), []byte("lgc: write result: disk full")) {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestCoverageExecuteJSONWriteFailure(t *testing.T) {
	var stderr bytes.Buffer
	executor := NewExecutorWithStreams(
		covExecutorFailingWriter{err: errors.New("broken pipe")},
		&stderr,
		nil,
	)
	bundle := &resources.ExecutionResources{
		Command:    resources.CommandVersion,
		OutputJSON: true,
	}
	result, exitCode := executor.Execute(context.Background(), bundle)
	if exitCode != ExitInternal {
		t.Fatalf("exit = %d, want %d", exitCode, ExitInternal)
	}
	if !result.OK {
		t.Fatalf("command itself succeeded: %+v", result)
	}
	if !bytes.Contains(stderr.Bytes(), []byte("lgc: write result")) {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestCoverageExecutorConstructors(t *testing.T) {
	executor := NewExecutor(nil)
	if executor.output == nil || executor.stderr == nil || executor.stdin == nil {
		t.Fatalf("NewExecutor left nil streams: %+v", executor)
	}
	var output bytes.Buffer
	executor = NewExecutorWithStreams(&output, nil, nil)
	if executor.output != &output {
		t.Fatal("output was replaced")
	}
	if executor.stderr == nil || executor.stdin == nil {
		t.Fatalf("nil streams were not defaulted: %+v", executor)
	}
	executor = NewExecutorWithStreams(nil, nil, nil)
	if executor.output == nil || executor.stderr == nil || executor.stdin == nil {
		t.Fatalf("nil streams were not defaulted: %+v", executor)
	}
}

func TestCoverageExecuteNullBundleTextFields(t *testing.T) {
	var stderr bytes.Buffer
	executor := NewExecutorWithStreams(nil, &stderr, nil)
	result, exitCode := executor.Execute(context.Background(), &resources.ExecutionResources{
		Command: resources.CommandVersion,
	})
	if exitCode != ExitSuccess {
		t.Fatalf("exit = %d", exitCode)
	}
	if result.Command != resources.CommandVersion {
		t.Fatalf("command = %q", result.Command)
	}
}
