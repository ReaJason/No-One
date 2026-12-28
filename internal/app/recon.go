package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"noone/internal/assets"
	"noone/internal/opsec"
	"noone/internal/recon"
	"noone/internal/store"
)

func reconCallTimeout(base time.Duration, budgetMS int) time.Duration {
	return max(base, time.Duration(budgetMS)*time.Millisecond+6*time.Second)
}

func logReconRejected(ctx context.Context, s *Service, actor Actor, siteID, opID, target string, params map[string]any, authScope *store.ActivityAuthScope, err error) {
	s.logActivityWithDetails(ctx, actor, opID, siteID, target, "deny", errorCodeOf(err), &store.ActivityDetails{
		Summary:    "Recon operation rejected due to invalid input",
		Params:     params,
		TargetPath: target,
		AuthScope:  authScope,
		Result:     errorResultDetails(err),
	})
}

func invokeReconOperation[T any](
	ctx context.Context,
	s *Service,
	actor Actor,
	siteID, opID, target string,
	params map[string]any,
	timeout time.Duration,
	invoke func(context.Context, *recon.Client) (*T, error),
	summarize func(*T) (string, map[string]any),
) (*T, error) {
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopePortScan, nil)
	fail := func(decision, summary string, err error) {
		s.logActivityWithDetails(ctx, actor, opID, siteID, target, decision, errorCodeOf(err), &store.ActivityDetails{
			Summary:    summary,
			Params:     params,
			TargetPath: target,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
	}
	call, err := s.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		fail("deny", "Recon operation denied or failed", err)
		return nil, err
	}
	defer call.cancel()
	payload, entry, _, _, err := s.resolveBuiltinPluginArtifact(call.ctx, call.site, call.keys, call.sess, recon.PluginID)
	if err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			rErr := &recon.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("net.recon plugin is not available for runtime %q", call.site.Runtime)}
			fail("deny", "Recon operation unsupported on site runtime", rErr)
			return nil, rErr
		}
		fail("allow", "Recon operation failed to resolve plugin artifact", err)
		return nil, err
	}
	cli := recon.NewClient(call.sess, payload, entry)
	out, err := invoke(call.ctx, cli)
	if err != nil {
		fail("allow", "Recon operation failed", err)
		return nil, err
	}
	summary, result := summarize(out)
	s.logActivityWithDetails(ctx, actor, opID, call.site.ID, target, "allow", "ok", &store.ActivityDetails{
		Summary:    summary,
		Params:     params,
		TargetPath: target,
		AuthScope:  authScope,
		Result:     result,
	})
	return out, nil
}

func (s *Service) ReconDNSBulk(ctx context.Context, actor Actor, siteID string, req recon.DNSBulkRequest) (*recon.DNSBulkResult, error) {
	norm, err := recon.NormalizeDNSBulk(req)
	if err != nil {
		params := map[string]any{"record_type": req.RecordType, "resolver_mode": req.ResolverMode, "server": req.Server, "server_port": req.ServerPort, "timeout_ms": req.TimeoutMS, "concurrency": req.Concurrency}
		authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopePortScan, nil)
		logReconRejected(ctx, s, actor, siteID, opsec.OperationDNSBulk, "", params, authScope, err)
		return nil, err
	}
	params := map[string]any{
		"names":         norm.Names,
		"name_count":    len(norm.Names),
		"record_type":   norm.RecordType,
		"resolver_mode": norm.ResolverMode,
		"server":        norm.Server,
		"server_port":   norm.ServerPort,
		"timeout_ms":    norm.TimeoutMS,
		"concurrency":   norm.Concurrency,
	}
	target := norm.Names[0]
	batches := (len(norm.Names) + norm.Concurrency - 1) / norm.Concurrency
	budget := min(norm.TimeoutMS*batches+3000, 30000)
	return invokeReconOperation(ctx, s, actor, siteID, opsec.OperationDNSBulk, target, params, reconCallTimeout(s.fileTimeout, budget), func(callCtx context.Context, cli *recon.Client) (*recon.DNSBulkResult, error) {
		return cli.DNSBulk(callCtx, req)
	}, func(out *recon.DNSBulkResult) (string, map[string]any) {
		via := out.Server
		if out.ResolverMode == recon.ResolverModeSystem || via == "" {
			via = "system resolver"
		}
		return fmt.Sprintf("Resolved %d of %d %s names via %s", out.Resolved, out.Total, out.RecordType, via), map[string]any{
			"record_type":   out.RecordType,
			"resolver_mode": out.ResolverMode,
			"server":        out.Server,
			"server_port":   out.ServerPort,
			"total":         out.Total,
			"resolved":      out.Resolved,
			"failed":        out.Failed,
			"duration_ms":   out.DurationMS,
			"backend":       out.Backend,
		}
	})
}

func (s *Service) ReconDNSQuery(ctx context.Context, actor Actor, siteID string, req recon.DNSQueryRequest) (*recon.DNSQueryResult, error) {
	norm, err := recon.NormalizeDNSQuery(req)
	if err != nil {
		params := map[string]any{"name": req.Name, "record_type": req.RecordType, "resolver_mode": req.ResolverMode, "server": req.Server, "server_port": req.ServerPort, "timeout_ms": req.TimeoutMS}
		authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopePortScan, nil)
		logReconRejected(ctx, s, actor, siteID, opsec.OperationDNSQuery, req.Name, params, authScope, err)
		return nil, err
	}
	params := map[string]any{
		"name":          norm.Name,
		"record_type":   norm.RecordType,
		"resolver_mode": norm.ResolverMode,
		"server":        norm.Server,
		"server_port":   norm.ServerPort,
		"timeout_ms":    norm.TimeoutMS,
	}
	return invokeReconOperation(ctx, s, actor, siteID, opsec.OperationDNSQuery, norm.Name, params, reconCallTimeout(s.fileTimeout, norm.TimeoutMS+2000), func(callCtx context.Context, cli *recon.Client) (*recon.DNSQueryResult, error) {
		return cli.DNSQuery(callCtx, req)
	}, func(out *recon.DNSQueryResult) (string, map[string]any) {
		return fmt.Sprintf("Queried %s %s (%s, %d answers)", out.Query, out.RecordType, out.Status, len(out.Answers)), map[string]any{
			"record_type":   out.RecordType,
			"resolver_mode": out.ResolverMode,
			"method":        out.Method,
			"server":        out.Server,
			"server_port":   out.ServerPort,
			"status":        out.Status,
			"rcode":         out.RCode,
			"rcode_name":    out.RCodeName,
			"answer_count":  len(out.Answers),
			"address_count": out.AddressCount,
			"truncated":     out.Truncated,
			"duration_ms":   out.DurationMS,
			"backend":       out.Backend,
		}
	})
}

func (s *Service) ReconUDPProbe(ctx context.Context, actor Actor, siteID string, req recon.UDPProbeRequest) (*recon.UDPProbeResult, error) {
	norm, err := recon.NormalizeUDPProbe(req)
	if err != nil {
		params := map[string]any{"host": req.Host, "port": req.Port, "payload_hex": req.PayloadHex, "expect_response": req.ExpectResponse, "timeout_ms": req.TimeoutMS, "max_bytes": req.MaxBytes}
		authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopePortScan, nil)
		logReconRejected(ctx, s, actor, siteID, opsec.OperationUDPProbe, req.Host, params, authScope, err)
		return nil, err
	}
	params := map[string]any{
		"host":            norm.Host,
		"port":            norm.Port,
		"payload_hex":     norm.PayloadHex,
		"payload_len":     len(norm.Payload),
		"expect_response": norm.ExpectResponse,
		"timeout_ms":      norm.TimeoutMS,
		"max_bytes":       norm.MaxBytes,
	}
	return invokeReconOperation(ctx, s, actor, siteID, opsec.OperationUDPProbe, norm.Host, params, reconCallTimeout(s.fileTimeout, norm.TimeoutMS+1000), func(callCtx context.Context, cli *recon.Client) (*recon.UDPProbeResult, error) {
		return cli.UDPProbe(callCtx, req)
	}, func(out *recon.UDPProbeResult) (string, map[string]any) {
		return fmt.Sprintf("UDP probe %s:%d %s", out.Host, out.Port, out.Status), map[string]any{
			"host":              out.Host,
			"port":              out.Port,
			"status":            out.Status,
			"expect_response":   out.ExpectResponse,
			"response_received": out.ResponseReceived,
			"service":           out.Service,
			"source":            out.Source,
			"sent_bytes":        out.SentBytes,
			"response_bytes":    out.ResponseBytes,
			"duration_ms":       out.DurationMS,
			"backend":           out.Backend,
		}
	})
}

func (s *Service) ReconTCPProbe(ctx context.Context, actor Actor, siteID string, req recon.TCPProbeRequest) (*recon.TCPProbeResult, error) {
	norm, err := recon.NormalizeTCPProbe(req)
	if err != nil {
		readResponse := true
		if req.ReadResponse != nil {
			readResponse = *req.ReadResponse
		}
		params := map[string]any{"host": req.Host, "port": req.Port, "payload_hex": req.PayloadHex, "read_response": readResponse, "timeout_ms": req.TimeoutMS, "max_bytes": req.MaxBytes}
		authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopePortScan, nil)
		logReconRejected(ctx, s, actor, siteID, opsec.OperationTCPProbe, req.Host, params, authScope, err)
		return nil, err
	}
	params := map[string]any{
		"host":          norm.Host,
		"port":          norm.Port,
		"payload_hex":   norm.PayloadHex,
		"payload_len":   len(norm.Payload),
		"read_response": norm.ReadResponse,
		"timeout_ms":    norm.TimeoutMS,
		"max_bytes":     norm.MaxBytes,
	}
	return invokeReconOperation(ctx, s, actor, siteID, opsec.OperationTCPProbe, norm.Host, params, reconCallTimeout(s.fileTimeout, norm.TimeoutMS+1500), func(callCtx context.Context, cli *recon.Client) (*recon.TCPProbeResult, error) {
		return cli.TCPProbe(callCtx, req)
	}, func(out *recon.TCPProbeResult) (string, map[string]any) {
		return fmt.Sprintf("TCP probe %s:%d %s", out.Host, out.Port, out.Status), map[string]any{
			"host":               out.Host,
			"port":               out.Port,
			"status":             out.Status,
			"reachable":          out.Reachable,
			"connected":          out.Connected,
			"latency_ms":         out.LatencyMS,
			"local_address":      out.LocalAddress,
			"sent_bytes":         out.SentBytes,
			"read_response":      out.ReadResponse,
			"response_bytes":     out.ResponseBytes,
			"response_truncated": out.ResponseTruncated,
			"duration_ms":        out.DurationMS,
			"backend":            out.Backend,
		}
	})
}

func (s *Service) ReconICMPProbe(ctx context.Context, actor Actor, siteID string, req recon.ICMPProbeRequest) (*recon.ICMPProbeResult, error) {
	norm, err := recon.NormalizeICMPProbe(req)
	if err != nil {
		params := map[string]any{"host": req.Host, "timeout_ms": req.TimeoutMS}
		authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopePortScan, nil)
		logReconRejected(ctx, s, actor, siteID, opsec.OperationICMPProbe, req.Host, params, authScope, err)
		return nil, err
	}
	params := map[string]any{"host": norm.Host, "timeout_ms": norm.TimeoutMS}
	return invokeReconOperation(ctx, s, actor, siteID, opsec.OperationICMPProbe, norm.Host, params, reconCallTimeout(s.fileTimeout, norm.TimeoutMS+3000), func(callCtx context.Context, cli *recon.Client) (*recon.ICMPProbeResult, error) {
		return cli.ICMPProbe(callCtx, req)
	}, func(out *recon.ICMPProbeResult) (string, map[string]any) {
		return fmt.Sprintf("ICMP probe %s %s", out.Host, out.Status), map[string]any{
			"host":             out.Host,
			"status":           out.Status,
			"reachable":        out.Reachable,
			"method":           out.Method,
			"output_truncated": out.OutputTruncated,
			"latency_ms":       out.LatencyMS,
			"duration_ms":      out.DurationMS,
			"backend":          out.Backend,
		}
	})
}

func (s *Service) ReconSMBProbe(ctx context.Context, actor Actor, siteID string, req recon.HostPortRequest) (*recon.SMBProbeResult, error) {
	norm, err := recon.NormalizeSMBProbe(req)
	if err != nil {
		params := map[string]any{"host": req.Host, "port": req.Port, "timeout_ms": req.TimeoutMS}
		authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopePortScan, nil)
		logReconRejected(ctx, s, actor, siteID, opsec.OperationSMBProbe, req.Host, params, authScope, err)
		return nil, err
	}
	params := map[string]any{"host": norm.Host, "port": norm.Port, "timeout_ms": norm.TimeoutMS}
	return invokeReconOperation(ctx, s, actor, siteID, opsec.OperationSMBProbe, norm.Host, params, reconCallTimeout(s.fileTimeout, norm.TimeoutMS+1000), func(callCtx context.Context, cli *recon.Client) (*recon.SMBProbeResult, error) {
		return cli.SMBProbe(callCtx, req)
	}, func(out *recon.SMBProbeResult) (string, map[string]any) {
		return fmt.Sprintf("SMB probe %s:%d %s (%s)", out.Host, out.Port, out.Status, out.SMBVersion), map[string]any{
			"host":             out.Host,
			"port":             out.Port,
			"status":           out.Status,
			"smb_version":      out.SMBVersion,
			"dialect":          out.Dialect,
			"smb_status_hex":   out.SMBStatusHex,
			"signing_required": out.SigningRequired,
			"signing_enabled":  out.SigningEnabled,
			"duration_ms":      out.DurationMS,
			"backend":          out.Backend,
		}
	})
}

func (s *Service) ReconNetBIOSProbe(ctx context.Context, actor Actor, siteID string, req recon.HostPortRequest) (*recon.NetBIOSProbeResult, error) {
	norm, err := recon.NormalizeNetBIOSProbe(req)
	if err != nil {
		params := map[string]any{"host": req.Host, "port": req.Port, "timeout_ms": req.TimeoutMS}
		authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopePortScan, nil)
		logReconRejected(ctx, s, actor, siteID, opsec.OperationNetBIOSProbe, req.Host, params, authScope, err)
		return nil, err
	}
	params := map[string]any{"host": norm.Host, "port": norm.Port, "timeout_ms": norm.TimeoutMS}
	return invokeReconOperation(ctx, s, actor, siteID, opsec.OperationNetBIOSProbe, norm.Host, params, reconCallTimeout(s.fileTimeout, norm.TimeoutMS+1000), func(callCtx context.Context, cli *recon.Client) (*recon.NetBIOSProbeResult, error) {
		return cli.NetBIOSProbe(callCtx, req)
	}, func(out *recon.NetBIOSProbeResult) (string, map[string]any) {
		return fmt.Sprintf("NetBIOS probe %s:%d %s (%d names)", out.Host, out.Port, out.Status, out.NameCount), map[string]any{
			"host":         out.Host,
			"port":         out.Port,
			"status":       out.Status,
			"netbios_name": out.NetBIOSName,
			"workgroup":    out.Workgroup,
			"name_count":   out.NameCount,
			"mac_address":  out.MACAddress,
			"duration_ms":  out.DurationMS,
			"backend":      out.Backend,
		}
	})
}

func (s *Service) ReconOXIDProbe(ctx context.Context, actor Actor, siteID string, req recon.HostPortRequest) (*recon.OXIDProbeResult, error) {
	norm, err := recon.NormalizeOXIDProbe(req)
	if err != nil {
		params := map[string]any{"host": req.Host, "port": req.Port, "timeout_ms": req.TimeoutMS}
		authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopePortScan, nil)
		logReconRejected(ctx, s, actor, siteID, opsec.OperationOXIDProbe, req.Host, params, authScope, err)
		return nil, err
	}
	params := map[string]any{"host": norm.Host, "port": norm.Port, "timeout_ms": norm.TimeoutMS}
	return invokeReconOperation(ctx, s, actor, siteID, opsec.OperationOXIDProbe, norm.Host, params, reconCallTimeout(s.fileTimeout, norm.TimeoutMS+1000), func(callCtx context.Context, cli *recon.Client) (*recon.OXIDProbeResult, error) {
		return cli.OXIDProbe(callCtx, req)
	}, func(out *recon.OXIDProbeResult) (string, map[string]any) {
		return fmt.Sprintf("OXID probe %s:%d %s", out.Host, out.Port, out.Status), map[string]any{
			"host":           out.Host,
			"port":           out.Port,
			"status":         out.Status,
			"endpoint":       out.Endpoint,
			"interface_uuid": out.InterfaceUUID,
			"server_alive":   out.ServerAlive,
			"binding_count":  len(out.Bindings),
			"duration_ms":    out.DurationMS,
			"backend":        out.Backend,
		}
	})
}

func (s *Service) ReconMS17Probe(ctx context.Context, actor Actor, siteID string, req recon.HostPortRequest) (*recon.MS17ProbeResult, error) {
	norm, err := recon.NormalizeMS17Probe(req)
	if err != nil {
		params := map[string]any{"host": req.Host, "port": req.Port, "timeout_ms": req.TimeoutMS}
		authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopePortScan, nil)
		logReconRejected(ctx, s, actor, siteID, opsec.OperationMS17Probe, req.Host, params, authScope, err)
		return nil, err
	}
	params := map[string]any{"host": norm.Host, "port": norm.Port, "timeout_ms": norm.TimeoutMS}
	return invokeReconOperation(ctx, s, actor, siteID, opsec.OperationMS17Probe, norm.Host, params, reconCallTimeout(s.fileTimeout, norm.TimeoutMS+1500), func(callCtx context.Context, cli *recon.Client) (*recon.MS17ProbeResult, error) {
		return cli.MS17Probe(callCtx, req)
	}, func(out *recon.MS17ProbeResult) (string, map[string]any) {
		summary := fmt.Sprintf("MS17 probe %s:%d %s", out.Host, out.Port, out.Status)
		res := map[string]any{
			"host":            out.Host,
			"port":            out.Port,
			"status":          out.Status,
			"access_denied":   out.AccessDenied,
			"nt_status_hex":   out.NTStatusHex,
			"smb1_negotiated": out.Smb1Negotiated,
			"pipe_probe_sent": out.PipeProbeSent,
			"duration_ms":     out.DurationMS,
			"backend":         out.Backend,
		}
		if out.Vulnerable != nil {
			summary = fmt.Sprintf("MS17 probe %s:%d %s (vulnerable=%t)", out.Host, out.Port, out.Status, *out.Vulnerable)
			res["vulnerable"] = *out.Vulnerable
		}
		return summary, res
	})
}
