package webapi

import (
	"net/http"

	"noone/internal/app"
)

func (s *Server) handleDotNetNativeProbe(w http.ResponseWriter, r *http.Request) {
	var in app.DotNetNativeProbeInput
	if err := decodeActionEnvelopeOpt(w, r, 1<<20, true, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ProbeDotNetNative(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDotNetNativeShellcode(w http.ResponseWriter, r *http.Request) {
	var in app.DotNetNativeShellcodeInput
	if err := decodeActionEnvelope(w, r, maxJavaNativeHTTPBodyBytes, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ExecuteDotNetNativeShellcode(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDotNetNativePE(w http.ResponseWriter, r *http.Request) {
	var in app.DotNetNativePEInput
	if err := decodeActionEnvelope(w, r, maxJavaNativeHTTPBodyBytes, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ExecuteDotNetNativePE(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}
