package webapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"noone/internal/app"
	"noone/internal/comm/handshake"
	"noone/internal/comm/tlsfp"
	"noone/internal/comm/traffic"
	"noone/internal/privilege"
	"noone/internal/store"
)

// ==================== Site Groups ====================

type siteGroupView struct {
	store.SiteGroup
	SiteCount int `json:"site_count"`
}

func (s *Server) handleListGroups(w http.ResponseWriter, r *http.Request) {
	groups, err := s.app.ListSiteGroups(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	counts, _ := s.app.GetAllGroupSiteCounts(r.Context())
	out := make([]siteGroupView, 0, len(groups))
	for _, g := range groups {
		out = append(out, siteGroupView{
			SiteGroup: g,
			SiteCount: counts[g.ID],
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": out})
}

func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	var in app.CreateSiteGroupInput
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	grp, err := s.app.CreateSiteGroup(r.Context(), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"group": siteGroupView{SiteGroup: *grp, SiteCount: 0},
	})
}

func (s *Server) handleUpdateGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var raw map[string]json.RawMessage
	if err := decodeJSON(r, &raw); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	var in app.UpdateSiteGroupInput
	if v, ok := raw["name"]; ok {
		var name string
		if err := json.Unmarshal(v, &name); err != nil {
			writeErrCode(w, http.StatusBadRequest, "invalid_input", "invalid name")
			return
		}
		in.Name = &name
	}
	if v, ok := raw["parent_id"]; ok {
		in.HasParent = true
		trimmed := strings.TrimSpace(string(v))
		if trimmed != "null" {
			var pid string
			if err := json.Unmarshal(v, &pid); err != nil {
				writeErrCode(w, http.StatusBadRequest, "invalid_input", "invalid parent_id")
				return
			}
			in.ParentID = &pid
		}
	}
	if v, ok := raw["sort_order"]; ok {
		var so int
		if err := json.Unmarshal(v, &so); err != nil {
			writeErrCode(w, http.StatusBadRequest, "invalid_input", "invalid sort_order")
			return
		}
		in.SortOrder = &so
	}
	grp, err := s.app.UpdateSiteGroup(r.Context(), id, in)
	if err != nil {
		writeErr(w, err)
		return
	}
	counts, _ := s.app.GetAllGroupSiteCounts(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"group": siteGroupView{SiteGroup: *grp, SiteCount: counts[grp.ID]},
	})
}

func (s *Server) handleDeleteGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	res, err := s.app.DeleteSiteGroup(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"deleted_group_id":  res.DeletedGroupID,
		"deleted_group_ids": res.DeletedGroupIDs,
		"moved_sites_count": res.MovedSitesCount,
	})
}

// ==================== Sites ====================

type siteView struct {
	store.Site
	GroupName               string                 `json:"group_name"`
	Protocol                string                 `json:"protocol"` // none | http | https | ws | wss
	TLSMode                 string                 `json:"tls_mode"` // none | http | https_insecure | https_custom_ca | https_strict | ws | wss_insecure | wss_custom_ca | wss_strict
	ProxyMode               string                 `json:"proxy_mode,omitempty"`
	ProxyChainDepth         int                    `json:"proxy_chain_depth"`
	ProxyChainIDs           []string               `json:"proxy_chain_ids,omitempty"`
	ProxyDisplay            string                 `json:"proxy_display,omitempty"`
	Status                  string                 `json:"status"` // pending_deploy | connected | offline | archived | credential_unbound
	LatestSnapshotAt        string                 `json:"latest_snapshot_at,omitempty"`
	LatestRunStatus         string                 `json:"latest_run_status,omitempty"`
	LatestRunError          string                 `json:"latest_run_error,omitempty"`
	SnapshotCount           int                    `json:"snapshot_count"`
	HostOS                  *store.SiteHostOS      `json:"host_os,omitempty"`
	RuntimeInfo             *store.SiteRuntimeInfo `json:"runtime_info,omitempty"`
	ActiveTransport         string                 `json:"active_transport,omitempty"`
	CandidateTransports     []string               `json:"candidate_transports"`
	EffectiveTLSFingerprint string                 `json:"effective_tls_fingerprint,omitempty"`
	EffectiveTLSJA3Hash     string                 `json:"effective_tls_ja3_hash,omitempty"`
}

func normalizeCapabilityOSFamily(osName, pathSep string) string {
	lower := strings.ToLower(strings.TrimSpace(osName))
	switch {
	case strings.Contains(lower, "darwin") || strings.Contains(lower, "mac") || strings.Contains(lower, "osx"):
		return "darwin"
	case strings.Contains(lower, "win"):
		return "windows"
	case strings.Contains(lower, "linux"):
		return "linux"
	case strings.Contains(lower, "bsd"):
		return "bsd"
	case strings.Contains(lower, "unix") || strings.Contains(lower, "sunos") || strings.Contains(lower, "solaris") || strings.Contains(lower, "aix"):
		return "unix"
	}
	switch strings.TrimSpace(pathSep) {
	case `\`:
		return "windows"
	case "/":
		return "unix"
	default:
		return "unknown"
	}
}

func hostOSFromCapabilities(caps *handshake.EndpointCapabilities) *store.SiteHostOS {
	if caps == nil {
		return nil
	}
	rawOS := strings.TrimSpace(caps.Runtime.OS)
	if rawOS == "" || strings.EqualFold(rawOS, "unknown") {
		return nil
	}
	return &store.SiteHostOS{
		OSFamily: normalizeCapabilityOSFamily(rawOS, caps.Runtime.PathSep),
		OSName:   rawOS,
		Arch:     strings.TrimSpace(caps.Runtime.Arch),
	}
}

func runtimeInfoFromCapabilities(caps *handshake.EndpointCapabilities) *store.SiteRuntimeInfo {
	if caps == nil {
		return nil
	}
	ver := strings.TrimSpace(caps.Runtime.Version)
	if strings.EqualFold(ver, "unknown") {
		ver = ""
	}
	container := strings.TrimSpace(caps.Runtime.Container)
	if strings.EqualFold(container, "unknown") {
		container = ""
	}
	if ver == "" && container == "" {
		return nil
	}
	return &store.SiteRuntimeInfo{
		Version:   ver,
		Container: container,
	}
}

func mergeRuntimeInfo(snap *store.SiteRuntimeInfo, caps *handshake.EndpointCapabilities) *store.SiteRuntimeInfo {
	capRT := runtimeInfoFromCapabilities(caps)
	if snap == nil {
		return capRT
	}
	merged := *snap
	if merged.Version == "" && capRT != nil {
		merged.Version = capRT.Version
	}
	if merged.Container == "" && capRT != nil {
		merged.Container = capRT.Container
	}
	if merged.Version == "" && merged.Container == "" && merged.SAPIOrHost == "" {
		return nil
	}
	return &merged
}

func (s *Server) buildSiteView(st store.Site, groupName string, stat store.SiteSnapshotStat, latestRun *store.CollectionRun) siteView {
	if groupName == "" {
		groupName = store.DefaultGroupName
	}
	if st.TrafficProfile == nil {
		profile := traffic.DefaultTrafficProfile()
		st.TrafficProfile = &profile
	}
	hostOS := stat.HostOS
	if hostOS == nil {
		hostOS = hostOSFromCapabilities(st.Capabilities)
	}
	var profFP, profJA3 string
	if st.TrafficProfile != nil {
		profFP = st.TrafficProfile.TLSFingerprint
		profJA3 = st.TrafficProfile.TLSJA3
	}
	effFP, effJA3 := tlsfp.ResolveEffectiveConfig(st.TLSFingerprint, st.TLSJA3, profFP, profJA3)
	var effJA3Hash string
	if effFP == tlsfp.PresetCustomJA3 && effJA3 != "" {
		if parsed, parseErr := tlsfp.ParseJA3(effJA3); parseErr == nil {
			effJA3Hash = parsed.MD5Hex
		}
	}
	topoMeta := s.app.SiteProxyTopologyMeta(st.ID)
	proxyMode := topoMeta.ProxyMode
	if proxyMode == "" {
		proxyMode = st.ProxyMode()
	}
	v := siteView{
		Site:                    st,
		GroupName:               groupName,
		ProxyMode:               proxyMode,
		ProxyChainDepth:         topoMeta.ProxyChainDepth,
		ProxyChainIDs:           topoMeta.ProxyChainIDs,
		ProxyDisplay:            st.ProxyURL,
		SnapshotCount:           stat.Count,
		LatestSnapshotAt:        stat.LatestAt,
		HostOS:                  hostOS,
		RuntimeInfo:             mergeRuntimeInfo(stat.RuntimeInfo, st.Capabilities),
		ActiveTransport:         s.app.ActiveTransportForSite(st.ID),
		CandidateTransports:     app.CandidateTransportsForSite(&st),
		EffectiveTLSFingerprint: effFP,
		EffectiveTLSJA3Hash:     effJA3Hash,
	}
	ep := strings.ToLower(strings.TrimSpace(st.Endpoint))
	switch {
	case strings.HasPrefix(ep, "https://"):
		v.Protocol = "https"
		switch {
		case strings.TrimSpace(st.CACertPEM) != "":
			v.TLSMode = "https_custom_ca"
		case st.TLSVerify:
			v.TLSMode = "https_strict"
		default:
			v.TLSMode = "https_insecure"
		}
	case strings.HasPrefix(ep, "http://"):
		v.Protocol = "http"
		v.TLSMode = "http"
	case strings.HasPrefix(ep, "wss://"):
		v.Protocol = "wss"
		switch {
		case strings.TrimSpace(st.CACertPEM) != "":
			v.TLSMode = "wss_custom_ca"
		case st.TLSVerify:
			v.TLSMode = "wss_strict"
		default:
			v.TLSMode = "wss_insecure"
		}
	case strings.HasPrefix(ep, "ws://"):
		v.Protocol = "ws"
		v.TLSMode = "ws"
	default:
		v.Protocol = "none"
		v.TLSMode = "none"
	}

	if latestRun != nil {
		v.LatestRunStatus = latestRun.Status
		v.LatestRunError = latestRun.ErrorCode
	}

	v.Status = st.DerivedStatus()
	return v
}

func (s *Server) enrichSite(ctx context.Context, st store.Site) siteView {
	groupName := store.DefaultGroupName
	if g, err := s.app.GetSiteGroup(ctx, st.GroupID); err == nil && g != nil {
		groupName = g.Name
	}
	var stat store.SiteSnapshotStat
	if loaded, err := s.app.GetSiteSnapshotStat(ctx, st.ID); err == nil {
		stat = loaded
	}
	var latestRun *store.CollectionRun
	if runs, err := s.app.ListRuns(ctx, st.ID, 1); err == nil && len(runs) > 0 {
		r := runs[0]
		latestRun = &r
	}
	return s.buildSiteView(st, groupName, stat, latestRun)
}

func (s *Server) handleListSites(w http.ResponseWriter, r *http.Request) {
	includeArchived := r.URL.Query().Get("include_archived") != "0"
	groupFilter := strings.TrimSpace(r.URL.Query().Get("group_id"))
	filter := store.SiteListFilter{
		GroupID:         groupFilter,
		IncludeArchived: includeArchived,
	}
	sites, err := s.app.ListSitesFiltered(r.Context(), filter)
	if err != nil {
		writeErr(w, err)
		return
	}
	groups, _ := s.app.ListSiteGroups(r.Context())
	groupNameByID := make(map[string]string, len(groups))
	for _, g := range groups {
		groupNameByID[g.ID] = g.Name
	}
	statsBySite, _ := s.app.GetAllSiteSnapshotStats(r.Context(), filter)
	runsBySite, _ := s.app.GetAllSiteLatestRuns(r.Context(), filter)
	out := make([]siteView, 0, len(sites))
	for _, st := range sites {
		var latestRun *store.CollectionRun
		if lr, ok := runsBySite[st.ID]; ok {
			rCopy := lr
			latestRun = &rCopy
		}
		out = append(out, s.buildSiteView(st, groupNameByID[st.GroupID], statsBySite[st.ID], latestRun))
	}
	writeJSON(w, http.StatusOK, map[string]any{"sites": out})
}

func (s *Server) handleCreateSite(w http.ResponseWriter, r *http.Request) {
	var in app.CreateSiteInput
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	site, err := s.app.CreateSite(r.Context(), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"site": s.enrichSite(r.Context(), *site)})
}

func (s *Server) handleGetSite(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	site, err := s.app.GetSite(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	view := s.enrichSite(r.Context(), *site)
	writeJSON(w, http.StatusOK, map[string]any{
		"site": view,
	})
}

func (s *Server) handleUpdateSite(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in app.UpdateSiteInput
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	site, err := s.app.UpdateSite(r.Context(), id, in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"site": s.enrichSite(r.Context(), *site)})
}

func (s *Server) handleDeleteSite(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.app.DeleteSite(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	if s.windowMgr != nil {
		s.windowMgr.CloseSiteWindow(id)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"deleted_site_id": id,
	})
}

func (s *Server) handleArchiveSite(w http.ResponseWriter, r *http.Request) {
	site, err := s.app.ArchiveSite(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"site": s.enrichSite(r.Context(), *site)})
}

func (s *Server) handleUnarchiveSite(w http.ResponseWriter, r *http.Request) {
	site, err := s.app.UnarchiveSite(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"site": s.enrichSite(r.Context(), *site)})
}

func (s *Server) handleConfirmCredential(w http.ResponseWriter, r *http.Request) {
	site, err := s.app.ConfirmCredentialBinding(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"site": s.enrichSite(r.Context(), *site)})
}

func (s *Server) handleTestDraftConnection(w http.ResponseWriter, r *http.Request) {
	var in app.DraftConnectionInput
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	res, err := s.app.TestDraftConnection(r.Context(), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleConnectSite(w http.ResponseWriter, r *http.Request) {
	res, err := s.app.ConnectSite(r.Context(), app.AdminActor(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	site, _ := s.app.GetSite(r.Context(), r.PathValue("id"))
	out := map[string]any{
		"runtime_reported":   res.RuntimeReported,
		"rtt_ms":             res.RTTMS,
		"auto_collected":     res.AutoCollected,
		"initial_snapshot":   res.InitialSnapshot,
		"auto_collect_error": res.AutoCollectErr,
	}
	if site != nil {
		out["site"] = s.enrichSite(r.Context(), *site)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCheckConnection(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AllowHopUpgrade bool `json:"allow_hop_upgrade"`
	}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	start := time.Now()
	rt, err := s.app.CheckConnectionWithOptions(r.Context(), app.AdminActor(), r.PathValue("id"), body.AllowHopUpgrade)
	if err != nil {
		writeErr(w, err)
		return
	}
	rtt := time.Since(start).Milliseconds()
	site, _ := s.app.GetSite(r.Context(), r.PathValue("id"))
	out := map[string]any{"ok": true, "runtime_reported": rt, "rtt_ms": rtt}
	if site != nil {
		out["site"] = s.enrichSite(r.Context(), *site)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleUpgradeSiteTransport(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Preferred string `json:"preferred"`
	}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	result, err := s.app.UpgradeSiteTransport(r.Context(), app.AdminActor(), r.PathValue("id"), body.Preferred)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"site":                 s.enrichSite(r.Context(), *result.Site),
		"active_transport":     result.ActiveTransport,
		"candidate_transports": result.CandidateTransports,
	})
}

func (s *Server) handleDowngradeSiteTransport(w http.ResponseWriter, r *http.Request) {
	result, err := s.app.DowngradeSiteTransport(r.Context(), app.AdminActor(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"site":                 s.enrichSite(r.Context(), *result.Site),
		"active_transport":     result.ActiveTransport,
		"candidate_transports": result.CandidateTransports,
	})
}

func (s *Server) handleCollectSnapshot(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IdempotencyKey string `json:"idempotency_key"`
	}
	_ = decodeOptionalJSON(r, &body)
	snap, run, err := s.app.CollectSnapshot(r.Context(), app.AdminActor(), r.PathValue("id"), body.IdempotencyKey)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"snapshot": snap,
		"run":      run,
	})
}

func (s *Server) handleListSnapshots(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 100)
	var (
		snaps []store.Snapshot
		err   error
	)
	if r.URL.Query().Get("include_body") == "1" {
		snaps, err = s.app.ListSnapshots(r.Context(), r.PathValue("id"), limit)
	} else {
		snaps, err = s.app.ListSnapshotMetas(r.Context(), r.PathValue("id"), limit)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"snapshots": snaps})
}

func (s *Server) handleGetSnapshot(w http.ResponseWriter, r *http.Request) {
	snap, err := s.app.GetSnapshot(r.Context(), r.PathValue("id"), r.PathValue("runId"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"snapshot": snap})
}

func (s *Server) handleListRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := s.app.ListRuns(r.Context(), r.PathValue("id"), queryInt(r, "limit", 50))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

func (s *Server) handleGetSitePrivilege(w http.ResponseWriter, r *http.Request) {
	view, err := s.app.GetSitePrivilege(r.Context(), app.AdminActor(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleElevateSite(w http.ResponseWriter, r *http.Request) {
	var in privilege.ElevateRequest
	if err := decodeOptionalJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ElevateSite(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleUnelevateSite(w http.ResponseWriter, r *http.Request) {
	view, err := s.app.UnelevateSite(r.Context(), app.AdminActor(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleUpdateSitePrivilegePreferences(w http.ResponseWriter, r *http.Request) {
	var in privilege.PrivilegePreferencesUpdate
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	preferences, err := s.app.UpdateSitePrivilegePreferences(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, preferences)
}
