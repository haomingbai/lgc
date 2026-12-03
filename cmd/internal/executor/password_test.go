package executor

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/lib/domain"
)

func newPasswordExecutor(stdin string) *Executor {
	return NewExecutorWithStreams(io.Discard, io.Discard, strings.NewReader(stdin))
}

func TestReadPasswordFromStdin(t *testing.T) {
	password, err := newPasswordExecutor("secret\n").readPassword(arguments.Invocation{
		PasswordStdin:    true,
		PasswordStdinSet: true,
	})
	if err != nil {
		t.Fatalf("readPassword: %v", err)
	}
	if password != "secret" {
		t.Fatalf("password = %q", password)
	}
}

func TestReadPasswordRejectsInvalidStdin(t *testing.T) {
	cases := map[string]string{
		"empty":     "",
		"multiline": "first\nsecond",
		"oversized": strings.Repeat("a", maxPasswordInputBytes+1),
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := newPasswordExecutor(input).readPassword(arguments.Invocation{
				PasswordStdin:    true,
				PasswordStdinSet: true,
			})
			if err == nil || !errorsIsUsage(err) {
				t.Fatalf("error = %v, want usage", err)
			}
		})
	}
}

func errorsIsUsage(err error) bool {
	return errors.Is(err, domain.ErrUsage)
}

func TestReadPasswordExplicitEnvironment(t *testing.T) {
	t.Setenv("LGC_PASSWORD", "default-password")
	t.Setenv("LGC_TEST_PASSWORD", "explicit-password")

	password, err := newPasswordExecutor("").readPassword(arguments.Invocation{
		PasswordEnv:    "LGC_TEST_PASSWORD",
		PasswordEnvSet: true,
	})
	if err != nil {
		t.Fatalf("readPassword: %v", err)
	}
	if password != "explicit-password" {
		t.Fatalf("password = %q", password)
	}
}

func TestReadPasswordExplicitEnvironmentDoesNotFallBack(t *testing.T) {
	t.Setenv("LGC_PASSWORD", "default-password")
	t.Setenv("LGC_TEST_PASSWORD_MISSING", "")
	_ = os.Unsetenv("LGC_TEST_PASSWORD_MISSING")

	if _, err := newPasswordExecutor("").readPassword(arguments.Invocation{
		PasswordEnv:    "LGC_TEST_PASSWORD_MISSING",
		PasswordEnvSet: true,
	}); err == nil || !errorsIsUsage(err) {
		t.Fatalf("unset variable error = %v, want usage", err)
	}

	t.Setenv("LGC_TEST_PASSWORD_EMPTY", "")
	if _, err := newPasswordExecutor("").readPassword(arguments.Invocation{
		PasswordEnv:    "LGC_TEST_PASSWORD_EMPTY",
		PasswordEnvSet: true,
	}); err == nil || !errorsIsUsage(err) {
		t.Fatalf("empty variable error = %v, want usage", err)
	}
}

func TestReadPasswordDefaultEnvironment(t *testing.T) {
	t.Setenv("LGC_PASSWORD", "default-password")
	password, err := newPasswordExecutor("").readPassword(arguments.Invocation{})
	if err != nil {
		t.Fatalf("readPassword: %v", err)
	}
	if password != "default-password" {
		t.Fatalf("password = %q", password)
	}
}
