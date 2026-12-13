//go:build windows

package app

import (
	"os"

	"golang.org/x/sys/windows"
)

func acquireFileLock(f *os.File) error {
	var ov windows.Overlapped
	return windows.LockFileEx(
		windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0,
		1,
		0,
		&ov,
	)
}

func releaseFileLock(f *os.File) {
	if f == nil {
		return
	}
	var ov windows.Overlapped
	_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &ov)
	_ = f.Close()
}
