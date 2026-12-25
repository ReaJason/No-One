package webapi_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/dbmanager"
	"noone/internal/opsec"
)

func TestDatabaseWebAPICRUDHistorySavedQueriesAndOpsec(t *testing.T) {
	ctx := context.Background()
	srv, svc, token := newTestServer(t)
	h := srv.Handler()

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:    "DB-WebAPI-Site",
		Runtime: "php",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	reqJSON := func(method, path string, body any) *httptest.ResponseRecorder {
		var raw []byte
		if body != nil {
			raw, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, bytes.NewReader(raw))
		req.Header.Set("X-NoOne-Token", token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Open site window accepts tab="database".
	winRec := reqJSON(http.MethodPost, "/api/windows/site/"+site.ID, map[string]any{"tab": "database"})
	if winRec.Code != http.StatusOK {
		t.Fatalf("open site window database tab status = %d: %s", winRec.Code, winRec.Body.String())
	}

	// 2. Create connection & verify plaintext password visibility (No-Redaction policy).
	createRec := reqJSON(http.MethodPost, "/api/sites/"+site.ID+"/database/connections", map[string]any{
		"name":     "local-mysql",
		"engine":   "mysql",
		"host":     "127.0.0.1",
		"port":     3306,
		"database": "app",
		"username": "root",
		"password": "plaintext-db-password-123!",
		"notes":    "dev instance",
	})
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create connection status = %d: %s", createRec.Code, createRec.Body.String())
	}
	if !strings.Contains(createRec.Body.String(), "plaintext-db-password-123!") {
		t.Fatalf("create response did not return plaintext password: %s", createRec.Body.String())
	}
	var created struct {
		Connection struct {
			ID       string `json:"id"`
			Password string `json:"password"`
		} `json:"connection"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil || created.Connection.ID == "" {
		t.Fatalf("decode created connection: %v (%s)", err, createRec.Body.String())
	}
	connID := created.Connection.ID

	// Duplicate connection name -> 409 conflict.
	dupRec := reqJSON(http.MethodPost, "/api/sites/"+site.ID+"/database/connections", map[string]any{
		"name":   "local-mysql",
		"engine": "mysql",
		"host":   "127.0.0.1",
	})
	if dupRec.Code != http.StatusConflict {
		t.Fatalf("duplicate connection status = %d, want 409 (%s)", dupRec.Code, dupRec.Body.String())
	}

	// List & Get return plaintext password.
	listRec := reqJSON(http.MethodGet, "/api/sites/"+site.ID+"/database/connections", nil)
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), "plaintext-db-password-123!") {
		t.Fatalf("list connections = %d %s", listRec.Code, listRec.Body.String())
	}
	getRec := reqJSON(http.MethodGet, "/api/sites/"+site.ID+"/database/connections/"+connID, nil)
	if getRec.Code != http.StatusOK || !strings.Contains(getRec.Body.String(), "plaintext-db-password-123!") {
		t.Fatalf("get connection = %d %s", getRec.Code, getRec.Body.String())
	}

	// 3. Mutate SQL preview succeeds locally without remote site and carries OPSEC headers.
	mutPreview := reqJSON(http.MethodPost, "/api/sites/"+site.ID+"/database/connections/"+connID+"/mutate", map[string]any{
		"schema": "app",
		"table":  "users",
		"operations": []map[string]any{
			{"op": "insert", "values": map[string]any{"id": 1, "email": "a@example.com"}},
			{"op": "update", "keys": map[string]any{"id": 1}, "values": map[string]any{"email": "b@example.com"}},
			{"op": "delete", "keys": map[string]any{"id": 1}},
		},
		"preview_sql": true,
	})
	if mutPreview.Code != http.StatusOK {
		t.Fatalf("mutate preview status = %d: %s", mutPreview.Code, mutPreview.Body.String())
	}
	if mutPreview.Header().Get(opsec.HeaderOpsecOperation) != opsec.OperationDatabaseExec {
		t.Fatalf("mutate opsec header = %q, want %q", mutPreview.Header().Get(opsec.HeaderOpsecOperation), opsec.OperationDatabaseExec)
	}
	if !strings.Contains(mutPreview.Body.String(), "INSERT INTO `app`.`users`") {
		t.Fatalf("mutate preview missing MySQL quoted SQL: %s", mutPreview.Body.String())
	}

	// 4. Query with read_only=true rejects write SQL immediately via read-only classifier (pre-execution 403 -> no OPSEC trace).
	roRec := reqJSON(http.MethodPost, "/api/sites/"+site.ID+"/database/connections/"+connID+"/query", map[string]any{
		"sql":       "DELETE FROM users",
		"read_only": true,
	})
	if roRec.Code != http.StatusForbidden {
		t.Fatalf("read-only write query status = %d, want 403 (%s)", roRec.Code, roRec.Body.String())
	}
	if roRec.Header().Get(opsec.HeaderOpsecOperation) != "" {
		t.Fatalf("pre-execution 403 should not emit opsec header, got %q", roRec.Header().Get(opsec.HeaderOpsecOperation))
	}
	if errBody := decodeAPIError(t, roRec); errBody.ErrorCode != "read_only_violation" {
		t.Fatalf("read-only error_code = %q, want read_only_violation", errBody.ErrorCode)
	}

	// 4b. Read-only query rejects MySQL executable comment (/*!50000 ...*/).
	execCommentRec := reqJSON(http.MethodPost, "/api/sites/"+site.ID+"/database/connections/"+connID+"/query", map[string]any{
		"sql":       "SELECT 1 /*!50000 FOR UPDATE */",
		"read_only": true,
	})
	if execCommentRec.Code != http.StatusForbidden {
		t.Fatalf("read-only MySQL executable comment status = %d, want 403 (%s)", execCommentRec.Code, execCommentRec.Body.String())
	}
	if errBody := decodeAPIError(t, execCommentRec); errBody.ErrorCode != "read_only_violation" {
		t.Fatalf("exec comment error_code = %q, want read_only_violation", errBody.ErrorCode)
	}

	// 4c. Mutate rejects cross-table batch before remote execution.
	crossTableRec := reqJSON(http.MethodPost, "/api/sites/"+site.ID+"/database/connections/"+connID+"/mutate", map[string]any{
		"schema": "app",
		"table":  "users",
		"operations": []map[string]any{
			{"op": "insert", "table": "users", "values": map[string]any{"id": 1}},
			{"op": "insert", "table": "orders", "values": map[string]any{"id": 2}},
		},
		"preview_sql": true,
	})
	if crossTableRec.Code != http.StatusBadRequest {
		t.Fatalf("cross-table mutate status = %d, want 400 (%s)", crossTableRec.Code, crossTableRec.Body.String())
	}
	if errBody := decodeAPIError(t, crossTableRec); errBody.ErrorCode != "invalid_argument" {
		t.Fatalf("cross-table mutate error_code = %q, want invalid_argument", errBody.ErrorCode)
	}

	// 5. Saved queries CRUD.
	sqCreate := reqJSON(http.MethodPost, "/api/sites/"+site.ID+"/database/saved-queries", map[string]any{
		"connection_id": connID,
		"name":          "list users",
		"sql_text":      "SELECT * FROM users LIMIT 10",
	})
	if sqCreate.Code != http.StatusCreated {
		t.Fatalf("create saved query = %d: %s", sqCreate.Code, sqCreate.Body.String())
	}
	var sqResp struct {
		Query struct {
			ID string `json:"id"`
		} `json:"query"`
	}
	_ = json.Unmarshal(sqCreate.Body.Bytes(), &sqResp)
	sqUpdate := reqJSON(http.MethodPut, "/api/sites/"+site.ID+"/database/saved-queries/"+sqResp.Query.ID, map[string]any{
		"connection_id": connID,
		"name":          "list users v2",
		"sql_text":      "SELECT id FROM users",
	})
	if sqUpdate.Code != http.StatusOK {
		t.Fatalf("update saved query = %d: %s", sqUpdate.Code, sqUpdate.Body.String())
	}
	sqList := reqJSON(http.MethodGet, "/api/sites/"+site.ID+"/database/saved-queries", nil)
	if sqList.Code != http.StatusOK || !strings.Contains(sqList.Body.String(), "list users v2") {
		t.Fatalf("list saved queries = %d: %s", sqList.Code, sqList.Body.String())
	}
	// Saved queries connection_id filter returns matching queries and excludes others.
	sqCreateOther := reqJSON(http.MethodPost, "/api/sites/"+site.ID+"/database/saved-queries", map[string]any{
		"name":     "site-wide query",
		"sql_text": "SELECT 1",
	})
	if sqCreateOther.Code != http.StatusCreated {
		t.Fatalf("create second saved query = %d: %s", sqCreateOther.Code, sqCreateOther.Body.String())
	}
	sqFiltered := reqJSON(http.MethodGet, "/api/sites/"+site.ID+"/database/saved-queries?connection_id="+connID, nil)
	if sqFiltered.Code != http.StatusOK || !strings.Contains(sqFiltered.Body.String(), "list users v2") || strings.Contains(sqFiltered.Body.String(), "site-wide query") {
		t.Fatalf("filtered saved queries = %d: %s", sqFiltered.Code, sqFiltered.Body.String())
	}
	sqFilteredNone := reqJSON(http.MethodGet, "/api/sites/"+site.ID+"/database/saved-queries?connection_id=dbconn_nonexistent", nil)
	if sqFilteredNone.Code != http.StatusOK || strings.Contains(sqFilteredNone.Body.String(), "list users v2") {
		t.Fatalf("nonexistent connection_id filter = %d: %s", sqFilteredNone.Code, sqFilteredNone.Body.String())
	}
	// Inspect drivers with nonexistent connection_id returns 404 instead of silently ignoring lookup error.
	badDrvRec := reqJSON(http.MethodPost, "/api/sites/"+site.ID+"/database/drivers/inspect", map[string]any{
		"connection_id": "dbconn_does_not_exist",
	})
	if badDrvRec.Code != http.StatusNotFound {
		t.Fatalf("drivers inspect nonexistent connection_id status = %d, want 404 (%s)", badDrvRec.Code, badDrvRec.Body.String())
	}
	sqDel := reqJSON(http.MethodDelete, "/api/sites/"+site.ID+"/database/saved-queries/"+sqResp.Query.ID, nil)
	if sqDel.Code != http.StatusOK {
		t.Fatalf("delete saved query = %d: %s", sqDel.Code, sqDel.Body.String())
	}

	// 6. History list & clear with confirm check.
	histList := reqJSON(http.MethodGet, "/api/sites/"+site.ID+"/database/history", nil)
	if histList.Code != http.StatusOK {
		t.Fatalf("list history = %d: %s", histList.Code, histList.Body.String())
	}
	histNoConfirm := reqJSON(http.MethodDelete, "/api/sites/"+site.ID+"/database/history", map[string]any{"confirm": false})
	if histNoConfirm.Code != http.StatusBadRequest {
		t.Fatalf("clear history confirm=false status = %d, want 400", histNoConfirm.Code)
	}
	histClear := reqJSON(http.MethodDelete, "/api/sites/"+site.ID+"/database/history", map[string]any{"confirm": true})
	if histClear.Code != http.StatusOK {
		t.Fatalf("clear history status = %d: %s", histClear.Code, histClear.Body.String())
	}

	// 7. Delete connection.
	delRec := reqJSON(http.MethodDelete, "/api/sites/"+site.ID+"/database/connections/"+connID, nil)
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete connection status = %d: %s", delRec.Code, delRec.Body.String())
	}

	// 8. Verify database engines preset endpoints and route counts (34 database / 169 total).
	engRec := reqJSON(http.MethodGet, "/api/database/engines?runtime=nodejs", nil)
	if engRec.Code != http.StatusOK {
		t.Fatalf("GET /api/database/engines status = %d: %s", engRec.Code, engRec.Body.String())
	}
	siteEngRec := reqJSON(http.MethodGet, "/api/sites/"+site.ID+"/database/engines", nil)
	if siteEngRec.Code != http.StatusOK {
		t.Fatalf("GET /api/sites/{id}/database/engines status = %d: %s", siteEngRec.Code, siteEngRec.Body.String())
	}

	dbRoutes := 0
	for _, rt := range srv.Routes() {
		if rt.Category == "database" {
			dbRoutes++
		}
	}
	if dbRoutes != 34 {
		t.Fatalf("database WebAPI routes = %d, want 34", dbRoutes)
	}
	if got := len(srv.Routes()); got != 216 {
		t.Fatalf("total WebAPI routes = %d, want 216", got)
	}

	// 9. Verify inspect-site route rejects malformed JSON and nonexistent sites cleanly.
	badInspRec := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/sites/"+site.ID+"/database/inspect-site", strings.NewReader("{bad"))
	badInspRec.Header.Set("X-NoOne-Token", token)
	badInspRec.Header.Set("Content-Type", "application/json")
	badInspW := httptest.NewRecorder()
	h.ServeHTTP(badInspW, badInspRec)
	if badInspW.Code != http.StatusBadRequest {
		t.Fatalf("inspect-site invalid JSON status = %d, want 400", badInspW.Code)
	}
	missingSiteInsp := reqJSON(http.MethodPost, "/api/sites/site_missing/database/inspect-site", map[string]any{})
	if missingSiteInsp.Code != http.StatusNotFound {
		t.Fatalf("inspect-site missing site status = %d, want 404 (%s)", missingSiteInsp.Code, missingSiteInsp.Body.String())
	}
}

func TestDatabaseWebAPIInspectSiteRoundTrip(t *testing.T) {
	if _, err := assets.ResolveBaselinePluginArtifact(assets.PluginIDDBInspector, "nodejs"); errors.Is(err, fs.ErrNotExist) {
		t.Skip("db.inspector dist payload not yet built on this branch")
	}
	ctx := context.Background()
	srv, svc, token := newTestServer(t)
	h := srv.Handler()

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:    "DB-InspectSite-WebAPI",
		Runtime: "nodejs",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	psk, err := hex.DecodeString(site.PSKHex)
	if err != nil {
		t.Fatalf("decode PSK: %v", err)
	}
	nnepSrv, _ := sessiontest.NewServer(t, psk, func(_ context.Context, req map[string]any) map[string]any {
		if ntlv.ScalarString(req["plugin_id"]) == dbmanager.InspectorPluginID {
			raw, _ := json.Marshal(map[string]any{
				"kind":    "site_db_inspection",
				"runtime": map[string]any{"language": "nodejs", "version": "v22.0.0", "os": "linux"},
				"candidates": []map[string]any{
					{
						"source_type":   "env_var",
						"source_detail": "DATABASE_URL",
						"confidence":    "medium",
						"url":           "mysql://root:webapiPlainSecret!@127.0.0.1:3306/shop",
					},
				},
			})
			return map[string]any{
				"status":      "ok",
				"runtime":     "nodejs",
				"cache_mode":  "vm_context",
				"duration_ms": int64(3),
				"data":        map[string]any{"ok": "1", "rj": string(raw)},
			}
		}
		return map[string]any{"status": "error", "error_code": "unexpected_plugin"}
	})
	if _, err := svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &nnepSrv.URL}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/sites/"+site.ID+"/database/inspect-site", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("X-NoOne-Token", token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("inspect-site status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get(opsec.HeaderOpsecOperation) != opsec.OperationDatabaseQuery {
		t.Fatalf("inspect-site opsec header = %q, want %q", rec.Header().Get(opsec.HeaderOpsecOperation), opsec.OperationDatabaseQuery)
	}
	if !strings.Contains(rec.Body.String(), "webapiPlainSecret!") {
		t.Fatalf("inspect-site response missing plaintext password: %s", rec.Body.String())
	}
}
