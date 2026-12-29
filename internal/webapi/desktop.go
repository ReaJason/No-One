package webapi

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"noone/internal/buildinfo"
	"noone/internal/fsmanager"
)

// ==================== Workspace & Activity ====================

func (s *Server) handleGetWorkspace(w http.ResponseWriter, r *http.Request) {
	uv, _ := s.app.UserVersion()
	openSiteIDs := []string{}
	if s.windowMgr != nil {
		openSiteIDs = s.windowMgr.OpenSiteIDs()
	}
	devMode := s.devOrigin != ""
	appVersion := buildinfo.EffectiveVersion()
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace_dir":        s.app.WorkspaceDir(),
		"db_path":              s.app.DBPath(),
		"downloads_dir":        s.app.DownloadsDir(),
		"user_version":         uv,
		"app_version":          appVersion,
		"git_commit":           buildinfo.EffectiveCommit(),
		"prerelease":           buildinfo.IsPrerelease(appVersion),
		"released":             buildinfo.IsReleased(appVersion),
		"mcp_status":           s.mcp.Status(),
		"desktop_mode":         s.windowMgr != nil,
		"native_save_dialog":   s.fileSaver != nil,
		"native_clipboard":     s.clipboard != nil,
		"native_notifications": s.notifier != nil && s.notifier.NotificationsSupported(),
		"open_site_windows":    openSiteIDs,
		"api_url":              s.effectiveAPIURL(r),
		"dev_mode":             devMode,
		"dev_url":              s.devOrigin,
		"dev_browser_entry":    devMode,
		"authenticated":        s.validSession(r),
	})
}

func (s *Server) handleDevBrowserSession(w http.ResponseWriter, r *http.Request) {
	if s.devOrigin == "" {
		writeErrCode(w, http.StatusNotFound, "not_found", "development browser session is only available when -dev-url is enabled")
		return
	}
	if !devOriginMatches(r.Header.Get("Origin"), s.devOrigin) {
		writeErrCode(w, http.StatusForbidden, "forbidden_origin", "development browser session requires the configured loopback dev origin")
		return
	}
	if strings.TrimSpace(r.Header.Get(devEntryHeaderName)) != "1" {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "missing X-NoOne-Dev-Entry header")
		return
	}
	if s.sessionToken != "" {
		http.SetCookie(w, &http.Cookie{
			Name:     sessionCookieName,
			Value:    s.sessionToken,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"token":         s.sessionToken,
		"api_url":       s.effectiveAPIURL(r),
		"dev_url":       s.devOrigin,
		"workspace_dir": s.app.WorkspaceDir(),
		"session_mode":  "dev_browser",
	})
}

func (s *Server) handleListWindows(w http.ResponseWriter, r *http.Request) {
	openSiteIDs := []string{}
	if s.windowMgr != nil {
		openSiteIDs = s.windowMgr.OpenSiteIDs()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"desktop_mode":  s.windowMgr != nil,
		"open_site_ids": openSiteIDs,
	})
}

func (s *Server) handleSetTheme(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode string `json:"mode"`
	}
	if !decodeJSONOrWriteErr(w, r, &body, decodeStandard, "") {
		return
	}
	mode := strings.TrimSpace(strings.ToLower(body.Mode))
	switch mode {
	case "system", "light", "dark":
	default:
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "mode must be system, light, or dark")
		return
	}
	if s.themeCtrl != nil {
		s.themeCtrl.SetThemeSource(mode)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mode": mode})
}

func (s *Server) handleSetTextSize(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Size int `json:"size"`
	}
	if !decodeJSONOrWriteErr(w, r, &body, decodeStandard, "") {
		return
	}
	switch body.Size {
	case 100, 110, 115, 120, 125, 150:
	default:
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "size must be one of 100, 110, 115, 120, 125, or 150")
		return
	}
	if s.zoomCtrl != nil {
		s.zoomCtrl.SetZoomFactor(float64(body.Size) / 100.0)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "size": body.Size})
}

const maxDesktopSavePayloadBytes = 32 << 20

func validateSaveFilename(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || name == "." || name == ".." {
		return "", errors.New("filename is required")
	}
	if strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, 0) {
		return "", errors.New("filename must not contain path separators")
	}
	return name, nil
}

func (s *Server) handleSaveDesktopFile(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Filename string `json:"filename"`
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}
	if !decodeJSONOrWriteErr(w, r, &body, jsonDecodeOptions{maxBytes: maxDesktopSavePayloadBytes}, "") {
		return
	}
	filename, err := validateSaveFilename(body.Filename)
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}

	var data []byte
	switch strings.ToLower(strings.TrimSpace(body.Encoding)) {
	case "", "utf8", "utf-8":
		data = []byte(body.Content)
	case "base64":
		decoded, err := base64.StdEncoding.DecodeString(body.Content)
		if err != nil {
			writeErrCode(w, http.StatusBadRequest, "invalid_input", "invalid base64 content")
			return
		}
		data = decoded
	default:
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "encoding must be utf8 or base64")
		return
	}

	if s.fileSaver == nil {
		writeErrCode(w, http.StatusNotImplemented, "desktop_unavailable", "native save dialog is only available in desktop mode")
		return
	}
	savedPath, canceled, err := s.fileSaver.SaveFile(filename, data)
	if err != nil {
		writeErrCode(w, http.StatusInternalServerError, "io_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"saved":    !canceled,
		"canceled": canceled,
		"path":     savedPath,
	})
}

const maxDesktopClipboardBytes = 16 << 20

func (s *Server) handleReadDesktopClipboard(w http.ResponseWriter, _ *http.Request) {
	if s.clipboard == nil {
		writeErrCode(w, http.StatusNotImplemented, "desktop_unavailable", "native clipboard is only available in desktop mode")
		return
	}
	text, err := s.clipboard.ReadClipboardText()
	if err != nil {
		writeErrCode(w, http.StatusInternalServerError, "io_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"text": text,
	})
}

func (s *Server) handleWriteDesktopClipboard(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text *string `json:"text"`
	}
	if !decodeJSONOrWriteErr(w, r, &body, jsonDecodeOptions{maxBytes: maxDesktopClipboardBytes}, "") {
		return
	}
	if body.Text == nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "text is required")
		return
	}
	if s.clipboard == nil {
		writeErrCode(w, http.StatusNotImplemented, "desktop_unavailable", "native clipboard is only available in desktop mode")
		return
	}
	if err := s.clipboard.WriteClipboardText(*body.Text); err != nil {
		writeErrCode(w, http.StatusInternalServerError, "io_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true,
	})
}

func (s *Server) handleSendDesktopNotification(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID     string `json:"id"`
		Title  string `json:"title"`
		Body   string `json:"body"`
		SiteID string `json:"site_id"`
	}
	if !decodeJSONOrWriteErr(w, r, &body, decodeStandard, "") {
		return
	}
	title := strings.TrimSpace(body.Title)
	if title == "" {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "title is required")
		return
	}
	if s.notifier == nil {
		writeErrCode(w, http.StatusNotImplemented, "desktop_unavailable", "native notifications are only available in desktop mode")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	status, err := s.notifier.SendNotification(ctx, DesktopNotificationInput{
		ID:     strings.TrimSpace(body.ID),
		Title:  title,
		Body:   strings.TrimSpace(body.Body),
		SiteID: strings.TrimSpace(body.SiteID),
	})
	if err != nil {
		writeErrCode(w, http.StatusInternalServerError, "io_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"delivered": status == DesktopNotificationDelivered,
		"status":    string(status),
	})
}

func (s *Server) handleSetSiteWindowCloseGuard(w http.ResponseWriter, r *http.Request) {
	siteID := strings.TrimSpace(r.PathValue("id"))
	if siteID == "" {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "site id is required")
		return
	}
	var body struct {
		Dirty        *bool  `json:"dirty"`
		Title        string `json:"title"`
		Detail       string `json:"detail"`
		KeepLabel    string `json:"keep_label"`
		DiscardLabel string `json:"discard_label"`
	}
	if !decodeJSONOrWriteErr(w, r, &body, decodeStandard, "") {
		return
	}
	if body.Dirty == nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "dirty is required")
		return
	}
	mode := "browser"
	if s.closeGuardCtrl != nil {
		mode = "desktop"
		s.closeGuardCtrl.SetSiteWindowCloseGuard(siteID, WindowCloseGuard{
			Dirty:        *body.Dirty,
			Title:        strings.TrimSpace(body.Title),
			Detail:       strings.TrimSpace(body.Detail),
			KeepLabel:    strings.TrimSpace(body.KeepLabel),
			DiscardLabel: strings.TrimSpace(body.DiscardLabel),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"mode":  mode,
		"dirty": *body.Dirty,
	})
}

func (s *Server) handleFocusMainWindow(w http.ResponseWriter, r *http.Request) {
	if s.windowMgr == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mode": "browser"})
		return
	}
	if err := s.windowMgr.FocusMainWindow(); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mode": "desktop"})
}

func runtimeDisplayLabel(rt string) string {
	switch rt {
	case "php":
		return "PHP"
	case "java":
		return "Java"
	case "dotnet":
		return ".NET"
	case "nodejs":
		return "Node.js"
	case "asp":
		return "Classic ASP"
	default:
		return strings.ToUpper(rt)
	}
}

func (s *Server) handleOpenSiteWindow(w http.ResponseWriter, r *http.Request) {
	siteID := r.PathValue("id")
	site, err := s.app.GetSite(r.Context(), siteID)
	if err != nil {
		writeErr(w, err)
		return
	}
	var body struct {
		Tab  string `json:"tab"`
		Mode string `json:"mode"`
	}
	_ = decodeOptionalJSON(r, &body)
	tab := strings.TrimSpace(body.Tab)
	switch tab {
	case "", "diagnostics", "files", "transfers", "terminal", "portscan", "recon", "procnet", "http_repeater", "container", "java_exec", "java_inspector", "dotnet_exec", "plugins", "database":
	default:
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "tab must be diagnostics, files, transfers, terminal, portscan, recon, procnet, http_repeater, container, java_exec, java_inspector, dotnet_exec, plugins, or database")
		return
	}
	mode := strings.TrimSpace(body.Mode)
	switch mode {
	case "", "cached":
	default:
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "mode must be empty or cached")
		return
	}
	relURL := "/sites/" + url.PathEscape(site.ID)
	q := url.Values{}
	if tab != "" {
		q.Set("tab", tab)
	}
	if mode != "" {
		q.Set("mode", mode)
	}
	if encoded := q.Encode(); encoded != "" {
		relURL += "?" + encoded
	}
	if s.windowMgr == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"mode":             "browser",
			"site_id":          site.ID,
			"url":              relURL,
			"focused_existing": false,
		})
		return
	}
	title := fmt.Sprintf("%s [%s] — NoOne", site.Name, runtimeDisplayLabel(site.Runtime))
	focusedExisting, err := s.windowMgr.OpenSiteWindow(site.ID, title, tab, mode)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"mode":             "desktop",
		"site_id":          site.ID,
		"url":              relURL,
		"focused_existing": focusedExisting,
	})
}

func (s *Server) handleExportDatabase(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DestPath string `json:"dest_path"`
	}
	_ = decodeOptionalJSON(r, &body)
	destPath := strings.TrimSpace(body.DestPath)
	exportsDir := filepath.Join(s.app.WorkspaceDir(), "exports")
	if destPath != "" {
		if filepath.IsAbs(destPath) {
			writeErrCode(w, http.StatusForbidden, "permission_denied", "export destination must be a relative filename inside workspace exports directory")
			return
		}
		safe, err := fsmanager.EnsureWithinLocalDir(exportsDir, destPath)
		if err != nil {
			writeErr(w, err)
			return
		}
		destPath = safe
	}
	outPath, err := s.app.ExportDatabase(r.Context(), destPath)
	if err != nil {
		writeErr(w, err)
		return
	}
	var sz int64
	if st, serr := os.Stat(outPath); serr == nil {
		sz = st.Size()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":       outPath,
		"size_bytes": sz,
		"notice":     "Exported via SQLite VACUUM INTO consistent snapshot. Includes all workspace sites, credentials, and history.",
	})
}
