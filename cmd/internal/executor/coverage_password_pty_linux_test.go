package executor

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"golang.org/x/sys/unix"
)

// covExecutorPTY opens a pseudo-terminal pair. It skips when the host does not
// expose the Linux pty devices.
func covExecutorPTY(t *testing.T) (master, slave *os.File) {
	t.Helper()
	masterFD, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("open /dev/ptmx: %v", err)
	}
	master = os.NewFile(uintptr(masterFD), "/dev/ptmx")
	t.Cleanup(func() { _ = master.Close() })
	if err := unix.IoctlSetPointerInt(masterFD, unix.TIOCSPTLCK, 0); err != nil {
		t.Skipf("unlock pty: %v", err)
	}
	number, err := unix.IoctlGetInt(masterFD, unix.TIOCGPTN)
	if err != nil {
		t.Skipf("resolve pty number: %v", err)
	}
	slaveFD, err := unix.Open(
		fmt.Sprintf("/dev/pts/%d", number),
		unix.O_RDWR|unix.O_NOCTTY,
		0,
	)
	if err != nil {
		t.Skipf("open pty slave: %v", err)
	}
	slave = os.NewFile(uintptr(slaveFD), "pty-slave")
	t.Cleanup(func() { _ = slave.Close() })
	return master, slave
}

func TestCoverageReadPasswordTerminal(t *testing.T) {
	master, slave := covExecutorPTY(t)
	covExecutorUnsetEnv(t, defaultPasswordEnvironment)
	var stderr bytes.Buffer
	executor := NewExecutorWithStreams(nil, &stderr, slave)
	if _, err := master.Write([]byte("terminal-secret\n")); err != nil {
		t.Fatalf("write password: %v", err)
	}
	password, err := executor.readPassword(arguments.Invocation{})
	if err != nil {
		t.Fatalf("readPassword: %v", err)
	}
	if password != "terminal-secret" {
		t.Fatalf("password = %q", password)
	}
	if !strings.Contains(stderr.String(), "Password: ") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestCoverageReadPasswordTerminalEmpty(t *testing.T) {
	master, slave := covExecutorPTY(t)
	covExecutorUnsetEnv(t, defaultPasswordEnvironment)
	executor := NewExecutorWithStreams(nil, nil, slave)
	if _, err := master.Write([]byte("\n")); err != nil {
		t.Fatalf("write newline: %v", err)
	}
	_, err := executor.readPassword(arguments.Invocation{})
	if !errorsIsUsage(err) {
		t.Fatalf("error = %v, want usage", err)
	}
	if !strings.Contains(err.Error(), "must not be empty") {
		t.Fatalf("message = %q", err)
	}
}
