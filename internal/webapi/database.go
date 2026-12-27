package webapi

import (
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

func (s *Server) handleListDatabaseEngines(w http.ResponseWriter, r *http.Request) {
	runtime := strings.TrimSpace(r.URL.Query().Get("runtime"))
	writeJSON(w, http.StatusOK, map[string]any{
		"engines": s.app.ListDatabaseEngines(runtime),
	})
}

func (s *Server) handleDeleteDatabaseConnection(w http.ResponseWriter, r *http.Request) {
	connID := r.PathValue("connId")
	err := s.app.DeleteDatabaseConnection(r.Context(), app.AdminActor(), r.PathValue("id"), connID)
	writeResult(w, http.StatusOK, map[string]any{"ok": true, "deleted_connection_id": connID}, err)
}

func (s *Server) handleOpenDatabaseSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ReadOnly bool   `json:"read_only"`
		Database string `json:"database"`
		Schema   string `json:"schema"`
	}
	if !decodeJSONOrWriteErr(w, r, &body, decodeOptional, "") {
		return
	}
	res, err := s.app.OpenDatabaseSession(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("connId"), body.ReadOnly, dbmanager.OpenSessionOptions{
		Database: body.Database,
		Schema:   body.Schema,
	})
	writeKeyedResult(w, http.StatusOK, "result", res, err)
}

func (s *Server) handleCloseDatabaseSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SessionID string `json:"session_id"`
	}
	if !decodeJSONOrWriteErr(w, r, &body, decodeOptional, "") {
		return
	}
	err := s.app.CloseDatabaseSession(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("connId"), body.SessionID)
	writeResult(w, http.StatusOK, map[string]any{"ok": true, "session_id": body.SessionID}, err)
}

func (s *Server) handleCloseDatabaseCursor(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SessionID string `json:"session_id"`
		CursorID  string `json:"cursor_id"`
	}
	if !decodeJSONOrWriteErr(w, r, &body, decodeOptional, "") {
		return
	}
	err := s.app.CloseDatabaseCursor(r.Context(), r.PathValue("id"), r.PathValue("connId"), body.SessionID, body.CursorID)
	writeResult(w, http.StatusOK, map[string]any{"ok": true, "cursor_id": body.CursorID}, err)
}

func (s *Server) handleCancelDatabaseQuery(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SessionID string `json:"session_id"`
	}
	if !decodeJSONOrWriteErr(w, r, &body, decodeOptional, "") {
		return
	}
	cancelled, err := s.app.CancelDatabaseQuery(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("connId"), body.SessionID)
	writeResult(w, http.StatusOK, map[string]any{"ok": true, "cancelled": cancelled, "session_id": body.SessionID}, err)
}

func (s *Server) handleInspectDatabaseDrivers(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Engine       string   `json:"engine"`
		ConnectionID string   `json:"connection_id"`
		Libs         []string `json:"libs"`
	}
	if !decodeJSONOrWriteErr(w, r, &body, decodeOptional, "") {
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
	writeKeyedResult(w, http.StatusOK, "inspection", insp, err)
}

func (s *Server) handleListDatabaseHistory(w http.ResponseWriter, r *http.Request) {
	limit, offset, ok := parsePaginationOrWriteErr(w, r, 0, true)
	if !ok {
		return
	}
	q := r.URL.Query()
	filter := store.DatabaseQueryHistoryFilter{
		ConnectionID: strings.TrimSpace(q.Get("connection_id")),
		Status:       strings.TrimSpace(q.Get("status")),
		Limit:        limit,
		Offset:       offset,
	}
	entries, err := s.app.ListDatabaseHistory(r.Context(), r.PathValue("id"), filter)
	writeKeyedResult(w, http.StatusOK, "entries", entries, err)
}

func (s *Server) handleDeleteDatabaseHistoryEntry(w http.ResponseWriter, r *http.Request) {
	entryID := r.PathValue("entryId")
	err := s.app.DeleteDatabaseHistoryEntry(r.Context(), r.PathValue("id"), entryID)
	writeResult(w, http.StatusOK, map[string]any{"ok": true, "deleted_entry_id": entryID}, err)
}

func (s *Server) handleClearDatabaseHistory(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Confirm *bool `json:"confirm"`
	}
	if !decodeJSONOrWriteErr(w, r, &body, decodeOptional, "") {
		return
	}
	if body.Confirm != nil && !*body.Confirm {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "confirm must be true to clear database history")
		return
	}
	removed, err := s.app.ClearDatabaseHistory(r.Context(), app.AdminActor(), r.PathValue("id"))
	writeResult(w, http.StatusOK, map[string]any{"ok": true, "removed_count": removed}, err)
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

func (s *Server) handleDeleteDatabaseSavedQuery(w http.ResponseWriter, r *http.Request) {
	queryID := r.PathValue("queryId")
	err := s.app.DeleteDatabaseSavedQuery(r.Context(), app.AdminActor(), r.PathValue("id"), queryID)
	writeResult(w, http.StatusOK, map[string]any{"ok": true, "deleted_query_id": queryID}, err)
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
	s.saveArtifactDesktop(w, art.FileName, art.Path)
}

func (s *Server) handleDeleteDatabaseExport(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("jobId")
	err := s.app.DeleteDatabaseExport(r.Context(), app.AdminActor(), r.PathValue("id"), jobID)
	writeResult(w, http.StatusOK, map[string]any{"ok": true, "deleted_job_id": jobID}, err)
}
