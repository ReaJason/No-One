package webapi

import (
	"net/http"

	"noone/internal/app"
)

func (s *Server) handleGetUpdateStatus(w http.ResponseWriter, r *http.Request) {
	ctxGetHandler("", s.app.GetUpdateStatus)(w, r)
}

func (s *Server) handleSaveUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Channel   string `json:"channel"`
		AutoCheck *bool  `json:"auto_check"`
	}
	if !decodeJSONOrWriteErr(w, r, &body, decodeStandard, "") {
		return
	}
	status, err := s.app.SaveUpdateSettings(r.Context(), app.AdminActor(), body.Channel, body.AutoCheck)
	writeResult(w, http.StatusOK, status, err)
}

func (s *Server) handleCheckForUpdates(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Manual *bool `json:"manual"`
	}
	if !decodeJSONOrWriteErr(w, r, &body, decodeOptional, "") {
		return
	}
	manual := true
	if body.Manual != nil {
		manual = *body.Manual
	}
	status, err := s.app.CheckForUpdatesWithMode(r.Context(), manual)
	writeResult(w, http.StatusOK, status, err)
}

func (s *Server) handleInstallUpdate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Version  string `json:"version"`
		Relaunch bool   `json:"relaunch"`
		Async    bool   `json:"async"`
	}
	if !decodeJSONOrWriteErr(w, r, &body, decodeStandard, "") {
		return
	}
	if body.Async {
		status, err := s.app.StartInstallUpdate(r.Context(), app.AdminActor(), body.Version)
		writeResult(w, http.StatusOK, status, err)
		return
	}
	res, err := s.app.InstallUpdate(r.Context(), app.AdminActor(), body.Version, body.Relaunch)
	writeResult(w, http.StatusOK, res, err)
}

func (s *Server) handleRelaunchUpdate(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if !decodeJSONOrWriteErr(w, r, &body, decodeOptional, "") {
		return
	}
	writeResult(w, http.StatusOK, map[string]bool{"relaunching": true}, s.app.RelaunchForUpdate(r.Context(), app.AdminActor()))
}
