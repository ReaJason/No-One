package webapi

import (
	"net/http"

	"noone/internal/app"
	"noone/internal/comm/relay"
)

func (s *Server) handleListRelayPipelines(w http.ResponseWriter, r *http.Request) {
	pipelines, err := s.app.ListRelayPipelines(r.Context())
	writeKeyedResult(w, http.StatusOK, "relay_pipelines", pipelines, err)
}

func (s *Server) handleCreateRelayPipeline(w http.ResponseWriter, r *http.Request) {
	var in relay.PipelineSpec
	if !decodeJSONOrWriteErr(w, r, &in, decodeStandard, "") {
		return
	}
	created, err := s.app.CreateRelayPipeline(r.Context(), in)
	writeKeyedResult(w, http.StatusCreated, "relay_pipeline", created, err)
}

func (s *Server) handleUpdateRelayPipeline(w http.ResponseWriter, r *http.Request) {
	var in relay.PipelineSpec
	if !decodeJSONOrWriteErr(w, r, &in, decodeStandard, "") {
		return
	}
	updated, err := s.app.UpdateRelayPipeline(r.Context(), r.PathValue("id"), in)
	writeKeyedResult(w, http.StatusOK, "relay_pipeline", updated, err)
}

func (s *Server) handleDeleteRelayPipeline(w http.ResponseWriter, r *http.Request) {
	writeOKResult(w, s.app.DeleteRelayPipeline(r.Context(), r.PathValue("id")))
}

func (s *Server) handleImportRelayPipeline(w http.ResponseWriter, r *http.Request) {
	var in relay.PipelineSpec
	if !decodeJSONOrWriteErr(w, r, &in, decodeStandard, "") {
		return
	}
	imported, err := s.app.ImportRelayPipeline(r.Context(), in)
	writeKeyedResult(w, http.StatusCreated, "relay_pipeline", imported, err)
}

func (s *Server) handleTestRelayPipeline(w http.ResponseWriter, r *http.Request) {
	var in app.TestRelayPipelineInput
	if !decodeJSONOrWriteErr(w, r, &in, decodeStandard, "") {
		return
	}
	res, err := s.app.TestRelayPipeline(r.Context(), in)
	writeKeyedResult(w, http.StatusOK, "result", res, err)
}
