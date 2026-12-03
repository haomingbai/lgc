//go:build unix

package command

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// configureProcessGroup places the child in its own process group so timeout
// and cancellation can terminate descendants it spawned.
func configureProcessGroup(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killProcess terminates the child and every member of its process group.
func killProcess(command *exec.Cmd) error {
	if command.Process == nil {
		return os.ErrProcessDone
	}
	err := syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}
