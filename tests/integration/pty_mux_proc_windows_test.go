//go:build windows

package integration_test

func isUnixProcessExited(int) bool {
	return true
}
