package app

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/comm/carrier"
	"noone/internal/comm/handshake"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/store"
)

var ErrSiteRevoked = hostdeps.ErrSiteRevoked

type LogTailChunk struct {
	Content   string `json:"content"`
	Offset    int64  `json:"offset"`
	EOF       bool   `json:"eof,omitempty"`
	Transport string `json:"transport"`
}

func isNativeWebSocketSite(endpoint string, caps *handshake.EndpointCapabilities) bool {
	if carrier.IsDubboEndpoint(endpoint) {
		return false
	}
	ep := strings.ToLower(strings.TrimSpace(endpoint))
	if strings.HasPrefix(ep, "ws://") || strings.HasPrefix(ep, "wss://") {
		return true
	}
	return caps != nil && caps.Capabilities.HostTrack == "java_raw_ws"
}

func (s *Service) ActiveTransportForSite(siteID string) string {
	if s == nil || s.sessions == nil {
		return ""
	}
	sess, ok := s.sessions.GetSession(siteID)
	if !ok || sess == nil {
		return ""
	}
	return string(sess.ActiveTransport())
}

type TransportStatusResult struct {
	Site                *store.Site `json:"site"`
	ActiveTransport     string      `json:"active_transport"`
	CandidateTransports []string    `json:"candidate_transports"`
}

func CandidateTransportsForSite(site *store.Site) []string {
	if site == nil || site.Capabilities == nil {
		return []string{}
	}
	if carrier.IsDubboEndpoint(site.Endpoint) {
		return []string{}
	}
	modes := handshake.EffectiveStreamTransports(site.Capabilities.Capabilities, nil, time.Now())
	out := make([]string, 0, len(modes))
	for _, mode := range modes {
		out = append(out, string(mode))
	}
	return out
}

func (s *Service) UpgradeSiteTransport(ctx context.Context, actor Actor, siteID, preferred string) (TransportStatusResult, error) {
	preferred = strings.TrimSpace(preferred)
	if preferred == "" {
		preferred = "auto"
	}
	var policyPayload []byte
	if hop, ok := s.ResolveHop(siteID); ok && hop != nil && hop.CompiledPolicy != nil {
		policyPayload = hop.CompiledPolicy.BinaryPayload
	}
	return s.changeSiteTransport(ctx, actor, siteID, "site.transport.upgrade", preferred, func(sess session.EndpointSession) error {
		_, _, err := sess.EnsureStreamSession(ctx, session.EnsureStreamOptions{
			PreferredMode:  handshake.TransportMode(preferred),
			AllowAutoStage: true,
			RecordCooldown: true,
			PolicyPayload:  policyPayload,
		})
		return err
	})
}

func (s *Service) DowngradeSiteTransport(ctx context.Context, actor Actor, siteID string) (TransportStatusResult, error) {
	res, err := s.changeSiteTransport(ctx, actor, siteID, "site.transport.downgrade", "", func(sess session.EndpointSession) error {
		if s.reverseTunnels != nil {
			s.reverseTunnels.InvalidateSite(siteID)
		}
		s.closeSitePTYSessions(siteID)
		return sess.DowngradeTransport(ctx)
	})
	if err == nil {
		if s.tunnels != nil {
			s.tunnels.InvalidateHop(siteID)
		}
		if s.tunnelProxies != nil {
			s.tunnelProxies.InvalidateOutlet(siteID)
		}
	}
	return res, err
}

func (s *Service) changeSiteTransport(ctx context.Context, actor Actor, siteID, action, preferredStreamMode string, mutate func(session.EndpointSession) error) (TransportStatusResult, error) {
	resolved, err := s.resolveActiveSiteAndKeys(ctx, siteID)
	if err != nil {
		s.logActivity(ctx, actor, action, siteID, "", "deny", errorCodeOf(err))
		return TransportStatusResult{}, err
	}
	if carrier.IsDubboEndpoint(resolved.Site.Endpoint) {
		err = &session.SessionError{
			Code:    session.ErrCodeStreamUnsupported,
			Message: "Dubbo connections support unary requests only",
		}
		s.logActivity(ctx, actor, action, siteID, "", "allow", errorCodeOf(err))
		return TransportStatusResult{}, err
	}
	sess, err := s.acquireSiteSession(resolved, s.fileTimeout)
	if err == nil {
		caps, capsErr := sess.Capabilities(ctx)
		if capsErr != nil {
			err = capsErr
		} else if caps == nil || !caps.Capabilities.MemoryResident || len(handshake.EffectiveStreamTransports(caps.Capabilities, nil, time.Now())) == 0 {
			err = &session.SessionError{Code: session.ErrCodeStreamUnsupported, Message: "site has no candidate stream transport"}
		}
	}
	if err == nil {
		err = mutate(sess)
	}
	if err != nil {
		s.logActivity(ctx, actor, action, siteID, "", "allow", errorCodeOf(err))
		return TransportStatusResult{}, err
	}
	return s.completeTransportChange(ctx, actor, siteID, action, preferredStreamMode)
}

func (s *Service) completeTransportChange(ctx context.Context, actor Actor, siteID, action, preferredStreamMode string) (TransportStatusResult, error) {
	sess, ok := s.sessions.GetSession(siteID)
	if !ok {
		err := store.ErrNotFound
		s.logActivity(ctx, actor, action, siteID, "", "allow", errorCodeOf(err))
		return TransportStatusResult{}, err
	}
	caps, err := sess.Capabilities(ctx)
	if err != nil {
		s.logActivity(ctx, actor, action, siteID, "", "allow", errorCodeOf(err))
		return TransportStatusResult{}, err
	}
	if err := s.store.UpdateSiteCapabilities(ctx, siteID, caps); err != nil {
		s.logActivity(ctx, actor, action, siteID, "", "allow", errorCodeOf(err))
		return TransportStatusResult{}, err
	}
	if err := s.store.SetSitePreferredStreamMode(ctx, siteID, preferredStreamMode); err != nil {
		s.logActivity(ctx, actor, action, siteID, "", "allow", errorCodeOf(err))
		return TransportStatusResult{}, err
	}
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		s.logActivity(ctx, actor, action, siteID, "", "allow", errorCodeOf(err))
		return TransportStatusResult{}, err
	}
	s.logActivity(ctx, actor, action, siteID, "", "allow", "ok")
	s.notifySiteChanged(siteID)
	return TransportStatusResult{
		Site:                site,
		ActiveTransport:     s.ActiveTransportForSite(siteID),
		CandidateTransports: CandidateTransportsForSite(site),
	}, nil
}

// RevokeSite transitions a site to revoked status and immediately terminates all active streams.
func (s *Service) RevokeSite(ctx context.Context, actor Actor, siteID string) error {
	s.cleanupSitePrivilege(ctx, siteID, "site_revoked")
	s.cleanupSiteDatabase(ctx, siteID)

	s.topologyWriteMu.Lock()
	if err := s.store.SetSiteLifecycleStatus(ctx, siteID, "revoked"); err != nil {
		s.topologyWriteMu.Unlock()
		s.logActivity(ctx, actor, "site.revoke", siteID, "", "deny", errorCodeOf(err))
		return err
	}
	affected := s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()

	s.invalidateSiteCache(siteID, true)
	s.invalidateAffectedTopologyBranches(ctx, affected)
	s.logActivity(ctx, actor, "site.revoke", siteID, "", "allow", "ok")
	s.notifySiteChanged(siteID)
	return nil
}

// TailLogs streams remote log output over EnvelopeMux ("log.tail") for resident runtimes,
// transparently falling back to offset-based declarative CallAPI("log.tail") for stateless runtimes.
func (s *Service) TailLogs(
	ctx context.Context,
	actor Actor,
	siteID, logPath string,
	offset int64,
	limit int,
	follow bool,
	onChunk func(LogTailChunk) error,
) error {
	logPath = strings.TrimSpace(logPath)
	if logPath == "" {
		s.logActivity(ctx, actor, "log.tail", siteID, "", "deny", "invalid_input")
		return ErrInvalidInput
	}
	if limit <= 0 || limit > 64*1024 {
		limit = 16 * 1024
	}
	resolved, err := s.resolveActiveSiteAndKeys(ctx, siteID)
	if err != nil {
		s.logActivity(ctx, actor, "log.tail", siteID, logPath, "deny", errorCodeOf(err))
		return err
	}
	sess, err := s.acquireSiteSession(resolved, s.fileTimeout)
	if err != nil {
		s.logActivity(ctx, actor, "log.tail", siteID, logPath, "allow", errorCodeOf(err))
		return err
	}

	s.logActivity(ctx, actor, "log.tail", siteID, logPath, "allow", "ok")

	args := map[string]any{
		"path":   logPath,
		"offset": offset,
		"limit":  int32(limit),
		"follow": follow,
	}

	// Prefer EnvelopeMux stream when endpoint is resident and stream upgrade succeeds.
	caps, capErr := sess.Capabilities(ctx)
	if capErr == nil && caps != nil && caps.Capabilities.MemoryResident {
		if st, sErr := sess.OpenStream(ctx, "log.tail", args); sErr == nil {
			defer st.Close()
			buf := make([]byte, 16*1024)
			curOff := offset
			tr := string(sess.ActiveTransport())
			for {
				n, rErr := st.Read(buf)
				if n > 0 {
					curOff += int64(n)
					if cbErr := onChunk(LogTailChunk{
						Content:   string(buf[:n]),
						Offset:    curOff,
						Transport: tr,
					}); cbErr != nil {
						return cbErr
					}
				}
				if errors.Is(rErr, io.EOF) {
					return onChunk(LogTailChunk{Offset: curOff, EOF: true, Transport: tr})
				}
				if rErr != nil {
					return rErr
				}
			}
		}
	}

	// Fallback: stateless offset-based declarative API polling.
	curOff := offset
	for {
		callCtx, cancel := context.WithTimeout(ctx, s.fileTimeout)
		res, err := sess.CallAPI(callCtx, "log.tail", map[string]any{
			"path":   logPath,
			"offset": curOff,
			"limit":  int32(limit),
		})
		cancel()
		if err != nil {
			return err
		}
		rawContent, _ := ntlv.GetString(res, "content")
		if nextOff, ok := ntlv.GetInt64(res, "next_offset"); ok && nextOff >= curOff {
			curOff = nextOff
		} else {
			curOff += int64(len(rawContent))
		}
		eof, _ := ntlv.GetBool(res, "eof")
		if rawContent != "" || !follow {
			if cbErr := onChunk(LogTailChunk{
				Content:   rawContent,
				Offset:    curOff,
				EOF:       eof || !follow,
				Transport: string(handshake.TransportUnaryHTTP),
			}); cbErr != nil {
				return cbErr
			}
		}
		if !follow {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(1 * time.Second):
		}
	}
}
