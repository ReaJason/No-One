package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"noone/internal/assets"
	"noone/internal/linuxaudit"
	"noone/internal/store"
)

func (s *Service) RunLinuxPrivAudit(ctx context.Context, actor Actor, siteID string, req linuxaudit.AuditRequest) (*linuxaudit.AuditReport, error) {
	actName := "linux.priv_audit"
	if actor.Type == "mcp" {
		actName = "mcp.linux_priv_audit"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopePrivRead, nil)
	norm, err := linuxaudit.NormalizeAuditRequest(req)
	params := map[string]any{
		"action": strings.TrimSpace(req.Action),
		"checks": append([]string(nil), req.Checks...),
	}
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, norm.Action, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Linux privilege audit rejected due to invalid input",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	params["action"] = norm.Action
	params["timeout_ms"] = norm.TimeoutMS

	timeout := max(s.fileTimeout, time.Duration(norm.TimeoutMS)*time.Millisecond+6*time.Second)
	call, err := s.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, norm.Action, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Linux privilege audit denied or failed",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	if !strings.EqualFold(site.Runtime, "java") {
		uerr := &linuxaudit.Error{
			Code:    "unsupported_runtime",
			Message: fmt.Sprintf("linux.priv_audit plugin requires a Java site (got %q)", site.Runtime),
		}
		s.logActivityWithDetails(ctx, actor, actName, site.ID, norm.Action, "deny", uerr.Code, &store.ActivityDetails{
			Summary:   "Linux privilege audit unsupported on non-Java runtime",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(uerr),
		})
		return nil, uerr
	}

	target, err := s.resolveSiteTargetProfile(reqCtx, site, pc)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, site.ID, norm.Action, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Linux privilege audit failed to resolve target profile",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	if target.OSFamily != "" && target.OSFamily != assets.OSLinux {
		uerr := &linuxaudit.Error{
			Code:    "unsupported_platform",
			Message: fmt.Sprintf("linux.priv_audit plugin requires a Linux target (detected %q)", target.OSFamily),
		}
		s.logActivityWithDetails(ctx, actor, actName, site.ID, norm.Action, "deny", uerr.Code, &store.ActivityDetails{
			Summary:   "Linux privilege audit rejected on non-Linux target",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(uerr),
		})
		return nil, uerr
	}
	if target.OSFamily == "" {
		target.OSFamily = assets.OSLinux
	}

	payload, entry, _, _, err := s.resolveBuiltinPluginArtifact(reqCtx, site, keys, pc, linuxaudit.PluginID)
	if err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			err = &linuxaudit.Error{
				Code:    "unsupported_platform",
				Message: fmt.Sprintf("linux.priv_audit plugin is not supported for %s/%s", site.Runtime, target.OSFamily),
			}
		}
		s.logActivityWithDetails(ctx, actor, actName, site.ID, norm.Action, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Linux privilege audit failed to resolve plugin artifact",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}

	cli := linuxaudit.NewClient(pc, payload, entry)
	report, err := cli.Audit(reqCtx, norm)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, site.ID, norm.Action, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Linux privilege audit failed",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}

	summaryBytes, _ := json.Marshal(report.Summary)
	findingsBytes, _ := json.Marshal(report.Findings)
	reportBytes, _ := json.Marshal(report)
	_, _ = s.store.AppendLinuxPrivAuditHistory(context.Background(), store.LinuxPrivAuditHistoryEntry{
		ID:         newID("laudit"),
		SiteID:     site.ID,
		Action:     norm.Action,
		CreatedAt:  nowRFC3339(),
		DurationMS: report.DurationMS,
		Summary:    summaryBytes,
		Findings:   findingsBytes,
		Report:     reportBytes,
		RawJSON:    string(reportBytes),
	}, store.DefaultLinuxAuditHistoryLimit)

	s.logActivityWithDetails(ctx, actor, actName, site.ID, norm.Action, "allow", "ok", &store.ActivityDetails{
		Summary:   fmt.Sprintf("Completed Linux privilege audit (%s, %d findings)", report.Summary.OverallRisk, report.Summary.FindingCount),
		Params:    params,
		AuthScope: authScope,
		Result: map[string]any{
			"overall_risk":  report.Summary.OverallRisk,
			"risk_score":    report.Summary.RiskScore,
			"finding_count": report.Summary.FindingCount,
			"duration_ms":   report.DurationMS,
		},
	})
	return report, nil
}

func (s *Service) ListLinuxPrivAuditHistory(ctx context.Context, siteID string, limit int) ([]store.LinuxPrivAuditHistoryEntry, error) {
	if _, err := s.store.GetSite(ctx, strings.TrimSpace(siteID)); err != nil {
		return nil, err
	}
	return s.store.ListLinuxPrivAuditHistory(ctx, siteID, limit)
}
