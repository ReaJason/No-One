//go:build !nogui && (darwin || windows)

package main

import (
	"fmt"

	"github.com/egoist/mygo"
)

const desktopGUIAvailable = true

func runDesktopApp(cfg desktopRunConfig) error {
	mygo.App.SetName("NoOne")
	mygo.App.SetVersion("0.1.0")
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
