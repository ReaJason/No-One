package webapi

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"noone/internal/app"
	"noone/internal/dbmanager"
	"noone/internal/store"
)

const (
	maxDBQueryBodyBytes  = dbmanager.MaxSQLBytes + 256*1024
	maxDBScriptBodyBytes = dbmanager.MaxBatchSQLBytes + 256*1024
)

func decodeJSONWithLimit(r *http.Request, limit int64, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, limit))
	dec.UseNumber()
	return dec.Decode(dst)
}

func (s *Server) handleListDatabaseEngines(w http.ResponseWriter, r *http.Request) {
	runtime := strings.TrimSpace(r.URL.Query().Get("runtime"))
	writeJSON(w, http.StatusOK, map[string]any{
		"engines": s.app.ListDatabaseEngines(runtime),
	})
}

func (s *Server) handleListSiteDatabaseEngines(w http.ResponseWriter, r *http.Request) {
	engines, err := s.app.ListSiteDatabaseEngines(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"engines": engines,
	})
}

func (s *Server) handleListDatabaseConnections(w http.ResponseWriter, r *http.Request) {
	conns, err := s.app.ListDatabaseConnections(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"connections": conns})
}

func (s *Server) handleCreateDatabaseConnection(w http.ResponseWriter, r *http.Request) {
	var cfg dbmanager.ConnectionConfig
	if err := decodeJSON(r, &cfg); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	conn, err := s.app.CreateDatabaseConnection(r.Context(), app.AdminActor(), r.PathValue("id"), cfg)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"connection": conn})
}

func (s *Server) handleGetDatabaseConnection(w http.ResponseWriter, r *http.Request) {
	conn, err := s.app.GetDatabaseConnection(r.Context(), r.PathValue("id"), r.PathValue("connId"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"connection": conn})
}

func (s *Server) handleUpdateDatabaseConnection(w http.ResponseWriter, r *http.Request) {
	var cfg dbmanager.ConnectionConfig
	if err := decodeJSON(r, &cfg); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	conn, err := s.app.UpdateDatabaseConnection(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("connId"), cfg)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"connection": conn})
}

func (s *Server) handleDeleteDatabaseConnection(w http.ResponseWriter, r *http.Request) {
	connID := r.PathValue("connId")
	if err := s.app.DeleteDatabaseConnection(r.Context(), app.AdminActor(), r.PathValue("id"), connID); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_connection_id": connID})
}

func (s *Server) handleTestDatabaseConnection(w http.ResponseWriter, r *http.Request) {
	res, err := s.app.TestDatabaseConnection(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("connId"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": res})
}

func (s *Server) handleOpenDatabaseSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ReadOnly bool   `json:"read_only"`
		Database string `json:"database"`
		Schema   string `json:"schema"`
	}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	res, err := s.app.OpenDatabaseSession(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("connId"), body.ReadOnly, dbmanager.OpenSessionOptions{
		Database: body.Database,
		Schema:   body.Schema,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": res})
}

func (s *Server) handleCloseDatabaseSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SessionID string `json:"session_id"`
	}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	if err := s.app.CloseDatabaseSession(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("connId"), body.SessionID); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "session_id": body.SessionID})
}

func (s *Server) handleLoadDatabaseCatalog(w http.ResponseWriter, r *http.Request) {
	var req dbmanager.CatalogRequest
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	res, err := s.app.LoadDatabaseCatalog(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("connId"), req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"catalog": res})
}

func (s *Server) handleQueryDatabase(w http.ResponseWriter, r *http.Request) {
	var req dbmanager.QueryRequest
	if err := decodeJSONWithLimit(r, maxDBQueryBodyBytes, &req); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	res, err := s.app.QueryDatabase(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("connId"), req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": res})
}

func (s *Server) handleExecuteDatabase(w http.ResponseWriter, r *http.Request) {
	var req dbmanager.ExecuteRequest
	if err := decodeJSONWithLimit(r, maxDBScriptBodyBytes, &req); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	res, err := s.app.ExecuteDatabase(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("connId"), req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": res})
}

func (s *Server) handleFetchDatabaseCursor(w http.ResponseWriter, r *http.Request) {
	var req dbmanager.FetchRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	res, err := s.app.FetchDatabaseCursor(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("connId"), req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": res})
}

func (s *Server) handleCloseDatabaseCursor(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SessionID string `json:"session_id"`
		CursorID  string `json:"cursor_id"`
	}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	if err := s.app.CloseDatabaseCursor(r.Context(), r.PathValue("id"), r.PathValue("connId"), body.SessionID, body.CursorID); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cursor_id": body.CursorID})
}

func (s *Server) handleCancelDatabaseQuery(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SessionID string `json:"session_id"`
	}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	cancelled, err := s.app.CancelDatabaseQuery(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("connId"), body.SessionID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cancelled": cancelled, "session_id": body.SessionID})
}

func (s *Server) handleMutateDatabaseRows(w http.ResponseWriter, r *http.Request) {
	var req dbmanager.MutateRequest
	if err := decodeJSONWithLimit(r, maxDBScriptBodyBytes, &req); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	res, err := s.app.MutateDatabaseRows(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("connId"), req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": res})
}

func (s *Server) handleDatabaseTransaction(w http.ResponseWriter, r *http.Request) {
	var req dbmanager.TransactionRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	sess, err := s.app.DatabaseTransaction(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("connId"), req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"session": sess})
}

func (s *Server) handleInspectDatabaseDrivers(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Engine       string   `json:"engine"`
		ConnectionID string   `json:"connection_id"`
		Libs         []string `json:"libs"`
	}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	siteID := r.PathValue("id")
	if connID := strings.TrimSpace(body.ConnectionID); connID != "" {
		conn, err := s.app.GetDatabaseConnection(r.Context(), siteID, connID)
		if err != nil {
			writeErr(w, err)
			return
		}
		if conn != nil {
			if strings.TrimSpace(body.Engine) == "" {
				body.Engine = conn.Engine
			}
			if len(body.Libs) == 0 {
				switch {
				case conn.Java != nil && len(conn.Java.DriverLibs) > 0:
					body.Libs = conn.Java.DriverLibs
				case conn.DotNet != nil && len(conn.DotNet.ProviderPaths) > 0:
					body.Libs = conn.DotNet.ProviderPaths
				case conn.NodeJS != nil && strings.TrimSpace(conn.NodeJS.CLIPath) != "":
					body.Libs = []string{conn.NodeJS.CLIPath}
				}
			}
		}
	}
	insp, err := s.app.InspectDatabaseDrivers(r.Context(), app.AdminActor(), siteID, body.Engine, body.Libs)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"inspection": insp})
}

func (s *Server) handleInspectSiteDatabases(w http.ResponseWriter, r *http.Request) {
	var req dbmanager.SiteInspectionRequest
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	res, err := s.app.InspectSiteDatabases(r.Context(), app.AdminActor(), r.PathValue("id"), req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": res})
}

func (s *Server) handleListDatabaseHistory(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := store.DatabaseQueryHistoryFilter{
		ConnectionID: strings.TrimSpace(q.Get("connection_id")),
		Status:       strings.TrimSpace(q.Get("status")),
	}
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a non-negative integer")
			return
		}
		filter.Limit = n
	}
	if raw := strings.TrimSpace(q.Get("offset")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			writeErrCode(w, http.StatusBadRequest, "invalid_input", "offset must be a non-negative integer")
			return
		}
		filter.Offset = n
	}
	entries, err := s.app.ListDatabaseHistory(r.Context(), r.PathValue("id"), filter)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) handleDeleteDatabaseHistoryEntry(w http.ResponseWriter, r *http.Request) {
	entryID := r.PathValue("entryId")
	if err := s.app.DeleteDatabaseHistoryEntry(r.Context(), r.PathValue("id"), entryID); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_entry_id": entryID})
}

func (s *Server) handleClearDatabaseHistory(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Confirm *bool `json:"confirm"`
	}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	if body.Confirm != nil && !*body.Confirm {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "confirm must be true to clear database history")
		return
	}
	removed, err := s.app.ClearDatabaseHistory(r.Context(), app.AdminActor(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed_count": removed})
}

func (s *Server) handleListDatabaseSavedQueries(w http.ResponseWriter, r *http.Request) {
	queries, err := s.app.ListDatabaseSavedQueries(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if connID := strings.TrimSpace(r.URL.Query().Get("connection_id")); connID != "" {
		filtered := make([]store.DatabaseSavedQuery, 0, len(queries))
		for _, q := range queries {
			if q.ConnectionID == connID {
				filtered = append(filtered, q)
			}
		}
		queries = filtered
	}
	writeJSON(w, http.StatusOK, map[string]any{"queries": queries})
}

func (s *Server) handleCreateDatabaseSavedQuery(w http.ResponseWriter, r *http.Request) {
	var in app.SavedQueryInput
	if err := decodeJSONWithLimit(r, maxDBScriptBodyBytes, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	q, err := s.app.CreateDatabaseSavedQuery(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"query": q})
}

func (s *Server) handleUpdateDatabaseSavedQuery(w http.ResponseWriter, r *http.Request) {
	var in app.SavedQueryInput
	if err := decodeJSONWithLimit(r, maxDBScriptBodyBytes, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	q, err := s.app.UpdateDatabaseSavedQuery(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("queryId"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"query": q})
}

func (s *Server) handleDeleteDatabaseSavedQuery(w http.ResponseWriter, r *http.Request) {
	queryID := r.PathValue("queryId")
	if err := s.app.DeleteDatabaseSavedQuery(r.Context(), app.AdminActor(), r.PathValue("id"), queryID); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_query_id": queryID})
}

func (s *Server) handleStartDatabaseExport(w http.ResponseWriter, r *http.Request) {
	var req dbmanager.StartExportRequest
	if err := decodeJSONWithLimit(r, maxDBQueryBodyBytes, &req); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	job, err := s.app.StartDatabaseExport(r.Context(), app.AdminActor(), r.PathValue("id"), req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job": job})
}

func (s *Server) handleListDatabaseExports(w http.ResponseWriter, r *http.Request) {
	jobs, err := s.app.ListDatabaseExports(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs})
}

func (s *Server) handleGetDatabaseExport(w http.ResponseWriter, r *http.Request) {
	job, err := s.app.GetDatabaseExport(r.Context(), r.PathValue("id"), r.PathValue("jobId"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (s *Server) handleCancelDatabaseExport(w http.ResponseWriter, r *http.Request) {
	job, err := s.app.CancelDatabaseExport(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("jobId"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (s *Server) handleDownloadDatabaseExportArtifact(w http.ResponseWriter, r *http.Request) {
	art, err := s.app.GetDatabaseExportArtifact(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("jobId"), true)
	if err != nil {
		writeErr(w, err)
		return
	}
	f, err := os.Open(art.Path)
	if err != nil {
		writeErr(w, err)
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", art.ContentType)
	w.Header().Set("Content-Disposition", formatContentDisposition(art.FileName))
	w.Header().Set("Access-Control-Expose-Headers", "Content-Disposition")
	w.Header().Set("Content-Length", strconv.FormatInt(art.SizeBytes, 10))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
}

func (s *Server) handleSaveDatabaseExportDesktop(w http.ResponseWriter, r *http.Request) {
	art, err := s.app.GetDatabaseExportArtifact(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("jobId"), false)
	if err != nil {
		writeErr(w, err)
		return
	}
	if s.fileSaver == nil {
		writeErrCode(w, http.StatusNotImplemented, "desktop_unavailable", "native save dialog is only available in desktop mode")
		return
	}
	filename := sanitizeDownloadName(art.FileName)
	var (
		savedPath string
		canceled  bool
	)
	if pathSaver, ok := s.fileSaver.(FilePathSaver); ok {
		savedPath, canceled, err = pathSaver.SaveFileFromPath(filename, art.Path)
	} else {
		raw, readErr := os.ReadFile(art.Path)
		if readErr != nil {
			writeErr(w, readErr)
			return
		}
		savedPath, canceled, err = s.fileSaver.SaveFile(filename, raw)
	}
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

func (s *Server) handleDeleteDatabaseExport(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("jobId")
	if err := s.app.DeleteDatabaseExport(r.Context(), app.AdminActor(), r.PathValue("id"), jobID); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_job_id": jobID})
}
