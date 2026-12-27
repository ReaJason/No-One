//go:build !windows

package integration_test

import (
	"errors"
	"syscall"
)

func isUnixProcessExited(pid int) bool {
	return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}
