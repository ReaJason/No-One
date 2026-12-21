package webapi

import (
	"net/http"
	"strings"

	"noone/internal/app"
)

const maxSiteShareBodyBytes = 2 << 20

func (s *Server) handleCreateSiteShareLinks(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SiteIDs      []string `json:"site_ids"`
		IncludeProxy *bool    `json:"include_proxy,omitempty"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSiteShareBodyBytes)
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	includeProxy := true
	if body.IncludeProxy != nil {
		includeProxy = *body.IncludeProxy
	}
	items, err := s.app.BuildSiteShareLinks(r.Context(), app.CreateSiteShareLinksInput{
		SiteIDs:      body.SiteIDs,
		IncludeProxy: includeProxy,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	links := make([]string, 0, len(items))
	for _, it := range items {
		links = append(links, it.ShareLink)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"links": links,
		"text":  strings.Join(links, "\n"),
	})
}

func (s *Server) handleParseSiteShareLinks(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RawText string   `json:"raw_text,omitempty"`
		Links   []string `json:"links,omitempty"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSiteShareBodyBytes)
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	items, err := s.app.ParseSiteShareLinks(r.Context(), body.RawText, body.Links)
	if err != nil {
		writeErr(w, err)
		return
	}
	validCount := 0
	conflictCount := 0
	loopbackProxyCount := 0
	hasGroupPathCount := 0
	for _, it := range items {
		if !it.Valid {
			continue
		}
		validCount++
		if it.ConflictSite != nil {
			conflictCount++
		}
		if it.IsLoopbackProxy {
			loopbackProxyCount++
		}
		if it.Payload != nil && len(it.Payload.GroupPath) > 0 {
			hasGroupPathCount++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":                items,
		"total_count":          len(items),
		"valid_count":          validCount,
		"invalid_count":        len(items) - validCount,
		"conflict_count":       conflictCount,
		"loopback_proxy_count": loopbackProxyCount,
		"group_path_count":     hasGroupPathCount,
	})
}

type importedSiteItemView struct {
	Index            int      `json:"index"`
	Action           string   `json:"action"`
	Site             siteView `json:"site"`
	SiteProxyCleared bool     `json:"site_proxy_cleared,omitempty"`
}

func (s *Server) handleImportSiteShareLinks(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RawText           string   `json:"raw_text,omitempty"`
		Links             []string `json:"links,omitempty"`
		GroupID           string   `json:"group_id,omitempty"`
		PreserveGroupPath bool     `json:"preserve_group_path"`
		ConflictPolicy    string   `json:"conflict_policy,omitempty"`
		ProxyMode         string   `json:"proxy_mode,omitempty"`
		OverrideProxyURL  string   `json:"override_proxy_url,omitempty"`
		NameOverride      string   `json:"name_override,omitempty"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSiteShareBodyBytes)
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	conflictPolicy := strings.TrimSpace(body.ConflictPolicy)
	if conflictPolicy == "" {
		conflictPolicy = app.ShareConflictUpdateExisting
	}
	proxyMode := strings.TrimSpace(body.ProxyMode)
	if proxyMode == "" {
		proxyMode = app.ShareProxyKeep
	}

	res, err := s.app.ImportSiteShareLinks(r.Context(), app.ImportSiteShareInput{
		RawText:           body.RawText,
		Links:             body.Links,
		GroupID:           body.GroupID,
		PreserveGroupPath: body.PreserveGroupPath,
		ConflictPolicy:    conflictPolicy,
		ProxyMode:         proxyMode,
		OverrideProxyURL:  body.OverrideProxyURL,
		NameOverride:      body.NameOverride,
	})
	if err != nil {
		writeErr(w, err)
		return
	}

	createdViews := make([]siteView, 0, len(res.Created))
	for _, st := range res.Created {
		if st != nil {
			createdViews = append(createdViews, s.enrichSite(r.Context(), *st))
		}
	}
	updatedViews := make([]siteView, 0, len(res.Updated))
	for _, st := range res.Updated {
		if st != nil {
			updatedViews = append(updatedViews, s.enrichSite(r.Context(), *st))
		}
	}
	skippedViews := make([]siteView, 0, len(res.Skipped))
	for _, st := range res.Skipped {
		if st != nil {
			skippedViews = append(skippedViews, s.enrichSite(r.Context(), *st))
		}
	}
	itemViews := make([]importedSiteItemView, 0, len(res.Items))
	for _, item := range res.Items {
		if item.Site != nil {
			itemViews = append(itemViews, importedSiteItemView{
				Index:            item.Index,
				Action:           item.Action,
				Site:             s.enrichSite(r.Context(), *item.Site),
				SiteProxyCleared: item.SiteProxyCleared,
			})
		}
	}

	status := http.StatusOK
	if len(createdViews) > 0 && len(updatedViews) == 0 && len(skippedViews) == 0 {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]any{
		"created":            createdViews,
		"updated":            updatedViews,
		"skipped":            skippedViews,
		"items":              itemViews,
		"site_proxy_cleared": res.SiteProxyCleared,
	})
}
