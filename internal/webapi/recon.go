package webapi

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"noone/internal/app"
	"noone/internal/recon"
	"noone/internal/store"
)

func parsePortScanHistoryTimeParam(name, raw string, endOfDay bool) (time.Time, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, "", nil
	}
	if t, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
		return t.UTC(), t.UTC().Format(time.RFC3339Nano), nil
	}
	if t, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return t.UTC(), t.UTC().Format(time.RFC3339Nano), nil
	}
	if t, err := time.Parse("2006-01-02", trimmed); err == nil {
		if endOfDay {
			t = t.Add(24*time.Hour - time.Nanosecond)
		}
		return t.UTC(), t.UTC().Format(time.RFC3339Nano), nil
	}
	return time.Time{}, "", fmt.Errorf("%s must be a valid RFC3339 timestamp or YYYY-MM-DD date", name)
}

func parsePortScanHistoryFilter(r *http.Request) (store.PortScanHistoryFilter, error) {
	q := r.URL.Query()
	limit, ok := parsePositiveLimitParam(r, store.DefaultPortScanHistoryLimit)
	if !ok {
		return store.PortScanHistoryFilter{}, fmt.Errorf("limit must be a positive integer")
	}
	offset := 0
	if rawOffset := strings.TrimSpace(q.Get("offset")); rawOffset != "" {
		parsed, err := strconv.Atoi(rawOffset)
		if err != nil || parsed < 0 {
			return store.PortScanHistoryFilter{}, fmt.Errorf("offset must be a non-negative integer")
		}
		offset = parsed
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
	rawFrom := strings.TrimSpace(q.Get("from"))
	if rawFrom == "" {
		rawFrom = strings.TrimSpace(q.Get("since"))
	}
	rawTo := strings.TrimSpace(q.Get("to"))
	if rawTo == "" {
		rawTo = strings.TrimSpace(q.Get("until"))
	}
	fromTime, normFrom, err := parsePortScanHistoryTimeParam("from", rawFrom, false)
	if err != nil {
		return store.PortScanHistoryFilter{}, err
	}
	toTime, normTo, err := parsePortScanHistoryTimeParam("to", rawTo, true)
	if err != nil {
		return store.PortScanHistoryFilter{}, err
	}
	if !fromTime.IsZero() && !toTime.IsZero() && fromTime.After(toTime) {
		return store.PortScanHistoryFilter{}, fmt.Errorf("from must be earlier than or equal to to")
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

func (s *Server) handleGetPortScanHistory(w http.ResponseWriter, r *http.Request) {
	entry, err := s.app.GetPortScanHistory(r.Context(), r.PathValue("id"), r.PathValue("entryId"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entry": entry})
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

func (s *Server) handleStartPortScanCIDR(w http.ResponseWriter, r *http.Request) {
	var in app.PortScanCIDRRequest
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	task, err := s.app.StartPortScanCIDRTask(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"task": task})
}

func (s *Server) handleListPortScanCIDRTasks(w http.ResponseWriter, r *http.Request) {
	limit, ok := parsePositiveLimitParam(r, store.DefaultPortScanCIDRTaskLimit)
	if !ok {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
		return
	}
	tasks, err := s.app.ListPortScanCIDRTasks(r.Context(), r.PathValue("id"), limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks})
}

func (s *Server) handleGetPortScanCIDRTask(w http.ResponseWriter, r *http.Request) {
	task, err := s.app.GetPortScanCIDRTask(r.Context(), r.PathValue("id"), r.PathValue("taskId"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": task})
}

func (s *Server) handleCancelPortScanCIDRTask(w http.ResponseWriter, r *http.Request) {
	task, err := s.app.CancelPortScanCIDRTask(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("taskId"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": task})
}

func (s *Server) handleReconDNSBulk(w http.ResponseWriter, r *http.Request) {
	var in recon.DNSBulkRequest
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ReconDNSBulk(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleReconDNSQuery(w http.ResponseWriter, r *http.Request) {
	var in recon.DNSQueryRequest
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ReconDNSQuery(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleReconUDPProbe(w http.ResponseWriter, r *http.Request) {
	var in recon.UDPProbeRequest
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ReconUDPProbe(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleReconTCPProbe(w http.ResponseWriter, r *http.Request) {
	var in recon.TCPProbeRequest
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ReconTCPProbe(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleReconICMPProbe(w http.ResponseWriter, r *http.Request) {
	var in recon.ICMPProbeRequest
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ReconICMPProbe(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleReconSMBProbe(w http.ResponseWriter, r *http.Request) {
	var in recon.HostPortRequest
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ReconSMBProbe(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleReconNetBIOSProbe(w http.ResponseWriter, r *http.Request) {
	var in recon.HostPortRequest
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ReconNetBIOSProbe(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleReconOXIDProbe(w http.ResponseWriter, r *http.Request) {
	var in recon.HostPortRequest
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ReconOXIDProbe(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleReconMS17Probe(w http.ResponseWriter, r *http.Request) {
	var in recon.HostPortRequest
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ReconMS17Probe(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}
