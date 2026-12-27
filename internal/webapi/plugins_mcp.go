package webapi

import (
	"net/http"

	"noone/internal/app"
	"noone/internal/mcpserver"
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
		"running":         status.Running,
		"address":         status.Address,
		"url":             status.URL,
		"configured_addr": status.ConfiguredAddr,
		"tools":           s.mcp.ToolMetadata(),
	}
}

func (s *Server) handleMCPStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.mcpStatusPayload(s.mcp.Status()))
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
