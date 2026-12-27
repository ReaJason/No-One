package webapi

import (
	"net/http"

	"noone/internal/app"
	"noone/internal/store"
)

func (s *Server) handleGetTunnelSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.app.GetTunnelSettings(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings})
}

func (s *Server) handleUpdateTunnelSettings(w http.ResponseWriter, r *http.Request) {
	var in store.TunnelSettings
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	saved, err := s.app.UpdateTunnelSettings(r.Context(), app.AdminActor(), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": saved})
}

func (s *Server) handleGetSiteTunnelPolicy(w http.ResponseWriter, r *http.Request) {
	policy, err := s.app.GetSiteTunnelPolicy(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"policy": policy})
}

func (s *Server) handleUpdateSiteTunnelPolicy(w http.ResponseWriter, r *http.Request) {
	var in app.SiteTunnelPolicyInput
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	saved, err := s.app.UpsertSiteTunnelPolicy(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"policy": saved})
}

func (s *Server) handleDeleteSiteTunnelPolicy(w http.ResponseWriter, r *http.Request) {
	resetPolicy, err := s.app.DeleteSiteTunnelPolicy(r.Context(), app.AdminActor(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "policy": resetPolicy})
}

func (s *Server) handleListTunnelProxies(w http.ResponseWriter, r *http.Request) {
	proxies, err := s.app.ListTunnelProxies(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"proxies": proxies})
}

func (s *Server) handleCreateTunnelProxy(w http.ResponseWriter, r *http.Request) {
	var in app.TunnelProxyInput
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	created, err := s.app.CreateTunnelProxy(r.Context(), app.AdminActor(), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"proxy": created})
}

func (s *Server) handleUpdateTunnelProxy(w http.ResponseWriter, r *http.Request) {
	var in app.TunnelProxyInput
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	updated, err := s.app.UpdateTunnelProxy(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"proxy": updated})
}

func (s *Server) handleDeleteTunnelProxy(w http.ResponseWriter, r *http.Request) {
	if err := s.app.DeleteTunnelProxy(r.Context(), app.AdminActor(), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleStartTunnelProxy(w http.ResponseWriter, r *http.Request) {
	started, err := s.app.StartTunnelProxy(r.Context(), app.AdminActor(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"proxy": started})
}

func (s *Server) handleStopTunnelProxy(w http.ResponseWriter, r *http.Request) {
	stopped, err := s.app.StopTunnelProxy(r.Context(), app.AdminActor(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"proxy": stopped})
}

func (s *Server) handleGetTunnelMetrics(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.app.TunnelMetrics(r.Context()))
}

func (s *Server) handleListReverseTunnels(w http.ResponseWriter, r *http.Request) {
	items, err := s.app.ListReverseTunnels(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reverse_tunnels": items})
}

func (s *Server) handleCreateReverseTunnel(w http.ResponseWriter, r *http.Request) {
	var in app.ReverseTunnelInput
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	created, err := s.app.CreateReverseTunnel(r.Context(), app.AdminActor(), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"reverse_tunnel": created})
}

func (s *Server) handleDeleteReverseTunnel(w http.ResponseWriter, r *http.Request) {
	if err := s.app.DeleteReverseTunnel(r.Context(), app.AdminActor(), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": true})
}

func (s *Server) handleStartReverseTunnel(w http.ResponseWriter, r *http.Request) {
	started, err := s.app.StartReverseTunnel(r.Context(), app.AdminActor(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reverse_tunnel": started})
}

func (s *Server) handleStopReverseTunnel(w http.ResponseWriter, r *http.Request) {
	stopped, err := s.app.StopReverseTunnel(r.Context(), app.AdminActor(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reverse_tunnel": stopped})
}
