package executor

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
)

// covExecutorErrorReader fails every read.
type covExecutorErrorReader struct{}

func (covExecutorErrorReader) Read([]byte) (int, error) {
	return 0, errors.New("input broken")
}

func TestCoverageReadPasswordStdinFlagCombinations(t *testing.T) {
	t.Setenv(defaultPasswordEnvironment, "from-environment")
	cases := []struct {
		name       string
		invocation arguments.Invocation
	}{
		{
			name: "stdin-true-but-not-set",
			invocation: arguments.Invocation{
				PasswordStdin: true,
			},
		},
		{
			name: "stdin-set-but-false",
			invocation: arguments.Invocation{
				PasswordStdinSet: true,
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			password, err := newPasswordExecutor("stdin-value\n").
				readPassword(testCase.invocation)
			if err != nil {
				t.Fatalf("readPassword: %v", err)
			}
			if password != "from-environment" {
				t.Fatalf("password = %q", password)
			}
		})
	}
}

func TestCoverageReadPasswordStdinCarriageReturn(t *testing.T) {
	password, err := newPasswordExecutor("secret\r\n").readPassword(
		arguments.Invocation{PasswordStdin: true, PasswordStdinSet: true},
	)
	if err != nil {
		t.Fatalf("readPassword: %v", err)
	}
	if password != "secret" {
		t.Fatalf("password = %q", password)
	}
}

func TestCoverageReadPasswordStdinAtLimit(t *testing.T) {
	input := strings.Repeat("a", maxPasswordInputBytes)
	password, err := newPasswordExecutor(input).readPassword(
		arguments.Invocation{PasswordStdin: true, PasswordStdinSet: true},
	)
	if err != nil {
		t.Fatalf("readPassword: %v", err)
	}
	if password != input {
		t.Fatalf("password length = %d", len(password))
	}
}

func TestCoverageReadPasswordStdinReadError(t *testing.T) {
	executor := NewExecutorWithStreams(nil, nil, covExecutorErrorReader{})
	_, err := executor.readPassword(
		arguments.Invocation{PasswordStdin: true, PasswordStdinSet: true},
	)
	if !errorsIsUsage(err) {
		t.Fatalf("error = %v, want usage", err)
	}
	if !strings.Contains(err.Error(), "read password from standard input") {
		t.Fatalf("message = %q", err)
	}
}

func TestCoverageReadPasswordNilStdin(t *testing.T) {
	executor := NewExecutorWithStreams(nil, nil, strings.NewReader("x"))
	executor.stdin = nil
	_, err := executor.readPassword(
		arguments.Invocation{PasswordStdin: true, PasswordStdinSet: true},
	)
	if !errorsIsUsage(err) {
		t.Fatalf("error = %v, want usage", err)
	}
	if !strings.Contains(err.Error(), "standard input is not available") {
		t.Fatalf("message = %q", err)
	}
}

func TestCoverageReadPasswordEmptyEnvironment(t *testing.T) {
	t.Setenv(defaultPasswordEnvironment, "")
	_, err := newPasswordExecutor("").readPassword(arguments.Invocation{})
	if !errorsIsUsage(err) {
		t.Fatalf("error = %v, want usage", err)
	}
	if !strings.Contains(err.Error(), "is empty") {
		t.Fatalf("message = %q", err)
	}
}

func TestCoverageReadPasswordNonTerminalFile(t *testing.T) {
	covExecutorUnsetEnv(t, defaultPasswordEnvironment)
	readEnd, writeEnd, err := os.Pipe()
	if err != nil {
		t.Fatalf("create pipe: %v", err)
	}
	t.Cleanup(func() {
		_ = readEnd.Close()
		_ = writeEnd.Close()
	})
	executor := NewExecutorWithStreams(nil, nil, readEnd)
	_, err = executor.readPassword(arguments.Invocation{})
	if !errorsIsUsage(err) {
		t.Fatalf("error = %v, want usage", err)
	}
	if !strings.Contains(err.Error(), "no password available") {
		t.Fatalf("message = %q", err)
	}
}

func TestCoverageReadPasswordStdinInternalCarriageReturn(t *testing.T) {
	_, err := newPasswordExecutor("first\rsecond").readPassword(
		arguments.Invocation{PasswordStdin: true, PasswordStdinSet: true},
	)
	if !errorsIsUsage(err) {
		t.Fatalf("error = %v, want usage", err)
	}
	if !strings.Contains(err.Error(), "single line") {
		t.Fatalf("message = %q", err)
	}
}
