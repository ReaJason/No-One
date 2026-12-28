//go:build !nogui && (darwin || windows || linux)

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"

	"noone/internal/webapi"
)

func applyPlatformTitleBar(opts mygo.WindowOptions) mygo.WindowOptions {
	if runtime.GOOS == "darwin" {
		opts.TitleBarStyle = mygo.TitleBarHiddenInset
		opts.TrafficLightPosition = &mygo.Point{X: 16, Y: 17}
	}
	return opts
}

type desktopWindowManager struct {
	mu                  sync.Mutex
	openMu              sync.Mutex
	saveDialogMu        sync.Mutex
	baseURL             string // React UI origin; the API origin can differ under Vite or mygo://.
	preloadScript       string
	mainWin             *mygo.Window
	siteWins            map[string]*mygo.Window
	siteCloseGuards     map[string]webapi.WindowCloseGuard
	siteCloseConfirming map[string]bool
	notifTargets        map[string]string
	notifTargetOrder    []string
	sessionEnding       bool
	cascadeIdx          int
	lastSaveDir         string
	zoomFactor          float64
	onSiteClosed        func(siteID string)
}

func (m *desktopWindowManager) SetSiteWindowCloseListener(fn func(siteID string)) {
	m.mu.Lock()
	m.onSiteClosed = fn
	m.mu.Unlock()
}

func (m *desktopWindowManager) notifySiteWindowClosed(siteID string) {
	m.mu.Lock()
	fn := m.onSiteClosed
	m.mu.Unlock()
	if fn != nil && strings.TrimSpace(siteID) != "" {
		go fn(siteID)
	}
}

func newDesktopWindowManager(baseURL, preloadScript string) *desktopWindowManager {
	return &desktopWindowManager{
		baseURL:             strings.TrimRight(baseURL, "/"),
		preloadScript:       preloadScript,
		siteWins:            make(map[string]*mygo.Window),
		siteCloseGuards:     make(map[string]webapi.WindowCloseGuard),
		siteCloseConfirming: make(map[string]bool),
		notifTargets:        make(map[string]string),
		zoomFactor:          1.0,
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
		opts := applyPlatformTitleBar(mygo.WindowOptions{
			Title:     "NoOne Control",
			URL:       target.String(),
			Width:     1280,
			Height:    820,
			MinWidth:  960,
			MinHeight: 640,
			Page:      mygo.PageOptions{PreloadScript: m.preloadScript},
		})
		return &opts
	})
}

func (m *desktopWindowManager) OpenMainWindow() {
	m.openMu.Lock()
	defer m.openMu.Unlock()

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

	win := mygo.NewWindow(m.windowOptions(applyPlatformTitleBar(mygo.WindowOptions{
		Title:     "NoOne",
		URL:       m.baseURL + "/",
		Width:     1280,
		Height:    820,
		MinWidth:  960,
		MinHeight: 640,
		StateKey:  "main-control",
	})))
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

func (m *desktopWindowManager) NotifySitesChanged(siteID string) {
	trimmedID := strings.TrimSpace(siteID)
	payload, err := json.Marshal(struct {
		SiteID string `json:"siteId,omitempty"`
	}{SiteID: trimmedID})
	if err != nil {
		return
	}
	script := fmt.Sprintf(
		`window.dispatchEvent(new CustomEvent('noone:sites-changed', { detail: %s }));`,
		string(payload),
	)

	m.mu.Lock()
	targets := make([]*mygo.Window, 0, len(m.siteWins)+1)
	if m.mainWin != nil && !m.mainWin.IsDestroyed() {
		targets = append(targets, m.mainWin)
	}
	if trimmedID != "" {
		if win := m.siteWins[trimmedID]; win != nil && !win.IsDestroyed() {
			targets = append(targets, win)
		}
	} else {
		for _, win := range m.siteWins {
			if win != nil && !win.IsDestroyed() {
				targets = append(targets, win)
			}
		}
	}
	m.mu.Unlock()

	if len(targets) == 0 {
		return
	}
	go func() {
		for _, win := range targets {
			if win == nil || win.IsDestroyed() {
				continue
			}
			if page := win.Page(); page != nil {
				_, _ = page.Eval(script)
			}
		}
	}()
}

func (m *desktopWindowManager) OpenSiteWindow(siteID, title, tab, mode string) (bool, error) {
	m.openMu.Lock()
	defer m.openMu.Unlock()

	m.mu.Lock()
	existing := m.siteWins[siteID]
	if existing != nil && !existing.IsDestroyed() {
		m.mu.Unlock()
		if existing.IsMinimized() {
			existing.Restore()
		}
		existing.Show()
		existing.Focus()
		if (tab != "" || mode != "") && existing.Page() != nil {
			detail := map[string]string{}
			if tab != "" {
				detail["tab"] = tab
			}
			if mode != "" {
				detail["mode"] = mode
			}
			if encoded, err := json.Marshal(detail); err == nil {
				go func() {
					_, _ = existing.Page().Eval(fmt.Sprintf(
						`window.dispatchEvent(new CustomEvent('noone:navigate-tab', { detail: %s }));`,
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
	q := url.Values{}
	if tab != "" {
		q.Set("tab", tab)
	}
	if mode != "" {
		q.Set("mode", mode)
	}
	if encoded := q.Encode(); encoded != "" {
		targetURL += "?" + encoded
	}
	if strings.TrimSpace(title) == "" {
		title = "Site Management — NoOne"
	}

	opts := applyPlatformTitleBar(mygo.WindowOptions{
		Title:     title,
		URL:       targetURL,
		Width:     1280,
		Height:    820,
		MinWidth:  960,
		MinHeight: 640,
		StateKey:  "site-" + siteID,
	})
	if startX > 0 || startY > 0 {
		opts.X = startX
		opts.Y = startY
	}

	win := mygo.NewWindow(m.windowOptions(opts))
	m.attachWindowOpenHandler(win)
	win.OnClose(func(e *mygo.CloseEvent) {
		m.handleSiteWindowClose(siteID, win, e)
	})
	win.OnClosed(func() {
		m.mu.Lock()
		if m.siteWins[siteID] == win {
			delete(m.siteWins, siteID)
			delete(m.siteCloseGuards, siteID)
			delete(m.siteCloseConfirming, siteID)
		}
		m.mu.Unlock()
		m.notifySiteWindowClosed(siteID)
		m.notifyMainWindowsChanged()
	})

	m.mu.Lock()
	m.siteWins[siteID] = win
	delete(m.siteCloseGuards, siteID)
	delete(m.siteCloseConfirming, siteID)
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
	delete(m.siteCloseGuards, siteID)
	delete(m.siteCloseConfirming, siteID)
	m.mu.Unlock()

	if win != nil && !win.IsDestroyed() {
		win.SetDocumentEdited(false)
		win.Close()
	}
	m.notifySiteWindowClosed(siteID)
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
	slices.Sort(ids)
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

func (m *desktopWindowManager) ReadClipboardText() (string, error) {
	return mygo.Clipboard.ReadText(), nil
}

func (m *desktopWindowManager) WriteClipboardText(text string) error {
	return mygo.Clipboard.Write(transfer.TextData(text))
}

func (m *desktopWindowManager) MarkSessionEnding() {
	m.mu.Lock()
	m.sessionEnding = true
	m.mu.Unlock()
}

func (m *desktopWindowManager) SetSiteWindowCloseGuard(siteID string, guard webapi.WindowCloseGuard) {
	trimmedID := strings.TrimSpace(siteID)
	if trimmedID == "" {
		return
	}
	m.mu.Lock()
	if guard.Dirty {
		m.siteCloseGuards[trimmedID] = guard
	} else {
		delete(m.siteCloseGuards, trimmedID)
	}
	win := m.siteWins[trimmedID]
	m.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.SetDocumentEdited(guard.Dirty)
	}
}

func (m *desktopWindowManager) handleSiteWindowClose(siteID string, win *mygo.Window, e *mygo.CloseEvent) {
	if e.DefaultPrevented() {
		return
	}
	m.mu.Lock()
	if m.sessionEnding || m.siteWins[siteID] != win {
		m.mu.Unlock()
		return
	}
	guard, dirty := m.siteCloseGuards[siteID]
	if !dirty || !guard.Dirty {
		m.mu.Unlock()
		return
	}
	if m.siteCloseConfirming[siteID] {
		m.mu.Unlock()
		e.PreventDefault()
		return
	}
	m.siteCloseConfirming[siteID] = true
	m.mu.Unlock()

	e.PreventDefault()
	quitting := e.Quitting
	go m.confirmSiteWindowClose(siteID, win, guard, quitting)
}

func (m *desktopWindowManager) confirmSiteWindowClose(siteID string, win *mygo.Window, guard webapi.WindowCloseGuard, quitting bool) {
	title := strings.TrimSpace(guard.Title)
	if title == "" {
		title = "Discard Unsaved Changes?"
	}
	keepLabel := strings.TrimSpace(guard.KeepLabel)
	if keepLabel == "" {
		keepLabel = "Keep Editing"
	}
	discardLabel := strings.TrimSpace(guard.DiscardLabel)
	if discardLabel == "" {
		discardLabel = "Discard Changes"
	}

	res, err := mygo.Dialog.Message(mygo.MessageOptions{
		Parent:             win,
		Type:               mygo.MessageWarning,
		Title:              title,
		Message:            title,
		Detail:             strings.TrimSpace(guard.Detail),
		Buttons:            []string{keepLabel, discardLabel},
		DefaultButton:      0,
		CancelButton:       0,
		DestructiveButtons: []int{1},
	})

	m.mu.Lock()
	delete(m.siteCloseConfirming, siteID)
	stillOpen := m.siteWins[siteID] == win && !win.IsDestroyed()
	if err == nil && res.Button == 1 && stillOpen {
		delete(m.siteCloseGuards, siteID)
	}
	m.mu.Unlock()

	if err != nil || res.Button != 1 || !stillOpen {
		return
	}
	win.SetDocumentEdited(false)
	win.Destroy()
	if quitting {
		mygo.App.Quit()
	}
}

func (m *desktopWindowManager) NotificationsSupported() bool {
	return mygo.NotificationsSupported()
}

func (m *desktopWindowManager) recordNotificationTarget(notifID, siteID string) {
	if notifID == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.notifTargets[notifID]; !exists {
		m.notifTargetOrder = append(m.notifTargetOrder, notifID)
		if len(m.notifTargetOrder) > 128 {
			oldest := m.notifTargetOrder[0]
			m.notifTargetOrder = m.notifTargetOrder[1:]
			delete(m.notifTargets, oldest)
		}
	}
	m.notifTargets[notifID] = strings.TrimSpace(siteID)
}

func (m *desktopWindowManager) SendNotification(ctx context.Context, input webapi.DesktopNotificationInput) (webapi.DesktopNotificationStatus, error) {
	if !mygo.NotificationsSupported() {
		return webapi.DesktopNotificationUnsupported, nil
	}
	n := mygo.NewNotification(mygo.NotificationOptions{
		ID:    input.ID,
		Title: input.Title,
		Body:  input.Body,
	})
	m.recordNotificationTarget(n.ID(), input.SiteID)
	if err := n.ShowContext(ctx); err != nil {
		if errors.Is(err, mygo.ErrNotificationsDenied) {
			return webapi.DesktopNotificationDenied, nil
		}
		return webapi.DesktopNotificationUnsupported, err
	}
	return webapi.DesktopNotificationDelivered, nil
}

func (m *desktopWindowManager) HandleNotificationClick(id string) {
	m.mu.Lock()
	siteID := m.notifTargets[id]
	var siteWin *mygo.Window
	if siteID != "" {
		siteWin = m.siteWins[siteID]
	}
	m.mu.Unlock()

	if siteWin != nil && !siteWin.IsDestroyed() {
		if siteWin.IsMinimized() {
			siteWin.Restore()
		}
		siteWin.Show()
		siteWin.Focus()
		return
	}
	go m.OpenMainWindow()
}
