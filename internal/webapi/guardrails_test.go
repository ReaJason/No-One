package webapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/cmdexec"
	"noone/internal/comm/carrier"
	"noone/internal/comm/relay"
	"noone/internal/comm/session"
	"noone/internal/comm/traffic"
	"noone/internal/comm/tunnel"
	"noone/internal/dbmanager"
	"noone/internal/dotnetcontainer"
	"noone/internal/dotnetgen"
	"noone/internal/fsmanager"
	"noone/internal/httpdownload"
	"noone/internal/javagen"
	"noone/internal/recon"
	"noone/internal/store"
	"noone/internal/tunnelproxy"
	"noone/internal/webapi"
)

type apiErrorBody struct {
	ErrorCode     string `json:"error_code"`
	ErrorMessage  string `json:"error_message"`
	Field         string `json:"field"`
	RollbackGuide string `json:"rollback_guide"`
}

func decodeAPIError(t *testing.T, rec *httptest.ResponseRecorder) apiErrorBody {
	t.Helper()
	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("expected structured JSON error body, got %q (err=%v)", rec.Body.String(), err)
	}
	if strings.TrimSpace(body.ErrorCode) == "" || strings.TrimSpace(body.ErrorMessage) == "" {
		t.Fatalf("expected non-empty error_code and error_message, got %+v", body)
	}
	return body
}

func validateRouteSpec(t *testing.T, rt webapi.RouteSpec, seen map[string]bool) {
	t.Helper()
	validMethods := map[string]bool{
		http.MethodGet:    true,
		http.MethodPost:   true,
		http.MethodPatch:  true,
		http.MethodPut:    true,
		http.MethodDelete: true,
	}
	if !validMethods[rt.Method] {
		t.Errorf("route %q has unsupported method %q", rt.Pattern(), rt.Method)
	}
	if !strings.HasPrefix(rt.Path, "/api/") {
		t.Errorf("route %q path must start with /api/", rt.Pattern())
	}
	if strings.TrimSpace(rt.Category) == "" {
		t.Errorf("route %q missing category", rt.Pattern())
	}
	if rt.Handler == nil {
		t.Errorf("route %q missing handler", rt.Pattern())
	}
	if seen[rt.Pattern()] {
		t.Errorf("duplicate route registration %q", rt.Pattern())
	}
	seen[rt.Pattern()] = true

	switch rt.Auth {
	case webapi.RouteAuthSession, webapi.RouteAuthPublic, webapi.RouteAuthDevOrigin:
	default:
		t.Errorf("route %q has invalid auth mode %q", rt.Pattern(), rt.Auth)
	}

	switch rt.Audit {
	case webapi.RouteAuditNone:
		if len(rt.AuditActions) > 0 {
			t.Errorf("route %q has Audit=none but declares AuditActions=%v", rt.Pattern(), rt.AuditActions)
		}
	case webapi.RouteAuditRecorded:
		if len(rt.AuditActions) == 0 {
			t.Errorf("route %q has Audit=recorded but declares no AuditActions", rt.Pattern())
		}
		for _, act := range rt.AuditActions {
			if strings.TrimSpace(act) == "" {
				t.Errorf("route %q contains empty AuditAction", rt.Pattern())
			}
		}
	default:
		t.Errorf("route %q has invalid audit mode %q", rt.Pattern(), rt.Audit)
	}
}

func assertNoBypassRouteRegistration(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("readdir internal/webapi: %v", err)
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(".", name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "HandleFunc" && sel.Sel.Name != "Handle") {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			if strings.Contains(lit.Value, "/api/") {
				pos := fset.Position(call.Pos())
				t.Errorf("%s:%d registers literal /api/ route %s outside RouteSpec registry", name, pos.Line, lit.Value)
			}
			return true
		})
	}
}

func TestRouteRegistryIntegrity(t *testing.T) {
	srv, _, _ := newTestServer(t)
	routes := srv.Routes()
	if len(routes) < 50 {
		t.Fatalf("expected >= 50 registered routes, got %d", len(routes))
	}

	seen := make(map[string]bool, len(routes))
	for _, rt := range routes {
		validateRouteSpec(t, rt, seen)
	}
	assertNoBypassRouteRegistration(t)
}

func TestAllAPIRoutesRequireSessionTokenExceptWorkspace(t *testing.T) {
	reParam := regexp.MustCompile(`\{[^}]+\}`)

	t.Run("default_mode", func(t *testing.T) {
		srv, _, _ := newTestServer(t)
		h := srv.Handler()

		for _, rt := range srv.Routes() {
			path := reParam.ReplaceAllString(rt.Path, "test-id")
			req := httptest.NewRequest(rt.Method, "http://127.0.0.1:18760"+path, http.NoBody)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rt.Auth == webapi.RouteAuthPublic {
				if rec.Code != http.StatusOK {
					t.Errorf("public route %s without token: status = %d, want 200", rt.Pattern(), rec.Code)
				}
				continue
			}
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s without X-NoOne-Token: status = %d, want 401 (body=%s)", rt.Pattern(), rec.Code, rec.Body.String())
				continue
			}
			errBody := decodeAPIError(t, rec)
			if errBody.ErrorCode != "unauthorized" {
				t.Errorf("%s without token: error_code = %q, want unauthorized", rt.Pattern(), errBody.ErrorCode)
			}

			badReq := httptest.NewRequest(rt.Method, "http://127.0.0.1:18760"+path, http.NoBody)
			badReq.Header.Set("X-NoOne-Token", "invalid-session-token")
			badRec := httptest.NewRecorder()
			h.ServeHTTP(badRec, badReq)
			if badRec.Code != http.StatusUnauthorized {
				t.Errorf("%s with invalid token: status = %d, want 401", rt.Pattern(), badRec.Code)
			}
		}
	})

	t.Run("dev_origin_mode", func(t *testing.T) {
		srv, _, _ := newTestServer(t)
		srv.SetDevOrigin("http://127.0.0.1:5173")
		h := srv.Handler()

		for _, rt := range srv.Routes() {
			path := reParam.ReplaceAllString(rt.Path, "test-id")
			req := httptest.NewRequest(rt.Method, "http://127.0.0.1:18760"+path, http.NoBody)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			switch rt.Auth {
			case webapi.RouteAuthPublic:
				if rec.Code != http.StatusOK {
					t.Errorf("public route %s in dev mode: status = %d, want 200", rt.Pattern(), rec.Code)
				}
			case webapi.RouteAuthDevOrigin:
				if rec.Code == http.StatusUnauthorized {
					t.Errorf("dev_origin route %s should bypass session token when dev origin is enabled, got 401", rt.Pattern())
				}
			default:
				if rec.Code != http.StatusUnauthorized {
					t.Errorf("%s in dev mode without token: status = %d, want 401", rt.Pattern(), rec.Code)
				}
			}
		}
	})
}

func TestAllAPIRoutesReturnStructuredErrorCodes(t *testing.T) {
	srv, _, sessionToken := newTestServer(t)
	h := srv.Handler()

	send := func(method, path string, body []byte, contentType string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, bytes.NewReader(body))
		req.Header.Set("X-NoOne-Token", sessionToken)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	type errProbe struct {
		method      string
		path        string
		body        string
		contentType string
		wantStatus  int
		wantCode    string
	}

	probes := map[string]errProbe{
		"POST /api/dev/session":                                           {http.MethodPost, "/api/dev/session", "", "", http.StatusNotFound, "not_found"},
		"POST /api/workspace/export":                                      {http.MethodPost, "/api/workspace/export", `{"dest_path":"/tmp/escape.db"}`, "application/json", http.StatusForbidden, "permission_denied"},
		"GET /api/activity":                                               {http.MethodGet, "/api/activity?from=invalid-ts", "", "", http.StatusBadRequest, "invalid_input"},
		"GET /api/activity/export":                                        {http.MethodGet, "/api/activity/export?format=xml", "", "", http.StatusBadRequest, "invalid_input"},
		"POST /api/windows/site/{id}":                                     {http.MethodPost, "/api/windows/site/missing-site", "", "", http.StatusNotFound, "not_found"},
		"PUT /api/windows/site/{id}/close-guard":                          {http.MethodPut, "/api/windows/site/missing-site/close-guard", `{}`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/theme":                                                 {http.MethodPost, "/api/theme", `{"mode":"neon"}`, "application/json", http.StatusBadRequest, "invalid_input"},
		"PUT /api/opsec":                                                  {http.MethodPut, "/api/opsec", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/text-size":                                             {http.MethodPost, "/api/text-size", `{"size":999}`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/desktop/save-file":                                     {http.MethodPost, "/api/desktop/save-file", `{"filename":"../escape.jsp","content":"x"}`, "application/json", http.StatusBadRequest, "invalid_input"},
		"GET /api/desktop/clipboard":                                      {http.MethodGet, "/api/desktop/clipboard", "", "", http.StatusNotImplemented, "desktop_unavailable"},
		"POST /api/desktop/clipboard":                                     {http.MethodPost, "/api/desktop/clipboard", `{}`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/desktop/notifications":                                 {http.MethodPost, "/api/desktop/notifications", `{}`, "application/json", http.StatusBadRequest, "invalid_input"},
		"PUT /api/updates/settings":                                       {http.MethodPut, "/api/updates/settings", `{"channel":"nightly"}`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/updates/check":                                         {http.MethodPost, "/api/updates/check", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/updates/install":                                       {http.MethodPost, "/api/updates/install", `{}`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/updates/relaunch":                                      {http.MethodPost, "/api/updates/relaunch", `{}`, "application/json", http.StatusBadRequest, "invalid_input"},
		"PUT /api/javagen/config":                                         {http.MethodPut, "/api/javagen/config", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/groups":                                                {http.MethodPost, "/api/groups", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"PATCH /api/groups/{id}":                                          {http.MethodPatch, "/api/groups/missing-group", `{"name":"x"}`, "application/json", http.StatusNotFound, "not_found"},
		"DELETE /api/groups/{id}":                                         {http.MethodDelete, "/api/groups/missing-group", "", "", http.StatusNotFound, "not_found"},
		"POST /api/traffic-profiles":                                      {http.MethodPost, "/api/traffic-profiles", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"PATCH /api/traffic-profiles/{id}":                                {http.MethodPatch, "/api/traffic-profiles/missing-tp", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"PATCH /api/traffic-profiles/{id}/password":                       {http.MethodPatch, "/api/traffic-profiles/missing-tp/password", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"DELETE /api/traffic-profiles/{id}":                               {http.MethodDelete, "/api/traffic-profiles/missing-tp", "", "", http.StatusNotFound, "not_found"},
		"POST /api/traffic-profiles/preview":                              {http.MethodPost, "/api/traffic-profiles/preview", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/relay-pipelines":                                       {http.MethodPost, "/api/relay-pipelines", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"PUT /api/relay-pipelines/{id}":                                   {http.MethodPut, "/api/relay-pipelines/missing-rp", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"DELETE /api/relay-pipelines/{id}":                                {http.MethodDelete, "/api/relay-pipelines/missing-rp", "", "", http.StatusNotFound, "not_found"},
		"POST /api/relay-pipelines/import":                                {http.MethodPost, "/api/relay-pipelines/import", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/relay-pipelines/test":                                  {http.MethodPost, "/api/relay-pipelines/test", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/scripts/preview":                                       {http.MethodPost, "/api/scripts/preview", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/scripts/file-to-memory":                                {http.MethodPost, "/api/scripts/file-to-memory", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"GET /api/generator/history":                                      {http.MethodGet, "/api/generator/history?limit=invalid", "", "", http.StatusBadRequest, "invalid_input"},
		"POST /api/generator/history":                                     {http.MethodPost, "/api/generator/history", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"DELETE /api/generator/history/{entryId}":                         {http.MethodDelete, "/api/generator/history/missing-entry", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/test-draft":                                      {http.MethodPost, "/api/sites/test-draft", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites":                                                 {http.MethodPost, "/api/sites", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/share-links":                                     {http.MethodPost, "/api/sites/share-links", `{"site_ids":["missing-site"]}`, "application/json", http.StatusNotFound, "not_found"},
		"POST /api/sites/share-links/parse":                               {http.MethodPost, "/api/sites/share-links/parse", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/share-links/import":                              {http.MethodPost, "/api/sites/share-links/import", `{"raw_text":"no-links"}`, "application/json", http.StatusBadRequest, "invalid_input"},
		"GET /api/sites/{id}":                                             {http.MethodGet, "/api/sites/missing-site", "", "", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/preferences":                                 {http.MethodGet, "/api/sites/missing-site/preferences", "", "", http.StatusNotFound, "not_found"},
		"PUT /api/sites/{id}/preferences":                                 {http.MethodPut, "/api/sites/missing-site/preferences", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"PATCH /api/sites/{id}":                                           {http.MethodPatch, "/api/sites/missing-site", `{"name":"x"}`, "application/json", http.StatusNotFound, "not_found"},
		"DELETE /api/sites/{id}":                                          {http.MethodDelete, "/api/sites/missing-site", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/archive":                                    {http.MethodPost, "/api/sites/missing-site/archive", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/unarchive":                                  {http.MethodPost, "/api/sites/missing-site/unarchive", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/confirm-credential":                         {http.MethodPost, "/api/sites/missing-site/confirm-credential", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/script":                                     {http.MethodPost, "/api/sites/missing-site/script", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/deployment/confirm":                         {http.MethodPost, "/api/sites/missing-site/deployment/confirm", `{"traffic_profile_hash":"x"}`, "application/json", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/rotate-key":                                 {http.MethodPost, "/api/sites/missing-site/rotate-key", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/connect":                                    {http.MethodPost, "/api/sites/missing-site/connect", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/check":                                      {http.MethodPost, "/api/sites/missing-site/check", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/transport/upgrade":                          {http.MethodPost, "/api/sites/missing-site/transport/upgrade", `{}`, "application/json", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/transport/downgrade":                        {http.MethodPost, "/api/sites/missing-site/transport/downgrade", `{}`, "application/json", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/collect":                                    {http.MethodPost, "/api/sites/missing-site/collect", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/portscan":                                   {http.MethodPost, "/api/sites/missing-site/portscan", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"GET /api/sites/{id}/portscan/history":                            {http.MethodGet, "/api/sites/missing-site/portscan/history", "", "", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/portscan/history/export":                     {http.MethodGet, "/api/sites/missing-site/portscan/history/export", "", "", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/portscan/history/{entryId}":                  {http.MethodGet, "/api/sites/missing-site/portscan/history/missing-entry", "", "", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/portscan/history/{entryId}/export":           {http.MethodGet, "/api/sites/missing-site/portscan/history/missing-entry/export", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/portscan/cidr":                              {http.MethodPost, "/api/sites/missing-site/portscan/cidr", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"GET /api/sites/{id}/portscan/cidr":                               {http.MethodGet, "/api/sites/missing-site/portscan/cidr", "", "", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/portscan/cidr/{taskId}":                      {http.MethodGet, "/api/sites/missing-site/portscan/cidr/missing-task", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/portscan/cidr/{taskId}/cancel":              {http.MethodPost, "/api/sites/missing-site/portscan/cidr/missing-task/cancel", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/recon/dns-bulk":                             {http.MethodPost, "/api/sites/missing-site/recon/dns-bulk", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/recon/dns-query":                            {http.MethodPost, "/api/sites/missing-site/recon/dns-query", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/recon/tcp-probe":                            {http.MethodPost, "/api/sites/missing-site/recon/tcp-probe", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/recon/icmp-probe":                           {http.MethodPost, "/api/sites/missing-site/recon/icmp-probe", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/recon/udp-probe":                            {http.MethodPost, "/api/sites/missing-site/recon/udp-probe", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/recon/smb-probe":                            {http.MethodPost, "/api/sites/missing-site/recon/smb-probe", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/recon/netbios-probe":                        {http.MethodPost, "/api/sites/missing-site/recon/netbios-probe", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/recon/oxid-probe":                           {http.MethodPost, "/api/sites/missing-site/recon/oxid-probe", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/recon/ms17-probe":                           {http.MethodPost, "/api/sites/missing-site/recon/ms17-probe", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/portscan/presets":                                      {http.MethodPost, "/api/portscan/presets", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"PATCH /api/portscan/presets/{id}":                                {http.MethodPatch, "/api/portscan/presets/missing-preset", `{"name":"x","risk_level":"high","ports":[80]}`, "application/json", http.StatusNotFound, "not_found"},
		"DELETE /api/portscan/presets/{id}":                               {http.MethodDelete, "/api/portscan/presets/missing-preset", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/procnet":                                    {http.MethodPost, "/api/sites/missing-site/procnet", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"GET /api/sites/{id}/procnet/history":                             {http.MethodGet, "/api/sites/missing-site/procnet/history", "", "", http.StatusNotFound, "not_found"},
		"DELETE /api/sites/{id}/procnet/history/{entryId}":                {http.MethodDelete, "/api/sites/missing-site/procnet/history/missing-entry", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/java-container":                             {http.MethodPost, "/api/sites/missing-site/java-container", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-container/remove":                      {http.MethodPost, "/api/sites/missing-site/java-container/remove", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"GET /api/sites/{id}/java-container/history":                      {http.MethodGet, "/api/sites/missing-site/java-container/history", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/linux-audit":                                {http.MethodPost, "/api/sites/missing-site/linux-audit", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"GET /api/sites/{id}/linux-audit/history":                         {http.MethodGet, "/api/sites/missing-site/linux-audit/history", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/dotnet-container":                           {http.MethodPost, "/api/sites/missing-site/dotnet-container", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/dotnet-container/remove":                    {http.MethodPost, "/api/sites/missing-site/dotnet-container/remove", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"GET /api/sites/{id}/dotnet-container/history":                    {http.MethodGet, "/api/sites/missing-site/dotnet-container/history", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/dotnet-native/probe":                        {http.MethodPost, "/api/sites/missing-site/dotnet-native/probe", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/dotnet-native/shellcode":                    {http.MethodPost, "/api/sites/missing-site/dotnet-native/shellcode", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/dotnet-native/pe":                           {http.MethodPost, "/api/sites/missing-site/dotnet-native/pe", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"GET /api/sites/{id}/dotnet-exec/status":                          {http.MethodGet, "/api/sites/missing-site/dotnet-exec/status", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/dotnet-exec/assembly/inspect":               {http.MethodPost, "/api/sites/missing-site/dotnet-exec/assembly/inspect", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/dotnet-exec/assembly/invoke":                {http.MethodPost, "/api/sites/missing-site/dotnet-exec/assembly/invoke", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/dotnet-exec/snippet/compile":                {http.MethodPost, "/api/sites/missing-site/dotnet-exec/snippet/compile", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/dotnet-exec/snippet/run":                    {http.MethodPost, "/api/sites/missing-site/dotnet-exec/snippet/run", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/dotnet-exec/compiler/status":                {http.MethodPost, "/api/sites/missing-site/dotnet-exec/compiler/status", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/dotnet-exec/compiler/install":               {http.MethodPost, "/api/sites/missing-site/dotnet-exec/compiler/install", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/dotnet-exec/interop/inspect":                {http.MethodPost, "/api/sites/missing-site/dotnet-exec/interop/inspect", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/dotnet-exec/interop/runtime":                {http.MethodPost, "/api/sites/missing-site/dotnet-exec/interop/runtime", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/dotnet-exec/interop/native":                 {http.MethodPost, "/api/sites/missing-site/dotnet-exec/interop/native", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/dotnet-exec/bundle/load":                    {http.MethodPost, "/api/sites/missing-site/dotnet-exec/bundle/load", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/dotnet-exec/bundle/inspect":                 {http.MethodPost, "/api/sites/missing-site/dotnet-exec/bundle/inspect", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/dotnet-exec/bundle/invoke":                  {http.MethodPost, "/api/sites/missing-site/dotnet-exec/bundle/invoke", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/dotnet-exec/bundle/unload":                  {http.MethodPost, "/api/sites/missing-site/dotnet-exec/bundle/unload", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"GET /api/sites/{id}/dotnet-exec/history":                         {http.MethodGet, "/api/sites/missing-site/dotnet-exec/history", "", "", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/dotnet-exec/artifacts/{artifactId}":          {http.MethodGet, "/api/sites/missing-site/dotnet-exec/artifacts/missing-art", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/java-inspector/probe":                       {http.MethodPost, "/api/sites/missing-site/java-inspector/probe", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-inspector/threads":                     {http.MethodPost, "/api/sites/missing-site/java-inspector/threads", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-inspector/threads/interrupt":           {http.MethodPost, "/api/sites/missing-site/java-inspector/threads/interrupt", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-inspector/objects":                     {http.MethodPost, "/api/sites/missing-site/java-inspector/objects", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-inspector/classes":                     {http.MethodPost, "/api/sites/missing-site/java-inspector/classes", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-inspector/classloaders":                {http.MethodPost, "/api/sites/missing-site/java-inspector/classloaders", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-inspector/heap/info":                   {http.MethodPost, "/api/sites/missing-site/java-inspector/heap/info", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-inspector/heap/histogram":              {http.MethodPost, "/api/sites/missing-site/java-inspector/heap/histogram", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-inspector/heap/dump":                   {http.MethodPost, "/api/sites/missing-site/java-inspector/heap/dump", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"GET /api/sites/{id}/java-inspector/history":                      {http.MethodGet, "/api/sites/missing-site/java-inspector/history", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/java-exec/probe":                            {http.MethodPost, "/api/sites/missing-site/java-exec/probe", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-exec/bytecode":                         {http.MethodPost, "/api/sites/missing-site/java-exec/bytecode", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-exec/snippet/compile":                  {http.MethodPost, "/api/sites/missing-site/java-exec/snippet/compile", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-exec/snippet/run":                      {http.MethodPost, "/api/sites/missing-site/java-exec/snippet/run", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-exec/jna/runtime":                      {http.MethodPost, "/api/sites/missing-site/java-exec/jna/runtime", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-exec/jna/native":                       {http.MethodPost, "/api/sites/missing-site/java-exec/jna/native", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-exec/jar/load":                         {http.MethodPost, "/api/sites/missing-site/java-exec/jar/load", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-exec/jar/inspect":                      {http.MethodPost, "/api/sites/missing-site/java-exec/jar/inspect", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-exec/jar/invoke":                       {http.MethodPost, "/api/sites/missing-site/java-exec/jar/invoke", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-exec/script-plugins/{pluginId}/run":    {http.MethodPost, "/api/sites/missing-site/java-exec/script-plugins/missing-sp/run", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/java-script-plugins":                                   {http.MethodPost, "/api/java-script-plugins", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/java-script-plugins/import":                            {http.MethodPost, "/api/java-script-plugins/import", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"PUT /api/java-script-plugins/{pluginId}":                         {http.MethodPut, "/api/java-script-plugins/missing-sp", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"DELETE /api/java-script-plugins/{pluginId}":                      {http.MethodDelete, "/api/java-script-plugins/missing-sp", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/java-exec/jar/unload":                       {http.MethodPost, "/api/sites/missing-site/java-exec/jar/unload", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-exec/native/probe":                     {http.MethodPost, "/api/sites/missing-site/java-exec/native/probe", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-exec/native/shellcode":                 {http.MethodPost, "/api/sites/missing-site/java-exec/native/shellcode", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-exec/native/pe":                        {http.MethodPost, "/api/sites/missing-site/java-exec/native/pe", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-exec/native/bof":                       {http.MethodPost, "/api/sites/missing-site/java-exec/native/bof", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-exec/instrument/status":                {http.MethodPost, "/api/sites/missing-site/java-exec/instrument/status", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-exec/instrument":                       {http.MethodPost, "/api/sites/missing-site/java-exec/instrument", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-exec/secrets":                          {http.MethodPost, "/api/sites/missing-site/java-exec/secrets", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-exec/redis/read":                       {http.MethodPost, "/api/sites/missing-site/java-exec/redis/read", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/java-exec/redis/exec":                       {http.MethodPost, "/api/sites/missing-site/java-exec/redis/exec", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"GET /api/sites/{id}/java-exec/history":                           {http.MethodGet, "/api/sites/missing-site/java-exec/history", "", "", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/java-exec/artifacts/{artifactId}":            {http.MethodGet, "/api/sites/missing-site/java-exec/artifacts/missing-art", "", "", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/cache/summary":                               {http.MethodGet, "/api/sites/missing-site/cache/summary", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/http-repeater":                              {http.MethodPost, "/api/sites/missing-site/http-repeater", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/http-repeater/preview":                      {http.MethodPost, "/api/sites/missing-site/http-repeater/preview", `{}`, "application/json", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/http-repeater/history":                       {http.MethodGet, "/api/sites/missing-site/http-repeater/history", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/http-repeater/history":                      {http.MethodPost, "/api/sites/missing-site/http-repeater/history", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/http-downloads":                             {http.MethodPost, "/api/sites/missing-site/http-downloads", `{}`, "application/json", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/http-downloads/probe":                       {http.MethodPost, "/api/sites/missing-site/http-downloads/probe", `{}`, "application/json", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/http-downloads/{taskId}/cancel":             {http.MethodPost, "/api/sites/missing-site/http-downloads/missing-task/cancel", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/http-downloads/{taskId}/retry":              {http.MethodPost, "/api/sites/missing-site/http-downloads/missing-task/retry", `{}`, "application/json", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/http-downloads":                              {http.MethodGet, "/api/sites/missing-site/http-downloads", "", "", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/http-downloads/{taskId}":                     {http.MethodGet, "/api/sites/missing-site/http-downloads/missing-task", "", "", http.StatusNotFound, "not_found"},
		"DELETE /api/sites/{id}/http-downloads/{taskId}":                  {http.MethodDelete, "/api/sites/missing-site/http-downloads/missing-task", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/http-downloads/clear":                       {http.MethodPost, "/api/sites/missing-site/http-downloads/clear", `{}`, "application/json", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/snapshots/{runId}":                           {http.MethodGet, "/api/sites/missing-site/snapshots/missing-run", "", "", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/files/list":                                  {http.MethodGet, "/api/sites/missing-site/files/list", "", "", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/files/read":                                  {http.MethodGet, "/api/sites/missing-site/files/read?path=/etc/hosts", "", "", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/files/cache/dirs":                            {http.MethodGet, "/api/sites/missing-site/files/cache/dirs", "", "", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/files/cache/files":                           {http.MethodGet, "/api/sites/missing-site/files/cache/files", "", "", http.StatusNotFound, "not_found"},
		"DELETE /api/sites/{id}/files/cache":                              {http.MethodDelete, "/api/sites/missing-site/files/cache", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/files/write":                                {http.MethodPost, "/api/sites/missing-site/files/write", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/files/upload":                               {http.MethodPost, "/api/sites/missing-site/files/upload", "", "", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/files/download":                              {http.MethodGet, "/api/sites/missing-site/files/download", "", "", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/files/download-to-workspace":                {http.MethodPost, "/api/sites/missing-site/files/download-to-workspace", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/files/delete":                               {http.MethodPost, "/api/sites/missing-site/files/delete", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/files/mkdir":                                {http.MethodPost, "/api/sites/missing-site/files/mkdir", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/files/rename":                               {http.MethodPost, "/api/sites/missing-site/files/rename", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/files/copy":                                 {http.MethodPost, "/api/sites/missing-site/files/copy", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/files/attributes":                           {http.MethodPost, "/api/sites/missing-site/files/attributes", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/files/archive":                              {http.MethodPost, "/api/sites/missing-site/files/archive", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/files/archive/list":                         {http.MethodPost, "/api/sites/missing-site/files/archive/list", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/files/archive/extract":                      {http.MethodPost, "/api/sites/missing-site/files/archive/extract", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"GET /api/sites/{id}/files/transfers":                             {http.MethodGet, "/api/sites/missing-site/files/transfers", "", "", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/files/transfers/{taskId}":                    {http.MethodGet, "/api/sites/missing-site/files/transfers/missing-task", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/files/transfers/upload":                     {http.MethodPost, "/api/sites/missing-site/files/transfers/upload", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/files/transfers/download":                   {http.MethodPost, "/api/sites/missing-site/files/transfers/download", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/files/transfers/{taskId}/cancel":            {http.MethodPost, "/api/sites/missing-site/files/transfers/missing-task/cancel", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/files/transfers/{taskId}/retry":             {http.MethodPost, "/api/sites/missing-site/files/transfers/missing-task/retry", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"DELETE /api/sites/{id}/files/transfers/{taskId}":                 {http.MethodDelete, "/api/sites/missing-site/files/transfers/missing-task", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/files/transfers/clear":                      {http.MethodPost, "/api/sites/missing-site/files/transfers/clear", "", "", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/files/transfers/{taskId}/artifact":           {http.MethodGet, "/api/sites/missing-site/files/transfers/missing-task/artifact", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/files/transfers/{taskId}/save-desktop":      {http.MethodPost, "/api/sites/missing-site/files/transfers/missing-task/save-desktop", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/cmd/exec":                                   {http.MethodPost, "/api/sites/missing-site/cmd/exec", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"GET /api/sites/{id}/cmd/history":                                 {http.MethodGet, "/api/sites/missing-site/cmd/history", "", "", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/terminal/pty":                                {http.MethodGet, "/api/sites/missing-site/terminal/pty?cols=bad", "", "", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/terminal/pty/{ptyId}/resize":                {http.MethodPost, "/api/sites/missing-site/terminal/pty/missing-pty/resize", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"DELETE /api/sites/{id}/terminal/pty/{ptyId}":                     {http.MethodDelete, "/api/sites/missing-site/terminal/pty/missing-pty", "", "", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/privilege":                                   {http.MethodGet, "/api/sites/missing-site/privilege", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/privilege/elevate":                          {http.MethodPost, "/api/sites/missing-site/privilege/elevate", `{}`, "application/json", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/privilege/unelevate":                        {http.MethodPost, "/api/sites/missing-site/privilege/unelevate", "", "", http.StatusNotFound, "not_found"},
		"PUT /api/sites/{id}/privilege/preferences":                       {http.MethodPut, "/api/sites/missing-site/privilege/preferences", `{}`, "application/json", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/plugins":                                     {http.MethodGet, "/api/sites/missing-site/plugins", "", "", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/plugins/cache":                               {http.MethodGet, "/api/sites/missing-site/plugins/cache", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/plugins/load":                               {http.MethodPost, "/api/sites/missing-site/plugins/load", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"GET /api/sites/{id}/logs/tail":                                   {http.MethodGet, "/api/sites/missing-site/logs/tail", "", "", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/plugins/unload":                             {http.MethodPost, "/api/sites/missing-site/plugins/unload", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/plugins/exec":                               {http.MethodPost, "/api/sites/missing-site/plugins/exec", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"GET /api/sites/{id}/database/connections":                        {http.MethodGet, "/api/sites/missing-site/database/connections", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/database/connections":                       {http.MethodPost, "/api/sites/missing-site/database/connections", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"GET /api/sites/{id}/database/connections/{connId}":               {http.MethodGet, "/api/sites/missing-site/database/connections/missing-conn", "", "", http.StatusNotFound, "not_found"},
		"PUT /api/sites/{id}/database/connections/{connId}":               {http.MethodPut, "/api/sites/missing-site/database/connections/missing-conn", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"DELETE /api/sites/{id}/database/connections/{connId}":            {http.MethodDelete, "/api/sites/missing-site/database/connections/missing-conn", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/database/connections/{connId}/test":         {http.MethodPost, "/api/sites/missing-site/database/connections/missing-conn/test", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/database/connections/{connId}/open":         {http.MethodPost, "/api/sites/missing-site/database/connections/missing-conn/open", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/database/connections/{connId}/close":        {http.MethodPost, "/api/sites/missing-site/database/connections/missing-conn/close", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/database/connections/{connId}/catalog":      {http.MethodPost, "/api/sites/missing-site/database/connections/missing-conn/catalog", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"GET /api/sites/{id}/database/engines":                            {http.MethodGet, "/api/sites/missing-site/database/engines", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/database/connections/{connId}/query":        {http.MethodPost, "/api/sites/missing-site/database/connections/missing-conn/query", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/database/connections/{connId}/execute":      {http.MethodPost, "/api/sites/missing-site/database/connections/missing-conn/execute", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/database/connections/{connId}/fetch":        {http.MethodPost, "/api/sites/missing-site/database/connections/missing-conn/fetch", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/database/connections/{connId}/cursor/close": {http.MethodPost, "/api/sites/missing-site/database/connections/missing-conn/cursor/close", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/database/connections/{connId}/cancel":       {http.MethodPost, "/api/sites/missing-site/database/connections/missing-conn/cancel", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/database/connections/{connId}/mutate":       {http.MethodPost, "/api/sites/missing-site/database/connections/missing-conn/mutate", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/database/connections/{connId}/transaction":  {http.MethodPost, "/api/sites/missing-site/database/connections/missing-conn/transaction", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/database/drivers/inspect":                   {http.MethodPost, "/api/sites/missing-site/database/drivers/inspect", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"POST /api/sites/{id}/database/inspect-site":                      {http.MethodPost, "/api/sites/missing-site/database/inspect-site", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"GET /api/sites/{id}/database/history":                            {http.MethodGet, "/api/sites/missing-site/database/history", "", "", http.StatusNotFound, "not_found"},
		"DELETE /api/sites/{id}/database/history/{entryId}":               {http.MethodDelete, "/api/sites/missing-site/database/history/missing-entry", "", "", http.StatusNotFound, "not_found"},
		"DELETE /api/sites/{id}/database/history":                         {http.MethodDelete, "/api/sites/missing-site/database/history", `{"confirm":true}`, "application/json", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/database/saved-queries":                      {http.MethodGet, "/api/sites/missing-site/database/saved-queries", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/database/saved-queries":                     {http.MethodPost, "/api/sites/missing-site/database/saved-queries", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"PUT /api/sites/{id}/database/saved-queries/{queryId}":            {http.MethodPut, "/api/sites/missing-site/database/saved-queries/missing-q", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"DELETE /api/sites/{id}/database/saved-queries/{queryId}":         {http.MethodDelete, "/api/sites/missing-site/database/saved-queries/missing-q", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/database/exports":                           {http.MethodPost, "/api/sites/missing-site/database/exports", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"GET /api/sites/{id}/database/exports":                            {http.MethodGet, "/api/sites/missing-site/database/exports", "", "", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/database/exports/{jobId}":                    {http.MethodGet, "/api/sites/missing-site/database/exports/missing-job", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/database/exports/{jobId}/cancel":            {http.MethodPost, "/api/sites/missing-site/database/exports/missing-job/cancel", "", "", http.StatusNotFound, "not_found"},
		"GET /api/sites/{id}/database/exports/{jobId}/artifact":           {http.MethodGet, "/api/sites/missing-site/database/exports/missing-job/artifact", "", "", http.StatusNotFound, "not_found"},
		"POST /api/sites/{id}/database/exports/{jobId}/save-desktop":      {http.MethodPost, "/api/sites/missing-site/database/exports/missing-job/save-desktop", "", "", http.StatusNotFound, "not_found"},
		"DELETE /api/sites/{id}/database/exports/{jobId}":                 {http.MethodDelete, "/api/sites/missing-site/database/exports/missing-job", "", "", http.StatusNotFound, "not_found"},
		"PUT /api/tunnel/settings":                                        {http.MethodPut, "/api/tunnel/settings", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"GET /api/sites/{id}/tunnel-policy":                               {http.MethodGet, "/api/sites/missing-site/tunnel-policy", "", "", http.StatusNotFound, "not_found"},
		"PUT /api/sites/{id}/tunnel-policy":                               {http.MethodPut, "/api/sites/missing-site/tunnel-policy", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"DELETE /api/sites/{id}/tunnel-policy":                            {http.MethodDelete, "/api/sites/missing-site/tunnel-policy", "", "", http.StatusNotFound, "not_found"},
		"POST /api/tunnel-proxies":                                        {http.MethodPost, "/api/tunnel-proxies", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"PUT /api/tunnel-proxies/{id}":                                    {http.MethodPut, "/api/tunnel-proxies/missing-proxy", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"DELETE /api/tunnel-proxies/{id}":                                 {http.MethodDelete, "/api/tunnel-proxies/missing-proxy", "", "", http.StatusNotFound, "not_found"},
		"POST /api/tunnel-proxies/{id}/start":                             {http.MethodPost, "/api/tunnel-proxies/missing-proxy/start", "", "", http.StatusNotFound, "not_found"},
		"POST /api/tunnel-proxies/{id}/stop":                              {http.MethodPost, "/api/tunnel-proxies/missing-proxy/stop", "", "", http.StatusNotFound, "not_found"},
		"POST /api/reverse-tunnels":                                       {http.MethodPost, "/api/reverse-tunnels", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"DELETE /api/reverse-tunnels/{id}":                                {http.MethodDelete, "/api/reverse-tunnels/missing-rtun", "", "", http.StatusNotFound, "not_found"},
		"POST /api/reverse-tunnels/{id}/start":                            {http.MethodPost, "/api/reverse-tunnels/missing-rtun/start", "", "", http.StatusNotFound, "not_found"},
		"POST /api/reverse-tunnels/{id}/stop":                             {http.MethodPost, "/api/reverse-tunnels/missing-rtun/stop", "", "", http.StatusNotFound, "not_found"},
		"POST /api/mcp/start":                                             {http.MethodPost, "/api/mcp/start", `{"address":"0.0.0.0:18765"}`, "application/json", http.StatusBadRequest, "mcp_start_failed"},
		"PUT /api/mcp/settings":                                           {http.MethodPut, "/api/mcp/settings", `{"listen_addr":"0.0.0.0:18765"}`, "application/json", http.StatusBadRequest, "invalid_input"},
		"PATCH /api/mcp/key":                                              {http.MethodPatch, "/api/mcp/key", `{"status":"disabled"}`, "application/json", http.StatusPreconditionFailed, "mcp_key_not_configured"},
		"POST /api/mcp/tokens":                                            {http.MethodPost, "/api/mcp/tokens", `{`, "application/json", http.StatusBadRequest, "invalid_input"},
		"PATCH /api/mcp/tokens/{tokenId}":                                 {http.MethodPatch, "/api/mcp/tokens/missing-tok", `{"status":"disabled"}`, "application/json", http.StatusNotFound, "not_found"},
		"POST /api/mcp/tokens/{tokenId}/rotate":                           {http.MethodPost, "/api/mcp/tokens/missing-tok/rotate", "", "", http.StatusNotFound, "not_found"},
		"DELETE /api/mcp/tokens/{tokenId}":                                {http.MethodDelete, "/api/mcp/tokens/missing-tok", "", "", http.StatusNotFound, "not_found"},
		"PUT /api/mcp/permissions/{siteId}":                               {http.MethodPut, "/api/mcp/permissions/missing-site", `{"scopes":["file:read"]}`, "application/json", http.StatusNotFound, "not_found"},
		"DELETE /api/mcp/permissions/{siteId}":                            {http.MethodDelete, "/api/mcp/permissions/missing-site", "", "", http.StatusNotFound, "not_found"},
	}

	// Parameterless read-only/idempotent endpoints without error-triggering input parameters.
	exemptFromErrorProbe := map[string]bool{
		"GET /api/workspace":               true,
		"GET /api/opsec":                   true,
		"GET /api/windows":                 true,
		"POST /api/windows/main":           true,
		"GET /api/groups":                  true,
		"GET /api/traffic-profiles":        true,
		"GET /api/relay-pipelines":         true,
		"GET /api/javagen/status":          true,
		"GET /api/dotnetgen/catalog":       true,
		"GET /api/updates/status":          true,
		"GET /api/sites":                   true,
		"GET /api/database/engines":        true,
		"GET /api/portscan/catalog":        true,
		"GET /api/portscan/presets":        true,
		"GET /api/java-script-plugins":     true,
		"POST /api/portscan/presets/reset": true,
		"GET /api/sites/{id}/snapshots":    true,
		"GET /api/sites/{id}/runs":         true,
		"GET /api/tunnel/settings":         true,
		"GET /api/tunnel-proxies":          true,
		"GET /api/tunnel/metrics":          true,
		"GET /api/reverse-tunnels":         true,
		"GET /api/mcp/status":              true,
		"GET /api/mcp/settings":            true,
		"POST /api/mcp/stop":               true,
		"GET /api/mcp/key":                 true,
		"POST /api/mcp/key/rotate":         true,
		"GET /api/mcp/tokens":              true,
		"GET /api/mcp/permissions":         true,
	}

	for _, rt := range srv.Routes() {
		pat := rt.Pattern()
		probe, ok := probes[pat]
		if !ok {
			if !exemptFromErrorProbe[pat] {
				t.Errorf("route %s has neither an error-code probe nor an explicit exemption", pat)
			}
			continue
		}
		rec := send(probe.method, probe.path, []byte(probe.body), probe.contentType)
		if rec.Code != probe.wantStatus {
			t.Errorf("%s error probe: status = %d, want %d (body=%s)", pat, rec.Code, probe.wantStatus, rec.Body.String())
			continue
		}
		errBody := decodeAPIError(t, rec)
		if errBody.ErrorCode != probe.wantCode {
			t.Errorf("%s error probe: error_code = %q, want %q", pat, errBody.ErrorCode, probe.wantCode)
		}
	}

	// Unknown /api/* routes must also return structured JSON 404 not_found.
	rec := send(http.MethodGet, "/api/unknown-contract-route", nil, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown api route status = %d, want 404", rec.Code)
	}
	if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "not_found" {
		t.Fatalf("unknown api route error_code = %q, want not_found", errBody.ErrorCode)
	}
}

func TestAllAuditedAPIRoutesRecordActivity(t *testing.T) {
	ctx := context.Background()
	srv, svc, sessionToken := newTestServer(t)
	h := srv.Handler()

	send := func(method, path string, body []byte, contentType string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, bytes.NewReader(body))
		req.Header.Set("X-NoOne-Token", sessionToken)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	snapshotActivityIDs := func() map[string]struct{} {
		items, err := svc.ListActivityFiltered(ctx, store.ActivityFilter{Limit: 500})
		if err != nil {
			t.Fatalf("ListActivityFiltered: %v", err)
		}
		ids := make(map[string]struct{}, len(items))
		for _, item := range items {
			ids[item.ID] = struct{}{}
		}
		return ids
	}

	newActivityActions := func(beforeIDs map[string]struct{}) []string {
		items, err := svc.ListActivityFiltered(ctx, store.ActivityFilter{Limit: 500})
		if err != nil {
			t.Fatalf("ListActivityFiltered: %v", err)
		}
		out := make([]string, 0, 4)
		for _, item := range items {
			if _, seen := beforeIDs[item.ID]; !seen {
				out = append(out, item.Action)
			}
		}
		return out
	}

	waitHTTPDownloadSettled := func(site, taskID string) {
		if site == "" || taskID == "" {
			return
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			st, err := svc.GetHTTPDownload(ctx, site, taskID)
			if err != nil || httpdownload.IsTerminalStatus(st.Status) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	var (
		groupID         string
		profileID       string
		relayPipelineID string
		siteID          string
		shareLink       string
		dbConnID        string
		dbSavedQID      string
		dbExportID      = "missing-export-job"
		cidrTaskID      string
		httpDlTaskID    string
		historyEntryID  string
		tunnelProxyID   string
		reverseTunnelID string
		mcpTokenID      string
	)
	tunnelOutlet, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "AuditTunnelOutlet",
		Runtime:  "nodejs",
		Endpoint: "http://127.0.0.1:19877/outlet",
	})
	if err != nil {
		t.Fatalf("CreateSite tunnelOutlet: %v", err)
	}
	shareFixture, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "AuditShareFixture",
		Runtime:  "php",
		Endpoint: "http://127.0.0.1:19876/share.php",
	})
	if err != nil {
		t.Fatalf("CreateSite shareFixture: %v", err)
	}

	makeUploadBody := func() ([]byte, string) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("path", "/tmp/audit.txt")
		fw, err := mw.CreateFormFile("file", "audit.txt")
		if err != nil {
			t.Fatalf("create form file: %v", err)
		}
		_, _ = fw.Write([]byte("audit-payload"))
		_ = mw.Close()
		return buf.Bytes(), mw.FormDataContentType()
	}

	validProfileJSON := func(name string) []byte {
		p := traffic.TrafficProfile{
			Name:        name,
			Description: "Audit contract profile",
			Request: traffic.RequestSpec{
				Method:      http.MethodPost,
				ContentType: "application/json",
				Carrier:     traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: `{"payload":"{{payload}}"}`},
				Encoding:    traffic.EncodingBase64URL,
			},
			Response: traffic.ResponseSpec{
				StatusCode:  http.StatusOK,
				ContentType: "application/json",
				Carrier:     traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: `{"ok":true,"payload":"{{payload}}"}`},
				Encoding:    traffic.EncodingBase64URL,
			},
		}
		b, _ := json.Marshal(p)
		return b
	}

	probes := map[string]func(){
		"POST /api/workspace/export": func() {
			rec := send(http.MethodPost, "/api/workspace/export", []byte(`{}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("POST /api/workspace/export status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"GET /api/activity/export": func() {
			rec := send(http.MethodGet, "/api/activity/export?format=json", nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("GET /api/activity/export status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/groups": func() {
			rec := send(http.MethodPost, "/api/groups", []byte(`{"name":"AuditGroup"}`), "application/json")
			if rec.Code != http.StatusCreated {
				t.Fatalf("POST /api/groups status = %d: %s", rec.Code, rec.Body.String())
			}
			var resp struct {
				Group struct {
					ID string `json:"id"`
				} `json:"group"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			groupID = resp.Group.ID
		},
		"PATCH /api/groups/{id}": func() {
			rec := send(http.MethodPatch, "/api/groups/"+groupID, []byte(`{"name":"AuditGroupRenamed"}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("PATCH /api/groups/{id} status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"DELETE /api/groups/{id}": func() {
			rec := send(http.MethodDelete, "/api/groups/"+groupID, nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("DELETE /api/groups/{id} status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/traffic-profiles": func() {
			rec := send(http.MethodPost, "/api/traffic-profiles", validProfileJSON("Audit Profile"), "application/json")
			if rec.Code != http.StatusCreated {
				t.Fatalf("POST /api/traffic-profiles status = %d: %s", rec.Code, rec.Body.String())
			}
			var resp struct {
				TrafficProfile struct {
					ID string `json:"id"`
				} `json:"traffic_profile"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			profileID = resp.TrafficProfile.ID
		},
		"PATCH /api/traffic-profiles/{id}": func() {
			rec := send(http.MethodPatch, "/api/traffic-profiles/"+profileID, validProfileJSON("Audit Profile Updated"), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("PATCH /api/traffic-profiles/{id} status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"PATCH /api/traffic-profiles/{id}/password": func() {
			rec := send(http.MethodPatch, "/api/traffic-profiles/"+profileID+"/password", []byte(`{"password":"audit-pass-123"}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("PATCH /api/traffic-profiles/{id}/password status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"DELETE /api/traffic-profiles/{id}": func() {
			rec := send(http.MethodDelete, "/api/traffic-profiles/"+profileID, nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("DELETE /api/traffic-profiles/{id} status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/relay-pipelines": func() {
			rec := send(http.MethodPost, "/api/relay-pipelines", []byte(`{"name":"Audit Relay","concurrency":"serial"}`), "application/json")
			if rec.Code != http.StatusCreated {
				t.Fatalf("POST /api/relay-pipelines status = %d: %s", rec.Code, rec.Body.String())
			}
			var resp struct {
				RelayPipeline struct {
					ID string `json:"id"`
				} `json:"relay_pipeline"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			relayPipelineID = resp.RelayPipeline.ID
		},
		"PUT /api/relay-pipelines/{id}": func() {
			rec := send(http.MethodPut, "/api/relay-pipelines/"+relayPipelineID, []byte(`{"name":"Audit Relay Updated","concurrency":"independent"}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT /api/relay-pipelines/{id} status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/relay-pipelines/import": func() {
			rec := send(http.MethodPost, "/api/relay-pipelines/import", []byte(`{"name":"Audit Relay Imported","concurrency":"serial"}`), "application/json")
			if rec.Code != http.StatusCreated {
				t.Fatalf("POST /api/relay-pipelines/import status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"DELETE /api/relay-pipelines/{id}": func() {
			rec := send(http.MethodDelete, "/api/relay-pipelines/"+relayPipelineID, nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("DELETE /api/relay-pipelines/{id} status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/sites": func() {
			rec := send(http.MethodPost, "/api/sites", []byte(`{"name":"AuditSite","runtime":"php"}`), "application/json")
			if rec.Code != http.StatusCreated {
				t.Fatalf("POST /api/sites status = %d: %s", rec.Code, rec.Body.String())
			}
			var resp struct {
				Site struct {
					ID string `json:"id"`
				} `json:"site"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			siteID = resp.Site.ID
		},
		"POST /api/sites/share-links": func() {
			rec := send(http.MethodPost, "/api/sites/share-links", []byte(`{"site_ids":["`+shareFixture.ID+`"]}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("POST /api/sites/share-links status = %d: %s", rec.Code, rec.Body.String())
			}
			var resp struct {
				Links []string `json:"links"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			if len(resp.Links) == 0 {
				t.Fatalf("POST /api/sites/share-links returned empty links: %s", rec.Body.String())
			}
			shareLink = resp.Links[0]
		},
		"POST /api/sites/share-links/import": func() {
			body, _ := json.Marshal(map[string]any{
				"links":           []string{shareLink},
				"conflict_policy": "skip_existing",
			})
			rec := send(http.MethodPost, "/api/sites/share-links/import", body, "application/json")
			if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
				t.Fatalf("POST /api/sites/share-links/import status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"PATCH /api/sites/{id}": func() {
			rec := send(http.MethodPatch, "/api/sites/"+siteID, []byte(`{"name":"AuditSiteUpdated"}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("PATCH /api/sites/{id} status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/sites/{id}/archive": func() {
			rec := send(http.MethodPost, "/api/sites/"+siteID+"/archive", nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("POST /api/sites/{id}/archive status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/sites/{id}/unarchive": func() {
			rec := send(http.MethodPost, "/api/sites/"+siteID+"/unarchive", nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("POST /api/sites/{id}/unarchive status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/sites/{id}/confirm-credential": func() {
			rec := send(http.MethodPost, "/api/sites/"+siteID+"/confirm-credential", nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("POST /api/sites/{id}/confirm-credential status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/sites/{id}/script": func() {
			rec := send(http.MethodPost, "/api/sites/"+siteID+"/script", []byte(`{}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("POST /api/sites/{id}/script status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/sites/{id}/deployment/confirm": func() {
			rec := send(http.MethodPost, "/api/sites/"+siteID+"/deployment/confirm", []byte(`{"traffic_profile_hash":""}`), "application/json")
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("POST /api/sites/{id}/deployment/confirm status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/sites/{id}/rotate-key": func() {
			rec := send(http.MethodPost, "/api/sites/"+siteID+"/rotate-key", []byte(`{}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("POST /api/sites/{id}/rotate-key status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/sites/{id}/connect": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/connect", nil, "")
		},
		"POST /api/sites/{id}/check": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/check", nil, "")
		},
		"POST /api/sites/{id}/transport/upgrade": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/transport/upgrade", []byte(`{}`), "application/json")
		},
		"POST /api/sites/{id}/transport/downgrade": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/transport/downgrade", []byte(`{}`), "application/json")
		},
		"POST /api/sites/{id}/collect": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/collect", []byte(`{}`), "application/json")
		},
		"GET /api/sites/{id}/files/list": func() {
			_ = send(http.MethodGet, "/api/sites/"+siteID+"/files/list?path=/tmp", nil, "")
		},
		"GET /api/sites/{id}/files/read": func() {
			_ = send(http.MethodGet, "/api/sites/"+siteID+"/files/read?path=/tmp/a.txt", nil, "")
		},
		"POST /api/sites/{id}/files/write": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/files/write", []byte(`{"path":"/tmp/a.txt","content":"hi"}`), "application/json")
		},
		"POST /api/sites/{id}/files/upload": func() {
			body, ct := makeUploadBody()
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/files/upload", body, ct)
		},
		"GET /api/sites/{id}/files/download": func() {
			_ = send(http.MethodGet, "/api/sites/"+siteID+"/files/download?path=/tmp/a.txt", nil, "")
		},
		"POST /api/sites/{id}/files/download-to-workspace": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/files/download-to-workspace", []byte(`{"path":"/tmp/a.txt"}`), "application/json")
		},
		"POST /api/sites/{id}/files/delete": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/files/delete", []byte(`{"path":"/tmp/a.txt"}`), "application/json")
		},
		"POST /api/sites/{id}/files/mkdir": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/files/mkdir", []byte(`{"path":"/tmp/dir"}`), "application/json")
		},
		"POST /api/sites/{id}/files/rename": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/files/rename", []byte(`{"path":"/tmp/a.txt","new_path":"/tmp/b.txt"}`), "application/json")
		},
		"POST /api/sites/{id}/files/copy": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/files/copy", []byte(`{"path":"/tmp/a.txt","new_path":"/tmp/c.txt"}`), "application/json")
		},
		"POST /api/sites/{id}/files/attributes": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/files/attributes", []byte(`{"path":"/tmp/a.txt","mode":420}`), "application/json")
		},
		"POST /api/sites/{id}/files/archive": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/files/archive", []byte(`{"paths":["/tmp/a.txt"],"output":"/tmp/a.zip"}`), "application/json")
		},
		"POST /api/sites/{id}/files/archive/list": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/files/archive/list", []byte(`{"archive":"/tmp/a.zip"}`), "application/json")
		},
		"POST /api/sites/{id}/files/archive/extract": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/files/archive/extract", []byte(`{"archive":"/tmp/a.zip","output":"/tmp/out"}`), "application/json")
		},
		"POST /api/sites/{id}/files/transfers/upload": func() {
			body, ct := makeUploadBody()
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/files/transfers/upload", body, ct)
		},
		"POST /api/sites/{id}/files/transfers/download": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/files/transfers/download", []byte(`{"path":"/tmp/a.txt","destination":"workspace"}`), "application/json")
		},
		"POST /api/sites/{id}/files/transfers/{taskId}/cancel": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/files/transfers/missing-task/cancel", nil, "")
		},
		"POST /api/sites/{id}/files/transfers/{taskId}/retry": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/files/transfers/missing-task/retry", []byte(`{}`), "application/json")
		},
		"POST /api/sites/{id}/cmd/exec": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/cmd/exec", []byte(`{"command":"id"}`), "application/json")
		},
		"GET /api/sites/{id}/terminal/pty": func() {
			_ = send(http.MethodGet, "/api/sites/"+siteID+"/terminal/pty", nil, "")
		},
		"POST /api/sites/{id}/terminal/pty/{ptyId}/resize": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/terminal/pty/missing-pty/resize", []byte(`{"cols":80,"rows":24}`), "application/json")
		},
		"DELETE /api/sites/{id}/terminal/pty/{ptyId}": func() {
			_ = send(http.MethodDelete, "/api/sites/"+siteID+"/terminal/pty/missing-pty", nil, "")
		},
		"GET /api/sites/{id}/privilege": func() {
			_ = send(http.MethodGet, "/api/sites/"+siteID+"/privilege", nil, "")
		},
		"POST /api/sites/{id}/privilege/elevate": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/privilege/elevate", []byte(`{}`), "application/json")
		},
		"POST /api/sites/{id}/privilege/unelevate": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/privilege/unelevate", nil, "")
		},
		"PUT /api/sites/{id}/privilege/preferences": func() {
			_ = send(http.MethodPut, "/api/sites/"+siteID+"/privilege/preferences", []byte(`{"command_identity":"original","selected_chains":[],"allow_file_drop":false}`), "application/json")
		},
		"POST /api/sites/{id}/portscan": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/portscan", []byte(`{"ip":"127.0.0.1","ports":[22,80]}`), "application/json")
		},
		"POST /api/sites/{id}/portscan/cidr": func() {
			rec := send(http.MethodPost, "/api/sites/"+siteID+"/portscan/cidr", []byte(`{"cidr":"127.0.0.1/32","ports":[1],"timeout_ms":20,"concurrency":1}`), "application/json")
			if rec.Code != http.StatusAccepted {
				t.Fatalf("POST /api/sites/{id}/portscan/cidr status = %d: %s", rec.Code, rec.Body.String())
			}
			var resp struct {
				Task struct {
					ID string `json:"id"`
				} `json:"task"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			cidrTaskID = resp.Task.ID
		},
		"POST /api/sites/{id}/portscan/cidr/{taskId}/cancel": func() {
			rec := send(http.MethodPost, "/api/sites/"+siteID+"/portscan/cidr/"+cidrTaskID+"/cancel", nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("POST /api/sites/{id}/portscan/cidr/{taskId}/cancel status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"GET /api/sites/{id}/portscan/history/export": func() {
			rec := send(http.MethodGet, "/api/sites/"+siteID+"/portscan/history/export?format=json", nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("GET /api/sites/{id}/portscan/history/export status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"GET /api/sites/{id}/portscan/history/{entryId}/export": func() {
			if historyEntryID == "" {
				listRec := send(http.MethodGet, "/api/sites/"+siteID+"/portscan/history?limit=1", nil, "")
				var listResp struct {
					Entries []struct {
						ID string `json:"id"`
					} `json:"entries"`
				}
				_ = json.Unmarshal(listRec.Body.Bytes(), &listResp)
				if len(listResp.Entries) > 0 {
					historyEntryID = listResp.Entries[0].ID
				}
			}
			rec := send(http.MethodGet, "/api/sites/"+siteID+"/portscan/history/"+historyEntryID+"/export?format=csv", nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("GET /api/sites/{id}/portscan/history/{entryId}/export status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/sites/{id}/recon/dns-bulk": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/recon/dns-bulk", []byte(`{"names":["example.com"],"timeout_ms":100}`), "application/json")
		},
		"POST /api/sites/{id}/recon/dns-query": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/recon/dns-query", []byte(`{"name":"example.com","timeout_ms":100}`), "application/json")
		},
		"POST /api/sites/{id}/recon/tcp-probe": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/recon/tcp-probe", []byte(`{"host":"127.0.0.1","port":80,"timeout_ms":100}`), "application/json")
		},
		"POST /api/sites/{id}/recon/icmp-probe": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/recon/icmp-probe", []byte(`{"host":"127.0.0.1","timeout_ms":100}`), "application/json")
		},
		"POST /api/sites/{id}/recon/udp-probe": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/recon/udp-probe", []byte(`{"host":"127.0.0.1","port":53,"timeout_ms":100}`), "application/json")
		},
		"POST /api/sites/{id}/recon/smb-probe": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/recon/smb-probe", []byte(`{"host":"127.0.0.1","port":445,"timeout_ms":100}`), "application/json")
		},
		"POST /api/sites/{id}/recon/netbios-probe": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/recon/netbios-probe", []byte(`{"host":"127.0.0.1","port":137,"timeout_ms":100}`), "application/json")
		},
		"POST /api/sites/{id}/recon/oxid-probe": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/recon/oxid-probe", []byte(`{"host":"127.0.0.1","port":135,"timeout_ms":100}`), "application/json")
		},
		"POST /api/sites/{id}/recon/ms17-probe": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/recon/ms17-probe", []byte(`{"host":"127.0.0.1","port":445,"timeout_ms":100}`), "application/json")
		},
		"POST /api/portscan/presets": func() {
			rec := send(http.MethodPost, "/api/portscan/presets", []byte(`{"name":"Audit Preset","risk_level":"high","ports":[8443]}`), "application/json")
			if rec.Code != http.StatusCreated {
				t.Fatalf("POST /api/portscan/presets status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"PATCH /api/portscan/presets/{id}": func() {
			_ = send(http.MethodPatch, "/api/portscan/presets/database", []byte(`{"name":"Database Updated","risk_level":"critical","ports":[3306,6379]}`), "application/json")
		},
		"DELETE /api/portscan/presets/{id}": func() {
			_ = send(http.MethodDelete, "/api/portscan/presets/missing-preset", nil, "")
		},
		"POST /api/portscan/presets/reset": func() {
			rec := send(http.MethodPost, "/api/portscan/presets/reset", nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("POST /api/portscan/presets/reset status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/sites/{id}/procnet": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/procnet", []byte(`{"mode":"all"}`), "application/json")
		},
		"POST /api/sites/{id}/java-container": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-container", []byte(`{}`), "application/json")
		},
		"POST /api/sites/{id}/java-container/remove": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-container/remove", []byte(`{"type":"filter","context_path":"/","name":"probe"}`), "application/json")
		},
		"POST /api/sites/{id}/linux-audit": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/linux-audit", []byte(`{}`), "application/json")
		},
		"POST /api/sites/{id}/dotnet-container": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/dotnet-container", []byte(`{}`), "application/json")
		},
		"POST /api/sites/{id}/dotnet-container/remove": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/dotnet-container/remove", []byte(`{"type":"mvc_route","application_path":"/","route_pattern":"/api/probe"}`), "application/json")
		},
		"POST /api/sites/{id}/dotnet-native/probe": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/dotnet-native/probe", []byte(`{}`), "application/json")
		},
		"POST /api/sites/{id}/dotnet-native/shellcode": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/dotnet-native/shellcode", []byte(`{"payload_hex":"90","declared_os":"linux","declared_arch":"x86_64","declared_bits":"64"}`), "application/json")
		},
		"POST /api/sites/{id}/dotnet-native/pe": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/dotnet-native/pe", []byte(`{"payload_path":"/tmp/missing.exe"}`), "application/json")
		},
		"POST /api/sites/{id}/dotnet-exec/assembly/inspect": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/dotnet-exec/assembly/inspect", []byte(`{"action":"list_handles"}`), "application/json")
		},
		"POST /api/sites/{id}/dotnet-exec/assembly/invoke": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/dotnet-exec/assembly/invoke", []byte(`{"action":"invoke","asm_id":"missing"}`), "application/json")
		},
		"POST /api/sites/{id}/dotnet-exec/snippet/compile": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/dotnet-exec/snippet/compile", []byte(`{"mode":"body","body":"return 1;"}`), "application/json")
		},
		"POST /api/sites/{id}/dotnet-exec/snippet/run": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/dotnet-exec/snippet/run", []byte(`{"mode":"body","body":"return 1;"}`), "application/json")
		},
		"POST /api/sites/{id}/dotnet-exec/compiler/status": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/dotnet-exec/compiler/status", []byte(`{"action":"status"}`), "application/json")
		},
		"POST /api/sites/{id}/dotnet-exec/compiler/install": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/dotnet-exec/compiler/install", []byte(`{"action":"install"}`), "application/json")
		},
		"POST /api/sites/{id}/dotnet-exec/interop/inspect": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/dotnet-exec/interop/inspect", []byte(`{"action":"status"}`), "application/json")
		},
		"POST /api/sites/{id}/dotnet-exec/interop/runtime": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/dotnet-exec/interop/runtime", []byte(`{"action":"status"}`), "application/json")
		},
		"POST /api/sites/{id}/dotnet-exec/interop/native": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/dotnet-exec/interop/native", []byte(`{"action":"list_handles"}`), "application/json")
		},
		"POST /api/sites/{id}/dotnet-exec/bundle/load": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/dotnet-exec/bundle/load", []byte(`{"mode":"disk","path":"/tmp/missing.zip"}`), "application/json")
		},
		"POST /api/sites/{id}/dotnet-exec/bundle/inspect": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/dotnet-exec/bundle/inspect", []byte(`{"action":"list_bundles"}`), "application/json")
		},
		"POST /api/sites/{id}/dotnet-exec/bundle/invoke": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/dotnet-exec/bundle/invoke", []byte(`{"action":"invoke","bundle_id":"bnd_missing"}`), "application/json")
		},
		"POST /api/sites/{id}/dotnet-exec/bundle/unload": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/dotnet-exec/bundle/unload", []byte(`{"bundle_id":"bnd_missing"}`), "application/json")
		},
		"POST /api/sites/{id}/java-inspector/probe": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-inspector/probe", []byte(`{}`), "application/json")
		},
		"POST /api/sites/{id}/java-inspector/threads": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-inspector/threads", []byte(`{"action":"list"}`), "application/json")
		},
		"POST /api/sites/{id}/java-inspector/threads/interrupt": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-inspector/threads/interrupt", []byte(`{"thread_id":999999}`), "application/json")
		},
		"POST /api/sites/{id}/java-inspector/objects": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-inspector/objects", []byte(`{"action":"roots"}`), "application/json")
		},
		"POST /api/sites/{id}/java-inspector/classes": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-inspector/classes", []byte(`{"action":"search","pattern":"java.lang.String"}`), "application/json")
		},
		"POST /api/sites/{id}/java-inspector/classloaders": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-inspector/classloaders", []byte(`{}`), "application/json")
		},
		"POST /api/sites/{id}/java-inspector/heap/info": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-inspector/heap/info", []byte(`{}`), "application/json")
		},
		"POST /api/sites/{id}/java-inspector/heap/histogram": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-inspector/heap/histogram", []byte(`{"top":10}`), "application/json")
		},
		"POST /api/sites/{id}/java-inspector/heap/dump": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-inspector/heap/dump", []byte(`{}`), "application/json")
		},
		"POST /api/sites/{id}/java-exec/probe": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/probe", []byte(`{}`), "application/json")
		},
		"POST /api/sites/{id}/java-exec/bytecode": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/bytecode", []byte(`{"class_bytes_b64":"yv66vg==","method":"run"}`), "application/json")
		},
		"POST /api/sites/{id}/java-exec/snippet/compile": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/snippet/compile", []byte(`{"template":"body","body":"return \"ok\";"}`), "application/json")
		},
		"POST /api/sites/{id}/java-exec/snippet/run": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/snippet/run", []byte(`{"template":"body","body":"return \"ok\";"}`), "application/json")
		},
		"POST /api/java-script-plugins": func() {
			rec := send(http.MethodPost, "/api/java-script-plugins", []byte(`{"id":"audit_sp_1","name":"Audit Script Plugin","source":"return \"ok\";"}`), "application/json")
			if rec.Code != http.StatusCreated {
				t.Fatalf("POST /api/java-script-plugins status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/java-script-plugins/import": func() {
			rec := send(http.MethodPost, "/api/java-script-plugins/import", []byte(`{"plugins":[{"id":"audit_sp_imp","name":"Imported Audit Plugin","source":"return \"ok\";"}]}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("POST /api/java-script-plugins/import status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"PUT /api/java-script-plugins/{pluginId}": func() {
			rec := send(http.MethodPut, "/api/java-script-plugins/audit_sp_1", []byte(`{"name":"Audit Script Plugin Updated","source":"return \"ok2\";"}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT /api/java-script-plugins/{pluginId} status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/sites/{id}/java-exec/script-plugins/{pluginId}/run": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/script-plugins/audit_sp_1/run", []byte(`{}`), "application/json")
		},
		"DELETE /api/java-script-plugins/{pluginId}": func() {
			rec := send(http.MethodDelete, "/api/java-script-plugins/audit_sp_1", nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("DELETE /api/java-script-plugins/{pluginId} status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/sites/{id}/java-exec/jna/runtime": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/jna/runtime", []byte(`{"action":"status"}`), "application/json")
		},
		"POST /api/sites/{id}/java-exec/jna/native": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/jna/native", []byte(`{"action":"list_handles"}`), "application/json")
		},
		"POST /api/sites/{id}/java-exec/jar/load": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/jar/load", []byte(`{"action":"load_disk","path":"/tmp/missing.jar"}`), "application/json")
		},
		"POST /api/sites/{id}/java-exec/jar/inspect": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/jar/inspect", []byte(`{"action":"list_jars"}`), "application/json")
		},
		"POST /api/sites/{id}/java-exec/jar/invoke": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/jar/invoke", []byte(`{"jar_id":"jar_missing","class_name":"A","method":"run"}`), "application/json")
		},
		"POST /api/sites/{id}/java-exec/jar/unload": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/jar/unload", []byte(`{"jar_id":"jar_missing"}`), "application/json")
		},
		"POST /api/sites/{id}/java-exec/native/probe": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/native/probe", []byte(`{}`), "application/json")
		},
		"POST /api/sites/{id}/java-exec/native/shellcode": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/native/shellcode", []byte(`{"payload_hex":"90","declared_os":"linux","declared_arch":"x86_64","declared_bits":"64"}`), "application/json")
		},
		"POST /api/sites/{id}/java-exec/native/pe": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/native/pe", []byte(`{"payload_path":"/tmp/missing.exe"}`), "application/json")
		},
		"POST /api/sites/{id}/java-exec/native/bof": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/native/bof", []byte(`{"bof_bytes_hex":"90"}`), "application/json")
		},
		"POST /api/sites/{id}/java-exec/instrument/status": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/instrument/status", []byte(`{}`), "application/json")
		},
		"POST /api/sites/{id}/java-exec/instrument": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/instrument", []byte(`{"action":"bootstrap"}`), "application/json")
		},
		"POST /api/sites/{id}/java-exec/secrets": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/secrets", []byte(`{}`), "application/json")
		},
		"POST /api/sites/{id}/java-exec/redis/read": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/redis/read", []byte(`{"command":"PING"}`), "application/json")
		},
		"POST /api/sites/{id}/java-exec/redis/exec": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/redis/exec", []byte(`{"command":"SET","args":["k","v"]}`), "application/json")
		},
		"POST /api/sites/{id}/http-repeater": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/http-repeater", []byte(`{"method":"GET","url":"http://127.0.0.1:8080/health"}`), "application/json")
		},
		"POST /api/sites/{id}/http-downloads": func() {
			rec := send(http.MethodPost, "/api/sites/"+siteID+"/http-downloads", []byte(`{"url":"http://127.0.0.1:1/pkg.bin","dest_path":"/tmp/pkg.bin"}`), "application/json")
			if rec.Code != http.StatusAccepted {
				t.Fatalf("POST /api/sites/{id}/http-downloads status = %d: %s", rec.Code, rec.Body.String())
			}
			var resp struct {
				Task struct {
					ID string `json:"id"`
				} `json:"task"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			httpDlTaskID = resp.Task.ID
			waitHTTPDownloadSettled(siteID, httpDlTaskID)
		},
		"POST /api/sites/{id}/http-downloads/probe": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/http-downloads/probe", []byte(`{"url":"http://127.0.0.1:1/pkg.bin"}`), "application/json")
		},
		"POST /api/sites/{id}/http-downloads/{taskId}/cancel": func() {
			if httpDlTaskID == "" {
				t.Fatalf("http download task id is empty")
			}
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/http-downloads/"+httpDlTaskID+"/cancel", nil, "")
		},
		"POST /api/sites/{id}/http-downloads/{taskId}/retry": func() {
			if httpDlTaskID == "" {
				t.Fatalf("http download task id is empty")
			}
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/http-downloads/"+httpDlTaskID+"/retry", []byte(`{}`), "application/json")
			waitHTTPDownloadSettled(siteID, httpDlTaskID)
		},
		"GET /api/sites/{id}/logs/tail": func() {
			_ = send(http.MethodGet, "/api/sites/"+siteID+"/logs/tail?path=/var/log/app.log", nil, "")
		},
		"GET /api/sites/{id}/plugins": func() {
			_ = send(http.MethodGet, "/api/sites/"+siteID+"/plugins", nil, "")
		},
		"POST /api/sites/{id}/plugins/load": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/plugins/load", []byte(`{"plugin_id":"fs.manager"}`), "application/json")
		},
		"POST /api/sites/{id}/plugins/unload": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/plugins/unload", []byte(`{"plugin_id":"fs.manager"}`), "application/json")
		},
		"POST /api/sites/{id}/plugins/exec": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/plugins/exec", []byte(`{"plugin_id":"fs.manager","payload":{}}`), "application/json")
		},
		"POST /api/sites/{id}/database/connections": func() {
			rec := send(http.MethodPost, "/api/sites/"+siteID+"/database/connections", []byte(`{"name":"AuditDB","engine":"sqlite","path":"/tmp/audit.sqlite"}`), "application/json")
			if rec.Code != http.StatusCreated {
				t.Fatalf("POST /api/sites/{id}/database/connections status = %d: %s", rec.Code, rec.Body.String())
			}
			var resp struct {
				Connection struct {
					ID string `json:"id"`
				} `json:"connection"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			dbConnID = resp.Connection.ID
		},
		"PUT /api/sites/{id}/database/connections/{connId}": func() {
			rec := send(http.MethodPut, "/api/sites/"+siteID+"/database/connections/"+dbConnID, []byte(`{"name":"AuditDBUpdated","engine":"sqlite","path":"/tmp/audit2.sqlite"}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT /api/sites/{id}/database/connections/{connId} status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/sites/{id}/database/connections/{connId}/test": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/database/connections/"+dbConnID+"/test", nil, "")
		},
		"POST /api/sites/{id}/database/connections/{connId}/open": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/database/connections/"+dbConnID+"/open", []byte(`{}`), "application/json")
		},
		"POST /api/sites/{id}/database/connections/{connId}/close": func() {
			rec := send(http.MethodPost, "/api/sites/"+siteID+"/database/connections/"+dbConnID+"/close", []byte(`{}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("POST database close status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/sites/{id}/database/connections/{connId}/catalog": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/database/connections/"+dbConnID+"/catalog", []byte(`{"action":"objects"}`), "application/json")
		},
		"POST /api/sites/{id}/database/connections/{connId}/query": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/database/connections/"+dbConnID+"/query", []byte(`{"sql":"SELECT 1"}`), "application/json")
		},
		"POST /api/sites/{id}/database/connections/{connId}/execute": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/database/connections/"+dbConnID+"/execute", []byte(`{"sql":"SELECT 1"}`), "application/json")
		},
		"POST /api/sites/{id}/database/connections/{connId}/fetch": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/database/connections/"+dbConnID+"/fetch", []byte(`{"cursor_id":"c1"}`), "application/json")
		},
		"POST /api/sites/{id}/database/connections/{connId}/cancel": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/database/connections/"+dbConnID+"/cancel", []byte(`{"session_id":"s1"}`), "application/json")
		},
		"POST /api/sites/{id}/database/connections/{connId}/mutate": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/database/connections/"+dbConnID+"/mutate", []byte(`{"table":"users","operations":[{"op":"insert","values":{"id":1}}],"preview_sql":true}`), "application/json")
		},
		"POST /api/sites/{id}/database/connections/{connId}/transaction": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/database/connections/"+dbConnID+"/transaction", []byte(`{"session_id":"s1","op":"begin"}`), "application/json")
		},
		"POST /api/sites/{id}/database/drivers/inspect": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/database/drivers/inspect", []byte(`{"engine":"sqlite"}`), "application/json")
		},
		"POST /api/sites/{id}/database/inspect-site": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/database/inspect-site", []byte(`{}`), "application/json")
		},
		"DELETE /api/sites/{id}/database/history": func() {
			rec := send(http.MethodDelete, "/api/sites/"+siteID+"/database/history", []byte(`{"confirm":true}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("DELETE database history status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/sites/{id}/database/saved-queries": func() {
			rec := send(http.MethodPost, "/api/sites/"+siteID+"/database/saved-queries", []byte(`{"connection_id":"`+dbConnID+`","name":"AuditSavedQ","sql_text":"SELECT 1"}`), "application/json")
			if rec.Code != http.StatusCreated {
				t.Fatalf("POST saved-queries status = %d: %s", rec.Code, rec.Body.String())
			}
			var resp struct {
				Query struct {
					ID string `json:"id"`
				} `json:"query"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			dbSavedQID = resp.Query.ID
		},
		"PUT /api/sites/{id}/database/saved-queries/{queryId}": func() {
			rec := send(http.MethodPut, "/api/sites/"+siteID+"/database/saved-queries/"+dbSavedQID, []byte(`{"connection_id":"`+dbConnID+`","name":"AuditSavedQ2","sql_text":"SELECT 2"}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT saved-queries status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"DELETE /api/sites/{id}/database/saved-queries/{queryId}": func() {
			rec := send(http.MethodDelete, "/api/sites/"+siteID+"/database/saved-queries/"+dbSavedQID, nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("DELETE saved-queries status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/sites/{id}/database/exports": func() {
			rec := send(http.MethodPost, "/api/sites/"+siteID+"/database/exports", []byte(`{"connection_id":"`+dbConnID+`","format":"csv","source_sql":"SELECT 1"}`), "application/json")
			if rec.Code == http.StatusAccepted {
				var resp struct {
					Job struct {
						ID string `json:"id"`
					} `json:"job"`
				}
				_ = json.Unmarshal(rec.Body.Bytes(), &resp)
				if resp.Job.ID != "" {
					dbExportID = resp.Job.ID
				}
			}
		},
		"POST /api/sites/{id}/database/exports/{jobId}/cancel": func() {
			_ = send(http.MethodPost, "/api/sites/"+siteID+"/database/exports/"+dbExportID+"/cancel", nil, "")
		},
		"GET /api/sites/{id}/database/exports/{jobId}/artifact": func() {
			_ = send(http.MethodGet, "/api/sites/"+siteID+"/database/exports/"+dbExportID+"/artifact", nil, "")
		},
		"DELETE /api/sites/{id}/database/exports/{jobId}": func() {
			_ = send(http.MethodDelete, "/api/sites/"+siteID+"/database/exports/"+dbExportID, nil, "")
		},
		"DELETE /api/sites/{id}/database/connections/{connId}": func() {
			rec := send(http.MethodDelete, "/api/sites/"+siteID+"/database/connections/"+dbConnID, nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("DELETE database connection status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"PUT /api/opsec": func() {
			rec := send(http.MethodPut, "/api/opsec", []byte(`{"enabled":false}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT /api/opsec status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"PUT /api/javagen/config": func() {
			rec := send(http.MethodPut, "/api/javagen/config", []byte(`{"java_path":""}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT /api/javagen/config status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"PUT /api/updates/settings": func() {
			rec := send(http.MethodPut, "/api/updates/settings", []byte(`{"channel":"preview","auto_check":true}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT /api/updates/settings status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/updates/install": func() {
			_ = send(http.MethodPost, "/api/updates/install", []byte(`{"version":"0.2.0"}`), "application/json")
		},
		"POST /api/updates/relaunch": func() {
			_ = send(http.MethodPost, "/api/updates/relaunch", []byte(`{}`), "application/json")
		},
		"PUT /api/tunnel/settings": func() {
			rec := send(http.MethodPut, "/api/tunnel/settings", []byte(`{"default_connect_timeout_ms":15000,"default_idle_timeout_ms":300000,"max_hop_depth":4,"global_max_streams":512,"auto_upgrade_site_proxy":true,"drain_timeout_ms":30000}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT /api/tunnel/settings status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"PUT /api/sites/{id}/tunnel-policy": func() {
			rec := send(http.MethodPut, "/api/sites/"+tunnelOutlet.ID+"/tunnel-policy", []byte(`{"policy_mode":"denylist","rules":[{"action":"deny","target":"10.0.0.0/8"}],"max_concurrent_streams":64,"max_streams_per_client":32}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT /api/sites/{id}/tunnel-policy status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"DELETE /api/sites/{id}/tunnel-policy": func() {
			rec := send(http.MethodDelete, "/api/sites/"+tunnelOutlet.ID+"/tunnel-policy", nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("DELETE /api/sites/{id}/tunnel-policy status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/tunnel-proxies": func() {
			rec := send(http.MethodPost, "/api/tunnel-proxies", []byte(`{"name":"AuditProxy","outlet_site_id":"`+tunnelOutlet.ID+`","listen_host":"127.0.0.1","listen_port":0,"auto_start":false,"connect_timeout_ms":15000,"idle_timeout_ms":300000,"max_concurrent_streams":64}`), "application/json")
			if rec.Code != http.StatusCreated {
				t.Fatalf("POST /api/tunnel-proxies status = %d: %s", rec.Code, rec.Body.String())
			}
			var resp struct {
				Proxy struct {
					ID string `json:"id"`
				} `json:"proxy"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			tunnelProxyID = resp.Proxy.ID
		},
		"PUT /api/tunnel-proxies/{id}": func() {
			rec := send(http.MethodPut, "/api/tunnel-proxies/"+tunnelProxyID, []byte(`{"name":"AuditProxyUpdated","outlet_site_id":"`+tunnelOutlet.ID+`","listen_host":"127.0.0.1","listen_port":0,"auto_start":false,"connect_timeout_ms":15000,"idle_timeout_ms":300000,"max_concurrent_streams":32}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT /api/tunnel-proxies/{id} status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/tunnel-proxies/{id}/start": func() {
			rec := send(http.MethodPost, "/api/tunnel-proxies/"+tunnelProxyID+"/start", []byte(`{}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("POST /api/tunnel-proxies/{id}/start status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/tunnel-proxies/{id}/stop": func() {
			rec := send(http.MethodPost, "/api/tunnel-proxies/"+tunnelProxyID+"/stop", []byte(`{}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("POST /api/tunnel-proxies/{id}/stop status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"DELETE /api/tunnel-proxies/{id}": func() {
			rec := send(http.MethodDelete, "/api/tunnel-proxies/"+tunnelProxyID, nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("DELETE /api/tunnel-proxies/{id} status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/reverse-tunnels": func() {
			rec := send(http.MethodPost, "/api/reverse-tunnels", []byte(`{"name":"AuditRTun","site_id":"`+tunnelOutlet.ID+`","remote_bind_host":"127.0.0.1","remote_bind_port":18881,"local_target_host":"127.0.0.1","local_target_port":8080,"enabled":false}`), "application/json")
			if rec.Code != http.StatusCreated {
				t.Fatalf("POST /api/reverse-tunnels status = %d: %s", rec.Code, rec.Body.String())
			}
			var resp struct {
				ReverseTunnel struct {
					ID string `json:"id"`
				} `json:"reverse_tunnel"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			reverseTunnelID = resp.ReverseTunnel.ID
		},
		"POST /api/reverse-tunnels/{id}/start": func() {
			_ = send(http.MethodPost, "/api/reverse-tunnels/"+reverseTunnelID+"/start", []byte(`{}`), "application/json")
		},
		"POST /api/reverse-tunnels/{id}/stop": func() {
			rec := send(http.MethodPost, "/api/reverse-tunnels/"+reverseTunnelID+"/stop", []byte(`{}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("POST /api/reverse-tunnels/{id}/stop status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"DELETE /api/reverse-tunnels/{id}": func() {
			rec := send(http.MethodDelete, "/api/reverse-tunnels/"+reverseTunnelID, nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("DELETE /api/reverse-tunnels/{id} status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/mcp/start": func() {
			rec := send(http.MethodPost, "/api/mcp/start", []byte(`{"address":"127.0.0.1:0"}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("POST /api/mcp/start status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"PUT /api/mcp/settings": func() {
			rec := send(http.MethodPut, "/api/mcp/settings", []byte(`{"listen_addr":"127.0.0.1:18765","auto_start":true,"allow_container_hosts":false,"allowed_hosts":[],"allowed_origins":[],"allow_non_loopback_bind":false}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT /api/mcp/settings status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/mcp/stop": func() {
			rec := send(http.MethodPost, "/api/mcp/stop", nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("POST /api/mcp/stop status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/mcp/key/rotate": func() {
			rec := send(http.MethodPost, "/api/mcp/key/rotate", nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("POST /api/mcp/key/rotate status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"PATCH /api/mcp/key": func() {
			rec := send(http.MethodPatch, "/api/mcp/key", []byte(`{"status":"disabled"}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("PATCH /api/mcp/key status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/mcp/tokens": func() {
			rec := send(http.MethodPost, "/api/mcp/tokens", []byte(`{"name":"Audit Token","grant_mode":"token_direct","site_scope":"all","control_scopes":["site:read"]}`), "application/json")
			if rec.Code != http.StatusCreated {
				t.Fatalf("POST /api/mcp/tokens status = %d: %s", rec.Code, rec.Body.String())
			}
			var resp struct {
				Token struct {
					ID string `json:"id"`
				} `json:"token"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			mcpTokenID = resp.Token.ID
		},
		"PATCH /api/mcp/tokens/{tokenId}": func() {
			rec := send(http.MethodPatch, "/api/mcp/tokens/"+mcpTokenID, []byte(`{"status":"disabled"}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("PATCH /api/mcp/tokens/{tokenId} status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"POST /api/mcp/tokens/{tokenId}/rotate": func() {
			rec := send(http.MethodPost, "/api/mcp/tokens/"+mcpTokenID+"/rotate", nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("POST /api/mcp/tokens/{tokenId}/rotate status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"DELETE /api/mcp/tokens/{tokenId}": func() {
			rec := send(http.MethodDelete, "/api/mcp/tokens/"+mcpTokenID, nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("DELETE /api/mcp/tokens/{tokenId} status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"PUT /api/mcp/permissions/{siteId}": func() {
			rec := send(http.MethodPut, "/api/mcp/permissions/"+siteID, []byte(`{"scopes":["file:read"]}`), "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT /api/mcp/permissions/{siteId} status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"DELETE /api/mcp/permissions/{siteId}": func() {
			rec := send(http.MethodDelete, "/api/mcp/permissions/"+siteID, nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("DELETE /api/mcp/permissions/{siteId} status = %d: %s", rec.Code, rec.Body.String())
			}
		},
		"DELETE /api/sites/{id}": func() {
			rec := send(http.MethodDelete, "/api/sites/"+siteID, nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("DELETE /api/sites/{id} status = %d: %s", rec.Code, rec.Body.String())
			}
		},
	}

	routeByPattern := make(map[string]webapi.RouteSpec)
	for _, rt := range srv.Routes() {
		if rt.Audit != webapi.RouteAuditRecorded {
			continue
		}
		routeByPattern[rt.Pattern()] = rt
		if _, ok := probes[rt.Pattern()]; !ok {
			t.Fatalf("audited route %s is missing an audit contract probe", rt.Pattern())
		}
	}

	// Execute in dependency order so created fixtures (group, traffic profile, site, mcp key) are available and deleted last.
	executionOrder := []string{
		"POST /api/workspace/export",
		"GET /api/activity/export",
		"PUT /api/opsec",
		"PUT /api/javagen/config",
		"PUT /api/updates/settings",
		"POST /api/updates/install",
		"POST /api/updates/relaunch",
		"POST /api/groups",
		"PATCH /api/groups/{id}",
		"DELETE /api/groups/{id}",
		"POST /api/traffic-profiles",
		"PATCH /api/traffic-profiles/{id}",
		"DELETE /api/traffic-profiles/{id}",
		"POST /api/relay-pipelines",
		"PUT /api/relay-pipelines/{id}",
		"POST /api/relay-pipelines/import",
		"DELETE /api/relay-pipelines/{id}",
		"POST /api/sites",
		"POST /api/sites/share-links",
		"POST /api/sites/share-links/import",
		"PATCH /api/sites/{id}",
		"POST /api/sites/{id}/archive",
		"POST /api/sites/{id}/unarchive",
		"POST /api/sites/{id}/confirm-credential",
		"POST /api/sites/{id}/script",
		"POST /api/sites/{id}/deployment/confirm",
		"POST /api/sites/{id}/rotate-key",
		"POST /api/sites/{id}/connect",
		"POST /api/sites/{id}/check",
		"POST /api/sites/{id}/transport/upgrade",
		"POST /api/sites/{id}/transport/downgrade",
		"GET /api/sites/{id}/files/list",
		"GET /api/sites/{id}/files/read",
		"POST /api/sites/{id}/files/write",
		"POST /api/sites/{id}/files/upload",
		"GET /api/sites/{id}/files/download",
		"POST /api/sites/{id}/files/download-to-workspace",
		"POST /api/sites/{id}/files/delete",
		"POST /api/sites/{id}/files/mkdir",
		"POST /api/sites/{id}/files/rename",
		"POST /api/sites/{id}/files/copy",
		"POST /api/sites/{id}/files/attributes",
		"POST /api/sites/{id}/files/archive",
		"POST /api/sites/{id}/files/archive/list",
		"POST /api/sites/{id}/files/archive/extract",
		"POST /api/sites/{id}/files/transfers/upload",
		"POST /api/sites/{id}/files/transfers/download",
		"POST /api/sites/{id}/files/transfers/{taskId}/cancel",
		"POST /api/sites/{id}/files/transfers/{taskId}/retry",
		"POST /api/sites/{id}/cmd/exec",
		"GET /api/sites/{id}/terminal/pty",
		"POST /api/sites/{id}/terminal/pty/{ptyId}/resize",
		"DELETE /api/sites/{id}/terminal/pty/{ptyId}",
		"GET /api/sites/{id}/privilege",
		"POST /api/sites/{id}/privilege/elevate",
		"POST /api/sites/{id}/privilege/unelevate",
		"PUT /api/sites/{id}/privilege/preferences",
		"POST /api/sites/{id}/portscan",
		"POST /api/portscan/presets",
		"POST /api/sites/{id}/portscan/cidr",
		"POST /api/sites/{id}/portscan/cidr/{taskId}/cancel",
		"POST /api/sites/{id}/recon/dns-bulk",
		"POST /api/sites/{id}/recon/dns-query",
		"POST /api/sites/{id}/recon/tcp-probe",
		"POST /api/sites/{id}/recon/icmp-probe",
		"POST /api/sites/{id}/recon/udp-probe",
		"POST /api/sites/{id}/recon/smb-probe",
		"POST /api/sites/{id}/recon/netbios-probe",
		"POST /api/sites/{id}/recon/oxid-probe",
		"POST /api/sites/{id}/recon/ms17-probe",
		"GET /api/sites/{id}/portscan/history/export",
		"GET /api/sites/{id}/portscan/history/{entryId}/export",
		"PATCH /api/portscan/presets/{id}",
		"DELETE /api/portscan/presets/{id}",
		"POST /api/portscan/presets/reset",
		"POST /api/sites/{id}/procnet",
		"POST /api/sites/{id}/java-container",
		"POST /api/sites/{id}/java-container/remove",
		"POST /api/sites/{id}/linux-audit",
		"POST /api/sites/{id}/dotnet-container",
		"POST /api/sites/{id}/dotnet-container/remove",
		"POST /api/sites/{id}/dotnet-native/probe",
		"POST /api/sites/{id}/dotnet-native/shellcode",
		"POST /api/sites/{id}/dotnet-native/pe",
		"POST /api/sites/{id}/dotnet-exec/assembly/inspect",
		"POST /api/sites/{id}/dotnet-exec/assembly/invoke",
		"POST /api/sites/{id}/dotnet-exec/snippet/compile",
		"POST /api/sites/{id}/dotnet-exec/snippet/run",
		"POST /api/sites/{id}/dotnet-exec/compiler/status",
		"POST /api/sites/{id}/dotnet-exec/compiler/install",
		"POST /api/sites/{id}/dotnet-exec/interop/inspect",
		"POST /api/sites/{id}/dotnet-exec/interop/runtime",
		"POST /api/sites/{id}/dotnet-exec/interop/native",
		"POST /api/sites/{id}/dotnet-exec/bundle/load",
		"POST /api/sites/{id}/dotnet-exec/bundle/inspect",
		"POST /api/sites/{id}/dotnet-exec/bundle/invoke",
		"POST /api/sites/{id}/dotnet-exec/bundle/unload",
		"POST /api/sites/{id}/java-inspector/probe",
		"POST /api/sites/{id}/java-inspector/threads",
		"POST /api/sites/{id}/java-inspector/threads/interrupt",
		"POST /api/sites/{id}/java-inspector/objects",
		"POST /api/sites/{id}/java-inspector/classes",
		"POST /api/sites/{id}/java-inspector/classloaders",
		"POST /api/sites/{id}/java-inspector/heap/info",
		"POST /api/sites/{id}/java-inspector/heap/histogram",
		"POST /api/sites/{id}/java-inspector/heap/dump",
		"POST /api/sites/{id}/java-exec/probe",
		"POST /api/sites/{id}/java-exec/bytecode",
		"POST /api/sites/{id}/java-exec/snippet/compile",
		"POST /api/sites/{id}/java-exec/snippet/run",
		"POST /api/java-script-plugins",
		"POST /api/java-script-plugins/import",
		"PUT /api/java-script-plugins/{pluginId}",
		"POST /api/sites/{id}/java-exec/script-plugins/{pluginId}/run",
		"DELETE /api/java-script-plugins/{pluginId}",
		"POST /api/sites/{id}/java-exec/jna/runtime",
		"POST /api/sites/{id}/java-exec/jna/native",
		"POST /api/sites/{id}/java-exec/jar/load",
		"POST /api/sites/{id}/java-exec/jar/inspect",
		"POST /api/sites/{id}/java-exec/jar/invoke",
		"POST /api/sites/{id}/java-exec/jar/unload",
		"POST /api/sites/{id}/java-exec/native/probe",
		"POST /api/sites/{id}/java-exec/native/shellcode",
		"POST /api/sites/{id}/java-exec/native/pe",
		"POST /api/sites/{id}/java-exec/native/bof",
		"POST /api/sites/{id}/java-exec/instrument/status",
		"POST /api/sites/{id}/java-exec/instrument",
		"POST /api/sites/{id}/java-exec/secrets",
		"POST /api/sites/{id}/java-exec/redis/read",
		"POST /api/sites/{id}/java-exec/redis/exec",
		"POST /api/sites/{id}/http-repeater",
		"POST /api/sites/{id}/http-downloads",
		"POST /api/sites/{id}/http-downloads/probe",
		"POST /api/sites/{id}/http-downloads/{taskId}/cancel",
		"POST /api/sites/{id}/http-downloads/{taskId}/retry",
		"GET /api/sites/{id}/logs/tail",
		"GET /api/sites/{id}/plugins",
		"POST /api/sites/{id}/plugins/load",
		"POST /api/sites/{id}/plugins/unload",
		"POST /api/sites/{id}/plugins/exec",
		"POST /api/sites/{id}/database/connections",
		"PUT /api/sites/{id}/database/connections/{connId}",
		"POST /api/sites/{id}/database/connections/{connId}/test",
		"POST /api/sites/{id}/database/connections/{connId}/open",
		"POST /api/sites/{id}/database/connections/{connId}/close",
		"POST /api/sites/{id}/database/connections/{connId}/catalog",
		"POST /api/sites/{id}/database/connections/{connId}/query",
		"POST /api/sites/{id}/database/connections/{connId}/execute",
		"POST /api/sites/{id}/database/connections/{connId}/fetch",
		"POST /api/sites/{id}/database/connections/{connId}/cancel",
		"POST /api/sites/{id}/database/connections/{connId}/mutate",
		"POST /api/sites/{id}/database/connections/{connId}/transaction",
		"POST /api/sites/{id}/database/drivers/inspect",
		"POST /api/sites/{id}/database/inspect-site",
		"DELETE /api/sites/{id}/database/history",
		"POST /api/sites/{id}/database/saved-queries",
		"PUT /api/sites/{id}/database/saved-queries/{queryId}",
		"DELETE /api/sites/{id}/database/saved-queries/{queryId}",
		"POST /api/sites/{id}/database/exports",
		"POST /api/sites/{id}/database/exports/{jobId}/cancel",
		"GET /api/sites/{id}/database/exports/{jobId}/artifact",
		"DELETE /api/sites/{id}/database/exports/{jobId}",
		"DELETE /api/sites/{id}/database/connections/{connId}",
		"PUT /api/tunnel/settings",
		"PUT /api/sites/{id}/tunnel-policy",
		"DELETE /api/sites/{id}/tunnel-policy",
		"POST /api/tunnel-proxies",
		"PUT /api/tunnel-proxies/{id}",
		"POST /api/tunnel-proxies/{id}/start",
		"POST /api/tunnel-proxies/{id}/stop",
		"DELETE /api/tunnel-proxies/{id}",
		"POST /api/reverse-tunnels",
		"POST /api/reverse-tunnels/{id}/start",
		"POST /api/reverse-tunnels/{id}/stop",
		"DELETE /api/reverse-tunnels/{id}",
		"PUT /api/mcp/settings",
		"POST /api/mcp/start",
		"POST /api/mcp/stop",
		"POST /api/mcp/key/rotate",
		"PATCH /api/mcp/key",
		"POST /api/mcp/tokens",
		"PATCH /api/mcp/tokens/{tokenId}",
		"POST /api/mcp/tokens/{tokenId}/rotate",
		"DELETE /api/mcp/tokens/{tokenId}",
		"PUT /api/mcp/permissions/{siteId}",
		"DELETE /api/mcp/permissions/{siteId}",
		"DELETE /api/sites/{id}",
	}

	for _, pat := range executionOrder {
		rt, ok := routeByPattern[pat]
		if !ok {
			t.Fatalf("executionOrder references unknown or unaudited route %s", pat)
		}
		beforeIDs := snapshotActivityIDs()
		probes[pat]()
		recent := newActivityActions(beforeIDs)
		if len(recent) == 0 {
			t.Errorf("audited route %s recorded no activity log entry (expected one of %v)", pat, rt.AuditActions)
			continue
		}
		matched := false
		for _, act := range recent {
			if slices.Contains(rt.AuditActions, act) {
				matched = true
				break
			}
		}
		if !matched {
			t.Errorf("audited route %s logged actions %v, want at least one of %v", pat, recent, rt.AuditActions)
		}
	}
}

func TestWriteErrMapsStructuredAndSentinelErrors(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"transport timeout", &carrier.TransportError{Code: carrier.TransportErrTimeout, Message: "timed out"}, http.StatusGatewayTimeout, string(carrier.TransportErrTimeout)},
		{"transport invalid endpoint", &carrier.TransportError{Code: carrier.TransportErrInvalidEndpoint, Message: "bad url"}, http.StatusBadRequest, string(carrier.TransportErrInvalidEndpoint)},
		{"transport invalid ca cert", &carrier.TransportError{Code: carrier.TransportErrInvalidCACert, Message: "bad ca"}, http.StatusBadRequest, string(carrier.TransportErrInvalidCACert)},
		{"transport invalid proxy", &carrier.TransportError{Code: carrier.TransportErrInvalidProxy, Message: "bad proxy"}, http.StatusBadRequest, string(carrier.TransportErrInvalidProxy)},
		{"transport invalid headers", &carrier.TransportError{Code: carrier.TransportErrInvalidHeaders, Message: "bad headers"}, http.StatusBadRequest, string(carrier.TransportErrInvalidHeaders)},
		{"transport connection refused", &carrier.TransportError{Code: carrier.TransportErrConnectionRefused, Message: "connection refused"}, http.StatusBadGateway, string(carrier.TransportErrConnectionRefused)},
		{"transport dns failed", &carrier.TransportError{Code: carrier.TransportErrDNSFailed, Message: "no such host"}, http.StatusBadGateway, string(carrier.TransportErrDNSFailed)},
		{"transport proxy failed", &carrier.TransportError{Code: carrier.TransportErrProxyFailed, Message: "proxy failed"}, http.StatusBadGateway, string(carrier.TransportErrProxyFailed)},
		{"transport script not deployed", &carrier.TransportError{Code: carrier.TransportErrScriptNotDeployed, Message: "HTTP 404"}, http.StatusBadGateway, string(carrier.TransportErrScriptNotDeployed)},
		{"transport generic", &carrier.TransportError{Code: carrier.TransportErrNetwork, Message: "dial failed"}, http.StatusBadGateway, string(carrier.TransportErrNetwork)},
		{"transport payload too large", &carrier.TransportError{Code: carrier.TransportErrPayloadExceedsCarrierLimit, Message: "too large"}, http.StatusRequestEntityTooLarge, "payload_exceeds_carrier_limit"},
		{"transport raw invalid tls ca", &carrier.TransportError{Code: carrier.ErrCodeInvalidTLSCA, Message: "bad ca pem"}, http.StatusBadRequest, carrier.TransportErrInvalidCACert},
		{"transport raw invalid tls fp", &carrier.TransportError{Code: carrier.ErrCodeInvalidTLSFP, Message: "bad ja3"}, http.StatusBadRequest, carrier.TransportErrInvalidTLSFingerprint},
		{"transport raw invalid query", &carrier.TransportError{Code: carrier.ErrCodeInvalidQuery, Message: "bad query"}, http.StatusBadRequest, carrier.TransportErrInvalidHeaders},
		{"transport raw response too large", &carrier.TransportError{Code: carrier.ErrCodeResponseTooLarge, Message: "oversized response"}, http.StatusRequestEntityTooLarge, carrier.TransportErrPayloadExceedsCarrierLimit},
		{"fs not found", &fsmanager.Error{Code: "path_not_found", Message: "missing"}, http.StatusNotFound, "path_not_found"},
		{"fs permission denied", &fsmanager.Error{Code: "permission_denied", Message: "denied"}, http.StatusForbidden, "permission_denied"},
		{"fs already exists", &fsmanager.Error{Code: "already_exists", Message: "exists"}, http.StatusConflict, "already_exists"},
		{"fs unsafe archive entry", &fsmanager.Error{Code: "unsafe_archive_entry", Message: "path traversal"}, http.StatusUnprocessableEntity, "unsafe_archive_entry"},
		{"fs conflict", &fsmanager.Error{Code: "dir_not_empty", Message: "not empty"}, http.StatusConflict, "dir_not_empty"},
		{"fs too large", &fsmanager.Error{Code: "payload_too_large", Message: "big"}, http.StatusRequestEntityTooLarge, "payload_too_large"},
		{"fs io error", &fsmanager.Error{Code: "io_error", Message: "disk failed"}, http.StatusInternalServerError, "io_error"},
		{"cmd invalid encoding", &cmdexec.Error{Code: "invalid_encoding", Message: "bad encoding"}, http.StatusBadRequest, "invalid_encoding"},
		{"cmd disabled", &cmdexec.Error{Code: "exec_disabled", Message: "disabled"}, http.StatusForbidden, "exec_disabled"},
		{"cmd unsupported runtime", &cmdexec.Error{Code: "unsupported_runtime", Message: "unsupported"}, http.StatusForbidden, "unsupported_runtime"},
		{"cmd timeout", &cmdexec.Error{Code: "exec_timeout", Message: "timeout"}, http.StatusGatewayTimeout, "exec_timeout"},
		{"cmd failed", &cmdexec.Error{Code: "exec_failed", Message: "failed"}, http.StatusBadGateway, "exec_failed"},
		{"plugin error", &session.PluginError{Code: "exec_failed", Detail: "boom"}, http.StatusBadGateway, "exec_failed"},
		{"db invalid argument", dbmanager.NewError(dbmanager.CodeInvalidArgument, "bad arg"), http.StatusBadRequest, "invalid_argument"},
		{"db connection not found", dbmanager.NewError(dbmanager.CodeConnectionNotFound, "missing"), http.StatusNotFound, "connection_not_found"},
		{"db read only violation", dbmanager.NewError(dbmanager.CodeReadOnlyViolation, "write blocked"), http.StatusForbidden, "read_only_violation"},
		{"db path outside allowed roots", dbmanager.NewError(dbmanager.CodePathOutsideAllowedRoots, "outside"), http.StatusForbidden, "path_outside_allowed_roots"},
		{"db worker affinity lost", dbmanager.NewError(dbmanager.CodeWorkerAffinityLost, "drift"), http.StatusConflict, "worker_affinity_lost"},
		{"db payload exceeds carrier limit", dbmanager.NewError(dbmanager.CodePayloadExceedsCarrier, "too big"), http.StatusRequestEntityTooLarge, "payload_exceeds_carrier_limit"},
		{"db timeout", dbmanager.NewError(dbmanager.CodeTimeout, "timed out"), http.StatusGatewayTimeout, "timeout"},
		{"db driver jvm incompatible", dbmanager.NewError(dbmanager.CodeDriverJVMIncompatible, "v55 > v52"), http.StatusBadGateway, "driver_jvm_incompatible"},
		{"invalid input", app.ErrInvalidInput, http.StatusBadRequest, "invalid_input"},
		{"javagen unavailable", javagen.ErrUnavailable, http.StatusServiceUnavailable, "javagen_unavailable"},
		{"javagen timeout", javagen.ErrTimeout, http.StatusGatewayTimeout, "javagen_timeout"},
		{"javagen integrity", javagen.ErrIntegrity, http.StatusInternalServerError, "javagen_integrity_error"},
		{"dotnetgen invalid input", &dotnetgen.Error{Code: "unsupported_combination", Field: "target_version", Message: "bad combination"}, http.StatusBadRequest, "unsupported_combination"},
		{"dotnet container invalid input", &dotnetcontainer.Error{Code: "invalid_input", Message: "bad input"}, http.StatusBadRequest, "invalid_input"},
		{"dotnet container invalid type", &dotnetcontainer.Error{Code: "invalid_type", Message: "bad type"}, http.StatusBadRequest, "invalid_type"},
		{"dotnet container unsupported container type", &dotnetcontainer.Error{Code: "unsupported_container_type", Message: "bad container type"}, http.StatusBadRequest, "unsupported_container_type"},
		{"dotnet container invalid scope", &dotnetcontainer.Error{Code: "invalid_scope", Message: "bad scope"}, http.StatusBadRequest, "invalid_scope"},
		{"dotnet container unsupported runtime", &dotnetcontainer.Error{Code: "unsupported_runtime", Message: "wrong runtime"}, http.StatusBadRequest, "unsupported_runtime"},
		{"dotnet container not found", &dotnetcontainer.Error{Code: "component_not_found", Message: "missing"}, http.StatusNotFound, "component_not_found"},
		{"dotnet container immutable", &dotnetcontainer.Error{Code: "immutable_component", Message: "immutable"}, http.StatusConflict, "immutable_component"},
		{"dotnet container protected", &dotnetcontainer.Error{Code: "protected_component", Message: "protected"}, http.StatusConflict, "protected_component"},
		{"dotnet container active connector", &dotnetcontainer.Error{Code: "active_connector_component", Message: "active"}, http.StatusConflict, "active_connector_component"},
		{"dotnet container unsupported operation", &dotnetcontainer.Error{Code: "unsupported_operation", Message: "unsupported"}, http.StatusConflict, "unsupported_operation"},
		{"dotnet container not detected", &dotnetcontainer.Error{Code: "container_not_detected", Message: "not detected"}, http.StatusConflict, "container_not_detected"},
		{"dotnet container decode failed", &dotnetcontainer.Error{Code: "decode_failed", Message: "bad payload"}, http.StatusBadGateway, "decode_failed"},
		{"dotnet container remove failed", &dotnetcontainer.Error{Code: "remove_failed", Message: "remove failed"}, http.StatusBadGateway, "remove_failed"},
		{"dotnet container reaggregate failed", &dotnetcontainer.Error{Code: "reaggregate_failed", Message: "reaggregate failed"}, http.StatusBadGateway, "reaggregate_failed"},
		{"dotnet container error", &dotnetcontainer.Error{Code: "container_error", Message: "container failed"}, http.StatusBadGateway, "container_error"},
		{"context deadline exceeded", context.DeadlineExceeded, http.StatusGatewayTimeout, "timeout"},
		{"store not found", store.ErrNotFound, http.StatusNotFound, "not_found"},
		{"store traffic profile in use", store.ErrTrafficProfileInUse, http.StatusConflict, "traffic_profile_in_use"},
		{"store relay pipeline in use", store.ErrRelayPipelineInUse, http.StatusConflict, "relay_pipeline_in_use"},
		{"relay invalid pipeline", &relay.RelayError{Code: relay.ErrCodeInvalidPipeline, Message: "bad pipeline"}, http.StatusBadRequest, relay.ErrCodeInvalidPipeline},
		{"store conflict", store.ErrConflict, http.StatusConflict, "conflict"},
		{"store already running", store.ErrAlreadyRunning, http.StatusConflict, "already_running"},
		{"store idempotency clash", store.ErrIdempotencyClash, http.StatusConflict, "idempotency_conflict"},
		{"site archived", app.ErrSiteArchived, http.StatusConflict, "site_archived"},
		{"recon net disabled", &recon.Error{Code: "net_disabled", Message: "disabled"}, http.StatusForbidden, "net_disabled"},
		{"recon com unavailable", &recon.Error{Code: "com_unavailable", Message: "no com"}, http.StatusForbidden, "com_unavailable"},
		{"recon unsupported runtime", &recon.Error{Code: "unsupported_runtime", Message: "no runtime"}, http.StatusForbidden, "unsupported_runtime"},
		{"recon permission denied", &recon.Error{Code: "permission_denied", Message: "denied"}, http.StatusForbidden, "permission_denied"},
		{"recon timeout", &recon.Error{Code: "timeout", Message: "timeout"}, http.StatusGatewayTimeout, "timeout"},
		{"recon dns timeout", &recon.Error{Code: "dns_timeout", Message: "dns timeout"}, http.StatusGatewayTimeout, "dns_timeout"},
		{"recon scan timeout", &recon.Error{Code: "scan_timeout", Message: "scan timeout"}, http.StatusGatewayTimeout, "scan_timeout"},
		{"recon query timeout", &recon.Error{Code: "query_timeout", Message: "query timeout"}, http.StatusGatewayTimeout, "query_timeout"},
		{"recon read timeout", &recon.Error{Code: "read_timeout", Message: "read timeout"}, http.StatusGatewayTimeout, "read_timeout"},
		{"recon resolve failed", &recon.Error{Code: "resolve_failed", Message: "resolve failed"}, http.StatusBadGateway, "resolve_failed"},
		{"recon dns error", &recon.Error{Code: "dns_error", Message: "dns error"}, http.StatusBadGateway, "dns_error"},
		{"recon scan failed", &recon.Error{Code: "scan_failed", Message: "scan failed"}, http.StatusBadGateway, "scan_failed"},
		{"recon plugin exec failed", &recon.Error{Code: "plugin_exec_failed", Message: "exec failed"}, http.StatusBadGateway, "plugin_exec_failed"},
		{"recon connect failed", &recon.Error{Code: "connect_failed", Message: "connect failed"}, http.StatusBadGateway, "connect_failed"},
		{"recon connection refused", &recon.Error{Code: "connection_refused", Message: "refused"}, http.StatusBadGateway, "connection_refused"},
		{"recon no route", &recon.Error{Code: "no_route", Message: "no route"}, http.StatusBadGateway, "no_route"},
		{"recon unreachable", &recon.Error{Code: "unreachable", Message: "unreachable"}, http.StatusBadGateway, "unreachable"},
		{"recon probe failed", &recon.Error{Code: "probe_failed", Message: "probe failed"}, http.StatusBadGateway, "probe_failed"},
		{"recon read failed", &recon.Error{Code: "read_failed", Message: "read failed"}, http.StatusBadGateway, "read_failed"},
		{"recon write failed", &recon.Error{Code: "write_failed", Message: "write failed"}, http.StatusBadGateway, "write_failed"},
		{"recon socket error", &recon.Error{Code: "socket_error", Message: "socket error"}, http.StatusBadGateway, "socket_error"},
		{"recon ping failed", &recon.Error{Code: "ping_failed", Message: "ping failed"}, http.StatusBadGateway, "ping_failed"},
		{"recon invalid argument", &recon.Error{Code: "invalid_argument", Message: "bad arg"}, http.StatusBadRequest, "invalid_argument"},
		{"mcp key not configured", app.ErrMCPKeyNotConfigured, http.StatusPreconditionFailed, "mcp_key_not_configured"},
		{"credential missing", app.ErrCredentialMissing, http.StatusPreconditionFailed, "credential_missing"},
		{"credential unbound", app.ErrCredentialUnbound, http.StatusPreconditionFailed, "credential_unbound"},
		{"plugin not authorized", app.ErrPluginNotAuthorized, http.StatusForbidden, "authorization_required"},
		{"plugin auth expired", app.ErrPluginAuthExpired, http.StatusForbidden, "authorization_expired"},
		{"access denied", app.ErrAccessDenied, http.StatusForbidden, "access_denied"},
		{"site in use as proxy", &store.SiteInUseAsProxyError{SiteID: "hop1", ReferencingSites: []store.SiteRef{{ID: "s2", Name: "S2"}}}, http.StatusConflict, "site_in_use_as_proxy"},
		{"tunnel hop upgrade required", &app.TunnelHopUpgradeRequiredError{SiteIDs: []string{"hop1"}, SiteNames: []string{"Hop 1"}}, http.StatusConflict, "tunnel_hop_upgrade_required"},
		{"tunnel proxy listen conflict", tunnelproxy.ErrListenConflict, http.StatusConflict, "tunnel_proxy_listen_conflict"},
		{"tunnel proxy invalid listen host", tunnelproxy.ErrInvalidListenHost, http.StatusBadRequest, "invalid_input"},
		{"tunnel proxy invalid config", tunnelproxy.ErrInvalidConfig, http.StatusBadRequest, "invalid_input"},
		{"store proxy conflict", store.ErrProxyConflict, http.StatusBadRequest, "proxy_conflict"},
		{"tunnel proxy conflict", &tunnel.Error{Code: tunnel.CodeProxyConflict, Message: "conflict"}, http.StatusBadRequest, "proxy_conflict"},
		{"tunnel proxy cycle", &tunnel.Error{Code: tunnel.CodeProxyChainCycle, Message: "cycle"}, http.StatusBadRequest, "proxy_chain_cycle"},
		{"tunnel mcp unauthorized", &tunnel.Error{Code: tunnel.CodeMCPProxySiteUnauthorized, Message: "denied"}, http.StatusForbidden, "mcp_proxy_site_unauthorized"},
		{"unknown error", errors.New("unexpected"), http.StatusInternalServerError, "internal_error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			webapi.WriteErrForTest(rec, tc.err)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body=%s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			errBody := decodeAPIError(t, rec)
			if errBody.ErrorCode != tc.wantCode {
				t.Fatalf("error_code = %q, want %q (body=%s)", errBody.ErrorCode, tc.wantCode, rec.Body.String())
			}
		})
	}
}

func TestWriteErrPreservesDotNetStructuredMetadata(t *testing.T) {
	cases := []struct {
		name         string
		err          error
		wantStatus   int
		wantField    string
		wantRollback string
	}{
		{
			name:       "dotnetgen field",
			err:        &dotnetgen.Error{Code: "unsupported_combination", Field: "target_version", Message: "bad combination"},
			wantStatus: http.StatusBadRequest,
			wantField:  "target_version",
		},
		{
			name:         "dotnet container rollback guide",
			err:          &dotnetcontainer.Error{Code: "protected_component", Message: "protected", RollbackGuide: "restore the host declaration"},
			wantStatus:   http.StatusConflict,
			wantRollback: "restore the host declaration",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			webapi.WriteErrForTest(rec, tc.err)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body=%s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			body := decodeAPIError(t, rec)
			if body.Field != tc.wantField {
				t.Fatalf("field = %q, want %q (body=%s)", body.Field, tc.wantField, rec.Body.String())
			}
			if body.RollbackGuide != tc.wantRollback {
				t.Fatalf("rollback_guide = %q, want %q (body=%s)", body.RollbackGuide, tc.wantRollback, rec.Body.String())
			}
		})
	}
}
