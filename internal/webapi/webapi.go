package webapi

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"noone/internal/app"
	"noone/internal/buildinfo"
	"noone/internal/cmdexec"
	"noone/internal/comm/carrier"
	"noone/internal/comm/handshake"
	"noone/internal/comm/session"
	"noone/internal/comm/tlsfp"
	"noone/internal/comm/traffic"
	"noone/internal/comm/tunnel"
	"noone/internal/dbmanager"
	"noone/internal/desktopscreenshot"
	"noone/internal/dotnetcontainer"
	"noone/internal/dotnetexec"
	"noone/internal/dotnetgen"
	"noone/internal/fsmanager"
	"noone/internal/httpdownload"
	"noone/internal/httprepeater"
	"noone/internal/javacontainer"
	"noone/internal/javaexec"
	"noone/internal/javagen"
	"noone/internal/javainspector"
	"noone/internal/linuxaudit"
	"noone/internal/mcpserver"
	"noone/internal/portscan"
	"noone/internal/privilege"
	"noone/internal/procnet"
	"noone/internal/recon"
	"noone/internal/scriptgen"
	"noone/internal/store"
	"noone/internal/tunnelproxy"
)

const (
	sessionCookieName    = "noone_session"
	sessionHeaderName    = "X-NoOne-Token"
	devEntryHeaderName   = "X-NoOne-Dev-Entry"
	desktopOrigin        = "mygo://localhost"
	windowsDesktopOrigin = "http://mygo.localhost"
)

func isDesktopOrigin(origin string) bool {
	return origin == desktopOrigin || origin == windowsDesktopOrigin
}

type WindowManager interface {
	OpenSiteWindow(siteID, title, tab, mode string) (focusedExisting bool, err error)
	CloseSiteWindow(siteID string)
	FocusMainWindow() error
	OpenSiteIDs() []string
}

type SiteSyncNotifier interface {
	NotifySitesChanged(siteID string)
}

type ThemeController interface {
	SetThemeSource(mode string)
}

type ZoomController interface {
	SetZoomFactor(factor float64)
}

type FileSaver interface {
	SaveFile(filename string, data []byte) (savedPath string, canceled bool, err error)
}

type FilePathSaver interface {
	SaveFileFromPath(filename, srcPath string) (savedPath string, canceled bool, err error)
}

type Server struct {
	app               *app.Service
	mcp               *mcpserver.Server
	staticFS          fs.FS
	staticDir         string
	sessionToken      string
	apiURL            string
	devOrigin         string
	windowMgr         WindowManager
	themeCtrl         ThemeController
	zoomCtrl          ZoomController
	fileSaver         FileSaver
	portMu            sync.Mutex
	registeredAPIPort int
}

func parseLoopbackAddrPort(addr string) int {
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return 0
	}
	if !strings.EqualFold(host, "localhost") {
		ip := net.ParseIP(strings.Trim(host, "[]"))
		if ip == nil || !ip.IsLoopback() {
			return 0
		}
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return 0
	}
	return port
}

func parseLoopbackURLPort(raw string) int {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return 0
	}
	return parseLoopbackAddrPort(u.Host)
}

func New(appSvc *app.Service, mcpSrv *mcpserver.Server, staticFS fs.FS, staticDir string) *Server {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return NewWithToken(appSvc, mcpSrv, staticFS, staticDir, hex.EncodeToString(b))
}

func NewWithToken(appSvc *app.Service, mcpSrv *mcpserver.Server, staticFS fs.FS, staticDir, sessionToken string) *Server {
	srv := &Server{
		app:          appSvc,
		mcp:          mcpSrv,
		staticFS:     staticFS,
		staticDir:    staticDir,
		sessionToken: sessionToken,
	}
	if appSvc != nil && mcpSrv != nil {
		appSvc.SetProtectedControlPlanePortProvider("mcp", func() []int {
			st := mcpSrv.Status()
			if !st.Running {
				return nil
			}
			if port := parseLoopbackAddrPort(st.Address); port > 0 {
				return []int{port}
			}
			return nil
		})
	}
	return srv
}

func (s *Server) SessionToken() string { return s.sessionToken }

func (s *Server) SetWindowManager(wm WindowManager) {
	s.windowMgr = wm
	if s.app == nil {
		return
	}
	if notifier, ok := wm.(SiteSyncNotifier); ok {
		s.app.SetSiteChangeListener(notifier.NotifySitesChanged)
		return
	}
	s.app.SetSiteChangeListener(nil)
}

func (s *Server) SetThemeController(tc ThemeController) { s.themeCtrl = tc }

func (s *Server) SetZoomController(zc ZoomController) { s.zoomCtrl = zc }

func (s *Server) SetFileSaver(saver FileSaver) { s.fileSaver = saver }

func (s *Server) NotifySiteWindowClosed(siteID string) {
	if s.app == nil || strings.TrimSpace(siteID) == "" {
		return
	}
	s.app.CloseSiteDatabaseSessions(context.Background(), siteID)
}

func (s *Server) SetAPIURL(raw string) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	s.apiURL = trimmed
	if s.app == nil {
		return
	}
	nextPort := parseLoopbackURLPort(trimmed)
	s.portMu.Lock()
	prevPort := s.registeredAPIPort
	s.registeredAPIPort = nextPort
	s.portMu.Unlock()
	if prevPort > 0 && prevPort != nextPort {
		s.app.UnregisterProtectedControlPlanePort(prevPort)
	}
	if nextPort > 0 && nextPort != prevPort {
		s.app.RegisterProtectedControlPlanePort(nextPort)
	}
}

func (s *Server) SetDevOrigin(origin string) {
	s.devOrigin = strings.TrimRight(strings.TrimSpace(origin), "/")
}

func (s *Server) effectiveAPIURL(r *http.Request) string {
	if s.apiURL != "" {
		return s.apiURL
	}
	if r != nil && strings.TrimSpace(r.Host) != "" {
		return "http://" + strings.TrimSpace(r.Host)
	}
	return ""
}

func devOriginMatches(origin, devOrigin string) bool {
	if strings.TrimSpace(devOrigin) == "" {
		return false
	}
	if strings.TrimSpace(origin) == "" {
		return true
	}
	ou, err := url.Parse(strings.TrimSpace(origin))
	if err != nil || ou.Scheme != "http" || !isLoopbackOrigin(origin) {
		return false
	}
	du, err := url.Parse(strings.TrimSpace(devOrigin))
	if err != nil || du.Scheme != "http" {
		return false
	}
	return ou.Port() == du.Port()
}

func isLoopbackHostHeader(hostHdr string) bool {
	h := strings.TrimSpace(hostHdr)
	if h == "" {
		return false
	}
	host, _, err := net.SplitHostPort(h)
	if err != nil {
		host = strings.Trim(h, "[]")
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func isLoopbackOrigin(origin string) bool {
	u, err := url.Parse(strings.TrimSpace(origin))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	h := strings.ToLower(u.Hostname())
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) validSession(r *http.Request) bool {
	if s.sessionToken == "" {
		return true
	}
	hdr := strings.TrimSpace(r.Header.Get(sessionHeaderName))
	if hdr != "" && subtle.ConstantTimeCompare([]byte(hdr), []byte(s.sessionToken)) == 1 {
		return true
	}
	if r.Method == http.MethodGet {
		if ck, err := r.Cookie(sessionCookieName); err == nil {
			if subtle.ConstantTimeCompare([]byte(ck.Value), []byte(s.sessionToken)) == 1 {
				return true
			}
		}
		if strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket") {
			tok := strings.TrimSpace(r.URL.Query().Get("token"))
			if tok != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(s.sessionToken)) == 1 {
				return true
			}
		}
	}
	return false
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	routeAuth := s.registerRoutes(mux)
	mux.Handle("/", s.staticHandler())

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackHostHeader(r.Host) {
			writeErrCode(w, http.StatusForbidden, "forbidden_host", "non-loopback Host header rejected")
			return
		}
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		desktopReq := isDesktopOrigin(origin)
		if origin != "" && !desktopReq && !isLoopbackOrigin(origin) {
			writeErrCode(w, http.StatusForbidden, "forbidden_origin", "cross-origin request rejected")
			return
		}
		if desktopReq {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Add("Vary", "Origin")
		} else if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs == "cross-site" {
			writeErrCode(w, http.StatusForbidden, "forbidden_origin", "cross-site request rejected")
			return
		}

		if r.Method == http.MethodOptions && strings.HasPrefix(r.URL.Path, "/api/") && desktopReq {
			if r.Header.Get("Access-Control-Request-Method") == "" {
				writeErrCode(w, http.StatusBadRequest, "invalid_input", "missing Access-Control-Request-Method")
				return
			}
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, PUT, DELETE")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, "+sessionHeaderName)
			w.Header().Set("Access-Control-Max-Age", "300")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
			_, pattern := mux.Handler(r)
			if !s.allowsUnauthenticated(routeAuth[pattern]) && !s.validSession(r) {
				writeErrCode(w, http.StatusUnauthorized, "unauthorized", "missing or invalid desktop session token")
				return
			}
			w = s.wrapOpsecResponseWriter(w, r, pattern)
		}
		mux.ServeHTTP(w, r)
	})
}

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
		"workspace_dir":      s.app.WorkspaceDir(),
		"db_path":            s.app.DBPath(),
		"downloads_dir":      s.app.DownloadsDir(),
		"user_version":       uv,
		"app_version":        appVersion,
		"git_commit":         buildinfo.EffectiveCommit(),
		"prerelease":         buildinfo.IsPrerelease(appVersion),
		"released":           buildinfo.IsReleased(appVersion),
		"mcp_status":         s.mcp.Status(),
		"desktop_mode":       s.windowMgr != nil,
		"native_save_dialog": s.fileSaver != nil,
		"open_site_windows":  openSiteIDs,
		"api_url":            s.effectiveAPIURL(r),
		"dev_mode":           devMode,
		"dev_browser_entry":  devMode,
		"authenticated":      s.validSession(r),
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
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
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
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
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
	defer r.Body.Close()
	var body struct {
		Filename string `json:"filename"`
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxDesktopSavePayloadBytes)).Decode(&body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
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

// ==================== Site Groups ====================

type siteGroupView struct {
	store.SiteGroup
	SiteCount int `json:"site_count"`
}

func (s *Server) handleListGroups(w http.ResponseWriter, r *http.Request) {
	groups, err := s.app.ListSiteGroups(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	counts, _ := s.app.GetAllGroupSiteCounts(r.Context())
	out := make([]siteGroupView, 0, len(groups))
	for _, g := range groups {
		out = append(out, siteGroupView{
			SiteGroup: g,
			SiteCount: counts[g.ID],
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": out})
}

func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	var in app.CreateSiteGroupInput
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	grp, err := s.app.CreateSiteGroup(r.Context(), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"group": siteGroupView{SiteGroup: *grp, SiteCount: 0},
	})
}

func (s *Server) handleUpdateGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var raw map[string]json.RawMessage
	if err := decodeJSON(r, &raw); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	var in app.UpdateSiteGroupInput
	if v, ok := raw["name"]; ok {
		var name string
		if err := json.Unmarshal(v, &name); err != nil {
			writeErrCode(w, http.StatusBadRequest, "invalid_input", "invalid name")
			return
		}
		in.Name = &name
	}
	if v, ok := raw["parent_id"]; ok {
		in.HasParent = true
		trimmed := strings.TrimSpace(string(v))
		if trimmed != "null" {
			var pid string
			if err := json.Unmarshal(v, &pid); err != nil {
				writeErrCode(w, http.StatusBadRequest, "invalid_input", "invalid parent_id")
				return
			}
			in.ParentID = &pid
		}
	}
	if v, ok := raw["sort_order"]; ok {
		var so int
		if err := json.Unmarshal(v, &so); err != nil {
			writeErrCode(w, http.StatusBadRequest, "invalid_input", "invalid sort_order")
			return
		}
		in.SortOrder = &so
	}
	grp, err := s.app.UpdateSiteGroup(r.Context(), id, in)
	if err != nil {
		writeErr(w, err)
		return
	}
	counts, _ := s.app.GetAllGroupSiteCounts(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"group": siteGroupView{SiteGroup: *grp, SiteCount: counts[grp.ID]},
	})
}

func (s *Server) handleDeleteGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	res, err := s.app.DeleteSiteGroup(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"deleted_group_id":  res.DeletedGroupID,
		"deleted_group_ids": res.DeletedGroupIDs,
		"moved_sites_count": res.MovedSitesCount,
	})
}

// ==================== Sites ====================

type siteView struct {
	store.Site
	GroupName               string                 `json:"group_name"`
	Protocol                string                 `json:"protocol"` // none | http | https | ws | wss
	TLSMode                 string                 `json:"tls_mode"` // none | http | https_insecure | https_custom_ca | https_strict | ws | wss_insecure | wss_custom_ca | wss_strict
	ProxyMode               string                 `json:"proxy_mode,omitempty"`
	ProxyChainDepth         int                    `json:"proxy_chain_depth"`
	ProxyChainIDs           []string               `json:"proxy_chain_ids,omitempty"`
	ProxyDisplay            string                 `json:"proxy_display,omitempty"`
	Status                  string                 `json:"status"` // pending_deploy | connected | offline | archived | credential_unbound
	LatestSnapshotAt        string                 `json:"latest_snapshot_at,omitempty"`
	LatestRunStatus         string                 `json:"latest_run_status,omitempty"`
	LatestRunError          string                 `json:"latest_run_error,omitempty"`
	SnapshotCount           int                    `json:"snapshot_count"`
	HostOS                  *store.SiteHostOS      `json:"host_os,omitempty"`
	RuntimeInfo             *store.SiteRuntimeInfo `json:"runtime_info,omitempty"`
	ActiveTransport         string                 `json:"active_transport,omitempty"`
	CandidateTransports     []string               `json:"candidate_transports"`
	EffectiveTLSFingerprint string                 `json:"effective_tls_fingerprint,omitempty"`
	EffectiveTLSJA3Hash     string                 `json:"effective_tls_ja3_hash,omitempty"`
}

func normalizeCapabilityOSFamily(osName, pathSep string) string {
	lower := strings.ToLower(strings.TrimSpace(osName))
	switch {
	case strings.Contains(lower, "darwin") || strings.Contains(lower, "mac") || strings.Contains(lower, "osx"):
		return "darwin"
	case strings.Contains(lower, "win"):
		return "windows"
	case strings.Contains(lower, "linux"):
		return "linux"
	case strings.Contains(lower, "bsd"):
		return "bsd"
	case strings.Contains(lower, "unix") || strings.Contains(lower, "sunos") || strings.Contains(lower, "solaris") || strings.Contains(lower, "aix"):
		return "unix"
	}
	switch strings.TrimSpace(pathSep) {
	case `\`:
		return "windows"
	case "/":
		return "unix"
	default:
		return "unknown"
	}
}

func hostOSFromCapabilities(caps *handshake.EndpointCapabilities) *store.SiteHostOS {
	if caps == nil {
		return nil
	}
	rawOS := strings.TrimSpace(caps.Runtime.OS)
	if rawOS == "" || strings.EqualFold(rawOS, "unknown") {
		return nil
	}
	return &store.SiteHostOS{
		OSFamily: normalizeCapabilityOSFamily(rawOS, caps.Runtime.PathSep),
		OSName:   rawOS,
		Arch:     strings.TrimSpace(caps.Runtime.Arch),
	}
}

func runtimeInfoFromCapabilities(caps *handshake.EndpointCapabilities) *store.SiteRuntimeInfo {
	if caps == nil {
		return nil
	}
	ver := strings.TrimSpace(caps.Runtime.Version)
	if strings.EqualFold(ver, "unknown") {
		ver = ""
	}
	container := strings.TrimSpace(caps.Runtime.Container)
	if strings.EqualFold(container, "unknown") {
		container = ""
	}
	if ver == "" && container == "" {
		return nil
	}
	return &store.SiteRuntimeInfo{
		Version:   ver,
		Container: container,
	}
}

func mergeRuntimeInfo(snap *store.SiteRuntimeInfo, caps *handshake.EndpointCapabilities) *store.SiteRuntimeInfo {
	capRT := runtimeInfoFromCapabilities(caps)
	if snap == nil {
		return capRT
	}
	merged := *snap
	if merged.Version == "" && capRT != nil {
		merged.Version = capRT.Version
	}
	if merged.Container == "" && capRT != nil {
		merged.Container = capRT.Container
	}
	if merged.Version == "" && merged.Container == "" && merged.SAPIOrHost == "" {
		return nil
	}
	return &merged
}

func (s *Server) buildSiteView(st store.Site, groupName string, stat store.SiteSnapshotStat, latestRun *store.CollectionRun) siteView {
	if groupName == "" {
		groupName = store.DefaultGroupName
	}
	if st.TrafficProfile == nil {
		profile := traffic.DefaultTrafficProfile()
		st.TrafficProfile = &profile
	}
	hostOS := stat.HostOS
	if hostOS == nil {
		hostOS = hostOSFromCapabilities(st.Capabilities)
	}
	var profFP, profJA3 string
	if st.TrafficProfile != nil {
		profFP = st.TrafficProfile.TLSFingerprint
		profJA3 = st.TrafficProfile.TLSJA3
	}
	effFP, effJA3 := tlsfp.ResolveEffectiveConfig(st.TLSFingerprint, st.TLSJA3, profFP, profJA3)
	var effJA3Hash string
	if effFP == tlsfp.PresetCustomJA3 && effJA3 != "" {
		if parsed, parseErr := tlsfp.ParseJA3(effJA3); parseErr == nil {
			effJA3Hash = parsed.MD5Hex
		}
	}
	topoMeta := s.app.SiteProxyTopologyMeta(st.ID)
	proxyMode := topoMeta.ProxyMode
	if proxyMode == "" {
		proxyMode = st.ProxyMode()
	}
	v := siteView{
		Site:                    st,
		GroupName:               groupName,
		ProxyMode:               proxyMode,
		ProxyChainDepth:         topoMeta.ProxyChainDepth,
		ProxyChainIDs:           topoMeta.ProxyChainIDs,
		ProxyDisplay:            st.ProxyURL,
		SnapshotCount:           stat.Count,
		LatestSnapshotAt:        stat.LatestAt,
		HostOS:                  hostOS,
		RuntimeInfo:             mergeRuntimeInfo(stat.RuntimeInfo, st.Capabilities),
		ActiveTransport:         s.app.ActiveTransportForSite(st.ID),
		CandidateTransports:     app.CandidateTransportsForSite(&st),
		EffectiveTLSFingerprint: effFP,
		EffectiveTLSJA3Hash:     effJA3Hash,
	}
	ep := strings.ToLower(strings.TrimSpace(st.Endpoint))
	switch {
	case strings.HasPrefix(ep, "https://"):
		v.Protocol = "https"
		switch {
		case strings.TrimSpace(st.CACertPEM) != "":
			v.TLSMode = "https_custom_ca"
		case st.TLSVerify:
			v.TLSMode = "https_strict"
		default:
			v.TLSMode = "https_insecure"
		}
	case strings.HasPrefix(ep, "http://"):
		v.Protocol = "http"
		v.TLSMode = "http"
	case strings.HasPrefix(ep, "wss://"):
		v.Protocol = "wss"
		switch {
		case strings.TrimSpace(st.CACertPEM) != "":
			v.TLSMode = "wss_custom_ca"
		case st.TLSVerify:
			v.TLSMode = "wss_strict"
		default:
			v.TLSMode = "wss_insecure"
		}
	case strings.HasPrefix(ep, "ws://"):
		v.Protocol = "ws"
		v.TLSMode = "ws"
	default:
		v.Protocol = "none"
		v.TLSMode = "none"
	}

	if latestRun != nil {
		v.LatestRunStatus = latestRun.Status
		v.LatestRunError = latestRun.ErrorCode
	}

	v.Status = st.DerivedStatus()
	return v
}

func (s *Server) enrichSite(ctx context.Context, st store.Site) siteView {
	groupName := store.DefaultGroupName
	if g, err := s.app.GetSiteGroup(ctx, st.GroupID); err == nil && g != nil {
		groupName = g.Name
	}
	var stat store.SiteSnapshotStat
	if loaded, err := s.app.GetSiteSnapshotStat(ctx, st.ID); err == nil {
		stat = loaded
	}
	var latestRun *store.CollectionRun
	if runs, err := s.app.ListRuns(ctx, st.ID, 1); err == nil && len(runs) > 0 {
		r := runs[0]
		latestRun = &r
	}
	return s.buildSiteView(st, groupName, stat, latestRun)
}

func (s *Server) handleListSites(w http.ResponseWriter, r *http.Request) {
	includeArchived := r.URL.Query().Get("include_archived") != "0"
	groupFilter := strings.TrimSpace(r.URL.Query().Get("group_id"))
	filter := store.SiteListFilter{
		GroupID:         groupFilter,
		IncludeArchived: includeArchived,
	}
	sites, err := s.app.ListSitesFiltered(r.Context(), filter)
	if err != nil {
		writeErr(w, err)
		return
	}
	groups, _ := s.app.ListSiteGroups(r.Context())
	groupNameByID := make(map[string]string, len(groups))
	for _, g := range groups {
		groupNameByID[g.ID] = g.Name
	}
	statsBySite, _ := s.app.GetAllSiteSnapshotStats(r.Context(), filter)
	runsBySite, _ := s.app.GetAllSiteLatestRuns(r.Context(), filter)
	out := make([]siteView, 0, len(sites))
	for _, st := range sites {
		var latestRun *store.CollectionRun
		if lr, ok := runsBySite[st.ID]; ok {
			rCopy := lr
			latestRun = &rCopy
		}
		out = append(out, s.buildSiteView(st, groupNameByID[st.GroupID], statsBySite[st.ID], latestRun))
	}
	writeJSON(w, http.StatusOK, map[string]any{"sites": out})
}

func (s *Server) handleCreateSite(w http.ResponseWriter, r *http.Request) {
	var in app.CreateSiteInput
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	site, err := s.app.CreateSite(r.Context(), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"site": s.enrichSite(r.Context(), *site)})
}

func (s *Server) handleListTrafficProfiles(w http.ResponseWriter, r *http.Request) {
	profiles, err := s.app.ListTrafficProfiles(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"traffic_profiles": profiles})
}

func (s *Server) handleCreateTrafficProfile(w http.ResponseWriter, r *http.Request) {
	var profile traffic.TrafficProfile
	if err := decodeJSON(r, &profile); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	created, err := s.app.CreateTrafficProfile(r.Context(), profile)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"traffic_profile": created})
}

func (s *Server) handleUpdateTrafficProfile(w http.ResponseWriter, r *http.Request) {
	var profile traffic.TrafficProfile
	if err := decodeJSON(r, &profile); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	updated, err := s.app.UpdateTrafficProfile(r.Context(), r.PathValue("id"), profile)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"traffic_profile": updated})
}

func (s *Server) handleUpdateTrafficProfilePassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
		Rotate   bool   `json:"rotate"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	updated, err := s.app.UpdateTrafficProfilePassword(r.Context(), r.PathValue("id"), body.Password, body.Rotate)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"traffic_profile": updated})
}

func (s *Server) handleDeleteTrafficProfile(w http.ResponseWriter, r *http.Request) {
	if err := s.app.DeleteTrafficProfile(r.Context(), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handlePreviewTrafficProfile(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TrafficProfile   *traffic.TrafficProfile `json:"traffic_profile,omitempty"`
		TrafficProfileID string                  `json:"traffic_profile_id,omitempty"`
		Sample           string                  `json:"sample,omitempty"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	profile := body.TrafficProfile
	if profile == nil && body.TrafficProfileID != "" {
		loaded, err := s.app.GetTrafficProfile(r.Context(), body.TrafficProfileID)
		if err != nil {
			writeErr(w, err)
			return
		}
		profile = loaded
	}
	if profile == nil {
		defaultProfile := traffic.DefaultTrafficProfile()
		profile = &defaultProfile
	}
	sample := []byte(body.Sample)
	if len(sample) == 0 {
		sample = []byte("NNEP-SAMPLE-FRAME-0000000000001")
	}
	preview, err := s.app.PreviewTrafficProfile(*profile, sample, time.Now())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (s *Server) handleGetSite(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	site, err := s.app.GetSite(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	view := s.enrichSite(r.Context(), *site)
	writeJSON(w, http.StatusOK, map[string]any{
		"site": view,
	})
}

func (s *Server) handleUpdateSite(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in app.UpdateSiteInput
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	site, err := s.app.UpdateSite(r.Context(), id, in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"site": s.enrichSite(r.Context(), *site)})
}

func (s *Server) handleDeleteSite(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.app.DeleteSite(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	if s.windowMgr != nil {
		s.windowMgr.CloseSiteWindow(id)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"deleted_site_id": id,
	})
}

func (s *Server) handleArchiveSite(w http.ResponseWriter, r *http.Request) {
	site, err := s.app.ArchiveSite(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"site": s.enrichSite(r.Context(), *site)})
}

func (s *Server) handleUnarchiveSite(w http.ResponseWriter, r *http.Request) {
	site, err := s.app.UnarchiveSite(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"site": s.enrichSite(r.Context(), *site)})
}

func (s *Server) handleConfirmCredential(w http.ResponseWriter, r *http.Request) {
	site, err := s.app.ConfirmCredentialBinding(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"site": s.enrichSite(r.Context(), *site)})
}

func (s *Server) handleJavaGenStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.app.JavaGenStatus(r.Context()))
}

func (s *Server) handleUpdateJavaGenConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		JavaPath string `json:"java_path"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	status, err := s.app.UpdateJavaGenConfig(r.Context(), app.AdminActor(), body.JavaPath)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

type scriptGenerationRequest struct {
	Runtime          string                   `json:"runtime"`
	Profile          string                   `json:"profile"`
	TrafficProfile   *traffic.TrafficProfile  `json:"traffic_profile,omitempty"`
	TrafficProfileID string                   `json:"traffic_profile_id,omitempty"`
	JavaOptions      *javagen.JavaOptions     `json:"java_options,omitempty"`
	DotNetOptions    *scriptgen.DotNetOptions `json:"dotnet_options,omitempty"`
}

func (s *Server) resolveScriptTrafficProfile(ctx context.Context, inline *traffic.TrafficProfile, profileID string) (*traffic.TrafficProfile, error) {
	if inline != nil || strings.TrimSpace(profileID) == "" {
		return inline, nil
	}
	return s.app.GetTrafficProfile(ctx, profileID)
}

func (s *Server) decodeScriptGenerationRequest(w http.ResponseWriter, r *http.Request) (scriptGenerationRequest, *traffic.TrafficProfile, bool) {
	var body scriptGenerationRequest
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return body, nil, false
	}
	targetProfile, err := s.resolveScriptTrafficProfile(r.Context(), body.TrafficProfile, body.TrafficProfileID)
	if err != nil {
		writeErr(w, err)
		return body, nil, false
	}
	return body, targetProfile, true
}

func (s *Server) handleGenerateScript(w http.ResponseWriter, r *http.Request) {
	body, targetProfile, ok := s.decodeScriptGenerationRequest(w, r)
	if !ok {
		return
	}
	gen, err := s.app.GenerateScriptWithRequest(r.Context(), app.AdminActor(), r.PathValue("id"), app.GenerateScriptRequest{
		Runtime:        body.Runtime,
		Profile:        body.Profile,
		JavaOptions:    body.JavaOptions,
		DotNetOptions:  body.DotNetOptions,
		TrafficProfile: targetProfile,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, gen)
}

func (s *Server) handleConfirmDeployment(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TrafficProfileHash string `json:"traffic_profile_hash"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	site, err := s.app.ConfirmDeployment(r.Context(), app.AdminActor(), r.PathValue("id"), body.TrafficProfileHash)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"site": s.enrichSite(r.Context(), *site)})
}

func (s *Server) handleRotateKey(w http.ResponseWriter, r *http.Request) {
	body, targetProfile, ok := s.decodeScriptGenerationRequest(w, r)
	if !ok {
		return
	}
	gen, err := s.app.RotateSiteKeyWithAllOptions(r.Context(), r.PathValue("id"), body.Runtime, body.Profile, body.JavaOptions, body.DotNetOptions, targetProfile)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, gen)
}

// ==================== Connection & Diagnostics ====================

func (s *Server) handlePreviewScript(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Runtime          string                   `json:"runtime"`
		Profile          string                   `json:"profile"`
		DraftID          string                   `json:"draft_id"`
		TrafficProfile   *traffic.TrafficProfile  `json:"traffic_profile,omitempty"`
		TrafficProfileID string                   `json:"traffic_profile_id,omitempty"`
		JavaOptions      *javagen.JavaOptions     `json:"java_options,omitempty"`
		DotNetOptions    *scriptgen.DotNetOptions `json:"dotnet_options,omitempty"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	targetProfile, loadErr := s.resolveScriptTrafficProfile(r.Context(), body.TrafficProfile, body.TrafficProfileID)
	if loadErr != nil {
		writeErr(w, loadErr)
		return
	}
	res, err := s.app.PreviewScriptWithAllOptions(r.Context(), body.Runtime, body.Profile, body.DraftID, body.JavaOptions, body.DotNetOptions, targetProfile)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleConvertFileToMemory(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Runtime          string                  `json:"runtime"`
		Profile          string                  `json:"profile"`
		SourceScript     string                  `json:"source_script"`
		TrafficProfile   *traffic.TrafficProfile `json:"traffic_profile,omitempty"`
		TrafficProfileID string                  `json:"traffic_profile_id,omitempty"`
		JavaOptions      *javagen.JavaOptions    `json:"java_options"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	targetProfile, loadErr := s.resolveScriptTrafficProfile(r.Context(), body.TrafficProfile, body.TrafficProfileID)
	if loadErr != nil {
		writeErr(w, loadErr)
		return
	}
	res, err := s.app.ConvertFileToMemory(r.Context(), body.Runtime, body.Profile, body.SourceScript, body.JavaOptions, targetProfile)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleTestDraftConnection(w http.ResponseWriter, r *http.Request) {
	var in app.DraftConnectionInput
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	res, err := s.app.TestDraftConnection(r.Context(), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleConnectSite(w http.ResponseWriter, r *http.Request) {
	res, err := s.app.ConnectSite(r.Context(), app.AdminActor(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	site, _ := s.app.GetSite(r.Context(), r.PathValue("id"))
	out := map[string]any{
		"runtime_reported":   res.RuntimeReported,
		"rtt_ms":             res.RTTMS,
		"auto_collected":     res.AutoCollected,
		"initial_snapshot":   res.InitialSnapshot,
		"auto_collect_error": res.AutoCollectErr,
	}
	if site != nil {
		out["site"] = s.enrichSite(r.Context(), *site)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCheckConnection(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AllowHopUpgrade bool `json:"allow_hop_upgrade"`
	}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	start := time.Now()
	rt, err := s.app.CheckConnectionWithOptions(r.Context(), app.AdminActor(), r.PathValue("id"), body.AllowHopUpgrade)
	if err != nil {
		writeErr(w, err)
		return
	}
	rtt := time.Since(start).Milliseconds()
	site, _ := s.app.GetSite(r.Context(), r.PathValue("id"))
	out := map[string]any{"ok": true, "runtime_reported": rt, "rtt_ms": rtt}
	if site != nil {
		out["site"] = s.enrichSite(r.Context(), *site)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleUpgradeSiteTransport(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Preferred string `json:"preferred"`
	}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	result, err := s.app.UpgradeSiteTransport(r.Context(), app.AdminActor(), r.PathValue("id"), body.Preferred)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"site":                 s.enrichSite(r.Context(), *result.Site),
		"active_transport":     result.ActiveTransport,
		"candidate_transports": result.CandidateTransports,
	})
}

func (s *Server) handleDowngradeSiteTransport(w http.ResponseWriter, r *http.Request) {
	result, err := s.app.DowngradeSiteTransport(r.Context(), app.AdminActor(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"site":                 s.enrichSite(r.Context(), *result.Site),
		"active_transport":     result.ActiveTransport,
		"candidate_transports": result.CandidateTransports,
	})
}

func (s *Server) handleCollectSnapshot(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IdempotencyKey string `json:"idempotency_key"`
	}
	_ = decodeOptionalJSON(r, &body)
	snap, run, err := s.app.CollectSnapshot(r.Context(), app.AdminActor(), r.PathValue("id"), body.IdempotencyKey)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"snapshot": snap,
		"run":      run,
	})
}

func (s *Server) handleListSnapshots(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 100)
	var (
		snaps []store.Snapshot
		err   error
	)
	if r.URL.Query().Get("include_body") == "1" {
		snaps, err = s.app.ListSnapshots(r.Context(), r.PathValue("id"), limit)
	} else {
		snaps, err = s.app.ListSnapshotMetas(r.Context(), r.PathValue("id"), limit)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"snapshots": snaps})
}

func (s *Server) handleGetSnapshot(w http.ResponseWriter, r *http.Request) {
	snap, err := s.app.GetSnapshot(r.Context(), r.PathValue("id"), r.PathValue("runId"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"snapshot": snap})
}

func (s *Server) handleListRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := s.app.ListRuns(r.Context(), r.PathValue("id"), queryInt(r, "limit", 50))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

// ==================== File Manager ====================

func (s *Server) handleFileList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	resp, err := s.app.FileList(r.Context(), app.AdminActor(), r.PathValue("id"), fsmanager.ListRequest{
		Path:        q.Get("path"),
		Page:        queryInt(r, "page", 1),
		PageSize:    queryInt(r, "page_size", 100),
		Sort:        q.Get("sort"),
		Order:       q.Get("order"),
		ForcePlugin: q.Get("include_attributes") == "1" || strings.EqualFold(q.Get("include_attributes"), "true"),
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileRead(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	offset, _ := strconv.ParseInt(q.Get("offset"), 10, 64)
	resp, err := s.app.FileRead(r.Context(), app.AdminActor(), r.PathValue("id"), fsmanager.ReadRequest{
		Path:              q.Get("path"),
		Mode:              q.Get("mode"),
		Offset:            offset,
		StartLine:         queryInt(r, "start_line", 1),
		Limit:             queryInt(r, "limit", 0),
		MaxBinaryHexBytes: fsmanager.MaxReadBytes,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileWrite(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path          string `json:"path"`
		Content       string `json:"content"`
		CreateParents bool   `json:"create_parents"`
		Overwrite     *bool  `json:"overwrite"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	overwrite := true
	if body.Overwrite != nil {
		overwrite = *body.Overwrite
	}
	resp, err := s.app.FileWrite(r.Context(), app.AdminActor(), r.PathValue("id"), fsmanager.WriteRequest{
		Path:          body.Path,
		Content:       []byte(body.Content),
		CreateParents: body.CreateParents,
		Overwrite:     overwrite,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileUpload(w http.ResponseWriter, r *http.Request) {
	// Validate site exists and is not archived BEFORE spooling multipart body to disk
	siteID := r.PathValue("id")
	site, err := s.app.GetSite(r.Context(), siteID)
	if err != nil {
		writeErr(w, err)
		return
	}
	if site.ArchivedAt != nil {
		writeErr(w, app.ErrSiteArchived)
		return
	}

	// Cap total upload body to 32 MiB to bound local staging disk usage
	const maxSyncUploadBodyBytes = 32 << 20
	if r.ContentLength > maxSyncUploadBodyBytes {
		writeErrCode(w, http.StatusRequestEntityTooLarge, "payload_too_large", "upload exceeds 32 MiB limit; use async chunked transfer")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSyncUploadBodyBytes)
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeErrCode(w, http.StatusRequestEntityTooLarge, "payload_too_large", "upload exceeds 32 MiB limit; use async chunked transfer")
			return
		}
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "expected multipart/form-data upload (<= 32 MiB): "+err.Error())
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	remotePath := strings.TrimSpace(r.FormValue("path"))
	if remotePath == "" {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "path is required")
		return
	}
	createParents := r.FormValue("create_parents") == "1" || strings.EqualFold(r.FormValue("create_parents"), "true")
	overwrite := true
	overwriteRaw := strings.TrimSpace(r.FormValue("overwrite"))
	if overwriteRaw == "0" || strings.EqualFold(overwriteRaw, "false") {
		overwrite = false
		exists, err := s.app.FilePathExists(r.Context(), siteID, remotePath)
		if err != nil {
			writeErr(w, err)
			return
		}
		if exists {
			writeErrCode(w, http.StatusConflict, "already_exists", "file already exists: "+remotePath)
			return
		}
	}
	opts, err := parseTransferOptionsForm(r.FormValue("chunk_size"), r.FormValue("checksum_algorithm"), r.FormValue("verify_checksum"), r.FormValue("chunk_max_retries"))
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	opts.Overwrite = &overwrite

	file, hdr, err := r.FormFile("file")
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "file field is required")
		return
	}
	defer file.Close()

	resp, err := s.app.FileUploadReaderWithOptions(r.Context(), app.AdminActor(), siteID, remotePath, file, hdr.Size, createParents, opts, nil)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileDownloadToWorkspace(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path              string `json:"path"`
		SaveAs            string `json:"save_as"`
		ChunkSize         int    `json:"chunk_size"`
		ChunkMaxRetries   *int   `json:"chunk_max_retries"`
		ChecksumAlgorithm string `json:"checksum_algorithm"`
		VerifyChecksum    *bool  `json:"verify_checksum"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	remotePath := strings.TrimSpace(body.Path)
	if remotePath == "" {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "path is required")
		return
	}
	opts, err := resolveTransferOptionsJSON(body.ChunkSize, body.ChecksumAlgorithm, body.VerifyChecksum, body.ChunkMaxRetries)
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	saveAs := strings.TrimSpace(body.SaveAs)
	if saveAs == "" {
		saveAs = fsmanager.RemoteBaseName(remotePath)
	}
	resp, err := s.app.FileDownloadToFileWithOptions(r.Context(), app.AdminActor(), r.PathValue("id"), remotePath, saveAs, opts, nil, true)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileDownload(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	remotePath := strings.TrimSpace(q.Get("path"))
	if remotePath == "" {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "path is required")
		return
	}
	opts, err := parseTransferOptionsForm(q.Get("chunk_size"), q.Get("checksum_algorithm"), q.Get("verify_checksum"), q.Get("chunk_max_retries"))
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	saveAs := strings.TrimSpace(q.Get("save_as"))
	if saveAs == "" {
		saveAs = fsmanager.RemoteBaseName(remotePath)
	}

	// Download via chunked verified transfer into private workspace staging directory (0700)
	stageDir := filepath.Join(s.app.WorkspaceDir(), ".staging")
	if err := os.MkdirAll(stageDir, 0o700); err != nil {
		writeErr(w, err)
		return
	}
	tmpFile, err := os.CreateTemp(stageDir, "dl-*")
	if err != nil {
		writeErr(w, err)
		return
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer os.Remove(tmpPath)

	resp, err := s.app.FileDownloadToFileWithOptions(r.Context(), app.AdminActor(), r.PathValue("id"), remotePath, tmpPath, opts, nil, false)
	if err != nil {
		writeErr(w, err)
		return
	}
	f, err := os.Open(tmpPath)
	if err != nil {
		writeErr(w, err)
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", formatContentDisposition(saveAs))
	w.Header().Set("Access-Control-Expose-Headers", "Content-Disposition, X-NoOne-SHA256, X-NoOne-MD5, X-NoOne-Checksum, X-NoOne-Checksum-Algorithm")
	w.Header().Set("Content-Length", strconv.FormatInt(resp.FileSize, 10))
	w.Header().Set("X-NoOne-Checksum-Algorithm", string(resp.ChecksumAlgorithm))
	if resp.Checksum != "" {
		w.Header().Set("X-NoOne-Checksum", resp.Checksum)
	}
	if resp.SHA256 != "" {
		w.Header().Set("X-NoOne-SHA256", resp.SHA256)
	}
	if resp.MD5 != "" {
		w.Header().Set("X-NoOne-MD5", resp.MD5)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
}

func (s *Server) handleFileDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path      string `json:"path"`
		Recursive bool   `json:"recursive"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.FileDelete(r.Context(), app.AdminActor(), r.PathValue("id"), fsmanager.DeleteRequest{
		Path:      body.Path,
		Recursive: body.Recursive,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileMkdir(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path          string `json:"path"`
		CreateParents *bool  `json:"create_parents"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	createParents := true
	if body.CreateParents != nil {
		createParents = *body.CreateParents
	}
	resp, err := s.app.FileMkdir(r.Context(), app.AdminActor(), r.PathValue("id"), fsmanager.MkdirRequest{
		Path:          body.Path,
		CreateParents: createParents,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileRename(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path      string `json:"path"`
		NewPath   string `json:"new_path"`
		Overwrite bool   `json:"overwrite"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.FileRename(r.Context(), app.AdminActor(), r.PathValue("id"), fsmanager.RenameRequest{
		Path:      body.Path,
		NewPath:   body.NewPath,
		Overwrite: body.Overwrite,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileCopy(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path          string `json:"path"`
		NewPath       string `json:"new_path"`
		Overwrite     bool   `json:"overwrite"`
		Recursive     *bool  `json:"recursive,omitempty"`
		CreateParents bool   `json:"create_parents,omitempty"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	if strings.TrimSpace(body.Path) == "" || strings.TrimSpace(body.NewPath) == "" {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "path and new_path are required")
		return
	}
	resp, err := s.app.FileCopy(r.Context(), app.AdminActor(), r.PathValue("id"), fsmanager.CopyRequest{
		Path:          body.Path,
		NewPath:       body.NewPath,
		Overwrite:     body.Overwrite,
		Recursive:     body.Recursive,
		CreateParents: body.CreateParents,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileSetAttributes(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path  string `json:"path"`
		Mode  *int   `json:"mode"`
		Mtime *int64 `json:"mtime"`
		Atime *int64 `json:"atime"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.FileSetAttributes(r.Context(), app.AdminActor(), r.PathValue("id"), fsmanager.SetAttributesRequest{
		Path:  body.Path,
		Mode:  body.Mode,
		Mtime: body.Mtime,
		Atime: body.Atime,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileArchive(w http.ResponseWriter, r *http.Request) {
	var body app.FileArchiveRequest
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	if len(body.Paths) == 0 || strings.TrimSpace(body.Output) == "" {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "paths and output are required")
		return
	}
	resp, err := s.app.FilePackArchive(r.Context(), app.AdminActor(), r.PathValue("id"), body)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileArchiveList(w http.ResponseWriter, r *http.Request) {
	var body app.FileListArchiveRequest
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	if strings.TrimSpace(body.Archive) == "" {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "archive is required")
		return
	}
	resp, err := s.app.FileListArchive(r.Context(), app.AdminActor(), r.PathValue("id"), body)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileArchiveExtract(w http.ResponseWriter, r *http.Request) {
	var body app.FileExtractArchiveRequest
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	if strings.TrimSpace(body.Archive) == "" || strings.TrimSpace(body.Output) == "" {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "archive and output are required")
		return
	}
	resp, err := s.app.FileExtractArchive(r.Context(), app.AdminActor(), r.PathValue("id"), body)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// ==================== Command Terminal & Remote Plugin Manager ====================

func (s *Server) handleCmdExec(w http.ResponseWriter, r *http.Request) {
	var in cmdexec.ExecRequest
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	// The OPSEC gate is enforced at the control-plane entry point; the JSON
	// body cannot opt out of it because EnforceOpsec is json:"-".
	in.EnforceOpsec = true
	resp, err := s.app.ExecCommand(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleListCmdExecHistory(w http.ResponseWriter, r *http.Request) {
	limit := store.DefaultCmdExecHistoryLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
			return
		}
		limit = v
	}
	entries, err := s.app.ListCmdExecHistory(r.Context(), r.PathValue("id"), limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) handleGetSitePrivilege(w http.ResponseWriter, r *http.Request) {
	view, err := s.app.GetSitePrivilege(r.Context(), app.AdminActor(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleElevateSite(w http.ResponseWriter, r *http.Request) {
	var in privilege.ElevateRequest
	if err := decodeOptionalJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ElevateSite(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleUnelevateSite(w http.ResponseWriter, r *http.Request) {
	view, err := s.app.UnelevateSite(r.Context(), app.AdminActor(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleUpdateSitePrivilegePreferences(w http.ResponseWriter, r *http.Request) {
	var in privilege.PrivilegePreferencesUpdate
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	preferences, err := s.app.UpdateSitePrivilegePreferences(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, preferences)
}

func (s *Server) handlePortScanCatalog(w http.ResponseWriter, r *http.Request) {
	ports, presets, err := s.app.EffectiveRiskPortCatalog(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ports":           ports,
		"presets":         presets,
		"default_ip":      portscan.DefaultIP,
		"default_timeout": portscan.DefaultTimeoutMS,
		"max_ports":       portscan.MaxPorts,
	})
}

func (s *Server) handleListPortScanPresets(w http.ResponseWriter, r *http.Request) {
	presets, err := s.app.ListPortScanPresets(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"presets": presets})
}

func (s *Server) handleCreatePortScanPreset(w http.ResponseWriter, r *http.Request) {
	var in app.PortScanPresetInput
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	preset, err := s.app.CreatePortScanPreset(r.Context(), app.AdminActor(), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"preset": preset})
}

func (s *Server) handleUpdatePortScanPreset(w http.ResponseWriter, r *http.Request) {
	var in app.PortScanPresetInput
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	preset, err := s.app.UpdatePortScanPreset(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"preset": preset})
}

func (s *Server) handleDeletePortScanPreset(w http.ResponseWriter, r *http.Request) {
	if err := s.app.DeletePortScanPreset(r.Context(), app.AdminActor(), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleResetPortScanPresets(w http.ResponseWriter, r *http.Request) {
	presets, err := s.app.ResetPortScanPresets(r.Context(), app.AdminActor())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"presets": presets})
}

func (s *Server) handlePortScan(w http.ResponseWriter, r *http.Request) {
	var in portscan.ScanRequest
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ScanPorts(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleCollectProcNet(w http.ResponseWriter, r *http.Request) {
	var in procnet.SnapshotRequest
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.CollectProcNet(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleInspectJavaContainer(w http.ResponseWriter, r *http.Request) {
	var in javacontainer.InspectRequest
	if err := decodeOptionalJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.InspectJavaContainer(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRemoveJavaComponent(w http.ResponseWriter, r *http.Request) {
	var in javacontainer.RemoveRequest
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.RemoveJavaComponent(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleInspectDotNetContainer(w http.ResponseWriter, r *http.Request) {
	var in dotnetcontainer.InspectRequest
	if err := decodeOptionalJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.InspectDotNetContainer(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRemoveDotNetComponent(w http.ResponseWriter, r *http.Request) {
	var in dotnetcontainer.RemoveRequest
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.RemoveDotNetComponent(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

type httpRepeaterRequest struct {
	Method          string                      `json:"method"`
	URL             string                      `json:"url"`
	QueryParams     []httprepeater.KeyValue     `json:"query_params,omitempty"`
	Headers         []httprepeater.KeyValue     `json:"headers,omitempty"`
	BodyType        string                      `json:"body_type,omitempty"`
	BodyText        string                      `json:"body_text,omitempty"`
	FormData        []httprepeater.FormDataItem `json:"form_data,omitempty"`
	URLEncoded      []httprepeater.KeyValue     `json:"urlencoded,omitempty"`
	Auth            httprepeater.AuthConfig     `json:"auth,omitzero"`
	TimeoutMS       *int                        `json:"timeout_ms,omitempty"`
	FollowRedirects bool                        `json:"follow_redirects,omitempty"`
	InsecureTLS     *bool                       `json:"insecure_tls,omitempty"`
	MaxBodyBytes    *int                        `json:"max_body_bytes,omitempty"`
}

func resolveHTTPRepeaterRequest(in httpRepeaterRequest) httprepeater.SendRequest {
	method := strings.TrimSpace(in.Method)
	if method == "" {
		method = http.MethodGet
	}
	rawURL := strings.TrimSpace(in.URL)
	if rawURL != "" && !strings.Contains(rawURL, "://") {
		rawURL = "http://" + rawURL
	}
	timeoutMS := httprepeater.DefaultTimeoutMS
	if in.TimeoutMS != nil && *in.TimeoutMS > 0 {
		timeoutMS = *in.TimeoutMS
	}
	timeoutMS = max(httprepeater.MinTimeoutMS, min(httprepeater.MaxTimeoutMS, timeoutMS))

	maxBodyBytes := httprepeater.DefaultMaxBodyBytes
	if in.MaxBodyBytes != nil && *in.MaxBodyBytes > 0 {
		maxBodyBytes = *in.MaxBodyBytes
	}
	maxBodyBytes = max(httprepeater.MinMaxBodyBytes, min(httprepeater.MaxBodyBytesLimit, maxBodyBytes))

	insecureTLS := true
	if in.InsecureTLS != nil {
		insecureTLS = *in.InsecureTLS
	}

	return httprepeater.SendRequest{
		Method:          method,
		URL:             rawURL,
		QueryParams:     in.QueryParams,
		Headers:         in.Headers,
		BodyType:        in.BodyType,
		BodyText:        in.BodyText,
		FormData:        in.FormData,
		URLEncoded:      in.URLEncoded,
		Auth:            in.Auth,
		TimeoutMS:       timeoutMS,
		FollowRedirects: in.FollowRedirects,
		InsecureTLS:     &insecureTLS,
		MaxBodyBytes:    maxBodyBytes,
	}
}

func (s *Server) handleHTTPRepeater(w http.ResponseWriter, r *http.Request) {
	var in httpRepeaterRequest
	if err := decodeJSONLimit(w, r, &in, 12<<20); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeErrCode(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body exceeds 12 MiB limit")
			return
		}
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.SendHTTPRequest(r.Context(), app.AdminActor(), r.PathValue("id"), resolveHTTPRepeaterRequest(in))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePreviewHTTPRepeater(w http.ResponseWriter, r *http.Request) {
	if _, err := s.app.GetSite(r.Context(), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	var in httpRepeaterRequest
	if err := decodeJSONLimit(w, r, &in, 12<<20); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeErrCode(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body exceeds 12 MiB limit")
			return
		}
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	norm, err := httprepeater.NormalizeRequest(resolveHTTPRepeaterRequest(in))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"method":      norm.Method,
		"url":         norm.URL,
		"raw_request": norm.RawRequest,
	})
}

func (s *Server) handleListHTTPRepeaterHistory(w http.ResponseWriter, r *http.Request) {
	limit := store.DefaultHTTPRepeaterHistoryLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
			return
		}
		limit = v
	}
	rawMode := strings.TrimSpace(r.URL.Query().Get("include_response"))
	var mode store.HTTPRepeaterHistoryResponseMode
	switch rawMode {
	case "", string(store.HTTPRepeaterHistoryResponseAll):
		mode = store.HTTPRepeaterHistoryResponseAll
	case string(store.HTTPRepeaterHistoryResponseLatest):
		mode = store.HTTPRepeaterHistoryResponseLatest
	case string(store.HTTPRepeaterHistoryResponseNone):
		mode = store.HTTPRepeaterHistoryResponseNone
	default:
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "include_response must be one of all, latest, none")
		return
	}
	entries, err := s.app.QueryHTTPRepeaterHistory(r.Context(), r.PathValue("id"), store.HTTPRepeaterHistoryQuery{
		Limit:        limit,
		EntryID:      strings.TrimSpace(r.URL.Query().Get("entry_id")),
		ResponseMode: mode,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) handleAppendHTTPRepeaterHistory(w http.ResponseWriter, r *http.Request) {
	var in store.HTTPRepeaterHistoryEntry
	if err := decodeJSONLimit(w, r, &in, 16<<20); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeErrCode(w, http.StatusRequestEntityTooLarge, "payload_too_large", "history entry exceeds 16 MiB limit")
			return
		}
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	saved, err := s.app.AppendHTTPRepeaterHistory(r.Context(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"entry": saved})
}

func (s *Server) handleListSitePlugins(w http.ResponseWriter, r *http.Request) {
	resp, err := s.app.ListSitePlugins(r.Context(), app.AdminActor(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleLoadSitePlugin(w http.ResponseWriter, r *http.Request) {
	var in app.LoadSitePluginInput
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.LoadSitePlugin(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleUnloadSitePlugin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		PluginID string `json:"plugin_id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.UnloadSitePlugin(r.Context(), app.AdminActor(), r.PathValue("id"), body.PluginID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleExecSitePlugin(w http.ResponseWriter, r *http.Request) {
	var in app.ExecSitePluginInput
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ExecSitePlugin(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// ==================== MCP Server, Key & Site Authorizations ====================

func (s *Server) mcpStatusPayload(status mcpserver.Status) map[string]any {
	return map[string]any{
		"running":         status.Running,
		"address":         status.Address,
		"url":             status.URL,
		"configured_addr": status.ConfiguredAddr,
		"tools":           s.mcp.ToolMetadata(),
	}
}

func (s *Server) handleMCPStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.mcpStatusPayload(s.mcp.Status()))
}

func (s *Server) handleMCPStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Address string `json:"address"`
	}
	_ = decodeOptionalJSON(r, &body)
	st, err := s.mcp.Start(body.Address)
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "mcp_start_failed", err.Error())
		return
	}
	s.app.LogActivity(r.Context(), app.AdminActor(), "mcp.start", "", "ok")
	writeJSON(w, http.StatusOK, s.mcpStatusPayload(st))
}

func (s *Server) handleMCPStop(w http.ResponseWriter, r *http.Request) {
	if err := s.mcp.Stop(r.Context()); err != nil {
		writeErr(w, err)
		return
	}
	s.app.LogActivity(r.Context(), app.AdminActor(), "mcp.stop", "", "ok")
	writeJSON(w, http.StatusOK, s.mcpStatusPayload(s.mcp.Status()))
}

func (s *Server) handleGetMCPKey(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.app.GetMCPConfig(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": cfg})
}

func (s *Server) handleRotateMCPKey(w http.ResponseWriter, r *http.Request) {
	issued, err := s.app.RotateMCPKey(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, issued)
}

func (s *Server) handleUpdateMCPKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Status string `json:"status"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	cfg, err := s.app.SetMCPKeyStatus(r.Context(), body.Status)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": cfg})
}

func (s *Server) handleListMCPPermissions(w http.ResponseWriter, r *http.Request) {
	perms, err := s.app.ListMCPSitePermissions(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"permissions": perms})
}

func (s *Server) handleSetMCPPermission(w http.ResponseWriter, r *http.Request) {
	var in app.MCPSitePermissionInput
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	perm, err := s.app.SetMCPSitePermission(r.Context(), r.PathValue("siteId"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"permission": perm})
}

func (s *Server) handleRevokeMCPPermission(w http.ResponseWriter, r *http.Request) {
	if err := s.app.RevokeMCPSitePermission(r.Context(), r.PathValue("siteId")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ==================== Static SPA ====================

func (s *Server) serveIndexWithToken(w http.ResponseWriter, fsys fs.FS) {
	data, err := fs.ReadFile(fsys, "index.html")
	if err != nil {
		http.NotFound(w, nil)
		return
	}
	html := string(data)
	if s.sessionToken != "" {
		http.SetCookie(w, &http.Cookie{
			Name:     sessionCookieName,
			Value:    s.sessionToken,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
		})
		meta := `<meta name="noone-token" content="` + s.sessionToken + `" />`
		html = strings.Replace(html, "</head>", "  "+meta+"\n  </head>", 1)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(html))
}

func (s *Server) staticHandler() http.Handler {
	var fsys fs.FS
	if s.staticFS != nil {
		fsys = s.staticFS
	} else if s.staticDir != "" {
		if info, err := os.Stat(s.staticDir); err == nil && info.IsDir() {
			fsys = os.DirFS(s.staticDir)
		}
	}
	if fsys == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeErrCode(w, http.StatusNotFound, "not_found", "api route not found")
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("NoOne Desktop API running. Build frontend/dist to serve the Web UI."))
		})
	}
	fileServer := http.FileServer(http.FS(fsys))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeErrCode(w, http.StatusNotFound, "not_found", "api route not found")
			return
		}
		clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if clean == "" || clean == "index.html" {
			s.serveIndexWithToken(w, fsys)
			return
		}
		if f, err := fsys.Open(clean); err == nil {
			_ = f.Close()
			fileServer.ServeHTTP(w, r)
			return
		}
		if isMissingStaticAssetPath(clean) {
			http.NotFound(w, r)
			return
		}
		s.serveIndexWithToken(w, fsys)
	})
}

func isMissingStaticAssetPath(cleanPath string) bool {
	if strings.HasPrefix(cleanPath, "assets/") {
		return true
	}
	switch strings.ToLower(path.Ext(cleanPath)) {
	case ".js", ".mjs", ".cjs", ".css", ".map", ".wasm",
		".png", ".jpg", ".jpeg", ".gif", ".svg", ".ico", ".webp",
		".woff", ".woff2", ".ttf", ".eot", ".otf",
		".json", ".txt", ".xml":
		return true
	default:
		return false
	}
}

// ==================== Helpers ====================

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<20))
	return dec.Decode(dst)
}

func decodeJSONLimit(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	defer r.Body.Close()
	return json.NewDecoder(r.Body).Decode(dst)
}

func decodeOptionalJSON(r *http.Request, dst any) error {
	if r.Body == nil || r.ContentLength == 0 {
		return nil
	}
	defer r.Body.Close()
	err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(dst)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func queryInt(r *http.Request, key string, def int) int {
	v := strings.TrimSpace(r.URL.Query().Get(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func sanitizeDownloadName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.NewReplacer(`"`, "_", "\r", "_", "\n", "_", "/", "_", "\\", "_", "\x00", "_").Replace(name)
	if name == "" || name == "." || name == ".." {
		return "download.bin"
	}
	return name
}

func formatContentDisposition(name string) string {
	safe := sanitizeDownloadName(name)
	var asciiBuf strings.Builder
	hasNonASCII := false
	for i := 0; i < len(safe); i++ {
		b := safe[i]
		if b >= 0x20 && b <= 0x7e && b != '"' && b != '\\' && b != ';' {
			asciiBuf.WriteByte(b)
		} else {
			hasNonASCII = true
			asciiBuf.WriteByte('_')
		}
	}
	asciiName := strings.Trim(asciiBuf.String(), " ")
	if asciiName == "" || strings.Trim(asciiName, "_") == "" {
		asciiName = "download.bin"
	}
	if !hasNonASCII {
		return `attachment; filename="` + asciiName + `"`
	}
	return `attachment; filename="` + asciiName + `"; filename*=UTF-8''` + url.PathEscape(safe)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeErrCode(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"error_code":    code,
		"error_message": msg,
	})
}

func writeErr(w http.ResponseWriter, err error) {
	if err == nil {
		return
	}
	if inUseErr, ok := errors.AsType[*store.SiteInUseAsProxyError](err); ok {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error_code":    "site_in_use_as_proxy",
			"error_message": inUseErr.Error(),
			"details": map[string]any{
				"referencing_sites":   inUseErr.ReferencingSites,
				"referencing_proxies": inUseErr.ReferencingProxies,
			},
		})
		return
	}
	if hopErr, ok := errors.AsType[*app.TunnelHopUpgradeRequiredError](err); ok {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error_code":                  "tunnel_hop_upgrade_required",
			"error_message":               hopErr.Error(),
			"upgrade_required_site_ids":   hopErr.SiteIDs,
			"upgrade_required_site_names": hopErr.SiteNames,
			"details": map[string]any{
				"upgrade_required_site_ids":   hopErr.SiteIDs,
				"upgrade_required_site_names": hopErr.SiteNames,
			},
		})
		return
	}
	if te, ok := errors.AsType[*tunnel.Error](err); ok {
		status := http.StatusBadGateway
		switch te.Code {
		case tunnel.CodeProxyConflict,
			tunnel.CodeProxySiteNotFound,
			tunnel.CodeProxySiteUnavailable,
			tunnel.CodeProxySiteUnsupported,
			tunnel.CodeProxyChainCycle,
			tunnel.CodeProxyChainTooDeep,
			tunnel.CodeInvalidArgument:
			status = http.StatusBadRequest
		case tunnel.CodeMCPProxySiteUnauthorized, tunnel.CodeDenied, tunnel.CodeRouteBlocked:
			status = http.StatusForbidden
		case tunnel.CodeProxyHopNotStaged, tunnel.CodeSiteInUseAsProxy:
			status = http.StatusConflict
		case tunnel.CodeConnectTimeout, tunnel.CodeDeadlineExceeded, tunnel.CodeIdleTimeout:
			status = http.StatusGatewayTimeout
		case tunnel.CodeStreamLimit, tunnel.CodeBusy, tunnel.CodeResourceExhausted, tunnel.CodeQueueTimeout:
			status = http.StatusServiceUnavailable
		}
		writeErrCode(w, status, te.Code, te.Error())
		return
	}
	if pe, ok := errors.AsType[*privilege.Error](err); ok {
		status := http.StatusUnprocessableEntity
		switch pe.Code {
		case "invalid_input":
			status = http.StatusBadRequest
		case privilege.CodeElevationUnsupported, privilege.CodeInternalPlugin:
			status = http.StatusForbidden
		case privilege.CodeWorkerBusy, privilege.CodeElevationRequired, privilege.CodeCapabilityExpired,
			privilege.CodeTokenStale, privilege.CodeAlreadyElevated, privilege.CodeCannotUnelevateExistingRoot:
			status = http.StatusConflict
		case privilege.CodeExecutorLost, privilege.CodeAllChainsFailed, "plugin_exec_failed":
			status = http.StatusBadGateway
		case privilege.CodeElevationTimeout, "timeout":
			status = http.StatusGatewayTimeout
		}
		body := map[string]any{
			"error_code":    pe.Code,
			"error_message": pe.Message,
			"retryable":     pe.Retryable,
		}
		if pe.Details != nil {
			body["details"] = pe.Details
		}
		writeJSON(w, status, body)
		return
	}
	if te, ok := errors.AsType[*carrier.TransportError](err); ok {
		normCode, normMsg := carrier.NormalizeErrorCode(te)
		status := http.StatusBadGateway
		switch normCode {
		case carrier.TransportErrTimeout:
			status = http.StatusGatewayTimeout
		case carrier.TransportErrPayloadExceedsCarrierLimit:
			status = http.StatusRequestEntityTooLarge
		case carrier.TransportErrInvalidEndpoint, carrier.TransportErrInvalidCACert, carrier.TransportErrInvalidTLSFingerprint, carrier.TransportErrInvalidProxy, carrier.TransportErrInvalidHeaders:
			status = http.StatusBadRequest
		}
		writeErrCode(w, status, normCode, normMsg)
		return
	}
	if fe, ok := errors.AsType[*fsmanager.Error](err); ok {
		status := http.StatusBadRequest
		switch fe.Code {
		case "path_not_found":
			status = http.StatusNotFound
		case "permission_denied", "unsupported_runtime":
			status = http.StatusForbidden
		case "already_exists", "output_exists", "dir_not_empty":
			status = http.StatusConflict
		case "unsafe_archive_entry":
			status = http.StatusUnprocessableEntity
		case "payload_too_large":
			status = http.StatusRequestEntityTooLarge
		case "io_error":
			status = http.StatusInternalServerError
		}
		writeErrCode(w, status, fe.Code, fe.Message)
		return
	}
	if dse, ok := errors.AsType[*desktopscreenshot.Error](err); ok {
		status := http.StatusBadRequest
		switch dse.Code {
		case desktopscreenshot.CodeUnsupportedRuntime, desktopscreenshot.CodeUnsupportedPlatform, desktopscreenshot.CodePermissionDenied:
			status = http.StatusForbidden
		}
		body := map[string]any{
			"error_code":    dse.Code,
			"error_message": dse.Message,
		}
		if dse.ReasonCode != "" {
			body["reason_code"] = dse.ReasonCode
		}
		writeJSON(w, status, body)
		return
	}
	if ce, ok := errors.AsType[*cmdexec.Error](err); ok {
		status := http.StatusBadRequest
		switch ce.Code {
		case "exec_disabled", "unsupported_runtime", cmdexec.CodeOpsecBlocked:
			status = http.StatusForbidden
		case "exec_timeout":
			status = http.StatusGatewayTimeout
		case "exec_failed":
			status = http.StatusBadGateway
		}
		writeErrCode(w, status, ce.Code, ce.Message)
		return
	}
	if pse, ok := errors.AsType[*portscan.Error](err); ok {
		status := http.StatusBadRequest
		switch pse.Code {
		case "net_disabled", "com_unavailable", "unsupported_runtime":
			status = http.StatusForbidden
		case "scan_timeout":
			status = http.StatusGatewayTimeout
		case "resolve_failed", "scan_failed":
			status = http.StatusBadGateway
		}
		writeErrCode(w, status, pse.Code, pse.Message)
		return
	}
	if re, ok := errors.AsType[*recon.Error](err); ok {
		status := http.StatusBadRequest
		switch re.Code {
		case "net_disabled", "com_unavailable", "unsupported_runtime", "permission_denied":
			status = http.StatusForbidden
		case "timeout", "dns_timeout", "scan_timeout", "query_timeout", "read_timeout":
			status = http.StatusGatewayTimeout
		case "resolve_failed", "dns_error", "scan_failed", "plugin_exec_failed",
			"connect_failed", "connection_refused", "no_route", "unreachable",
			"probe_failed", "read_failed", "write_failed", "socket_error", "ping_failed":
			status = http.StatusBadGateway
		}
		writeErrCode(w, status, re.Code, re.Message)
		return
	}
	if pne, ok := errors.AsType[*procnet.Error](err); ok {
		status := http.StatusBadRequest
		switch pne.Code {
		case "unsupported_runtime":
			status = http.StatusForbidden
		case "collect_failed", "decode_failed":
			status = http.StatusBadGateway
		}
		writeErrCode(w, status, pne.Code, pne.Message)
		return
	}
	if hre, ok := errors.AsType[*httprepeater.Error](err); ok {
		status := http.StatusBadRequest
		switch hre.Code {
		case "net_disabled", "com_unavailable", "unsupported_runtime":
			status = http.StatusForbidden
		case "payload_too_large":
			status = http.StatusRequestEntityTooLarge
		case "timeout":
			status = http.StatusGatewayTimeout
		case "tls_failed", "request_failed", "decode_failed", "empty_response", "plugin_exec_failed":
			status = http.StatusBadGateway
		}
		writeErrCode(w, status, hre.Code, hre.Message)
		return
	}
	if hde, ok := errors.AsType[*httpdownload.Error](err); ok {
		status := http.StatusBadRequest
		switch hde.Code {
		case httpdownload.CodeUnsupportedRuntime, httpdownload.CodeUnsupportedFeature,
			httpdownload.CodePermissionDenied, httpdownload.CodePathOutsideRoots,
			httpdownload.CodeAllowedRootsRequired:
			status = http.StatusForbidden
		case httpdownload.CodeTaskNotFound, httpdownload.CodePathNotFound:
			status = http.StatusNotFound
		case httpdownload.CodeTaskInProgress, httpdownload.CodeAlreadyExists, httpdownload.CodeTooManyTasks:
			status = http.StatusConflict
		case httpdownload.CodeMaxBytesExceeded, httpdownload.CodeChecksumMismatch,
			httpdownload.CodeResumeInvalidated, httpdownload.CodeRedirectLimit:
			status = http.StatusUnprocessableEntity
		case httpdownload.CodeNetworkError, httpdownload.CodeTLSFailed,
			httpdownload.CodeProxyConnectFailed, httpdownload.CodeHTTPStatusError:
			status = http.StatusBadGateway
		case httpdownload.CodeTimeout:
			status = http.StatusGatewayTimeout
		case httpdownload.CodeIOError:
			status = http.StatusInternalServerError
		}
		if hde.HTTPStatus > 0 || hde.Location != "" || len(hde.Headers) > 0 {
			body := map[string]any{
				"error_code":    hde.Code,
				"error_message": hde.Message,
			}
			if hde.HTTPStatus > 0 {
				body["http_status"] = hde.HTTPStatus
			}
			if hde.Location != "" {
				body["location"] = hde.Location
			}
			if len(hde.Headers) > 0 {
				body["headers"] = hde.Headers
			}
			writeJSON(w, status, body)
			return
		}
		writeErrCode(w, status, hde.Code, hde.Message)
		return
	}
	if jce, ok := errors.AsType[*javacontainer.Error](err); ok {
		status := http.StatusBadRequest
		switch jce.Code {
		case "unsupported_runtime":
			status = http.StatusBadRequest
		case "cannot_remove_basic_valve", "cannot_remove_active_endpoint", "unsupported_operation", "container_not_detected":
			status = http.StatusConflict
		case "component_not_found":
			status = http.StatusNotFound
		case "decode_failed", "remove_failed", "reaggregate_failed", "container_error":
			status = http.StatusBadGateway
		}
		writeErrCode(w, status, jce.Code, jce.Message)
		return
	}
	if dge, ok := errors.AsType[*dotnetgen.Error](err); ok {
		payload := map[string]any{
			"error_code":    dge.Code,
			"error_message": dge.Message,
		}
		if strings.TrimSpace(dge.Field) != "" {
			payload["field"] = dge.Field
		}
		writeJSON(w, http.StatusBadRequest, payload)
		return
	}
	if dce, ok := errors.AsType[*dotnetcontainer.Error](err); ok {
		status := http.StatusBadGateway
		switch dce.Code {
		case "invalid_input", "invalid_type", "unsupported_container_type", "invalid_scope", "unsupported_runtime":
			status = http.StatusBadRequest
		case "component_not_found":
			status = http.StatusNotFound
		case "immutable_component", "protected_component", "active_connector_component", "unsupported_operation", "container_not_detected":
			status = http.StatusConflict
		case "decode_failed", "remove_failed", "reaggregate_failed", "container_error":
			status = http.StatusBadGateway
		}
		payload := map[string]any{
			"error_code":    dce.Code,
			"error_message": dce.Message,
		}
		if strings.TrimSpace(dce.RollbackGuide) != "" {
			payload["rollback_guide"] = dce.RollbackGuide
		}
		writeJSON(w, status, payload)
		return
	}
	if jee, ok := errors.AsType[*javaexec.Error](err); ok {
		writeJavaExecErr(w, jee)
		return
	}
	if lae, ok := errors.AsType[*linuxaudit.Error](err); ok {
		status := http.StatusUnprocessableEntity
		switch lae.Code {
		case "invalid_input", "invalid_argument":
			status = http.StatusBadRequest
		case "unsupported_platform", "unsupported_runtime":
			status = http.StatusForbidden
		case "not_found":
			status = http.StatusNotFound
		case "timeout":
			status = http.StatusGatewayTimeout
		case "plugin_exec_failed", "audit_failed", "decode_failed":
			status = http.StatusBadGateway
		}
		writeErrCode(w, status, lae.Code, lae.Message)
		return
	}
	if dne, ok := errors.AsType[*dotnetexec.Error](err); ok {
		writeDotNetExecErr(w, dne)
		return
	}
	if jie, ok := errors.AsType[*javainspector.Error](err); ok {
		writeJavaInspectorErr(w, jie)
		return
	}
	if dbe, ok := errors.AsType[*dbmanager.Error](err); ok {
		status := http.StatusBadGateway
		switch dbe.Code {
		case dbmanager.CodeInvalidArgument, dbmanager.CodeSQLSyntaxError, dbmanager.CodeEngineUnsupported, dbmanager.CodeCapabilityUnsupported:
			status = http.StatusBadRequest
		case dbmanager.CodeConnectionNotFound, dbmanager.CodeObjectNotFound, dbmanager.CodeCursorNotFound, dbmanager.CodeSessionNotFound:
			status = http.StatusNotFound
		case dbmanager.CodePermissionDenied, dbmanager.CodeReadOnlyViolation, dbmanager.CodePathOutsideAllowedRoots, dbmanager.CodeAuthFailed:
			status = http.StatusForbidden
		case dbmanager.CodeConstraintViolation, dbmanager.CodeTransactionConflict, dbmanager.CodeTransactionStateError,
			dbmanager.CodeWorkerAffinityLost, dbmanager.CodeCursorExpired, dbmanager.CodeSessionExpired:
			status = http.StatusConflict
		case dbmanager.CodePayloadExceedsCarrier, dbmanager.CodeResultTooLarge:
			status = http.StatusRequestEntityTooLarge
		case dbmanager.CodeTimeout:
			status = http.StatusGatewayTimeout
		case dbmanager.CodeCancelled, dbmanager.CodeExportCancelled:
			status = http.StatusConflict
		case dbmanager.CodeDriverMissing, dbmanager.CodeDriverLoadFailed, dbmanager.CodeDriverJVMIncompatible,
			dbmanager.CodeDriverNativeLoadFailed, dbmanager.CodeDriverNativeAlreadyLoaded,
			dbmanager.CodeProviderMissing, dbmanager.CodeCLIMissing, dbmanager.CodeConnectFailed,
			dbmanager.CodeTLSFailed, dbmanager.CodeConnectionLost, dbmanager.CodeExportFailed, dbmanager.CodeExecFailed:
			status = http.StatusBadGateway
		}
		body := map[string]any{
			"error_code":    dbe.Code,
			"error_message": dbe.Message,
		}
		if dbe.SQLState != "" {
			body["sql_state"] = dbe.SQLState
		}
		if dbe.VendorCode != "" {
			body["vendor_code"] = dbe.VendorCode
		}
		if dbe.FailedIndex != nil {
			body["failed_index"] = *dbe.FailedIndex
		}
		if len(dbe.Details) > 0 {
			body["details"] = dbe.Details
		}
		writeJSON(w, status, body)
		return
	}
	if se, ok := errors.AsType[*session.SessionError](err); ok {
		status := http.StatusConflict
		if se.Code == session.ErrCodeCapabilityUnsupported || se.Code == session.ErrCodeStreamUnsupported {
			status = http.StatusBadRequest
		}
		writeErrCode(w, status, se.Code, se.Error())
		return
	}
	if pe, ok := errors.AsType[*session.PluginError](err); ok {
		writeErrCode(w, http.StatusBadGateway, pe.Code, pe.Error())
		return
	}
	switch {
	case errors.Is(err, tunnelproxy.ErrListenConflict):
		writeErrCode(w, http.StatusConflict, "tunnel_proxy_listen_conflict", err.Error())
	case errors.Is(err, tunnelproxy.ErrInvalidListenHost), errors.Is(err, tunnelproxy.ErrInvalidConfig):
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
	case errors.Is(err, store.ErrProxyConflict):
		writeErrCode(w, http.StatusBadRequest, tunnel.CodeProxyConflict, err.Error())
	case errors.Is(err, app.ErrInvalidInput):
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
	case errors.Is(err, app.ErrSiteRevoked):
		writeErrCode(w, http.StatusForbidden, "site_revoked", err.Error())
	case errors.Is(err, javagen.ErrUnavailable):
		writeErrCode(w, http.StatusServiceUnavailable, "javagen_unavailable", err.Error())
	case errors.Is(err, javagen.ErrTimeout):
		writeErrCode(w, http.StatusGatewayTimeout, "javagen_timeout", err.Error())
	case errors.Is(err, javagen.ErrIntegrity):
		writeErrCode(w, http.StatusInternalServerError, "javagen_integrity_error", err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		writeErrCode(w, http.StatusGatewayTimeout, "timeout", err.Error())
	case errors.Is(err, store.ErrNotFound):
		writeErrCode(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, store.ErrTrafficProfileInUse):
		writeErrCode(w, http.StatusConflict, "traffic_profile_in_use", err.Error())
	case errors.Is(err, store.ErrConflict):
		writeErrCode(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, app.ErrSiteArchived):
		writeErrCode(w, http.StatusConflict, "site_archived", err.Error())
	case errors.Is(err, app.ErrMCPKeyNotConfigured):
		writeErrCode(w, http.StatusPreconditionFailed, "mcp_key_not_configured", err.Error())
	case errors.Is(err, app.ErrPluginNotAuthorized):
		writeErrCode(w, http.StatusForbidden, "authorization_required", err.Error())
	case errors.Is(err, app.ErrPluginAuthExpired):
		writeErrCode(w, http.StatusForbidden, "authorization_expired", err.Error())
	case errors.Is(err, app.ErrCredentialMissing):
		writeErrCode(w, http.StatusPreconditionFailed, "credential_missing", err.Error())
	case errors.Is(err, app.ErrCredentialUnbound):
		writeErrCode(w, http.StatusPreconditionFailed, "credential_unbound", err.Error())
	case errors.Is(err, store.ErrAlreadyRunning):
		writeErrCode(w, http.StatusConflict, "already_running", err.Error())
	case errors.Is(err, store.ErrIdempotencyClash):
		writeErrCode(w, http.StatusConflict, "idempotency_conflict", err.Error())
	case errors.Is(err, app.ErrAccessDenied):
		writeErrCode(w, http.StatusForbidden, "access_denied", err.Error())
	default:
		writeErrCode(w, http.StatusInternalServerError, "internal_error", err.Error())
	}
}
