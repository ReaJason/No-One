//go:build !nogui && darwin

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/egoist/mygo"
)

type desktopWindowManager struct {
	mu            sync.Mutex
	saveDialogMu  sync.Mutex
	baseURL       string // React UI origin; the API origin can differ under Vite or mygo://.
	preloadScript string
	mainWin       *mygo.Window
	siteWins      map[string]*mygo.Window
	cascadeIdx    int
	lastSaveDir   string
	zoomFactor    float64
}

func newDesktopWindowManager(baseURL, preloadScript string) *desktopWindowManager {
	return &desktopWindowManager{
		baseURL:       strings.TrimRight(baseURL, "/"),
		preloadScript: preloadScript,
		siteWins:      make(map[string]*mygo.Window),
		zoomFactor:    1.0,
	}
}

func (m *desktopWindowManager) windowOptions(opts mygo.WindowOptions) mygo.WindowOptions {
	opts.Page.PreloadScript = m.preloadScript
	return opts
}

func (m *desktopWindowManager) attachWindowOpenHandler(win *mygo.Window) {
	if win == nil || win.Page() == nil {
		return
	}
	baseParsed, err := url.Parse(m.baseURL)
	if err != nil {
		return
	}
	win.Page().SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
		target, err := url.Parse(req.URL)
		if err != nil {
			return nil
		}
		if !target.IsAbs() {
			target = baseParsed.ResolveReference(target)
		}
		if !strings.EqualFold(target.Scheme, baseParsed.Scheme) || !strings.EqualFold(target.Host, baseParsed.Host) {
			if strings.EqualFold(target.Scheme, "https") || strings.EqualFold(target.Scheme, "http") {
				go func(u string) {
					_ = mygo.Shell.OpenExternal(u)
				}(target.String())
			}
			return nil
		}
		return &mygo.WindowOptions{
			Title:                "NoOne Control",
			URL:                  target.String(),
			Width:                1280,
			Height:               820,
			MinWidth:             960,
			MinHeight:            640,
			TitleBarStyle:        mygo.TitleBarHiddenInset,
			TrafficLightPosition: &mygo.Point{X: 16, Y: 17},
			Page:                 mygo.PageOptions{PreloadScript: m.preloadScript},
		}
	})
}

func (m *desktopWindowManager) OpenMainWindow() {
	m.mu.Lock()
	existing := m.mainWin
	if existing != nil && !existing.IsDestroyed() {
		m.mu.Unlock()
		if existing.IsMinimized() {
			existing.Restore()
		}
		existing.Show()
		existing.Focus()
		return
	}
	m.mu.Unlock()

	win := mygo.NewWindow(m.windowOptions(mygo.WindowOptions{
		Title:                "NoOne",
		URL:                  m.baseURL + "/",
		Width:                1280,
		Height:               820,
		MinWidth:             960,
		MinHeight:            640,
		TitleBarStyle:        mygo.TitleBarHiddenInset,
		TrafficLightPosition: &mygo.Point{X: 16, Y: 17},
		StateKey:             "main-control",
	}))
	m.attachWindowOpenHandler(win)
	win.OnClosed(func() {
		m.mu.Lock()
		if m.mainWin == win {
			m.mainWin = nil
		}
		m.mu.Unlock()
	})

	m.mu.Lock()
	m.mainWin = win
	zoom := m.zoomFactor
	m.mu.Unlock()
	if zoom != 1.0 && win.Page() != nil {
		win.Page().SetZoomFactor(zoom)
	}
}

func (m *desktopWindowManager) FocusMainWindow() error {
	m.OpenMainWindow()
	return nil
}

func (m *desktopWindowManager) notifyMainWindowsChanged() {
	m.mu.Lock()
	mw := m.mainWin
	m.mu.Unlock()
	if mw == nil || mw.IsDestroyed() || mw.Page() == nil {
		return
	}
	go func() {
		_, _ = mw.Page().Eval(`window.dispatchEvent(new Event('noone:windows-changed'));`)
	}()
}

func (m *desktopWindowManager) OpenSiteWindow(siteID, title, tab string) (bool, error) {
	m.mu.Lock()
	existing := m.siteWins[siteID]
	if existing != nil && !existing.IsDestroyed() {
		m.mu.Unlock()
		if existing.IsMinimized() {
			existing.Restore()
		}
		existing.Show()
		existing.Focus()
		if tab != "" && existing.Page() != nil {
			if encoded, err := json.Marshal(tab); err == nil {
				go func() {
					_, _ = existing.Page().Eval(fmt.Sprintf(
						`window.dispatchEvent(new CustomEvent('noone:navigate-tab', { detail: { tab: %s } }));`,
						string(encoded),
					))
				}()
			}
		}
		return true, nil
	}

	var startX, startY int
	if m.mainWin != nil && !m.mainWin.IsDestroyed() {
		mx, my := m.mainWin.Position()
		step := (m.cascadeIdx % 6) + 1
		m.cascadeIdx++
		startX = mx + step*32
		startY = my + step*32
	}
	m.mu.Unlock()

	targetURL := fmt.Sprintf("%s/sites/%s", m.baseURL, url.PathEscape(siteID))
	if tab != "" {
		targetURL += "?tab=" + url.QueryEscape(tab)
	}
	if strings.TrimSpace(title) == "" {
		title = "Site Management — NoOne"
	}

	opts := mygo.WindowOptions{
		Title:                title,
		URL:                  targetURL,
		Width:                1280,
		Height:               820,
		MinWidth:             960,
		MinHeight:            640,
		TitleBarStyle:        mygo.TitleBarHiddenInset,
		TrafficLightPosition: &mygo.Point{X: 16, Y: 17},
		StateKey:             "site-" + siteID,
	}
	if startX > 0 || startY > 0 {
		opts.X = startX
		opts.Y = startY
	}

	win := mygo.NewWindow(m.windowOptions(opts))
	m.attachWindowOpenHandler(win)
	win.OnClosed(func() {
		m.mu.Lock()
		if m.siteWins[siteID] == win {
			delete(m.siteWins, siteID)
		}
		m.mu.Unlock()
		m.notifyMainWindowsChanged()
	})

	m.mu.Lock()
	m.siteWins[siteID] = win
	zoom := m.zoomFactor
	m.mu.Unlock()
	if zoom != 1.0 && win.Page() != nil {
		win.Page().SetZoomFactor(zoom)
	}
	m.notifyMainWindowsChanged()

	return false, nil
}

func (m *desktopWindowManager) CloseSiteWindow(siteID string) {
	m.mu.Lock()
	win := m.siteWins[siteID]
	delete(m.siteWins, siteID)
	m.mu.Unlock()

	if win != nil && !win.IsDestroyed() {
		win.Close()
	}
	m.notifyMainWindowsChanged()
}

func (m *desktopWindowManager) SetThemeSource(mode string) {
	switch mode {
	case "light":
		mygo.Theme.SetSource(mygo.ThemeLight)
	case "dark":
		mygo.Theme.SetSource(mygo.ThemeDark)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
}

func (m *desktopWindowManager) SetZoomFactor(factor float64) {
	if factor < 1.0 || factor > 2.0 {
		factor = 1.0
	}
	m.mu.Lock()
	m.zoomFactor = factor
	targets := make([]*mygo.Window, 0, len(m.siteWins)+1)
	if m.mainWin != nil && !m.mainWin.IsDestroyed() {
		targets = append(targets, m.mainWin)
	}
	for _, win := range m.siteWins {
		if win != nil && !win.IsDestroyed() {
			targets = append(targets, win)
		}
	}
	m.mu.Unlock()

	for _, win := range targets {
		if page := win.Page(); page != nil {
			page.SetZoomFactor(factor)
		}
	}
}

func (m *desktopWindowManager) OpenSiteIDs() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := make([]string, 0, len(m.siteWins))
	for id, win := range m.siteWins {
		if win != nil && !win.IsDestroyed() {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

func (m *desktopWindowManager) defaultSaveDir() string {
	m.mu.Lock()
	lastDir := m.lastSaveDir
	m.mu.Unlock()
	if lastDir != "" {
		if st, err := os.Stat(lastDir); err == nil && st.IsDir() {
			return lastDir
		}
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	downloads := filepath.Join(home, "Downloads")
	if st, err := os.Stat(downloads); err == nil && st.IsDir() {
		return downloads
	}
	return home
}

func writeFileAtomically(destPath string, data []byte) error {
	dir := filepath.Dir(destPath)
	tmp, err := os.CreateTemp(dir, ".noone-save-*")
	if err != nil {
		return os.WriteFile(destPath, data, 0o600)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		return os.WriteFile(destPath, data, 0o600)
	}
	cleanup = false
	return nil
}

func copyFileAtomically(srcPath, destPath string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	dir := filepath.Dir(destPath)
	tmp, err := os.CreateTemp(dir, ".noone-save-*")
	if err != nil {
		dst, openErr := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if openErr != nil {
			return openErr
		}
		_, copyErr := io.Copy(dst, src)
		closeErr := dst.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := io.Copy(tmp, src); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		if _, seekErr := src.Seek(0, io.SeekStart); seekErr != nil {
			return err
		}
		dst, openErr := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if openErr != nil {
			return err
		}
		_, copyErr := io.Copy(dst, src)
		syncErr := dst.Sync()
		closeErr := dst.Close()
		if copyErr != nil {
			return copyErr
		}
		if syncErr != nil {
			return syncErr
		}
		return closeErr
	}
	cleanup = false
	return nil
}

func (m *desktopWindowManager) pickSaveDestination(filename string) (string, bool, error) {
	m.saveDialogMu.Lock()
	defer m.saveDialogMu.Unlock()

	parent := mygo.FocusedWindow()
	if parent == nil || parent.IsDestroyed() {
		m.mu.Lock()
		if m.mainWin != nil && !m.mainWin.IsDestroyed() {
			parent = m.mainWin
		}
		m.mu.Unlock()
	}

	defaultPath := filename
	if dir := m.defaultSaveDir(); dir != "" {
		defaultPath = filepath.Join(dir, filename)
	}

	destPath, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent:            parent,
		DefaultPath:       defaultPath,
		CreateDirectories: true,
	})
	if err != nil {
		if errors.Is(err, mygo.ErrCanceled) {
			return "", true, nil
		}
		return "", false, err
	}
	if strings.TrimSpace(destPath) == "" {
		return "", true, nil
	}
	return destPath, false, nil
}

func (m *desktopWindowManager) SaveFile(filename string, data []byte) (string, bool, error) {
	destPath, canceled, err := m.pickSaveDestination(filename)
	if err != nil || canceled {
		return "", canceled, err
	}
	if err := writeFileAtomically(destPath, data); err != nil {
		return "", false, err
	}
	m.mu.Lock()
	m.lastSaveDir = filepath.Dir(destPath)
	m.mu.Unlock()
	return destPath, false, nil
}

func (m *desktopWindowManager) SaveFileFromPath(filename, srcPath string) (string, bool, error) {
	destPath, canceled, err := m.pickSaveDestination(filename)
	if err != nil || canceled {
		return "", canceled, err
	}
	if err := copyFileAtomically(srcPath, destPath); err != nil {
		return "", false, err
	}
	m.mu.Lock()
	m.lastSaveDir = filepath.Dir(destPath)
	m.mu.Unlock()
	return destPath, false, nil
}
