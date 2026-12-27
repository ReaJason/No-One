package webapi

import (
	"net/http"
	"time"

	"noone/internal/comm/traffic"
)

func (s *Server) handleUpdateTrafficProfilePassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
		Rotate   bool   `json:"rotate"`
	}
	if !decodeJSONOrWriteErr(w, r, &body, decodeStandard, "") {
		return
	}
	updated, err := s.app.UpdateTrafficProfilePassword(r.Context(), r.PathValue("id"), body.Password, body.Rotate)
	writeKeyedResult(w, http.StatusOK, "traffic_profile", updated, err)
}

func (s *Server) handlePreviewTrafficProfile(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TrafficProfile   *traffic.TrafficProfile `json:"traffic_profile,omitempty"`
		TrafficProfileID string                  `json:"traffic_profile_id,omitempty"`
		Sample           string                  `json:"sample,omitempty"`
	}
	if !decodeJSONOrWriteErr(w, r, &body, decodeStandard, "") {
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
	writeResult(w, http.StatusOK, preview, err)
}
