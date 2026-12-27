package webapi

import (
	"net/http"
	"strings"

	"noone/internal/app"
)

func (s *Server) handleListJavaScriptedPlugins(w http.ResponseWriter, r *http.Request) {
	items, err := s.app.ListJavaScriptedPlugins(r.Context(), strings.TrimSpace(r.URL.Query().Get("q")))
	writeKeyedResult(w, http.StatusOK, "plugins", items, err)
}

func (s *Server) handleRunJavaScriptedPlugin(w http.ResponseWriter, r *http.Request) {
	var in app.JavaScriptedPluginRunInput
	if !decodeActionEnvelopeOrWriteErr(w, r, &in, actionEnvelopeLimit(2<<20, true)) {
		return
	}
	resp, err := s.app.RunJavaScriptedPlugin(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("pluginId"), in)
	writeResult(w, http.StatusOK, resp, err)
}
