package update

import (
	"context"
	"sync"

	"noone/internal/buildinfo"
)

type Status struct {
	CurrentVersion      string        `json:"current_version"`
	GitCommit           string        `json:"git_commit,omitempty"`
	Prerelease          bool          `json:"prerelease"`
	Released            bool          `json:"released"`
	Channel             string        `json:"channel"`
	ProxyURL            string        `json:"proxy_url"`
	PublicKeyConfigured bool          `json:"public_key_configured"`
	Target              InstallTarget `json:"target"`
	LastCheck           *CheckResult  `json:"last_check,omitempty"`
	Progress            Progress      `json:"progress"`
}

type Manager struct {
	mu         sync.RWMutex
	desktopGUI bool
	exePath    string
	lastCheck  *CheckResult
	progress   Progress
	onQuit     func()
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

func (m *Manager) Snapshot(channel, proxyURL string) Status {
	cur := buildinfo.EffectiveVersion()
	m.mu.RLock()
	var lastCopy *CheckResult
	if m.lastCheck != nil {
		cp := *m.lastCheck
		lastCopy = &cp
	}
	prog := m.progress
	m.mu.RUnlock()
	return Status{
		CurrentVersion:      cur,
		GitCommit:           buildinfo.EffectiveCommit(),
		Prerelease:          buildinfo.IsPrerelease(cur),
		Released:            buildinfo.IsReleased(cur),
		Channel:             NormalizeChannel(channel, cur),
		ProxyURL:            proxyURL,
		PublicKeyConfigured: EffectivePublicKey() != "",
		Target:              m.Target(),
		LastCheck:           lastCopy,
		Progress:            prog,
	}
}

func (m *Manager) Check(ctx context.Context, channel, proxyURL string) (*CheckResult, error) {
	m.setProgress(Progress{Phase: "checking"})
	res, err := Check(ctx, CheckOptions{
		CurrentVersion: buildinfo.EffectiveVersion(),
		Channel:        channel,
		ProxyURL:       proxyURL,
		Target:         m.Target(),
	})
	if err != nil {
		m.setProgress(Progress{Phase: "error", Error: err.Error()})
		return nil, err
	}
	m.mu.Lock()
	cp := *res
	m.lastCheck = &cp
	m.progress = Progress{Phase: "idle"}
	m.mu.Unlock()
	return res, nil
}

func (m *Manager) Install(ctx context.Context, channel, proxyURL, expectedVersion string, relaunch bool) (*InstallResult, error) {
	target := m.Target()
	checkRes, err := m.Check(ctx, channel, proxyURL)
	if err != nil {
		return nil, err
	}
	if checkRes.NoRelease {
		return nil, errNoMatchingRelease
	}
	if expectedVersion != "" && buildinfo.NormalizeVersion(expectedVersion) != buildinfo.NormalizeVersion(checkRes.LatestVersion) {
		return nil, errVersionMismatch(expectedVersion, checkRes.LatestVersion)
	}
	res, err := Install(ctx, InstallOptions{
		CheckResult: checkRes,
		Target:      target,
		ProxyURL:    proxyURL,
		Relaunch:    relaunch,
		OnProgress:  m.setProgress,
	})
	if err != nil {
		m.setProgress(Progress{Phase: "error", Version: checkRes.LatestVersion, Error: err.Error()})
		return nil, err
	}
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
