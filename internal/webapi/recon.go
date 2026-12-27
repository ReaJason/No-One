package webapi

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"noone/internal/app"
	"noone/internal/store"
)

func parsePortScanHistoryFilter(r *http.Request) (store.PortScanHistoryFilter, error) {
	q := r.URL.Query()
	limit, offset, err := parsePaginationQuery(r, store.DefaultPortScanHistoryLimit, false)
	if err != nil {
		return store.PortScanHistoryFilter{}, err
	}
	status := strings.ToLower(strings.TrimSpace(q.Get("status")))
	switch status {
	case "", "success", "ok", "error", "failed":
	case "all":
		status = ""
	default:
		return store.PortScanHistoryFilter{}, fmt.Errorf("status must be success, error, or all")
	}
	mode := strings.ToLower(strings.TrimSpace(q.Get("mode")))
	switch mode {
	case "", "cidr", "task", "single", "host", "enhanced", "basic":
	case "all":
		mode = ""
	default:
		return store.PortScanHistoryFilter{}, fmt.Errorf("mode must be cidr, single, enhanced, basic, or all")
	}
	normFrom, normTo, err := parseTimeRangeQuery(q, true)
	if err != nil {
		return store.PortScanHistoryFilter{}, err
	}
	queryText := strings.TrimSpace(q.Get("q"))
	if queryText == "" {
		queryText = strings.TrimSpace(q.Get("query"))
	}
	includeResponse := strings.ToLower(strings.TrimSpace(q.Get("include_response")))
	switch includeResponse {
	case "", "all", "latest", "none":
	default:
		return store.PortScanHistoryFilter{}, fmt.Errorf("include_response must be one of all, latest, none")
	}
	return store.PortScanHistoryFilter{
		Limit:           limit,
		Offset:          offset,
		Query:           queryText,
		Status:          status,
		Mode:            mode,
		TaskID:          strings.TrimSpace(q.Get("task_id")),
		From:            normFrom,
		To:              normTo,
		IncludeResponse: includeResponse,
	}, nil
}

func (s *Server) logPortScanHistoryExport(r *http.Request, siteID, target, format string, out *app.PortScanHistoryExport, exportErr error) {
	details := &store.ActivityDetails{
		Params: map[string]any{
			"format":       format,
			"target_entry": target,
		},
	}
	resultCode := "ok"
	if exportErr != nil {
		resultCode = "error"
		details.Summary = "Port scan history export failed"
		details.Result = map[string]any{
			"error_message": exportErr.Error(),
		}
	} else {
		details.Summary = fmt.Sprintf("Exported %d port scan history entries as %s", out.Count, strings.ToUpper(out.Format))
		details.Result = map[string]any{
			"exported_count": out.Count,
			"format":         out.Format,
			"filename":       out.Filename,
		}
	}
	s.app.LogActivityWithDetails(r.Context(), app.AdminActor(), "portscan.history.export", siteID, target, "allow", resultCode, details)
}

func (s *Server) writePortScanHistoryExport(w http.ResponseWriter, r *http.Request, siteID, target string, out *app.PortScanHistoryExport, err error) {
	rawFormat := strings.TrimSpace(r.URL.Query().Get("format"))
	s.logPortScanHistoryExport(r, siteID, target, rawFormat, out, err)
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", out.ContentType)
	w.Header().Set("Content-Disposition", formatContentDisposition(out.Filename))
	w.Header().Set("X-Export-Count", strconv.Itoa(out.Count))
	w.Header().Set("Access-Control-Expose-Headers", "Content-Disposition, X-Export-Count")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out.Body)
}

func (s *Server) handleExportPortScanHistory(w http.ResponseWriter, r *http.Request) {
	siteID := r.PathValue("id")
	filter, err := parsePortScanHistoryFilter(r)
	if err != nil {
		s.logPortScanHistoryExport(r, siteID, "", r.URL.Query().Get("format"), nil, err)
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	filter.IncludeResponse = "all"
	out, err := s.app.ExportPortScanHistory(r.Context(), siteID, filter, r.URL.Query().Get("format"))
	s.writePortScanHistoryExport(w, r, siteID, "", out, err)
}

func (s *Server) handleExportPortScanHistoryEntry(w http.ResponseWriter, r *http.Request) {
	siteID := r.PathValue("id")
	entryID := r.PathValue("entryId")
	out, err := s.app.ExportPortScanHistoryEntry(r.Context(), siteID, entryID, r.URL.Query().Get("format"))
	s.writePortScanHistoryExport(w, r, siteID, entryID, out, err)
}
