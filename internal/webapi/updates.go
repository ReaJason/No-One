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
		Channel   string `json:"channel"`
		AutoCheck *bool  `json:"auto_check"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	status, err := s.app.SaveUpdateSettings(r.Context(), app.AdminActor(), body.Channel, body.AutoCheck)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleCheckForUpdates(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Manual *bool `json:"manual"`
	}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	manual := true
	if body.Manual != nil {
		manual = *body.Manual
	}
	status, err := s.app.CheckForUpdatesWithMode(r.Context(), manual)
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
		Async    bool   `json:"async"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	if body.Async {
		status, err := s.app.StartInstallUpdate(r.Context(), app.AdminActor(), body.Version)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, status)
		return
	}
	res, err := s.app.InstallUpdate(r.Context(), app.AdminActor(), body.Version, body.Relaunch)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRelaunchUpdate(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	if err := s.app.RelaunchForUpdate(r.Context(), app.AdminActor()); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"relaunching": true})
}
