package webapi

import (
	"net/http"

	"noone/internal/app"
)

func (s *Server) handleGetUpdateStatus(w http.ResponseWriter, r *http.Request) {
	status, err := s.app.GetUpdateStatus(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleSaveUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Channel  string `json:"channel"`
		ProxyURL string `json:"proxy_url"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	status, err := s.app.SaveUpdateSettings(r.Context(), app.AdminActor(), body.Channel, body.ProxyURL)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleCheckForUpdates(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	status, err := s.app.CheckForUpdates(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleInstallUpdate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Version  string `json:"version"`
		Relaunch bool   `json:"relaunch"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	res, err := s.app.InstallUpdate(r.Context(), app.AdminActor(), body.Version, body.Relaunch)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
