package java

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/comm/envelope"
	"noone/internal/comm/session"
	"noone/internal/javaexec"
	"noone/internal/store"
)

func (s *Service) prunePendingJarUploadsLocked(siteID string, now time.Time) {
	m := s.pendingUploads[siteID]
	if len(m) == 0 {
		return
	}
	for uid, sess := range m {
		if sess == nil || sess.closed || !now.Before(sess.expiresAt) {
			if sess != nil {
				sess.closed = true
			}
			delete(m, uid)
		}
	}
}

func (s *Service) PruneSitePendingJarUploads(siteID string, now time.Time) {
	if siteID == "" {
		return
	}
	s.mu.Lock()
	s.prunePendingJarUploadsLocked(siteID, now)
	s.mu.Unlock()
}

func (s *Service) HasPendingJarUploads(siteID string) bool {
	if siteID == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prunePendingJarUploadsLocked(siteID, time.Now())
	return len(s.pendingUploads[siteID]) > 0
}

func (s *Service) ClearPendingJarUploads(siteID string) {
	if siteID == "" {
		return
	}
	s.mu.Lock()
	if m := s.pendingUploads[siteID]; len(m) > 0 {
		for _, sess := range m {
			if sess != nil {
				sess.closed = true
			}
		}
		delete(s.pendingUploads, siteID)
	}
	s.mu.Unlock()
}

func (s *Service) takePendingJarUploadBytes(siteID, uploadID string) []byte {
	uid := strings.TrimSpace(uploadID)
	if uid == "" {
		return nil
	}
	s.mu.Lock()
	s.prunePendingJarUploadsLocked(siteID, time.Now())
	var sess *pendingJarUploadSession
	if m := s.pendingUploads[siteID]; m != nil {
		sess = m[uid]
		if sess != nil {
			sess.closed = true
			delete(m, uid)
		}
	}
	s.mu.Unlock()
	if sess == nil {
		return nil
	}
	sess.mu.Lock()
	var out []byte
	if len(sess.buf) > 0 {
		out = append([]byte(nil), sess.buf...)
	}
	sess.buf = nil
	sess.mu.Unlock()
	return out
}

func parseHostUploadStatus(resp *session.PluginExecResponse) (m map[string]string, status, errCode, errMsg string) {
	m = NTLVStringMap(resp.Data)
	status = "ok"
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = hostdeps.FirstNonEmpty(resp.ErrorCode, m["error_code"], "upload_failed")
		errMsg = hostdeps.FirstNonEmpty(resp.ErrorMessage, m["error_message"])
	}
	return m, status, errCode, errMsg
}

type jarUploadAuditContext struct {
	actor     hostdeps.Actor
	actName   string
	siteID    string
	action    string
	source    string
	reqMeta   map[string]any
	authScope *store.ActivityAuthScope
	trace     *hostdeps.PluginRunTrace
}

func (s *Service) finishJARUploadAction(
	ctx context.Context,
	audit jarUploadAuditContext,
	resp *session.PluginExecResponse,
	uploadID string,
	summaryPrefix string,
	persistOnOK bool,
	includeErrMsg bool,
) *JavaExecEnvelope {
	m, status, errCode, errMsg := parseHostUploadStatus(resp)
	targetSummary := hostdeps.FirstNonEmpty(uploadID, audit.action)
	env := &JavaExecEnvelope{
		Panel:         javaexec.PanelJAR,
		Action:        audit.action,
		Source:        audit.source,
		PluginID:      javaexec.JARPluginID,
		LayerID:       javaexec.HostPluginID,
		PluginVer:     javaexec.JARPluginVer,
		RunID:         audit.trace.RunID,
		HostID:        m["host_id"],
		Status:        status,
		TargetSummary: targetSummary,
		CacheHit:      resp.CacheHit,
		DurationMS:    resp.DurationMS,
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          resp.Data,
		Logs:          audit.trace.Logs(),
	}
	if persistOnOK || status == "error" {
		s.PersistJavaExecHistory(audit.siteID, env, audit.reqMeta)
		result := map[string]any{"status": status, "upload_id": uploadID, "error_code": errCode}
		if includeErrMsg {
			result["error_message"] = errMsg
		}
		s.h.LogActivityWithDetails(ctx, audit.actor, audit.actName, audit.siteID, targetSummary, "allow", hostdeps.FirstNonEmpty(errCode, "ok"), &store.ActivityDetails{
			Summary:   summaryPrefix + targetSummary,
			Params:    audit.reqMeta,
			AuthScope: audit.authScope,
			Result:    result,
			HighRisk:  true,
		})
	}
	return env
}

func (s *Service) logJARUploadFail(ctx context.Context, audit jarUploadAuditContext, target string, opErr error) {
	s.h.LogActivityWithDetails(ctx, audit.actor, audit.actName, audit.siteID, target, "allow", s.h.ErrorCodeOf(opErr), &store.ActivityDetails{
		Summary:   "JAR upload " + audit.action + " failed",
		Params:    audit.reqMeta,
		AuthScope: audit.authScope,
		Result:    s.h.ErrorResultDetails(opErr),
		HighRisk:  true,
	})
}

func (s *Service) handleJARAssembleAction(
	ctx, reqCtx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	audit jarUploadAuditContext,
	in JavaJARLoadInput,
	timeoutMS uint32,
) (*JavaExecEnvelope, error) {
	switch audit.action {
	case "assemble_begin":
		return s.handleJARAssembleBegin(ctx, reqCtx, site, keys, pc, audit, in, timeoutMS)
	case "assemble_append":
		return s.handleJARAssembleAppend(ctx, reqCtx, site, keys, pc, audit, in, timeoutMS)
	default:
		return s.handleJARAssembleAbort(ctx, reqCtx, site, keys, pc, audit, in, timeoutMS)
	}
}

func (s *Service) handleJARAssembleBegin(
	ctx, reqCtx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	audit jarUploadAuditContext,
	in JavaJARLoadInput,
	timeoutMS uint32,
) (*JavaExecEnvelope, error) {
	if in.TotalBytes <= 0 {
		ierr := &javaexec.Error{Code: "invalid_argument", Message: "total_bytes must be positive"}
		s.logJARUploadFail(ctx, audit, audit.action, ierr)
		return nil, ierr
	}
	if in.TotalBytes > javaexec.MaxJARMemoryBytes {
		perr := &javaexec.Error{Code: "payload_too_large", Message: fmt.Sprintf("total_bytes %d exceeds limit of %d bytes", in.TotalBytes, javaexec.MaxJARMemoryBytes)}
		s.logJARUploadFail(ctx, audit, audit.action, perr)
		return nil, perr
	}
	if !IsValidOptionalSHA256Hex(in.SHA256) {
		serr := &javaexec.Error{Code: "invalid_argument", Message: "sha256 must be a 64-character hex digest"}
		s.logJARUploadFail(ctx, audit, audit.action, serr)
		return nil, serr
	}
	now := time.Now()
	s.mu.Lock()
	s.prunePendingJarUploadsLocked(site.ID, now)
	activeCount := len(s.pendingUploads[site.ID])
	s.mu.Unlock()
	if activeCount >= maxPendingJarUploadsPerSite {
		qerr := &javaexec.Error{Code: "too_many_uploads", Message: fmt.Sprintf("too many active JAR upload sessions (max %d)", maxPendingJarUploadsPerSite)}
		s.logJARUploadFail(ctx, audit, audit.action, qerr)
		return nil, qerr
	}

	hostArgs := map[string]any{
		"action":      []byte("assemble_begin"),
		"purpose":     []byte("jar"),
		"total_bytes": []byte(strconv.Itoa(in.TotalBytes)),
	}
	if strings.TrimSpace(in.SHA256) != "" {
		hostArgs["sha256"] = []byte(strings.ToLower(strings.TrimSpace(in.SHA256)))
	}
	resp, rerr := s.InvokeJavaExecHost(reqCtx, site, keys, pc, hostArgs, timeoutMS)
	if rerr != nil {
		s.logJARUploadFail(ctx, audit, audit.action, rerr)
		return nil, rerr
	}
	m, status, _, _ := parseHostUploadStatus(resp)
	uid := hostdeps.FirstNonEmpty(strings.TrimSpace(m["upload_id"]), strings.TrimSpace(in.UploadID))
	if status == "ok" && uid != "" {
		now = time.Now()
		var overQuota bool
		s.mu.Lock()
		if s.pendingUploads == nil {
			s.pendingUploads = make(map[string]map[string]*pendingJarUploadSession)
		}
		siteUploads := s.pendingUploads[site.ID]
		if siteUploads == nil {
			siteUploads = make(map[string]*pendingJarUploadSession)
			s.pendingUploads[site.ID] = siteUploads
		}
		s.prunePendingJarUploadsLocked(site.ID, now)
		if _, exists := siteUploads[uid]; !exists && len(siteUploads) >= maxPendingJarUploadsPerSite {
			overQuota = true
		} else {
			siteUploads[uid] = &pendingJarUploadSession{
				buf:         make([]byte, 0, min(in.TotalBytes, 65536)),
				totalBytes:  in.TotalBytes,
				expectedSHA: strings.ToLower(strings.TrimSpace(in.SHA256)),
				createdAt:   now,
				expiresAt:   now.Add(pendingJarUploadTTL),
			}
		}
		s.mu.Unlock()
		if overQuota {
			s.AbortHostUpload(reqCtx, site, keys, pc, uid)
			qerr := &javaexec.Error{Code: "too_many_uploads", Message: fmt.Sprintf("too many active JAR upload sessions (max %d)", maxPendingJarUploadsPerSite)}
			s.logJARUploadFail(ctx, audit, uid, qerr)
			return nil, qerr
		}
	}
	return s.finishJARUploadAction(ctx, audit, resp, uid, "JAR upload session started: ", true, false), nil
}

func (s *Service) handleJARAssembleAppend(
	ctx, reqCtx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	audit jarUploadAuditContext,
	in JavaJARLoadInput,
	timeoutMS uint32,
) (*JavaExecEnvelope, error) {
	uid := strings.TrimSpace(in.UploadID)
	if uid == "" {
		ierr := &javaexec.Error{Code: "invalid_argument", Message: "upload_id is required"}
		s.logJARUploadFail(ctx, audit, audit.action, ierr)
		return nil, ierr
	}
	chunk, derr := DecodeJARUploadChunk(in.ChunkB64)
	if derr != nil {
		s.logJARUploadFail(ctx, audit, uid, derr)
		return nil, derr
	}
	now := time.Now()
	s.mu.Lock()
	s.prunePendingJarUploadsLocked(site.ID, now)
	var sess *pendingJarUploadSession
	if m := s.pendingUploads[site.ID]; m != nil {
		sess = m[uid]
	}
	s.mu.Unlock()
	if sess == nil {
		herr := &javaexec.Error{Code: "handle_not_found", Message: "upload session not found or expired: " + uid}
		s.logJARUploadFail(ctx, audit, uid, herr)
		return nil, herr
	}

	sess.mu.Lock()
	defer sess.mu.Unlock()

	now = time.Now()
	s.mu.Lock()
	expiredOrClosed := sess.closed || !now.Before(sess.expiresAt)
	if expiredOrClosed {
		sess.closed = true
		if m := s.pendingUploads[site.ID]; m != nil && m[uid] == sess {
			delete(m, uid)
		}
	}
	s.mu.Unlock()
	if expiredOrClosed {
		herr := &javaexec.Error{Code: "handle_not_found", Message: "upload session expired or closed: " + uid}
		s.logJARUploadFail(ctx, audit, uid, herr)
		return nil, herr
	}
	if len(sess.buf)+len(chunk) > sess.totalBytes {
		perr := &javaexec.Error{
			Code:    "payload_too_large",
			Message: fmt.Sprintf("appended bytes (%d) exceed declared total_bytes (%d)", len(sess.buf)+len(chunk), sess.totalBytes),
		}
		s.logJARUploadFail(ctx, audit, uid, perr)
		return nil, perr
	}

	resp, rerr := s.InvokeJavaExecHost(reqCtx, site, keys, pc, map[string]any{
		"action":    []byte("assemble_append"),
		"upload_id": []byte(uid),
		"chunk":     chunk,
	}, timeoutMS)
	if rerr != nil {
		s.logJARUploadFail(ctx, audit, uid, rerr)
		return nil, rerr
	}
	_, status, errCode, _ := parseHostUploadStatus(resp)
	if status == "ok" {
		s.mu.Lock()
		if !sess.closed {
			if m := s.pendingUploads[site.ID]; m != nil && m[uid] == sess {
				sess.buf = append(sess.buf, chunk...)
				sess.expiresAt = time.Now().Add(pendingJarUploadTTL)
			}
		}
		s.mu.Unlock()
		audit.trace.Add("artifact", "info", "Appended JAR upload chunk", map[string]any{"upload_id": uid, "chunk_bytes": len(chunk)})
	} else if errCode == "handle_not_found" || errCode == "upload_expired" {
		sess.buf = nil
		s.mu.Lock()
		sess.closed = true
		if m := s.pendingUploads[site.ID]; m != nil && m[uid] == sess {
			delete(m, uid)
		}
		s.mu.Unlock()
	}
	return s.finishJARUploadAction(ctx, audit, resp, uid, "JAR upload chunk append failed: ", false, true), nil
}

func (s *Service) handleJARAssembleAbort(
	ctx, reqCtx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	audit jarUploadAuditContext,
	in JavaJARLoadInput,
	timeoutMS uint32,
) (*JavaExecEnvelope, error) {
	uid := strings.TrimSpace(in.UploadID)
	_ = s.takePendingJarUploadBytes(site.ID, uid)
	resp, rerr := s.InvokeJavaExecHost(reqCtx, site, keys, pc, map[string]any{
		"action":    []byte("assemble_abort"),
		"upload_id": []byte(uid),
	}, timeoutMS)
	if rerr != nil {
		s.logJARUploadFail(ctx, audit, hostdeps.FirstNonEmpty(uid, audit.action), rerr)
		return nil, rerr
	}
	return s.finishJARUploadAction(ctx, audit, resp, uid, "Aborted JAR upload session ", true, false), nil
}
