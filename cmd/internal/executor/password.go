package executor

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"golang.org/x/term"
)

const (
	defaultPasswordEnvironment = "LGC_PASSWORD"
	maxPasswordInputBytes      = 1 << 16
)

// readPassword obtains the transient login password. It never accepts the
// password as an ordinary command-line value and never echoes it.
func (e *Executor) readPassword(invocation arguments.Invocation) (string, error) {
	if invocation.PasswordStdinSet && invocation.PasswordStdin {
		return e.readPasswordFromStdin()
	}

	name := defaultPasswordEnvironment
	if invocation.PasswordEnvSet {
		name = invocation.PasswordEnv
	}
	value, present := os.LookupEnv(name)
	if present {
		if value == "" {
			return "", usageError("password environment variable %s is empty", name)
		}
		return value, nil
	}
	if invocation.PasswordEnvSet {
		return "", usageError("password environment variable %s is not set", name)
	}

	if file, ok := e.stdin.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		fmt.Fprint(e.stderr, "Password: ")
		password, err := term.ReadPassword(int(file.Fd()))
		fmt.Fprintln(e.stderr)
		if err != nil {
			return "", usageError("read password from the terminal: %v", err)
		}
		if len(password) == 0 {
			return "", usageError("password must not be empty")
		}
		return string(password), nil
	}

	return "", usageError(
		"no password available: set %s, pass --password-env NAME, or use --password-stdin",
		defaultPasswordEnvironment,
	)
}

func (e *Executor) readPasswordFromStdin() (string, error) {
	if e.stdin == nil {
		return "", usageError("standard input is not available")
	}
	data, err := io.ReadAll(io.LimitReader(e.stdin, maxPasswordInputBytes+1))
	if err != nil {
		return "", usageError("read password from standard input: %v", err)
	}
	if len(data) > maxPasswordInputBytes {
		return "", usageError("password input exceeds %d bytes", maxPasswordInputBytes)
	}
	password := strings.TrimRight(string(data), "\r\n")
	if password == "" {
		return "", usageError("password input is empty")
	}
	if strings.ContainsAny(password, "\r\n") {
		return "", usageError("password input must be a single line")
	}
	return password, nil
}
