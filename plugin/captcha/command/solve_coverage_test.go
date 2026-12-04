package command

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
)

func TestCoverageSolveNilContext(t *testing.T) {
	solver := newSolver(t, shellConfig(`printf abcd`))
	answer, err := solver.Solve(nil, challenge())
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	if answer != "abcd" {
		t.Fatalf("answer = %q, want abcd", answer)
	}
}

func TestCoverageSolveRejectsOversizedChallenge(t *testing.T) {
	solver := newSolver(t, shellConfig(`printf abcd`))
	_, err := solver.Solve(context.Background(), domain.CaptchaChallenge{
		MediaType: "image/jpeg",
		Image:     make([]byte, maxChallengeImageBytes+1),
	})
	if !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
	if !strings.Contains(err.Error(), "exceeds the supported bound") {
		t.Fatalf("error = %v, want bound diagnostic", err)
	}
}

func TestCoverageSolveReportsTemporaryDirectoryFailure(t *testing.T) {
	directory := t.TempDir()
	blocker := filepath.Join(directory, "not-a-directory")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	solver := newSolver(t, shellConfig(`printf abcd`))
	t.Setenv("TMPDIR", blocker)

	_, err := solver.Solve(context.Background(), challenge())
	if !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
}

func TestCoverageSolveUsesWorkingDirectory(t *testing.T) {
	directory := t.TempDir()
	recordPath := filepath.Join(t.TempDir(), "cwd.txt")
	values := shellConfig(`printf '%s' "$(pwd -P)" > "$1"; printf abcd`, recordPath)
	values["working_dir"] = directory

	answer, err := newSolver(t, values).Solve(context.Background(), challenge())
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	if answer != "abcd" {
		t.Fatalf("answer = %q, want abcd", answer)
	}

	recorded, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatalf("read working directory: %v", err)
	}
	want, err := filepath.EvalSymlinks(directory)
	if err != nil {
		t.Fatalf("resolve working directory: %v", err)
	}
	if got := strings.TrimSpace(string(recorded)); got != want {
		t.Fatalf("child working directory = %q, want %q", got, want)
	}
}

func TestCoverageSolveReportsStartFailure(t *testing.T) {
	directory := t.TempDir()
	executable := filepath.Join(directory, "solver.sh")
	if err := os.WriteFile(executable, []byte("#!/bin/sh\nprintf abcd\n"), 0o700); err != nil {
		t.Fatalf("write solver: %v", err)
	}
	if err := os.Chmod(executable, 0o700); err != nil {
		t.Fatalf("chmod solver: %v", err)
	}
	solver := newSolver(t, map[string]any{
		"executable": executable,
		"args":       []any{"{image}"},
		"timeout":    "5s",
	})
	if err := os.Remove(executable); err != nil {
		t.Fatalf("remove solver: %v", err)
	}

	_, err := solver.Solve(context.Background(), challenge())
	if !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
	if !strings.Contains(err.Error(), "solver failed") {
		t.Fatalf("error = %v, want start diagnostic", err)
	}
}
