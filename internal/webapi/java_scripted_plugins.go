package webapi

import (
	"net/http"
	"strings"

	"noone/internal/app"
)

func (s *Server) handleListJavaScriptedPlugins(w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	items, err := s.app.ListJavaScriptedPlugins(r.Context(), query)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugins": items})
}

func (s *Server) handleCreateJavaScriptedPlugin(w http.ResponseWriter, r *http.Request) {
	var in app.JavaScriptedPluginInput
	if err := decodeJSONLimit(w, r, &in, 2<<20); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	item, err := s.app.CreateJavaScriptedPlugin(r.Context(), app.AdminActor(), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"plugin": item})
}

func (s *Server) handleImportJavaScriptedPlugins(w http.ResponseWriter, r *http.Request) {
	var in app.JavaScriptedPluginImportInput
	if err := decodeJSONLimit(w, r, &in, 8<<20); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	res, err := s.app.ImportJavaScriptedPluginsWithOptions(r.Context(), app.AdminActor(), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleUpdateJavaScriptedPlugin(w http.ResponseWriter, r *http.Request) {
	var in app.JavaScriptedPluginInput
	if err := decodeJSONLimit(w, r, &in, 2<<20); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	item, err := s.app.UpdateJavaScriptedPlugin(r.Context(), app.AdminActor(), r.PathValue("pluginId"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugin": item})
}

func (s *Server) handleDeleteJavaScriptedPlugin(w http.ResponseWriter, r *http.Request) {
	if err := s.app.DeleteJavaScriptedPlugin(r.Context(), app.AdminActor(), r.PathValue("pluginId")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted"})
}

func (s *Server) handleRunJavaScriptedPlugin(w http.ResponseWriter, r *http.Request) {
	var in app.JavaScriptedPluginRunInput
	if err := decodeActionEnvelopeOpt(w, r, 2<<20, true, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.RunJavaScriptedPlugin(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("pluginId"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}
