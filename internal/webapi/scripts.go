package webapi

import (
	"context"
	"net/http"
	"strings"

	"noone/internal/app"
	"noone/internal/comm/traffic"
	"noone/internal/javagen"
	"noone/internal/scriptgen"
)

func (s *Server) handleJavaGenStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.app.JavaGenStatus(r.Context()))
}

func (s *Server) handleUpdateJavaGenConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		JavaPath string `json:"java_path"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	status, err := s.app.UpdateJavaGenConfig(r.Context(), app.AdminActor(), body.JavaPath)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

type scriptGenerationRequest struct {
	Runtime          string                   `json:"runtime"`
	Profile          string                   `json:"profile"`
	TrafficProfile   *traffic.TrafficProfile  `json:"traffic_profile,omitempty"`
	TrafficProfileID string                   `json:"traffic_profile_id,omitempty"`
	JavaOptions      *javagen.JavaOptions     `json:"java_options,omitempty"`
	DotNetOptions    *scriptgen.DotNetOptions `json:"dotnet_options,omitempty"`
}

func (s *Server) resolveScriptTrafficProfile(ctx context.Context, inline *traffic.TrafficProfile, profileID string) (*traffic.TrafficProfile, error) {
	if inline != nil || strings.TrimSpace(profileID) == "" {
		return inline, nil
	}
	return s.app.GetTrafficProfile(ctx, profileID)
}

func (s *Server) decodeScriptGenerationRequest(w http.ResponseWriter, r *http.Request) (scriptGenerationRequest, *traffic.TrafficProfile, bool) {
	var body scriptGenerationRequest
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return body, nil, false
	}
	targetProfile, err := s.resolveScriptTrafficProfile(r.Context(), body.TrafficProfile, body.TrafficProfileID)
	if err != nil {
		writeErr(w, err)
		return body, nil, false
	}
	return body, targetProfile, true
}

func (s *Server) handleGenerateScript(w http.ResponseWriter, r *http.Request) {
	body, targetProfile, ok := s.decodeScriptGenerationRequest(w, r)
	if !ok {
		return
	}
	gen, err := s.app.GenerateScriptWithRequest(r.Context(), app.AdminActor(), r.PathValue("id"), app.GenerateScriptRequest{
		Runtime:        body.Runtime,
		Profile:        body.Profile,
		JavaOptions:    body.JavaOptions,
		DotNetOptions:  body.DotNetOptions,
		TrafficProfile: targetProfile,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, gen)
}

func (s *Server) handleConfirmDeployment(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TrafficProfileHash string `json:"traffic_profile_hash"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	site, err := s.app.ConfirmDeployment(r.Context(), app.AdminActor(), r.PathValue("id"), body.TrafficProfileHash)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"site": s.enrichSite(r.Context(), *site)})
}

func (s *Server) handleRotateKey(w http.ResponseWriter, r *http.Request) {
	body, targetProfile, ok := s.decodeScriptGenerationRequest(w, r)
	if !ok {
		return
	}
	gen, err := s.app.RotateSiteKeyWithAllOptions(r.Context(), r.PathValue("id"), body.Runtime, body.Profile, body.JavaOptions, body.DotNetOptions, targetProfile)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, gen)
}

// ==================== Connection & Diagnostics ====================

func (s *Server) handlePreviewScript(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Runtime          string                   `json:"runtime"`
		Profile          string                   `json:"profile"`
		DraftID          string                   `json:"draft_id"`
		TrafficProfile   *traffic.TrafficProfile  `json:"traffic_profile,omitempty"`
		TrafficProfileID string                   `json:"traffic_profile_id,omitempty"`
		JavaOptions      *javagen.JavaOptions     `json:"java_options,omitempty"`
		DotNetOptions    *scriptgen.DotNetOptions `json:"dotnet_options,omitempty"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	targetProfile, loadErr := s.resolveScriptTrafficProfile(r.Context(), body.TrafficProfile, body.TrafficProfileID)
	if loadErr != nil {
		writeErr(w, loadErr)
		return
	}
	res, err := s.app.PreviewScriptWithAllOptions(r.Context(), body.Runtime, body.Profile, body.DraftID, body.JavaOptions, body.DotNetOptions, targetProfile)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleConvertFileToMemory(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Runtime          string                  `json:"runtime"`
		Profile          string                  `json:"profile"`
		SourceScript     string                  `json:"source_script"`
		TrafficProfile   *traffic.TrafficProfile `json:"traffic_profile,omitempty"`
		TrafficProfileID string                  `json:"traffic_profile_id,omitempty"`
		JavaOptions      *javagen.JavaOptions    `json:"java_options"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	targetProfile, loadErr := s.resolveScriptTrafficProfile(r.Context(), body.TrafficProfile, body.TrafficProfileID)
	if loadErr != nil {
		writeErr(w, loadErr)
		return
	}
	res, err := s.app.ConvertFileToMemory(r.Context(), body.Runtime, body.Profile, body.SourceScript, body.JavaOptions, targetProfile)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
