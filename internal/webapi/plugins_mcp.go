package webapi

import (
	"net/http"

	"noone/internal/app"
	"noone/internal/mcpserver"
)

func (s *Server) handleListSitePlugins(w http.ResponseWriter, r *http.Request) {
	resp, err := s.app.ListSitePlugins(r.Context(), app.AdminActor(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleLoadSitePlugin(w http.ResponseWriter, r *http.Request) {
	var in app.LoadSitePluginInput
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.LoadSitePlugin(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleUnloadSitePlugin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		PluginID string `json:"plugin_id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.UnloadSitePlugin(r.Context(), app.AdminActor(), r.PathValue("id"), body.PluginID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleExecSitePlugin(w http.ResponseWriter, r *http.Request) {
	var in app.ExecSitePluginInput
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ExecSitePlugin(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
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

func (s *Server) handleGetMCPKey(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.app.GetMCPConfig(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": cfg})
}

func (s *Server) handleRotateMCPKey(w http.ResponseWriter, r *http.Request) {
	issued, err := s.app.RotateMCPKey(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, issued)
}

func (s *Server) handleUpdateMCPKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Status string `json:"status"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	cfg, err := s.app.SetMCPKeyStatus(r.Context(), body.Status)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": cfg})
}

func (s *Server) handleListMCPPermissions(w http.ResponseWriter, r *http.Request) {
	perms, err := s.app.ListMCPSitePermissions(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"permissions": perms})
}

func (s *Server) handleSetMCPPermission(w http.ResponseWriter, r *http.Request) {
	var in app.MCPSitePermissionInput
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	perm, err := s.app.SetMCPSitePermission(r.Context(), r.PathValue("siteId"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"permission": perm})
}

func (s *Server) handleRevokeMCPPermission(w http.ResponseWriter, r *http.Request) {
	if err := s.app.RevokeMCPSitePermission(r.Context(), r.PathValue("siteId")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
