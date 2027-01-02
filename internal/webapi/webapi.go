package webapi

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"noone/internal/app"
	"noone/internal/mcpserver"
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

type Clipboard interface {
	ReadClipboardText() (string, error)
	WriteClipboardText(text string) error
}

type DesktopNotificationStatus string

const (
	DesktopNotificationDelivered   DesktopNotificationStatus = "delivered"
	DesktopNotificationDenied      DesktopNotificationStatus = "denied"
	DesktopNotificationUnsupported DesktopNotificationStatus = "unsupported"
)

type DesktopNotificationInput struct {
	ID     string
	Title  string
	Body   string
	SiteID string
}

type DesktopNotifier interface {
	NotificationsSupported() bool
	SendNotification(ctx context.Context, input DesktopNotificationInput) (DesktopNotificationStatus, error)
}

type WindowCloseGuard struct {
	Dirty        bool
	Title        string
	Detail       string
	KeepLabel    string
	DiscardLabel string
}

type WindowCloseGuardController interface {
	SetSiteWindowCloseGuard(siteID string, guard WindowCloseGuard)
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
	clipboard         Clipboard
	notifier          DesktopNotifier
	closeGuardCtrl    WindowCloseGuardController
	portMu            sync.Mutex
	registeredAPIPort int
}

func parseAddrPort(addr string) int {
	_, portStr, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return 0
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return 0
	}
	return port
}

func parseLoopbackAddrPort(addr string) int {
	host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return 0
	}
	if !strings.EqualFold(host, "localhost") {
		ip := net.ParseIP(strings.Trim(host, "[]"))
		if ip == nil || !ip.IsLoopback() {
			return 0
		}
	}
	return parseAddrPort(addr)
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
			if port := parseAddrPort(st.Address); port > 0 {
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

func (s *Server) SetClipboard(clipboard Clipboard) { s.clipboard = clipboard }

func (s *Server) SetDesktopNotifier(notifier DesktopNotifier) { s.notifier = notifier }

func (s *Server) SetWindowCloseGuardController(ctrl WindowCloseGuardController) {
	s.closeGuardCtrl = ctrl
}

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

// ==================== Helpers ====================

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
