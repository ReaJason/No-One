package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"noone/internal/assets"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/diag"
	"noone/internal/httprepeater"
	"noone/internal/portscan"
	"noone/internal/procnet"
	"noone/internal/store"
)

// CollectSnapshot runs diag.sys_info v1.0.0 with per-site single concurrency, idempotency, and hard 30s timeout.
func (s *Service) CollectSnapshot(ctx context.Context, actor Actor, siteID, idempotencyKey string) (*store.Snapshot, *store.CollectionRun, error) {
	resolved, err := s.resolveActiveSiteAndKeys(ctx, siteID)
	if err != nil {
		s.recordPrecheckConnectionError(siteID, err)
		s.logActivity(ctx, actor, "diag.collect", siteID, "", "deny", errorCodeOf(err))
		return nil, nil, err
	}

	site := resolved.Site
	paramsHash := sha256Hex(site.ID + "|" + site.Endpoint + "|full")
	run := store.CollectionRun{
		ID:             newID("run"),
		SiteID:         site.ID,
		ClientID:       actor.ClientID,
		IdempotencyKey: strings.TrimSpace(idempotencyKey),
		ParamsHash:     paramsHash,
		StartedAt:      nowRFC3339(),
	}
	startedRun, reused, err := s.store.StartCollectionRun(ctx, run)
	if err != nil {
		if errors.Is(err, store.ErrAlreadyRunning) {
			if running, gerr := s.store.GetRunningRunForSite(ctx, site.ID); gerr == nil {
				s.logActivity(ctx, actor, "diag.collect", site.ID, "", "deny", "already_running")
				return nil, running, store.ErrAlreadyRunning
			}
		}
		s.logActivity(ctx, actor, "diag.collect", site.ID, "", "deny", errorCodeOf(err))
		return nil, nil, err
	}
	if reused {
		if startedRun.Status == "succeeded" {
			snap, gerr := s.store.GetSnapshot(ctx, startedRun.ID)
			if gerr == nil {
				return snap, startedRun, nil
			}
		}
		return nil, startedRun, nil
	}

	ReportProgress(ctx, 0, 3, "starting diagnostic snapshot collection")

	cctx, cancel := context.WithTimeout(ctx, s.collectTimeout)
	defer cancel()

	if err := cctx.Err(); err != nil {
		s.failRun(ctx, actor, startedRun.ID, site.ID, err)
		return nil, startedRun, err
	}

	sess, err := s.acquireSiteSession(resolved, s.collectTimeout)
	if err != nil {
		s.failRun(ctx, actor, startedRun.ID, site.ID, err)
		return nil, startedRun, err
	}

	payload, entry, _, _, err := s.resolveBuiltinPluginArtifact(cctx, site, resolved.Keys, sess, diag.DiagPluginID)
	if err != nil {
		s.failRun(ctx, actor, startedRun.ID, site.ID, err)
		return nil, startedRun, err
	}

	ReportProgress(ctx, 1, 3, "invoking diag.sys_info plugin on target")

	execResp, err := sess.InvokePlugin(cctx, session.PluginExecRequest{
		PluginID:  "diag.sys_info",
		PluginVer: "1.0.0",
		Payload:   payload,
		Entry:     entry,
		Args: map[string]any{
			"scope": "full",
		},
		TimeoutMS: uint32(minInt64(s.collectTimeout.Milliseconds(), 30000)),
	})
	if err != nil {
		s.failRun(ctx, actor, startedRun.ID, site.ID, err)
		return nil, startedRun, err
	}

	ReportProgress(ctx, 2, 3, "normalizing and persisting snapshot")

	if !execResp.OK {
		err = &session.SessionError{Code: execResp.ErrorCode, Message: execResp.ErrorMessage}
		s.failRun(ctx, actor, startedRun.ID, site.ID, err)
		return nil, startedRun, err
	}
	result, err := ntlv.LegacyResult(execResp.Data)
	if err != nil {
		s.failRun(ctx, actor, startedRun.ID, site.ID, err)
		return nil, startedRun, err
	}
	diagRes, err := diag.ParseAndValidateSysInfo(result, diag.ParseDiagOptions{
		Now:        time.Now().UTC(),
		Scope:      diag.ProbeScopeFull,
		DurationMS: execResp.DurationMS,
	})
	if err != nil {
		s.failRun(ctx, actor, startedRun.ID, site.ID, err)
		return nil, startedRun, err
	}
	norm := diagRes.Snapshot

	receivedAt := nowRFC3339()
	summary := buildCompactSummary(startedRun.ID, receivedAt, norm)
	bodyBytes, err := json.Marshal(norm)
	if err != nil {
		s.failRun(ctx, actor, startedRun.ID, site.ID, err)
		return nil, startedRun, err
	}

	observedAt := receivedAt
	if norm.Meta.ObservedAt != nil {
		observedAt = norm.Meta.ObservedAt.UTC().Format(time.RFC3339Nano)
	}
	snap := store.Snapshot{
		RunID:            startedRun.ID,
		SiteID:           site.ID,
		ObservedAt:       observedAt,
		ReceivedAt:       receivedAt,
		SchemaVersion:    norm.SchemaVersion,
		CollectorVersion: "1.0.0",
		Runtime:          norm.Runtime.Language,
		SummaryText:      summary,
		BodyJSON:         string(bodyBytes),
	}
	act := store.ActivityEntry{
		ID:           newID("act"),
		CreatedAt:    receivedAt,
		ActorType:    actor.Type,
		ClientID:     actor.ClientID,
		RequestID:    ensureReqID(actor.RequestID),
		Action:       "diag.collect",
		TargetSiteID: site.ID,
		Decision:     "allow",
		ResultCode:   "ok",
	}
	commitCtx, commitCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer commitCancel()
	if err := s.store.CompleteCollectionRun(commitCtx, snap, act); err != nil {
		s.failRun(context.Background(), actor, startedRun.ID, site.ID, err)
		return nil, startedRun, err
	}
	s.notifySiteChanged(site.ID)
	startedRun.Status = "succeeded"
	startedRun.FinishedAt = &receivedAt
	ReportProgress(ctx, 3, 3, "diagnostic snapshot completed")
	return &snap, startedRun, nil
}

func (s *Service) failRun(ctx context.Context, actor Actor, runID, siteID string, cause error) {
	code := errorCodeOf(cause)
	detail := cause.Error()
	if len(detail) > 400 {
		detail = detail[:400]
	}
	act := store.ActivityEntry{
		ID:           newID("act"),
		CreatedAt:    nowRFC3339(),
		ActorType:    actor.Type,
		ClientID:     actor.ClientID,
		RequestID:    ensureReqID(actor.RequestID),
		Action:       "diag.collect",
		TargetSiteID: siteID,
		Decision:     "allow",
		ResultCode:   code,
	}
	// Use detached context so DB update succeeds even when caller ctx timed out
	_ = s.store.FailCollectionRun(detachedContext(ctx), runID, siteID, code, detail, act)
	s.notifySiteChanged(siteID)
}

func buildCompactSummary(runID, collectedAt string, snap *diag.SysInfoSnapshot) string {
	header := fmt.Sprintf("run_id=%s collected_at=%s\n", runID, collectedAt)
	if snap == nil {
		return header
	}
	budget := max(2048-len(header), 256)
	compact, err := diag.BuildLLMCompactView(snap, budget)
	if err != nil {
		return header
	}
	out := header + string(compact)
	if len(out) > 2048 {
		out = out[:2045] + "..."
	}
	return out
}

func (s *Service) ListSnapshots(ctx context.Context, siteID string, limit int) ([]store.Snapshot, error) {
	return s.store.ListSnapshots(ctx, siteID, limit)
}

func (s *Service) ListSnapshotMetas(ctx context.Context, siteID string, limit int) ([]store.Snapshot, error) {
	return s.store.ListSnapshotMetas(ctx, siteID, limit)
}

func (s *Service) GetAllSiteSnapshotStats(ctx context.Context, filter ...store.SiteListFilter) (map[string]store.SiteSnapshotStat, error) {
	return s.store.GetAllSiteSnapshotStats(ctx, filter...)
}

func (s *Service) GetAllSiteLatestRuns(ctx context.Context, filter ...store.SiteListFilter) (map[string]store.CollectionRun, error) {
	return s.store.GetAllSiteLatestRuns(ctx, filter...)
}

func (s *Service) GetSnapshot(ctx context.Context, siteID, runID string) (*store.Snapshot, error) {
	if strings.TrimSpace(runID) == "" {
		return s.store.GetLatestSnapshot(ctx, siteID)
	}
	snap, err := s.store.GetSnapshot(ctx, runID)
	if err != nil {
		return nil, err
	}
	if siteID != "" && snap.SiteID != siteID {
		return nil, store.ErrNotFound
	}
	return snap, nil
}

func (s *Service) ListRuns(ctx context.Context, siteID string, limit int) ([]store.CollectionRun, error) {
	return s.store.ListRuns(ctx, siteID, limit)
}

func (s *Service) ListRiskPortCatalog() []portscan.RiskPortSpec {
	return portscan.CommonRiskPorts()
}

func applyPortScanRequestDefaults(req *portscan.ScanRequest) {
	if strings.TrimSpace(req.IP) == "" {
		req.IP = portscan.DefaultIP
	}
	if len(req.Ports) == 0 && strings.TrimSpace(req.PortsExpr) == "" && !req.IncludeCommonRiskPorts {
		req.IncludeCommonRiskPorts = true
	}
}

func portScanActivityParams(req portscan.ScanRequest) map[string]any {
	params := map[string]any{
		"ip":                        strings.TrimSpace(req.IP),
		"include_common_risk_ports": req.IncludeCommonRiskPorts,
		"timeout_ms":                req.TimeoutMS,
		"concurrency":               req.Concurrency,
	}
	if req.GrabBanners {
		params["grab_banners"] = true
	}
	if req.Fingerprint {
		params["fingerprint"] = true
	}
	if req.BannerTimeoutMS > 0 {
		params["banner_timeout_ms"] = req.BannerTimeoutMS
	}
	if req.BannerMaxBytes > 0 {
		params["banner_max_bytes"] = req.BannerMaxBytes
	}
	if len(req.UDPProbePorts) > 0 {
		params["udp_probe_ports"] = req.UDPProbePorts
	}
	if req.UDPTimeoutMS > 0 {
		params["udp_timeout_ms"] = req.UDPTimeoutMS
	}
	if req.UDPMaxBytes > 0 {
		params["udp_max_bytes"] = req.UDPMaxBytes
	}
	if req.EnhancedBudgetMS > 0 {
		params["enhanced_budget_ms"] = req.EnhancedBudgetMS
	}
	return params
}

func (s *Service) ScanPorts(ctx context.Context, actor Actor, siteID string, req portscan.ScanRequest) (*portscan.ScanResponse, error) {
	applyPortScanRequestDefaults(&req)
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopePortScan, nil)
	params := portScanActivityParams(req)
	catalog, _, catalogErr := s.EffectiveRiskPortCatalog(ctx)
	if catalogErr != nil {
		s.logActivityWithDetails(ctx, actor, "net.port_scan", siteID, strings.TrimSpace(req.IP), "allow", errorCodeOf(catalogErr), &store.ActivityDetails{
			Summary:    "Risk port scan failed to load risk port catalog",
			Params:     params,
			TargetPath: strings.TrimSpace(req.IP),
			AuthScope:  authScope,
			Result:     errorResultDetails(catalogErr),
		})
		return nil, catalogErr
	}
	return s.scanHost(ctx, actor, siteID, req, catalog, params, authScope, true, true)
}

func portScanRemoteTimeout(base time.Duration, norm portscan.NormalizedScan) time.Duration {
	pluginBudget := norm.DeadlineMS + 4000
	if norm.Enhanced {
		budget := norm.EnhancedBudgetMS
		if norm.DeadlineMS+budget > 26000 {
			budget = max(portscan.MinEnhancedBudgetMS, 26000-norm.DeadlineMS)
		}
		pluginBudget = max(pluginBudget, norm.DeadlineMS+budget+2000)
	}
	timeout := time.Duration(min(pluginBudget, 26000))*time.Millisecond + 6*time.Second
	return max(base, timeout)
}

func (s *Service) scanHost(ctx context.Context, actor Actor, siteID string, req portscan.ScanRequest, catalog []portscan.RiskPortSpec, params map[string]any, authScope *store.ActivityAuthScope, recordHistory, logActivity bool) (*portscan.ScanResponse, error) {
	norm, normErr := portscan.NormalizeRequestWithCatalog(req, catalog)
	if normErr == nil && logActivity {
		params["ip"] = norm.IP
		params["port_count"] = len(norm.Ports)
		params["timeout_ms"] = norm.TimeoutMS
		params["concurrency"] = norm.Concurrency
		params["enhanced"] = norm.Enhanced
		if norm.Enhanced {
			params["grab_banners"] = norm.GrabBanners
			params["fingerprint"] = norm.Fingerprint
			params["banner_timeout_ms"] = norm.BannerTimeoutMS
			params["banner_max_bytes"] = norm.BannerMaxBytes
			params["udp_probe_ports"] = norm.UDPProbePorts
			params["udp_payload_hex"] = norm.UDPPayloadHex
			params["udp_timeout_ms"] = norm.UDPTimeoutMS
			params["udp_max_bytes"] = norm.UDPMaxBytes
			params["enhanced_budget_ms"] = norm.EnhancedBudgetMS
		}
	}
	if normErr != nil {
		if logActivity {
			s.logActivityWithDetails(ctx, actor, "net.port_scan", siteID, strings.TrimSpace(req.IP), "deny", errorCodeOf(normErr), &store.ActivityDetails{
				Summary:    "Risk port scan rejected due to invalid input",
				Params:     params,
				TargetPath: strings.TrimSpace(req.IP),
				AuthScope:  authScope,
				Result:     errorResultDetails(normErr),
			})
		}
		return nil, normErr
	}

	timeout := portScanRemoteTimeout(s.fileTimeout, norm)
	call, err := s.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		if logActivity {
			s.logActivityWithDetails(ctx, actor, "net.port_scan", siteID, norm.IP, "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Risk port scan denied or failed",
				Params:     params,
				TargetPath: norm.IP,
				AuthScope:  authScope,
				Result:     errorResultDetails(err),
			})
		}
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	payload, entry, _, _, err := s.resolveBuiltinPluginArtifact(reqCtx, site, keys, pc, portscan.PluginID)
	if err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			pErr := &portscan.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("net.port_scan plugin is not available for runtime %q", site.Runtime)}
			if logActivity {
				s.logActivityWithDetails(ctx, actor, "net.port_scan", site.ID, norm.IP, "deny", pErr.Code, &store.ActivityDetails{
					Summary:    "Risk port scan unsupported on site runtime",
					Params:     params,
					TargetPath: norm.IP,
					AuthScope:  authScope,
					Result:     errorResultDetails(pErr),
				})
			}
			return nil, pErr
		}
		if logActivity {
			s.logActivityWithDetails(ctx, actor, "net.port_scan", site.ID, norm.IP, "allow", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Risk port scan failed to resolve plugin artifact",
				Params:     params,
				TargetPath: norm.IP,
				AuthScope:  authScope,
				Result:     errorResultDetails(err),
			})
		}
		return nil, err
	}

	cli := portscan.NewClient(pc, payload, entry)
	resp, err := cli.ScanWithCatalogContext(reqCtx, req, catalog)
	if err != nil {
		if recordHistory {
			s.recordPortScanHistory(site.ID, req, norm.IP, norm.TimeoutMS, norm.Concurrency, nil, err)
		}
		if logActivity {
			s.logActivityWithDetails(ctx, actor, "net.port_scan", site.ID, norm.IP, "allow", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Risk port scan failed",
				Params:     params,
				TargetPath: norm.IP,
				AuthScope:  authScope,
				Result:     errorResultDetails(err),
			})
		}
		return nil, err
	}
	if recordHistory {
		s.recordPortScanHistory(site.ID, req, norm.IP, norm.TimeoutMS, norm.Concurrency, resp, nil)
	}

	if logActivity {
		s.logActivityWithDetails(ctx, actor, "net.port_scan", site.ID, resp.IP, "allow", "ok", &store.ActivityDetails{
			Summary:    fmt.Sprintf("Scanned %d ports on %s (%d open)", resp.Summary.CheckedCount, resp.IP, resp.Summary.OpenCount),
			Params:     params,
			TargetPath: resp.IP,
			AuthScope:  authScope,
			Result: map[string]any{
				"open_count":          resp.Summary.OpenCount,
				"critical_count":      resp.Summary.CriticalCount,
				"high_count":          resp.Summary.HighCount,
				"medium_count":        resp.Summary.MediumCount,
				"checked_count":       resp.Summary.CheckedCount,
				"duration_ms":         resp.DurationMS,
				"backend":             resp.Backend,
				"truncated":           resp.Truncated,
				"enhanced":            resp.Enhanced,
				"banner_count":        resp.Summary.BannerCount,
				"fingerprint_count":   resp.Summary.FingerprintCount,
				"udp_probe_count":     resp.Summary.UDPProbeCount,
				"udp_responded_count": resp.Summary.UDPRespondedCount,
			},
		})
	}
	return resp, nil
}

func (s *Service) CollectProcNet(ctx context.Context, actor Actor, siteID string, req procnet.SnapshotRequest) (*procnet.SnapshotResponse, error) {
	mode, timeoutMS, normErr := procnet.NormalizeRequest(req)
	params := map[string]any{
		"mode":       strings.TrimSpace(req.Mode),
		"timeout_ms": req.TimeoutMS,
	}
	if normErr == nil {
		params["mode"] = mode
		params["timeout_ms"] = timeoutMS
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeProcNet, nil)
	if normErr != nil {
		s.logActivityWithDetails(ctx, actor, "sys.proc_net", siteID, mode, "deny", errorCodeOf(normErr), &store.ActivityDetails{
			Summary:   "Process & port collection rejected due to invalid input",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(normErr),
		})
		return nil, normErr
	}

	timeout := max(s.fileTimeout, time.Duration(timeoutMS)*time.Millisecond+8*time.Second)
	call, err := s.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "sys.proc_net", siteID, mode, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Process & port collection denied or failed",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	payload, entry, _, _, err := s.resolveBuiltinPluginArtifact(reqCtx, site, keys, pc, procnet.PluginID)
	if err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			pErr := &procnet.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("sys.proc_net plugin is not available for runtime %q", site.Runtime)}
			s.logActivityWithDetails(ctx, actor, "sys.proc_net", site.ID, mode, "deny", pErr.Code, &store.ActivityDetails{
				Summary:   "Process & port collection unsupported on site runtime",
				Params:    params,
				AuthScope: authScope,
				Result:    errorResultDetails(pErr),
			})
			return nil, pErr
		}
		s.logActivityWithDetails(ctx, actor, "sys.proc_net", site.ID, mode, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Process & port collection failed to resolve plugin artifact",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}

	cli := procnet.NewClient(pc, payload, entry)
	resp, err := cli.CollectContext(reqCtx, req)
	if err != nil {
		s.recordProcNetHistory(site.ID, mode, nil, err)
		s.logActivityWithDetails(ctx, actor, "sys.proc_net", site.ID, mode, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Process & port collection failed",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	s.recordProcNetHistory(site.ID, mode, resp, nil)

	s.logActivityWithDetails(ctx, actor, "sys.proc_net", site.ID, resp.Mode, "allow", "ok", &store.ActivityDetails{
		Summary:   fmt.Sprintf("Collected %d processes and %d ports (%d correlated PIDs)", resp.Summary.ProcessCount, resp.Summary.PortCount, resp.Summary.CorrelatedPIDCount),
		Params:    params,
		AuthScope: authScope,
		Result: map[string]any{
			"os":                   resp.OS,
			"process_count":        resp.Summary.ProcessCount,
			"port_count":           resp.Summary.PortCount,
			"listening_count":      resp.Summary.ListeningCount,
			"established_count":    resp.Summary.EstablishedCount,
			"correlated_pid_count": resp.Summary.CorrelatedPIDCount,
			"duration_ms":          resp.DurationMS,
			"backend":              resp.Backend,
			"truncated":            resp.Truncated,
		},
	})
	return resp, nil
}

func (s *Service) SendHTTPRequest(ctx context.Context, actor Actor, siteID string, req httprepeater.SendRequest) (*httprepeater.SendResponse, error) {
	targetURL := strings.TrimSpace(req.URL)
	norm, normErr := httprepeater.NormalizeRequest(req)
	params := map[string]any{
		"method":           strings.ToUpper(strings.TrimSpace(req.Method)),
		"url":              targetURL,
		"body_type":        strings.TrimSpace(req.BodyType),
		"timeout_ms":       req.TimeoutMS,
		"follow_redirects": req.FollowRedirects,
		"max_body_bytes":   req.MaxBodyBytes,
	}
	if req.InsecureTLS != nil {
		params["insecure_tls"] = *req.InsecureTLS
	}
	if normErr == nil {
		targetURL = norm.URL
		params["method"] = norm.Method
		params["url"] = targetURL
		params["header_count"] = len(norm.Headers)
		params["body_bytes"] = len(norm.Body)
		params["timeout_ms"] = norm.TimeoutMS
		params["insecure_tls"] = norm.InsecureTLS
		params["max_body_bytes"] = norm.MaxBodyBytes
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeHTTPRepeater, nil)
	if normErr != nil {
		s.logActivityWithDetails(ctx, actor, "net.http_repeater", siteID, targetURL, "deny", errorCodeOf(normErr), &store.ActivityDetails{
			Summary:    "HTTP repeater request rejected due to invalid input",
			Params:     params,
			TargetPath: targetURL,
			AuthScope:  authScope,
			Result:     errorResultDetails(normErr),
		})
		return nil, normErr
	}

	timeout := max(s.fileTimeout, time.Duration(norm.TimeoutMS)*time.Millisecond+6*time.Second)
	call, err := s.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "net.http_repeater", siteID, targetURL, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "HTTP repeater request denied or failed",
			Params:     params,
			TargetPath: targetURL,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	payload, entry, _, _, err := s.resolveBuiltinPluginArtifact(reqCtx, site, keys, pc, httprepeater.PluginID)
	if err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			pErr := &httprepeater.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("net.http_repeater plugin is not available for runtime %q", site.Runtime)}
			s.logActivityWithDetails(ctx, actor, "net.http_repeater", site.ID, targetURL, "deny", pErr.Code, &store.ActivityDetails{
				Summary:    "HTTP repeater unsupported on site runtime",
				Params:     params,
				TargetPath: targetURL,
				AuthScope:  authScope,
				Result:     errorResultDetails(pErr),
			})
			return nil, pErr
		}
		s.logActivityWithDetails(ctx, actor, "net.http_repeater", site.ID, targetURL, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "HTTP repeater failed to resolve plugin artifact",
			Params:     params,
			TargetPath: targetURL,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}

	cli := httprepeater.NewClient(pc, payload, entry)
	resp, err := cli.SendContext(reqCtx, req)
	if err != nil {
		if actor.Type == "mcp" {
			s.recordMCPHTTPRepeaterHistory(site.ID, req, &norm, nil, err)
		}
		s.logActivityWithDetails(ctx, actor, "net.http_repeater", site.ID, targetURL, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "HTTP repeater request failed",
			Params:     params,
			TargetPath: targetURL,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	if actor.Type == "mcp" {
		s.recordMCPHTTPRepeaterHistory(site.ID, req, &norm, resp, nil)
	}

	s.logActivityWithDetails(ctx, actor, "net.http_repeater", site.ID, targetURL, "allow", "ok", &store.ActivityDetails{
		Summary:    fmt.Sprintf("HTTP %s %s -> %d (%d bytes, %dms)", resp.Method, targetURL, resp.StatusCode, resp.BodySize, resp.DurationMS),
		Params:     params,
		TargetPath: targetURL,
		AuthScope:  authScope,
		Result: map[string]any{
			"status_code": resp.StatusCode,
			"body_size":   resp.BodySize,
			"duration_ms": resp.DurationMS,
			"backend":     resp.Backend,
			"truncated":   resp.Truncated,
			"is_binary":   resp.IsBinary,
		},
	})
	return resp, nil
}

func (s *Service) ListHTTPRepeaterHistory(ctx context.Context, siteID string, limit int) ([]store.HTTPRepeaterHistoryEntry, error) {
	return s.QueryHTTPRepeaterHistory(ctx, siteID, store.HTTPRepeaterHistoryQuery{
		Limit:        limit,
		ResponseMode: store.HTTPRepeaterHistoryResponseAll,
	})
}

func (s *Service) QueryHTTPRepeaterHistory(ctx context.Context, siteID string, q store.HTTPRepeaterHistoryQuery) ([]store.HTTPRepeaterHistoryEntry, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.store.QueryHTTPRepeaterHistory(ctx, siteID, q)
}

func (s *Service) AppendHTTPRepeaterHistory(ctx context.Context, siteID string, entry store.HTTPRepeaterHistoryEntry) (*store.HTTPRepeaterHistoryEntry, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	entry.SiteID = siteID
	if strings.TrimSpace(entry.ID) == "" {
		entry.ID = newID("hrep")
	}
	entry.Method = strings.ToUpper(strings.TrimSpace(entry.Method))
	entry.URL = strings.TrimSpace(entry.URL)
	if entry.Method == "" || entry.URL == "" {
		return nil, fmt.Errorf("%w: method and url are required", ErrInvalidInput)
	}
	if !json.Valid(entry.Draft) {
		return nil, fmt.Errorf("%w: draft must be valid JSON", ErrInvalidInput)
	}
	if err := validateOptionalJSONField(entry.Response, "response"); err != nil {
		return nil, err
	}
	return s.store.AppendHTTPRepeaterHistory(ctx, entry, store.DefaultHTTPRepeaterHistoryLimit)
}
