package webapi

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"

	"noone/internal/app"
	"noone/internal/mcpserver"
	"noone/internal/store"
)

func (s *Server) handleUnloadSitePlugin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		PluginID string `json:"plugin_id"`
	}
	if !decodeJSONOrWriteErr(w, r, &body, decodeStandard, "") {
		return
	}
	resp, err := s.app.UnloadSitePlugin(r.Context(), app.AdminActor(), r.PathValue("id"), body.PluginID)
	writeResult(w, http.StatusOK, resp, err)
}

// ==================== MCP Server, Key & Site Authorizations ====================

func (s *Server) mcpStatusPayload(status mcpserver.Status) map[string]any {
	return map[string]any{
		"running":          status.Running,
		"address":          status.Address,
		"url":              status.URL,
		"configured_addr":  status.ConfiguredAddr,
		"network_settings": status.NetworkSettings,
		"tools":            s.mcp.ToolMetadata(),
	}
}

func mcpSettingsResponse(cfg store.MCPNetworkSettings) map[string]any {
	return map[string]any{
		"listen_addr":             cfg.ListenAddr,
		"auto_start":              cfg.AutoStart,
		"allow_container_hosts":   cfg.AllowContainerHosts,
		"allowed_hosts":           cfg.AllowedHosts,
		"allowed_origins":         cfg.AllowedOrigins,
		"allow_non_loopback_bind": cfg.AllowNonLoopbackBind,
		"settings":                cfg,
	}
}

func (s *Server) handleMCPStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.mcpStatusPayload(s.mcp.Status()))
}

func (s *Server) handleGetMCPSettings(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.app.GetMCPNetworkSettings(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, mcpSettingsResponse(cfg))
}

func (s *Server) handleUpdateMCPSettings(w http.ResponseWriter, r *http.Request) {
	var raw map[string]json.RawMessage
	if !decodeJSONOrWriteErr(w, r, &raw, decodeStandard, "") {
		return
	}
	in := store.MCPNetworkSettings{AutoStart: true}
	if settingsRaw, ok := raw["settings"]; ok && len(raw) == 1 {
		if err := json.Unmarshal(settingsRaw, &in); err != nil {
			writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
			return
		}
	} else {
		merged, err := json.Marshal(raw)
		if err != nil {
			writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
			return
		}
		if err := json.Unmarshal(merged, &in); err != nil {
			writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
			return
		}
	}
	updated, err := s.app.UpdateMCPNetworkSettings(r.Context(), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	if s.mcp != nil {
		s.mcp.SetNetworkSettings(updated)
		if !s.mcp.Status().Running {
			s.mcp.SetConfiguredAddr(updated.ListenAddr)
		}
	}
	writeJSON(w, http.StatusOK, mcpSettingsResponse(updated))
}

func hasNonZeroPort(addr string) bool {
	_, portStr, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return false
	}
	return portStr != "" && portStr != "0"
}

func (s *Server) handleMCPStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Address string `json:"address"`
	}
	_ = decodeOptionalJSON(r, &body)
	st, err := s.mcp.Start(body.Address)
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "mcp_start_failed", err.Error())
		return
	}
	if strings.TrimSpace(body.Address) != "" && hasNonZeroPort(body.Address) && s.app != nil {
		_ = s.app.PersistMCPListenAddr(r.Context(), body.Address)
		if netCfg, cfgErr := s.app.GetMCPNetworkSettings(r.Context()); cfgErr == nil {
			s.mcp.SetNetworkSettings(netCfg)
			st.NetworkSettings = netCfg
		}
	}
	s.app.LogActivity(r.Context(), app.AdminActor(), "mcp.start", "", "ok")
	writeJSON(w, http.StatusOK, s.mcpStatusPayload(st))
}

func (s *Server) handleMCPStop(w http.ResponseWriter, r *http.Request) {
	if err := s.mcp.Stop(r.Context()); err != nil {
		writeErr(w, err)
		return
	}
	s.app.LogActivity(r.Context(), app.AdminActor(), "mcp.stop", "", "ok")
	writeJSON(w, http.StatusOK, s.mcpStatusPayload(s.mcp.Status()))
}

func (s *Server) handleUpdateMCPKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Status string `json:"status"`
	}
	if !decodeJSONOrWriteErr(w, r, &body, decodeStandard, "") {
		return
	}
	cfg, err := s.app.SetMCPKeyStatus(r.Context(), body.Status)
	writeKeyedResult(w, http.StatusOK, "key", cfg, err)
}

func (s *Server) handleRotateMCPToken(w http.ResponseWriter, r *http.Request) {
	tok, err := s.app.RotateMCPToken(r.Context(), r.PathValue("tokenId"))
	writeKeyedResult(w, http.StatusOK, "token", tok, err)
}
