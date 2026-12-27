package webapi

import (
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
)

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
