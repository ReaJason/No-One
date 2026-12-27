package files

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/assets"
	"noone/internal/cmdexec"
	"noone/internal/diag"
	"noone/internal/privilege"
	"noone/internal/store"
)

func (s *Service) buildCmdExecParams(req cmdexec.ExecRequest, reqCwd string) map[string]any {
	params := map[string]any{
		"cmd_summary": s.host.SummarizeText(req.Cmd, 200),
		"shell":       strings.TrimSpace(req.Shell),
		"identity":    req.Identity,
		"timeout_ms":  req.TimeoutMS,
	}
	if shellPath := strings.TrimSpace(req.ShellPath); shellPath != "" {
		params["shell_path"] = shellPath
	}
	if template := strings.TrimSpace(req.CommandTemplate); template != "" {
		params["command_template"] = s.host.SummarizeText(template, 200)
	}
	if enc := strings.TrimSpace(req.Encoding); enc != "" {
		params["encoding"] = enc
	}
	if backend := strings.TrimSpace(req.Backend); backend != "" {
		params["backend"] = backend
	}
	if reqCwd != "" {
		params["cwd"] = reqCwd
	}
	return params
}

func (s *Service) preflightCmdExec(ctx context.Context, actor hostdeps.Actor, siteID, reqCwd string, req cmdexec.ExecRequest, params map[string]any, authScope *store.ActivityAuthScope) error {
	if err := cmdexec.ValidateCommandCustomization(req); err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "cmd.exec", siteID, reqCwd, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "Command execution rejected due to invalid shell or command template",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   true,
		})
		return err
	}
	if req.EnforceOpsec {
		enabled, opsecErr := s.host.Store().GetOpsecEnabled(ctx)
		if opsecErr != nil {
			// Match the HTTP middleware fail-safe: unknown state counts as on.
			enabled = true
		}
		if enabled {
			blockedErr := &cmdexec.Error{
				Code:    cmdexec.CodeOpsecBlocked,
				Message: "OPSEC mode blocked command execution; disable OPSEC in the warning or while creating the shell connection to continue",
			}
			s.host.LogActivityWithDetails(ctx, actor, "cmd.exec", siteID, reqCwd, "deny", blockedErr.Code, &store.ActivityDetails{
				Summary:    "Command execution blocked by OPSEC mode",
				Params:     params,
				TargetPath: reqCwd,
				AuthScope:  authScope,
				Result:     s.host.ErrorResultDetails(blockedErr),
				HighRisk:   true,
			})
			return blockedErr
		}
	}
	return nil
}

func (s *Service) logCmdExecArtifactErr(ctx context.Context, actor hostdeps.Actor, site *store.Site, reqCwd string, params map[string]any, authScope *store.ActivityAuthScope, err error) error {
	if errors.Is(err, assets.ErrUnsupportedRuntime) {
		cErr := &cmdexec.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("cmd.exec plugin is not available for runtime %q", site.Runtime)}
		s.host.LogActivityWithDetails(ctx, actor, "cmd.exec", site.ID, reqCwd, "deny", cErr.Code, &store.ActivityDetails{
			Summary:    "Command execution unsupported on site runtime",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(cErr),
			HighRisk:   true,
		})
		return cErr
	}
	s.host.LogActivityWithDetails(ctx, actor, "cmd.exec", site.ID, reqCwd, "allow", s.host.ErrorCodeOf(err), &store.ActivityDetails{
		Summary:    "Command execution failed to resolve plugin artifact",
		Params:     params,
		TargetPath: reqCwd,
		AuthScope:  authScope,
		Result:     s.host.ErrorResultDetails(err),
		HighRisk:   true,
	})
	return err
}

func (s *Service) ExecCommand(ctx context.Context, actor hostdeps.Actor, siteID string, req cmdexec.ExecRequest) (*cmdexec.ExecResponse, error) {
	identity, identityErr := privilege.NormalizeIdentity(strings.TrimSpace(req.Identity))
	if identityErr != nil {
		return nil, fmt.Errorf("%w: %s", hostdeps.ErrInvalidInput, identityErr.Error())
	}
	req.Identity = identity
	reqCwd := hostdeps.SanitizePath(req.Cwd)
	reqScope := "admin:cmd_exec"
	if actor.Type == "mcp" {
		reqScope = hostdeps.ScopeCmdExec
	}
	authScope := s.host.BuildActivityAuthScope(ctx, actor, siteID, reqScope, nil)
	params := s.buildCmdExecParams(req, reqCwd)

	if err := s.preflightCmdExec(ctx, actor, siteID, reqCwd, req, params, authScope); err != nil {
		return nil, err
	}

	timeout := s.host.FileTimeout()
	if req.TimeoutMS > 0 {
		reqDur := time.Duration(req.TimeoutMS)*time.Millisecond + 6*time.Second
		if reqDur > timeout {
			timeout = reqDur
		}
	}
	call, err := s.host.NewRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "cmd.exec", siteID, reqCwd, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "Command execution denied or failed",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer call.Cancel()
	reqCtx, site, keys, pc := call.Ctx, call.Site, call.Keys, call.Sess

	if _, berr := assets.ResolveBaselinePluginArtifact(cmdexec.PluginID, site.Runtime); berr != nil {
		return nil, s.logCmdExecArtifactErr(ctx, actor, site, reqCwd, params, authScope, berr)
	}
	if strings.TrimSpace(req.Cmd) == "" {
		cErr := &cmdexec.Error{Code: "invalid_command", Message: "command is required"}
		s.host.LogActivityWithDetails(ctx, actor, "cmd.exec", site.ID, reqCwd, "allow", cErr.Code, &store.ActivityDetails{
			Summary:    "Command execution failed",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(cErr),
			HighRisk:   true,
		})
		return nil, cErr
	}
	normalizedEncoding, encErr := cmdexec.NormalizeEncoding(req.Encoding)
	if encErr != nil {
		s.host.LogActivityWithDetails(ctx, actor, "cmd.exec", site.ID, reqCwd, "allow", s.host.ErrorCodeOf(encErr), &store.ActivityDetails{
			Summary:    "Command execution failed",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(encErr),
			HighRisk:   true,
		})
		return nil, encErr
	}
	req.Encoding = normalizedEncoding
	if req.Encoding == cmdexec.EncodingAuto && req.HintCharset == "" {
		req.HintCharset = s.latestSiteCharset(reqCtx, site.ID)
	}
	cmdSession, cmdMeta, bindErr := s.host.Privileges().BindCommandSession(reqCtx, site.ID, req.Identity, pc)
	if bindErr != nil {
		failedMeta := &privilege.CommandMeta{RequestedIdentity: req.Identity}
		s.recordCmdExecHistory(site.ID, req, reqCwd, nil, failedMeta, bindErr)
		s.host.LogActivityWithDetails(ctx, actor, "cmd.exec", site.ID, reqCwd, "allow", s.host.ErrorCodeOf(bindErr), &store.ActivityDetails{
			Summary:    "Command execution privilege binding failed",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result: map[string]any{
				"requested_identity": req.Identity,
				"effective_identity": "",
				"elevated":           false,
				"error_code":         s.host.ErrorCodeOf(bindErr),
				"error_message":      bindErr.Error(),
			},
			HighRisk: true,
		})
		return nil, bindErr
	}
	payload, entry, _, _, err := s.host.ResolveBuiltinPluginArtifact(reqCtx, site, keys, pc, cmdexec.PluginID)
	if err != nil {
		return nil, s.logCmdExecArtifactErr(ctx, actor, site, reqCwd, params, authScope, err)
	}
	cli := cmdexec.NewClient(cmdSession, payload, entry)
	resp, err := cli.ExecContext(reqCtx, req)
	if err != nil {
		s.recordCmdExecHistory(site.ID, req, reqCwd, nil, cmdMeta, err)
		s.host.LogActivityWithDetails(ctx, actor, "cmd.exec", site.ID, reqCwd, "allow", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "Command execution failed",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result: map[string]any{
				"requested_identity": cmdMeta.RequestedIdentity,
				"effective_identity": cmdMeta.EffectiveIdentity,
				"elevated":           cmdMeta.Elevated,
				"scope":              cmdMeta.Scope,
				"executor_kind":      cmdMeta.ExecutorKind,
				"error_code":         s.host.ErrorCodeOf(err),
				"error_message":      err.Error(),
			},
			HighRisk: true,
		})
		return nil, err
	}
	resp.Privilege = commandPrivilegeInfo(cmdMeta)
	s.recordCmdExecHistory(site.ID, req, reqCwd, resp, cmdMeta, nil)
	resCode := "ok"
	if resp.TimedOut {
		resCode = "exec_timeout"
	} else if resp.ExitCode != 0 {
		resCode = fmt.Sprintf("exit_%d", resp.ExitCode)
	}
	resolvedCwd := hostdeps.SanitizePath(resp.Cwd)
	s.host.LogActivityWithDetails(ctx, actor, "cmd.exec", site.ID, resolvedCwd, "allow", resCode, &store.ActivityDetails{
		Summary:    "Executed remote command",
		Params:     params,
		TargetPath: resolvedCwd,
		AuthScope:  authScope,
		Result: map[string]any{
			"exit_code":          resp.ExitCode,
			"duration_ms":        resp.DurationMS,
			"backend":            resp.Backend,
			"encoding":           resp.Encoding,
			"cwd":                resolvedCwd,
			"timed_out":          resp.TimedOut,
			"truncated":          resp.Truncated,
			"stdout_bytes":       len(resp.Stdout),
			"stderr_bytes":       len(resp.Stderr),
			"requested_identity": cmdMeta.RequestedIdentity,
			"effective_identity": cmdMeta.EffectiveIdentity,
			"elevated":           cmdMeta.Elevated,
			"scope":              cmdMeta.Scope,
			"executor_kind":      cmdMeta.ExecutorKind,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) recordCmdExecHistory(siteID string, req cmdexec.ExecRequest, reqCwd string, resp *cmdexec.ExecResponse, meta *privilege.CommandMeta, execErr error) {
	if siteID == "" || strings.TrimSpace(req.Cmd) == "" {
		return
	}
	shell := strings.TrimSpace(req.Shell)
	if shell == "" {
		shell = "auto"
	}
	entry := store.CmdExecHistoryEntry{
		ID:        hostdeps.NewID("cmdh"),
		SiteID:    siteID,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Cmd:       strings.TrimSpace(req.Cmd),
		CwdBefore: reqCwd,
		Shell:     shell,
		Encoding:  req.Encoding,
		Privilege: commandPrivilegeJSON(meta),
	}
	if resp != nil {
		exitCode := resp.ExitCode
		dur := resp.DurationMS
		resolvedCwd := hostdeps.SanitizePath(resp.Cwd)
		if entry.CwdBefore == "" {
			entry.CwdBefore = resolvedCwd
		}
		entry.CwdAfter = resolvedCwd
		entry.Encoding = resp.Encoding
		entry.ExitCode = &exitCode
		entry.Stdout = resp.Stdout
		entry.Stderr = resp.Stderr
		entry.Backend = resp.Backend
		entry.DurationMS = &dur
		entry.Truncated = resp.Truncated
		entry.TimedOut = resp.TimedOut
	} else if execErr != nil {
		entry.ErrorMessage = execErr.Error()
	}
	if _, err := s.host.Store().AppendCmdExecHistory(context.Background(), entry, store.DefaultCmdExecHistoryLimit); err != nil {
		log.Printf("recordCmdExecHistory: persist history for site %s: %v", siteID, err)
	}
}

func commandPrivilegeInfo(meta *privilege.CommandMeta) *cmdexec.PrivilegeInfo {
	if meta == nil {
		return nil
	}
	return meta.AsResponse()
}

func commandPrivilegeJSON(meta *privilege.CommandMeta) json.RawMessage {
	if meta == nil {
		return nil
	}
	raw, err := json.Marshal(meta.AsResponse())
	if err != nil {
		return nil
	}
	return raw
}

func (s *Service) ListCmdExecHistory(ctx context.Context, siteID string, limit int) ([]store.CmdExecHistoryEntry, error) {
	if _, err := s.host.Store().GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.host.Store().ListCmdExecHistory(ctx, siteID, limit)
}

func (s *Service) latestSiteCharset(ctx context.Context, siteID string) string {
	if siteID == "" || ctx.Err() != nil {
		return ""
	}
	snapRecord, err := s.host.Store().GetLatestSnapshot(ctx, siteID)
	if err != nil || snapRecord == nil || snapRecord.BodyJSON == "" {
		return ""
	}
	var snap diag.SysInfoSnapshot
	if err := json.Unmarshal([]byte(snapRecord.BodyJSON), &snap); err != nil {
		return ""
	}
	if snap.Runtime.Charset == nil {
		return ""
	}
	return strings.TrimSpace(*snap.Runtime.Charset)
}
