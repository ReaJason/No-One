package webapi

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"unicode/utf8"

	"noone/internal/app"
	"noone/internal/javaexec"
	"noone/internal/store"
)

const (
	maxJavaBytecodeHTTPBodyBytes = 6 << 20  // 6 MiB for up to 2 MiB class bytes in base64/hex JSON
	maxJavaJARHTTPBodyBytes      = 24 << 20 // 24 MiB for up to 16 MiB JAR in base64 JSON
	maxJavaNativeHTTPBodyBytes   = 2 << 20  // 2 MiB for inline 256 KiB shellcode/PE in base64/hex JSON
)

// decodeActionEnvelope accepts either {"action":"...","args":{...}} or a flat JSON object.
func decodeActionEnvelope[T any](w http.ResponseWriter, r *http.Request, maxBytes int64, dst *T) error {
	return decodeActionEnvelopeOpt(w, r, maxBytes, false, dst)
}

func decodeActionEnvelopeOpt[T any](w http.ResponseWriter, r *http.Request, maxBytes int64, allowEmpty bool, dst *T) error {
	if allowEmpty && (r.Body == nil || r.ContentLength == 0) {
		return nil
	}
	var raw map[string]json.RawMessage
	if err := decodeJSONLimit(w, r, &raw, maxBytes); err != nil {
		if allowEmpty && errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	if len(raw) == 0 {
		return nil
	}
	if argsRaw, hasArgs := raw["args"]; hasArgs {
		var trimmed string
		if len(argsRaw) > 0 {
			trimmed = strings.TrimSpace(string(argsRaw))
		}
		if strings.HasPrefix(trimmed, "{") {
			var inner map[string]json.RawMessage
			if err := json.Unmarshal(argsRaw, &inner); err != nil {
				return err
			}
			if actRaw, hasAct := raw["action"]; hasAct {
				if _, already := inner["action"]; !already {
					inner["action"] = actRaw
				}
			}
			merged, err := json.Marshal(inner)
			if err != nil {
				return err
			}
			return json.Unmarshal(merged, dst)
		}
	}
	flat, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	return json.Unmarshal(flat, dst)
}

func (s *Server) handleProbeJavaCodeExec(w http.ResponseWriter, r *http.Request) {
	var in struct {
		StagingPath string `json:"staging_path,omitempty"`
	}
	if err := decodeActionEnvelopeOpt(w, r, 1<<20, true, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ProbeJavaCodeExec(r.Context(), app.AdminActor(), r.PathValue("id"), in.StagingPath)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRunJavaBytecode(w http.ResponseWriter, r *http.Request) {
	var in app.JavaBytecodeRunInput
	if err := decodeActionEnvelope(w, r, maxJavaBytecodeHTTPBodyBytes, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.RunJavaBytecode(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleCompileJavaSnippet(w http.ResponseWriter, r *http.Request) {
	var in app.JavaSnippetCompileInput
	if err := decodeActionEnvelope(w, r, maxJavaJARHTTPBodyBytes, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.CompileJavaSnippet(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRunJavaSnippet(w http.ResponseWriter, r *http.Request) {
	var in app.JavaSnippetRunInput
	if err := decodeActionEnvelope(w, r, maxJavaJARHTTPBodyBytes, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.RunJavaSnippet(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaExecJNARuntime(w http.ResponseWriter, r *http.Request) {
	var in app.JavaJNARuntimeInput
	if err := decodeActionEnvelope(w, r, maxJavaNativeHTTPBodyBytes, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ManageJavaJNATool(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaExecJNANative(w http.ResponseWriter, r *http.Request) {
	var in app.JavaJNANativeInput
	if err := decodeActionEnvelope(w, r, maxJavaJARHTTPBodyBytes, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.InvokeJavaJNANative(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaExecJARLoad(w http.ResponseWriter, r *http.Request) {
	var in app.JavaJARLoadInput
	if err := decodeActionEnvelope(w, r, maxJavaJARHTTPBodyBytes, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.LoadJavaJAR(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaExecJARInspect(w http.ResponseWriter, r *http.Request) {
	var in app.JavaJARInspectInput
	if err := decodeActionEnvelope(w, r, 1<<20, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.InspectJavaJAR(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaExecJARInvoke(w http.ResponseWriter, r *http.Request) {
	var in app.JavaJARInvokeInput
	if err := decodeActionEnvelope(w, r, 1<<20, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.InvokeJavaJAR(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaExecJARUnload(w http.ResponseWriter, r *http.Request) {
	var in app.JavaJARUnloadInput
	if err := decodeActionEnvelope(w, r, 1<<20, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.UnloadJavaJAR(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaExecNativeProbe(w http.ResponseWriter, r *http.Request) {
	var in app.JavaNativeProbeInput
	if err := decodeActionEnvelope(w, r, 1<<20, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ProbeNativeLoader(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaExecNativeShellcode(w http.ResponseWriter, r *http.Request) {
	var in app.JavaNativeShellcodeInput
	if err := decodeActionEnvelope(w, r, maxJavaNativeHTTPBodyBytes, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ExecuteNativeShellcode(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaExecNativePE(w http.ResponseWriter, r *http.Request) {
	var in app.JavaNativePEInput
	if err := decodeActionEnvelope(w, r, maxJavaNativeHTTPBodyBytes, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ExecuteNativePE(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaExecNativeBOF(w http.ResponseWriter, r *http.Request) {
	var in app.JavaNativeBOFInput
	if err := decodeActionEnvelope(w, r, maxJavaNativeHTTPBodyBytes, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ExecuteNativeBOF(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaExecInstrumentStatus(w http.ResponseWriter, r *http.Request) {
	var in app.JavaInstrumentStatusInput
	if err := decodeActionEnvelopeOpt(w, r, 1<<20, true, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.InspectJavaInstrumentation(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaExecInstrument(w http.ResponseWriter, r *http.Request) {
	var in app.JavaInstrumentActionInput
	if err := decodeActionEnvelope(w, r, maxJavaBytecodeHTTPBodyBytes, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ManageJavaInstrumentation(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaExecSecrets(w http.ResponseWriter, r *http.Request) {
	var in app.JavaSecretsScanInput
	if err := decodeActionEnvelopeOpt(w, r, 1<<20, true, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.HarvestJavaSecrets(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaExecRedisRead(w http.ResponseWriter, r *http.Request) {
	var in app.JavaRedisExecInput
	if err := decodeActionEnvelope(w, r, 1<<20, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.InspectJavaRedis(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaExecRedisExec(w http.ResponseWriter, r *http.Request) {
	var in app.JavaRedisExecInput
	if err := decodeActionEnvelope(w, r, 1<<20, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ExecJavaRedis(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleListJavaExecHistory(w http.ResponseWriter, r *http.Request) {
	limit, ok := parsePositiveLimitParam(r, store.DefaultJavaExecHistoryLimit)
	if !ok {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
		return
	}
	includeMode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("include_response")))
	switch includeMode {
	case "", "all", "latest", "none":
		if includeMode == "" {
			includeMode = "all"
		}
	default:
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "include_response must be all, latest, or none")
		return
	}
	panel := strings.TrimSpace(r.URL.Query().Get("panel"))
	entries, err := s.app.ListJavaExecHistory(r.Context(), r.PathValue("id"), store.JavaExecHistoryQuery{
		Limit:           limit,
		Panel:           panel,
		IncludeResponse: includeMode,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

// SanitizeJavaExecArtifactFilename strips path separators and ASCII control bytes
// (0x00-0x1F, 0x7F) before formatting an attachment Content-Disposition header.
func SanitizeJavaExecArtifactFilename(filename string) string {
	cleaned := filename
	if !utf8.ValidString(cleaned) {
		cleaned = strings.ToValidUTF8(cleaned, "")
	}
	var b strings.Builder
	b.Grow(len(cleaned))
	for i := 0; i < len(cleaned); i++ {
		ch := cleaned[i]
		if ch == '/' || ch == '\\' || ch <= 0x1f || ch == 0x7f {
			continue
		}
		b.WriteByte(ch)
	}
	safe := strings.TrimSpace(b.String())
	if safe == "" || safe == "." || safe == ".." {
		return "artifact.class"
	}
	return safe
}

func (s *Server) handleGetJavaExecArtifact(w http.ResponseWriter, r *http.Request) {
	filename, contentType, data, err := s.app.GetJavaExecArtifact(
		r.Context(),
		r.PathValue("id"),
		r.PathValue("artifactId"),
		r.URL.Query().Get("class"),
	)
	if err != nil {
		writeErr(w, err)
		return
	}
	safe := SanitizeJavaExecArtifactFilename(filename)
	disp := mime.FormatMediaType("attachment", map[string]string{"filename": safe})
	if disp == "" {
		disp = `attachment; filename="artifact.class"`
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", disp)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func javaExecHTTPStatus(code string) int {
	switch code {
	case "path_not_allowed", "read_only_violation":
		return http.StatusForbidden
	case "invalid_input", "invalid_argument", "invalid_action", "invalid_source", "invalid_source_name",
		"invalid_class_bytes", "unsupported_target_release", "source_too_large",
		"too_many_classes", "artifact_too_large", "unsupported_runtime",
		"confirmation_required", "platform_mismatch", "invalid_payload":
		return http.StatusBadRequest
	case "payload_too_large":
		return http.StatusRequestEntityTooLarge
	case "not_found", "artifact_not_found", "handle_not_found":
		return http.StatusNotFound
	case "handle_in_use":
		return http.StatusConflict
	case "javagen_unavailable", "compiler_unavailable", "helper_not_available":
		return http.StatusServiceUnavailable
	default:
		return http.StatusUnprocessableEntity
	}
}

func writeJavaExecErr(w http.ResponseWriter, je *javaexec.Error) {
	writeErrCode(w, javaExecHTTPStatus(je.Code), je.Code, je.Message)
}
