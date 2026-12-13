//go:build !windows

package javagen

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

type procGroup struct{}

func configureProcGroup(cmd *exec.Cmd) *procGroup {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid: true,
	}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	return &procGroup{}
}

func (pg *procGroup) Attach(_ *exec.Cmd) {}

func (pg *procGroup) Close() {}
