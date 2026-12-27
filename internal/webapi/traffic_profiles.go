package webapi

import (
	"net/http"
	"time"

	"noone/internal/comm/traffic"
)

func (s *Server) handleListTrafficProfiles(w http.ResponseWriter, r *http.Request) {
	profiles, err := s.app.ListTrafficProfiles(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"traffic_profiles": profiles})
}

func (s *Server) handleCreateTrafficProfile(w http.ResponseWriter, r *http.Request) {
	var profile traffic.TrafficProfile
	if err := decodeJSON(r, &profile); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	created, err := s.app.CreateTrafficProfile(r.Context(), profile)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"traffic_profile": created})
}

func (s *Server) handleUpdateTrafficProfile(w http.ResponseWriter, r *http.Request) {
	var profile traffic.TrafficProfile
	if err := decodeJSON(r, &profile); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	updated, err := s.app.UpdateTrafficProfile(r.Context(), r.PathValue("id"), profile)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"traffic_profile": updated})
}

func (s *Server) handleUpdateTrafficProfilePassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
		Rotate   bool   `json:"rotate"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	updated, err := s.app.UpdateTrafficProfilePassword(r.Context(), r.PathValue("id"), body.Password, body.Rotate)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"traffic_profile": updated})
}

func (s *Server) handleDeleteTrafficProfile(w http.ResponseWriter, r *http.Request) {
	if err := s.app.DeleteTrafficProfile(r.Context(), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handlePreviewTrafficProfile(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TrafficProfile   *traffic.TrafficProfile `json:"traffic_profile,omitempty"`
		TrafficProfileID string                  `json:"traffic_profile_id,omitempty"`
		Sample           string                  `json:"sample,omitempty"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	profile := body.TrafficProfile
	if profile == nil && body.TrafficProfileID != "" {
		loaded, err := s.app.GetTrafficProfile(r.Context(), body.TrafficProfileID)
		if err != nil {
			writeErr(w, err)
			return
		}
		profile = loaded
	}
	if profile == nil {
		defaultProfile := traffic.DefaultTrafficProfile()
		profile = &defaultProfile
	}
	sample := []byte(body.Sample)
	if len(sample) == 0 {
		sample = []byte("NNEP-SAMPLE-FRAME-0000000000001")
	}
	preview, err := s.app.PreviewTrafficProfile(*profile, sample, time.Now())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}
