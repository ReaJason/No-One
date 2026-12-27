package webapi

import (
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

func (s *Server) handleProbeJavaCodeExec(w http.ResponseWriter, r *http.Request) {
	var in struct {
		StagingPath string `json:"staging_path,omitempty"`
	}
	if !decodeActionEnvelopeOrWriteErr(w, r, &in, actionEnvelopeLimit(1<<20, true)) {
		return
	}
	resp, err := s.app.ProbeJavaCodeExec(r.Context(), app.AdminActor(), r.PathValue("id"), in.StagingPath)
	writeResult(w, http.StatusOK, resp, err)
}

func (s *Server) handleListJavaExecHistory(w http.ResponseWriter, r *http.Request) {
	limit, ok := parseLimitOrWriteErr(w, r, store.DefaultJavaExecHistoryLimit)
	if !ok {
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
	entries, err := s.app.ListJavaExecHistory(r.Context(), r.PathValue("id"), store.JavaExecHistoryQuery{
		Limit:           limit,
		Panel:           strings.TrimSpace(r.URL.Query().Get("panel")),
		IncludeResponse: includeMode,
	})
	writeKeyedResult(w, http.StatusOK, "entries", entries, err)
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
