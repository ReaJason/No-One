package webapi

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"noone/internal/app"
	"noone/internal/store"
)

const maxActivityExportRows = 10000

func parseActivityTimeParam(name, raw string) (time.Time, string, error) {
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
	return time.Time{}, "", fmt.Errorf("%s must be a valid RFC3339 timestamp", name)
}

func parseActivityFilter(r *http.Request) (store.ActivityFilter, error) {
	q := r.URL.Query()
	rawFrom := strings.TrimSpace(q.Get("from"))
	if rawFrom == "" {
		rawFrom = strings.TrimSpace(q.Get("since"))
	}
	rawTo := strings.TrimSpace(q.Get("to"))
	if rawTo == "" {
		rawTo = strings.TrimSpace(q.Get("until"))
	}

	fromTime, normFrom, err := parseActivityTimeParam("from", rawFrom)
	if err != nil {
		return store.ActivityFilter{}, err
	}
	toTime, normTo, err := parseActivityTimeParam("to", rawTo)
	if err != nil {
		return store.ActivityFilter{}, err
	}
	if !fromTime.IsZero() && !toTime.IsZero() && fromTime.After(toTime) {
		return store.ActivityFilter{}, fmt.Errorf("from must be earlier than or equal to to")
	}

	highRiskRaw := strings.TrimSpace(q.Get("high_risk"))
	highRiskOnly := highRiskRaw == "1" || strings.EqualFold(highRiskRaw, "true")

	return store.ActivityFilter{
		Actor:        strings.TrimSpace(q.Get("actor")),
		SiteID:       strings.TrimSpace(q.Get("site_id")),
		Decision:     strings.TrimSpace(q.Get("decision")),
		Action:       strings.TrimSpace(q.Get("action")),
		RequestID:    strings.TrimSpace(q.Get("request_id")),
		Query:        strings.TrimSpace(q.Get("q")),
		HighRiskOnly: highRiskOnly,
		From:         normFrom,
		To:           normTo,
	}, nil
}

func (s *Server) handleListActivity(w http.ResponseWriter, r *http.Request) {
	pageSize := queryInt(r, "page_size", 0)
	if pageSize <= 0 {
		pageSize = queryInt(r, "limit", 100)
	}
	if pageSize <= 0 {
		pageSize = 100
	}
	if pageSize > 500 {
		pageSize = 500
	}

	page := queryInt(r, "page", 1)
	if page < 1 {
		page = 1
	}

	offset := (page - 1) * pageSize
	if rawOffset := strings.TrimSpace(r.URL.Query().Get("offset")); rawOffset != "" {
		if parsed := queryInt(r, "offset", 0); parsed >= 0 {
			offset = parsed
			page = offset/pageSize + 1
		}
	}

	filter, err := parseActivityFilter(r)
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	filter.Limit = pageSize
	filter.Offset = offset

	total, err := s.app.CountActivityFiltered(r.Context(), filter)
	if err != nil {
		writeErr(w, err)
		return
	}
	items, err := s.app.ListActivityFiltered(r.Context(), filter)
	if err != nil {
		writeErr(w, err)
		return
	}
	actions, err := s.app.ListActivityActions(r.Context())
	if err != nil {
		actions = []string{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items":     items,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
		"offset":    offset,
		"has_more":  offset+len(items) < total,
		"actions":   actions,
	})
}

func (s *Server) handleExportActivity(w http.ResponseWriter, r *http.Request) {
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "json"
	}
	if format != "json" && format != "csv" {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "format must be json or csv")
		return
	}

	filter, err := parseActivityFilter(r)
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}

	total, err := s.app.CountActivityFiltered(r.Context(), filter)
	if err != nil {
		writeErr(w, err)
		return
	}
	items, truncated, err := s.app.ListActivityExport(r.Context(), filter, maxActivityExportRows)
	if err != nil {
		writeErr(w, err)
		return
	}

	siteNames := map[string]string{}
	if sites, listErr := s.app.ListSites(r.Context(), true); listErr == nil {
		for _, st := range sites {
			siteNames[st.ID] = st.Name
		}
	}

	exportedAt := time.Now().UTC().Format(time.RFC3339)
	filename := fmt.Sprintf("noone-audit-%s.%s", time.Now().UTC().Format("20060102-150405"), format)

	activeFilters := map[string]any{}
	if filter.Actor != "" {
		activeFilters["actor"] = filter.Actor
	}
	if filter.SiteID != "" {
		activeFilters["site_id"] = filter.SiteID
	}
	if filter.Decision != "" {
		activeFilters["decision"] = filter.Decision
	}
	if filter.Action != "" {
		activeFilters["action"] = filter.Action
	}
	if filter.RequestID != "" {
		activeFilters["request_id"] = filter.RequestID
	}
	if filter.From != "" {
		activeFilters["from"] = filter.From
	}
	if filter.To != "" {
		activeFilters["to"] = filter.To
	}

	var payload []byte
	var contentType string

	switch format {
	case "json":
		type exportEntry struct {
			store.ActivityEntry
			TargetSiteName string `json:"target_site_name,omitempty"`
		}
		enriched := make([]exportEntry, 0, len(items))
		for _, item := range items {
			enriched = append(enriched, exportEntry{
				ActivityEntry:  item,
				TargetSiteName: siteNames[item.TargetSiteID],
			})
		}
		doc := map[string]any{
			"exported_at":    exportedAt,
			"filters":        activeFilters,
			"total":          total,
			"exported_count": len(enriched),
			"truncated":      truncated,
			"items":          enriched,
		}
		payload, err = json.MarshalIndent(doc, "", "  ")
		if err != nil {
			writeErr(w, err)
			return
		}
		contentType = "application/json; charset=utf-8"

	case "csv":
		var buf bytes.Buffer
		cw := csv.NewWriter(&buf)
		header := []string{
			"id",
			"created_at",
			"actor_type",
			"client_id",
			"request_id",
			"action",
			"target_site_id",
			"target_site_name",
			"target_path",
			"decision",
			"result_code",
			"high_risk",
			"summary",
			"auth_scope_json",
			"params_json",
			"result_json",
		}
		if err := cw.Write(header); err != nil {
			writeErr(w, err)
			return
		}
		for _, item := range items {
			highRisk := app.IsHighRiskAction(item.Action)
			var summary, authScopeJSON, paramsJSON, resultJSON string
			if item.Details != nil {
				if item.Details.HighRisk {
					highRisk = true
				}
				summary = item.Details.Summary
				if item.Details.AuthScope != nil {
					if raw, mErr := json.Marshal(item.Details.AuthScope); mErr == nil {
						authScopeJSON = string(raw)
					}
				}
				if len(item.Details.Params) > 0 {
					if raw, mErr := json.Marshal(item.Details.Params); mErr == nil {
						paramsJSON = string(raw)
					}
				}
				if len(item.Details.Result) > 0 {
					if raw, mErr := json.Marshal(item.Details.Result); mErr == nil {
						resultJSON = string(raw)
					}
				}
			}
			row := []string{
				item.ID,
				item.CreatedAt,
				item.ActorType,
				item.ClientID,
				item.RequestID,
				item.Action,
				item.TargetSiteID,
				siteNames[item.TargetSiteID],
				item.TargetPath,
				item.Decision,
				item.ResultCode,
				strconv.FormatBool(highRisk),
				summary,
				authScopeJSON,
				paramsJSON,
				resultJSON,
			}
			if err := cw.Write(row); err != nil {
				writeErr(w, err)
				return
			}
		}
		cw.Flush()
		if err := cw.Error(); err != nil {
			writeErr(w, err)
			return
		}
		payload = buf.Bytes()
		contentType = "text/csv; charset=utf-8"
	}

	s.app.LogActivityWithDetails(r.Context(), app.AdminActor(), "activity.export", filter.SiteID, "", "allow", "ok", &store.ActivityDetails{
		Summary: fmt.Sprintf("Exported %d audit records as %s", len(items), strings.ToUpper(format)),
		Params: map[string]any{
			"format":  format,
			"filters": activeFilters,
		},
		Result: map[string]any{
			"exported_count": len(items),
			"total":          total,
			"truncated":      truncated,
			"filename":       filename,
		},
	})

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("X-Export-Count", strconv.Itoa(len(items)))
	w.Header().Set("X-Export-Truncated", strconv.FormatBool(truncated))
	w.Header().Set("Access-Control-Expose-Headers", "Content-Disposition, X-Export-Count, X-Export-Truncated")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}
