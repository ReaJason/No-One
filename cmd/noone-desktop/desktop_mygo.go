//go:build !nogui && (darwin || windows || linux)

package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"

	"noone/internal/buildinfo"
)

const desktopGUIAvailable = true

func syncDesktopBuildInfo() {
	if buildinfo.RawVersion() != "" {
		mygo.App.SetVersion(buildinfo.EffectiveVersion())
		return
	}
	if v := strings.TrimSpace(mygo.App.Version()); v != "" {
		buildinfo.SetFallbackVersion(v)
	}
}

func quitDesktopApp(shutdown func()) {
	if shutdown != nil {
		shutdown()
	}
	mygo.App.Quit()
}

func runDesktopApp(cfg desktopRunConfig) error {
	mygo.App.SetName("NoOne")
	if buildinfo.RawVersion() != "" {
		mygo.App.SetVersion(buildinfo.EffectiveVersion())
	}
	mygo.Theme.SetSource(mygo.ThemeSystem)

	preloadScript, err := frontendPreload(cfg.uiBaseURL, cfg.apiURL, cfg.sessionToken)
	if err != nil {
		return fmt.Errorf("initialize desktop session: %w", err)
	}
	winMgr := newDesktopWindowManager(cfg.uiURL, preloadScript)
	winMgr.SetSiteWindowCloseListener(cfg.apiSrv.NotifySiteWindowClosed)
	cfg.apiSrv.SetWindowManager(winMgr)
	cfg.apiSrv.SetThemeController(winMgr)
	cfg.apiSrv.SetZoomController(winMgr)
	cfg.apiSrv.SetFileSaver(winMgr)
	cfg.apiSrv.SetClipboard(winMgr)
	cfg.apiSrv.SetDesktopNotifier(winMgr)
	cfg.apiSrv.SetWindowCloseGuardController(winMgr)

	mygo.App.OnNotificationClick(winMgr.HandleNotificationClick)
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if e.SessionEnding {
			winMgr.MarkSessionEnding()
		}
	})

	mygo.App.WhenReady(winMgr.OpenMainWindow)
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		if !hasVisibleWindows {
			winMgr.OpenMainWindow()
		}
	})
	mygo.App.OnWindowAllClosed(func() {
		mygo.App.Quit()
	})
	mygo.App.OnQuit(func() {
		cfg.shutdown()
	})

	if err := mygo.App.Run(); err != nil {
		cfg.shutdown()
		return fmt.Errorf("mygo desktop runtime error: %w", err)
	}
	return nil
}
