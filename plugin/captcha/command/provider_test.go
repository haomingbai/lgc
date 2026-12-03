package command

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

func testConfig(t *testing.T, values map[string]any) port.ProviderConfig {
	t.Helper()
	raw, err := json.Marshal(values)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	var config port.ProviderConfig
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatalf("unmarshal config: %v", err)
	}
	return config
}

func newSolver(t *testing.T, values map[string]any) port.CaptchaSolver {
	t.Helper()
	solver, err := NewSolver(context.Background(), testConfig(t, values))
	if err != nil {
		t.Fatalf("NewSolver: %v", err)
	}
	return solver
}

func shellConfig(script string, extraArgs ...any) map[string]any {
	args := []any{"-c", script, "{image}"}
	args = append(args, extraArgs...)
	return map[string]any{
		"executable":       "/bin/sh",
		"args":             args,
		"timeout":          "5s",
		"max_stdout_bytes": 4096,
		"max_stderr_bytes": 4096,
	}
}

func challenge() domain.CaptchaChallenge {
	return domain.CaptchaChallenge{
		Kind:      domain.CaptchaLogin,
		MediaType: "image/jpeg",
		Image:     []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10},
	}
}

func TestSolveSuccessAndCleanup(t *testing.T) {
	recordPath := filepath.Join(t.TempDir(), "path.txt")
	solver := newSolver(t, shellConfig(
		`printf '%s' "$0" > "$1"; printf abcd`,
		recordPath,
	))

	answer, err := solver.Solve(context.Background(), challenge())
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	if answer != "abcd" {
		t.Fatalf("answer = %q, want %q", answer, "abcd")
	}

	recorded, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatalf("read recorded path: %v", err)
	}
	imagePath := string(recorded)
	if !filepath.IsAbs(imagePath) {
		t.Fatalf("image path %q is not absolute", imagePath)
	}
	if _, err := os.Stat(imagePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("image file still present after Solve: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(imagePath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary directory still present after Solve: %v", err)
	}
}

func TestChallengeFilePermissionsDuringRun(t *testing.T) {
	tempRoot := t.TempDir()
	t.Setenv("TMPDIR", tempRoot)
	releasePath := filepath.Join(t.TempDir(), "release")
	solver := newSolver(t, shellConfig(
		`while [ ! -f "$1" ]; do :; done; printf abcd`,
		releasePath,
	))

	type outcome struct {
		answer string
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		answer, err := solver.Solve(context.Background(), challenge())
		done <- outcome{answer: answer, err: err}
	}()

	var imagePath string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		matches, _ := filepath.Glob(filepath.Join(tempRoot, "lgc-captcha-*"))
		for _, directory := range matches {
			candidates, _ := filepath.Glob(filepath.Join(directory, "captcha*"))
			if len(candidates) > 0 {
				imagePath = candidates[0]
				break
			}
		}
		if imagePath != "" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if imagePath == "" {
		_ = os.WriteFile(releasePath, nil, 0o600)
		t.Fatal("temporary image file was not observed")
	}

	directoryInfo, err := os.Stat(filepath.Dir(imagePath))
	if err != nil {
		t.Fatalf("stat temporary directory: %v", err)
	}
	if mode := directoryInfo.Mode().Perm(); mode != 0o700 {
		t.Errorf("temporary directory mode = %o, want 700", mode)
	}
	imageInfo, err := os.Stat(imagePath)
	if err != nil {
		t.Fatalf("stat image: %v", err)
	}
	if mode := imageInfo.Mode().Perm(); mode != 0o600 {
		t.Errorf("image mode = %o, want 600", mode)
	}

	if err := os.WriteFile(releasePath, nil, 0o600); err != nil {
		t.Fatalf("release child: %v", err)
	}
	result := <-done
	if result.err != nil {
		t.Fatalf("Solve: %v", result.err)
	}
	if result.answer != "abcd" {
		t.Fatalf("answer = %q", result.answer)
	}
}

func TestSolveNonZeroExit(t *testing.T) {
	recordPath := filepath.Join(t.TempDir(), "path.txt")
	solver := newSolver(t, shellConfig(`printf '%s' "$0" > "$1"; exit 3`, recordPath))
	_, err := solver.Solve(context.Background(), challenge())
	if !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
	if !strings.Contains(err.Error(), "status 3") {
		t.Fatalf("error = %v, want exit status in message", err)
	}
	assertRecordedPathCleaned(t, recordPath)
}

func TestSolveRejectsMultiline(t *testing.T) {
	solver := newSolver(t, shellConfig(`printf 'ab\ncd'`))
	if _, err := solver.Solve(context.Background(), challenge()); !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
}

func TestSolveRejectsOversizedOutput(t *testing.T) {
	values := shellConfig(`printf abcdef`)
	values["max_stdout_bytes"] = 4
	solver := newSolver(t, values)
	if _, err := solver.Solve(context.Background(), challenge()); !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
}

func TestSolveTimeout(t *testing.T) {
	recordPath := filepath.Join(t.TempDir(), "path.txt")
	values := shellConfig(`printf '%s' "$0" > "$1"; while :; do :; done`, recordPath)
	values["timeout"] = "150ms"
	solver := newSolver(t, values)
	start := time.Now()
	_, err := solver.Solve(context.Background(), challenge())
	if !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want context deadline", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Solve took %v after deadline; process termination may be broken", elapsed)
	}
	assertRecordedPathCleaned(t, recordPath)
}

func TestSolveCancelled(t *testing.T) {
	tempRoot := t.TempDir()
	t.Setenv("TMPDIR", tempRoot)
	solver := newSolver(t, shellConfig(`while :; do :; done`))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := solver.Solve(ctx, challenge())
	if !errors.Is(err, domain.ErrCaptchaRequired) || !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want ErrCaptchaRequired and context canceled", err)
	}
	remaining, _ := filepath.Glob(filepath.Join(tempRoot, "lgc-captcha-*"))
	if len(remaining) != 0 {
		t.Fatalf("temporary CAPTCHA resources remain after cancellation: %v", remaining)
	}
}

func assertRecordedPathCleaned(t *testing.T, recordPath string) {
	t.Helper()
	recorded, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatalf("read recorded path: %v", err)
	}
	imagePath := string(recorded)
	if imagePath == "" {
		t.Fatal("child did not record the image path")
	}
	if _, err := os.Stat(imagePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("image file still present after failure: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(imagePath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary directory still present after failure: %v", err)
	}
}

func TestEnvAllowlist(t *testing.T) {
	t.Setenv("LGC_TEST_VALUE", "allowed")

	allowed := shellConfig(`printf '%s' "${LGC_TEST_VALUE:-unset}"`)
	allowed["env_allowlist"] = []any{"LGC_TEST_VALUE"}
	answer, err := newSolver(t, allowed).Solve(context.Background(), challenge())
	if err != nil {
		t.Fatalf("Solve with allowlist: %v", err)
	}
	if answer != "allowed" {
		t.Fatalf("answer = %q, want allowed", answer)
	}

	blocked := shellConfig(`printf '%s' "${LGC_TEST_VALUE:-unset}"`)
	answer, err = newSolver(t, blocked).Solve(context.Background(), challenge())
	if err != nil {
		t.Fatalf("Solve without allowlist: %v", err)
	}
	if answer != "unset" {
		t.Fatalf("answer = %q, want unset", answer)
	}
}

func TestEmptyChallengeRejected(t *testing.T) {
	solver := newSolver(t, shellConfig(`printf abcd`))
	if _, err := solver.Solve(context.Background(), domain.CaptchaChallenge{MediaType: "image/jpeg"}); !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
}

func TestConfigValidation(t *testing.T) {
	cases := []map[string]any{
		{"args": []any{"{image}"}, "timeout": "5s"},
		{"executable": "/bin/sh", "args": []any{"-c", "x"}, "timeout": "5s"},
		{"executable": "/bin/sh", "args": []any{"{image}", "{image}"}, "timeout": "5s"},
		{"executable": "/bin/sh", "args": []any{"{image}"}, "timeout": "not-a-duration"},
		{"executable": "/bin/sh", "args": []any{"{image}"}, "timeout": "5s", "unknown": true},
		{"executable": "/definitely/not/a/program", "args": []any{"{image}"}, "timeout": "5s"},
		{"executable": "/bin/sh", "args": []any{"{image}"}, "timeout": "5s", "working_dir": "/definitely/not/a/directory"},
		{"executable": "/bin/sh", "args": []any{"{image}"}, "timeout": "5s", "max_stdout_bytes": 0},
	}
	for index, values := range cases {
		if _, err := NewSolver(context.Background(), testConfig(t, values)); !errors.Is(err, domain.ErrPlugin) {
			t.Errorf("case %d: error = %v, want ErrPlugin", index, err)
		}
	}
}

func TestChildEnvironmentIsIsolated(t *testing.T) {
	environment := childEnvironment(nil)
	if environment == nil {
		t.Fatal("environment must be non-nil to prevent inheritance")
	}
	if len(environment) != 0 {
		t.Fatalf("environment = %v, want empty", environment)
	}
}

func TestImageExtension(t *testing.T) {
	if got := imageExtension("image/jpeg"); got != ".jpg" {
		t.Errorf("imageExtension(jpeg) = %q", got)
	}
	if got := imageExtension("image/jpeg; charset=binary"); got != ".jpg" {
		t.Errorf("imageExtension(parameterized jpeg) = %q", got)
	}
	if got := imageExtension("image/png"); got != "" {
		t.Errorf("imageExtension(png) = %q, want extensionless", got)
	}
	if got := imageExtension("text/html"); got != "" {
		t.Errorf("imageExtension(html) = %q", got)
	}
}

func TestBoundedBuffer(t *testing.T) {
	buffer := &boundedBuffer{limit: 4}
	if _, err := buffer.Write([]byte("abcdef")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if buffer.String() != "abcd" || !buffer.overflow {
		t.Fatalf("buffer = %q, overflow = %v", buffer.String(), buffer.overflow)
	}
}

func TestDefaultTimeoutWhenOmitted(t *testing.T) {
	values := shellConfig(`printf abcd`)
	delete(values, "timeout")
	answer, err := newSolver(t, values).Solve(context.Background(), challenge())
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	if answer != "abcd" {
		t.Fatalf("answer = %q", answer)
	}
}

func TestExplicitZeroTimeoutRejected(t *testing.T) {
	values := shellConfig(`printf abcd`)
	values["timeout"] = "0s"
	if _, err := NewSolver(context.Background(), testConfig(t, values)); err == nil {
		t.Fatal("zero timeout was accepted")
	}
}
