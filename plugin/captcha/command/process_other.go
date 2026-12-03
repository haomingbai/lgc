//go:build !unix

package command

import "os/exec"

// configureProcessGroup is a no-op on platforms without process groups.
func configureProcessGroup(*exec.Cmd) {}

// killProcess terminates the direct child process.
func killProcess(command *exec.Cmd) error {
	if command.Process == nil {
		return nil
	}
	return command.Process.Kill()
}
