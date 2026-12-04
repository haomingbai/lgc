//go:build unix

package command

import (
	"errors"
	"os"
	"os/exec"
	"testing"
)

func TestCoverageKillProcessWithoutProcess(t *testing.T) {
	if err := killProcess(&exec.Cmd{}); !errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("killProcess without process = %v, want os.ErrProcessDone", err)
	}
}

func TestCoverageKillProcessWithGoneProcessGroup(t *testing.T) {
	// A PID far above the kernel's pid_max cannot identify a live process
	// group, so the kill returns ESRCH and is mapped to os.ErrProcessDone.
	process, err := os.FindProcess(1 << 30)
	if err != nil {
		t.Fatalf("FindProcess: %v", err)
	}
	command := &exec.Cmd{Process: process}
	if err := killProcess(command); !errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("killProcess(gone group) = %v, want os.ErrProcessDone", err)
	}
}

func TestCoverageConfigureProcessGroup(t *testing.T) {
	command := exec.Command("/bin/sh", "-c", "exit 0")
	configureProcessGroup(command)
	if command.SysProcAttr == nil || !command.SysProcAttr.Setpgid {
		t.Fatalf("SysProcAttr = %+v, want Setpgid", command.SysProcAttr)
	}
}
