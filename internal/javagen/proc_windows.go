//go:build windows

package javagen

import (
	"os"
	"os/exec"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

type procGroup struct {
	mu       sync.Mutex
	job      windows.Handle
	canceled bool
}

func configureProcGroup(cmd *exec.Cmd) *procGroup {
	pg := &procGroup{}
	cmd.SysProcAttr = &windows.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW,
	}
	cmd.Cancel = func() error {
		return pg.cancel(cmd)
	}
	return pg
}

func (pg *procGroup) Attach(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
		},
	}
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return
	}
	procHandle, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE,
		false,
		uint32(cmd.Process.Pid),
	)
	if err != nil {
		_ = windows.CloseHandle(job)
		return
	}
	defer func() { _ = windows.CloseHandle(procHandle) }()

	if err := windows.AssignProcessToJobObject(job, procHandle); err != nil {
		_ = windows.CloseHandle(job)
		return
	}

	pg.mu.Lock()
	if pg.canceled {
		pg.mu.Unlock()
		_ = windows.TerminateJobObject(job, 1)
		_ = windows.CloseHandle(job)
		return
	}
	pg.job = job
	pg.mu.Unlock()
}

func (pg *procGroup) cancel(cmd *exec.Cmd) error {
	pg.mu.Lock()
	pg.canceled = true
	job := pg.job
	pg.job = 0
	pg.mu.Unlock()

	if job != 0 {
		err := windows.TerminateJobObject(job, 1)
		_ = windows.CloseHandle(job)
		if err != nil {
			if cmd != nil && cmd.Process != nil {
				return cmd.Process.Kill()
			}
			return err
		}
		return nil
	}
	if cmd == nil || cmd.Process == nil {
		return os.ErrProcessDone
	}
	return cmd.Process.Kill()
}

func (pg *procGroup) Close() {
	if pg == nil {
		return
	}
	pg.mu.Lock()
	job := pg.job
	pg.job = 0
	pg.mu.Unlock()

	if job != 0 {
		_ = windows.CloseHandle(job)
	}
}
