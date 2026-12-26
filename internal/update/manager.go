package update

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"sync"
	"time"

	"noone/internal/buildinfo"
)

var (
	ErrUpdateNotReady   = errors.New("no staged update is ready to relaunch")
	ErrUpdateInProgress = errors.New("an update operation is already in progress")
)

type Status struct {
	CurrentVersion      string        `json:"current_version"`
	GitCommit           string        `json:"git_commit,omitempty"`
	Prerelease          bool          `json:"prerelease"`
	Released            bool          `json:"released"`
	Channel             string        `json:"channel"`
	AutoCheck           bool          `json:"auto_check"`
	PublicKeyConfigured bool          `json:"public_key_configured"`
	Target              InstallTarget `json:"target"`
	LastCheck           *CheckResult  `json:"last_check,omitempty"`
	Progress            Progress      `json:"progress"`
}

type inflightCheck struct {
	key  string
	done chan struct{}
	res  *CheckResult
	err  error
}

type Manager struct {
	mu            sync.RWMutex
	desktopGUI    bool
	exePath       string
	lastCheck     *CheckResult
	progress      Progress
	busy          bool
	manual        bool
	activeCheck   *inflightCheck
	stagedVersion string
	stagedWorkDir string
	stagedHelper  *exec.Cmd
	stagedTarget  InstallTarget
	onQuit        func()
}

func NewManager(exePath string, desktopGUI bool) *Manager {
	return &Manager{
		exePath:    exePath,
		desktopGUI: desktopGUI,
		progress:   Progress{Phase: "idle"},
	}
}

func (m *Manager) SetDesktopGUI(desktopGUI bool) {
	m.mu.Lock()
	m.desktopGUI = desktopGUI
	m.mu.Unlock()
}

func (m *Manager) SetQuitHook(fn func()) {
	m.mu.Lock()
	m.onQuit = fn
	m.mu.Unlock()
}

func (m *Manager) Target() InstallTarget {
	m.mu.RLock()
	exePath := m.exePath
	desktopGUI := m.desktopGUI
	m.mu.RUnlock()
	return DetectInstallTarget(exePath, desktopGUI, buildinfo.EffectiveVersion())
}

func cloneCheckResult(src *CheckResult) *CheckResult {
	if src == nil {
		return nil
	}
	cp := *src
	if len(src.ChangelogEntries) > 0 {
		cp.ChangelogEntries = append([]ReleaseNoteEntry(nil), src.ChangelogEntries...)
	}
	return &cp
}

func (m *Manager) OnSettingsChanged(channel string) {
	norm := NormalizeChannel(channel, buildinfo.EffectiveVersion())
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy || m.progress.Phase == "ready" {
		return
	}
	if m.lastCheck != nil && m.lastCheck.Channel != norm {
		m.lastCheck = nil
		if m.progress.Phase != "idle" {
			m.progress = Progress{Phase: "idle"}
		}
	}
}

func (m *Manager) Snapshot(channel string, autoCheck bool) Status {
	cur := buildinfo.EffectiveVersion()
	norm := NormalizeChannel(channel, cur)
	m.mu.RLock()
	var lastCopy *CheckResult
	if m.lastCheck != nil && m.lastCheck.Channel == norm {
		lastCopy = cloneCheckResult(m.lastCheck)
	}
	prog := m.progress
	if lastCopy == nil && (prog.Phase == "available" || prog.Phase == "latest") {
		prog = Progress{Phase: "idle"}
	}
	m.mu.RUnlock()
	return Status{
		CurrentVersion:      cur,
		GitCommit:           buildinfo.EffectiveCommit(),
		Prerelease:          buildinfo.IsPrerelease(cur),
		Released:            buildinfo.IsReleased(cur),
		Channel:             norm,
		AutoCheck:           autoCheck,
		PublicKeyConfigured: EffectivePublicKey() != "",
		Target:              m.Target(),
		LastCheck:           lastCopy,
		Progress:            prog,
	}
}

func (m *Manager) Check(ctx context.Context, channel string) (*CheckResult, error) {
	return m.CheckWithManual(ctx, channel, true)
}

func (m *Manager) CheckWithManual(ctx context.Context, channel string, manual bool) (*CheckResult, error) {
	norm := NormalizeChannel(channel, buildinfo.EffectiveVersion())
	checkKey := norm

	m.mu.Lock()
	m.manual = m.manual || manual
	if m.activeCheck != nil && m.activeCheck.key == checkKey {
		m.progress.Manual = m.manual
		inflight := m.activeCheck
		m.mu.Unlock()
		select {
		case <-inflight.done:
			return cloneCheckResult(inflight.res), inflight.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if m.busy || m.progress.Phase == "ready" {
		m.progress.Manual = m.manual
		existing := cloneCheckResult(m.lastCheck)
		m.mu.Unlock()
		return existing, nil
	}
	inflight := &inflightCheck{
		key:  checkKey,
		done: make(chan struct{}),
	}
	m.busy = true
	m.activeCheck = inflight
	m.progress = Progress{Phase: "checking", Manual: m.manual}
	m.mu.Unlock()

	var (
		finalRes *CheckResult
		finalErr error
	)
	defer func() {
		inflight.res = cloneCheckResult(finalRes)
		inflight.err = finalErr
		m.mu.Lock()
		m.busy = false
		m.manual = false
		if m.activeCheck == inflight {
			m.activeCheck = nil
		}
		m.mu.Unlock()
		close(inflight.done)
	}()

	res, err := Check(ctx, CheckOptions{
		CurrentVersion: buildinfo.EffectiveVersion(),
		Channel:        norm,
		Target:         m.Target(),
	})
	if err != nil {
		finalErr = err
		m.mu.Lock()
		m.progress = Progress{Phase: "error", Error: err.Error(), Manual: m.manual}
		m.mu.Unlock()
		return nil, err
	}

	finalRes = res
	m.mu.Lock()
	m.lastCheck = cloneCheckResult(res)
	if res.NoRelease || !res.UpdateAvailable {
		m.progress = Progress{
			Phase:   "latest",
			Version: res.LatestVersion,
			Manual:  m.manual,
		}
	} else {
		m.progress = Progress{
			Phase:   "available",
			Version: res.LatestVersion,
			Notes:   res.Notes,
			Manual:  m.manual,
		}
	}
	m.mu.Unlock()
	return res, nil
}

func (m *Manager) StartInstall(channel string, autoCheck bool, expectedVersion string) Status {
	target := m.Target()
	m.mu.Lock()
	if m.busy || m.progress.Phase == "ready" {
		m.mu.Unlock()
		return m.Snapshot(channel, autoCheck)
	}
	m.busy = true
	m.manual = true
	m.progress = Progress{
		Phase:   "checking",
		Version: buildinfo.NormalizeVersion(expectedVersion),
		Manual:  true,
	}
	m.mu.Unlock()

	go func() {
		defer func() {
			m.mu.Lock()
			m.busy = false
			m.manual = false
			m.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		_, _ = m.runInstallLocked(ctx, target, channel, expectedVersion, false)
	}()

	return m.Snapshot(channel, autoCheck)
}

func (m *Manager) Install(ctx context.Context, channel, expectedVersion string, relaunch bool) (*InstallResult, error) {
	target := m.Target()
	m.mu.Lock()
	if m.busy {
		m.mu.Unlock()
		return nil, ErrUpdateInProgress
	}
	m.busy = true
	m.manual = true
	m.progress = Progress{
		Phase:   "checking",
		Version: buildinfo.NormalizeVersion(expectedVersion),
		Manual:  true,
	}
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		m.busy = false
		m.manual = false
		m.mu.Unlock()
	}()

	return m.runInstallLocked(ctx, target, channel, expectedVersion, relaunch)
}

func (m *Manager) runInstallLocked(ctx context.Context, target InstallTarget, channel, expectedVersion string, relaunch bool) (*InstallResult, error) {
	checkRes, err := Check(ctx, CheckOptions{
		CurrentVersion: buildinfo.EffectiveVersion(),
		Channel:        channel,
		Target:         target,
	})
	if err != nil {
		m.setProgress(Progress{Phase: "error", Error: err.Error(), Manual: true})
		return nil, err
	}
	m.mu.Lock()
	cp := *checkRes
	if len(checkRes.ChangelogEntries) > 0 {
		cp.ChangelogEntries = append([]ReleaseNoteEntry(nil), checkRes.ChangelogEntries...)
	}
	m.lastCheck = &cp
	m.mu.Unlock()

	if checkRes.NoRelease {
		m.setProgress(Progress{Phase: "error", Error: errNoMatchingRelease.Error(), Manual: true})
		return nil, errNoMatchingRelease
	}
	if expectedVersion != "" && buildinfo.NormalizeVersion(expectedVersion) != buildinfo.NormalizeVersion(checkRes.LatestVersion) {
		vErr := errVersionMismatch(expectedVersion, checkRes.LatestVersion)
		m.setProgress(Progress{Phase: "error", Version: checkRes.LatestVersion, Error: vErr.Error(), Manual: true})
		return nil, vErr
	}
	res, err := Install(ctx, InstallOptions{
		CheckResult: checkRes,
		Target:      target,
		Relaunch:    relaunch,
		OnProgress: func(p Progress) {
			p.Manual = true
			m.setProgress(p)
		},
	})
	if err != nil {
		m.setProgress(Progress{Phase: "error", Version: checkRes.LatestVersion, Error: err.Error(), Manual: true})
		return nil, err
	}

	m.recordStaged(checkRes.LatestVersion, target, res)

	if relaunch {
		m.mu.RLock()
		quitFn := m.onQuit
		m.mu.RUnlock()
		if quitFn != nil {
			go quitFn()
		}
	}
	return res, nil
}

func (m *Manager) recordStaged(version string, target InstallTarget, res *InstallResult) {
	m.mu.Lock()
	oldHelper := m.stagedHelper
	oldWork := m.stagedWorkDir
	m.stagedVersion = buildinfo.NormalizeVersion(version)
	m.stagedTarget = target
	m.stagedWorkDir = res.stagedWorkDir
	m.stagedHelper = res.stagedHelper
	m.mu.Unlock()

	if oldHelper != nil && oldHelper.Process != nil {
		_ = oldHelper.Process.Kill()
		_ = oldHelper.Wait()
	}
	if oldWork != "" && oldWork != res.stagedWorkDir {
		_ = os.RemoveAll(oldWork)
	}
}

func (m *Manager) Relaunch() error {
	m.mu.RLock()
	ready := m.progress.Phase == "ready" && m.stagedVersion != ""
	target := m.stagedTarget
	workDir := m.stagedWorkDir
	quitFn := m.onQuit
	m.mu.RUnlock()

	if !ready {
		return ErrUpdateNotReady
	}
	if target.Surface == SurfaceMacOSApp {
		if err := markMacOSStagedRelaunch(workDir); err != nil {
			return err
		}
	} else if target.ExecutablePath != "" {
		cmd := exec.Command(target.ExecutablePath, os.Args[1:]...)
		if err := cmd.Start(); err != nil {
			return err
		}
	}
	if quitFn != nil {
		go quitFn()
	}
	return nil
}

func (m *Manager) setProgress(p Progress) {
	m.mu.Lock()
	m.progress = p
	m.mu.Unlock()
}

func errVersionMismatch(want, got string) error {
	return &versionMismatchError{want: buildinfo.NormalizeVersion(want), got: buildinfo.NormalizeVersion(got)}
}

type versionMismatchError struct {
	want, got string
}

func (e *versionMismatchError) Error() string {
	return "requested update version " + e.want + " does not match channel release " + e.got
}
