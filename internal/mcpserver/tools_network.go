package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/dbmanager"
	"noone/internal/desktopscreenshot"
	"noone/internal/fsmanager"
	"noone/internal/httpdownload"
	"noone/internal/httprepeater"
	"noone/internal/opsec"
	"noone/internal/portscan"
	"noone/internal/procnet"
	"noone/internal/recon"
	"noone/internal/store"
)

type upgradeTransportArgs struct {
	SiteID    string `json:"site_id" jsonschema:"Target site ID"`
	Preferred string `json:"preferred,omitempty" jsonschema:"Preferred stream transport: auto, websocket, grpc_stream, or http_duplex"`
}

type tunnelProxyManageArgs struct {
	Action               string `json:"action" jsonschema:"Management action: list, create, update, start, stop, or delete"`
	ID                   string `json:"id,omitempty" jsonschema:"Tunnel proxy ID (required for update, start, stop, and delete)"`
	Name                 string `json:"name,omitempty" jsonschema:"Listener display name (required for create; defaults to existing name on update)"`
	OutletSiteID         string `json:"outlet_site_id,omitempty" jsonschema:"Target outlet site ID forwarding outbound streams (required for create; optional on update)"`
	ListenHost           string `json:"listen_host,omitempty" jsonschema:"Local bind IP: 127.0.0.1 (default), ::1, or an allowlisted container bridge IP"`
	ListenPort           *int   `json:"listen_port,omitempty" jsonschema:"Local TCP port (0-65535; default 0 for OS-assigned ephemeral port on create)"`
	AutoStart            *bool  `json:"auto_start,omitempty" jsonschema:"Start listener immediately and auto-start on workspace launch (default true on create)"`
	ConnectTimeoutMS     int    `json:"connect_timeout_ms,omitempty" jsonschema:"Per-stream outbound dial timeout in milliseconds (1000-120000)"`
	IdleTimeoutMS        int    `json:"idle_timeout_ms,omitempty" jsonschema:"Per-stream idle timeout in milliseconds (10000-3600000)"`
	MaxConcurrentStreams int    `json:"max_concurrent_streams,omitempty" jsonschema:"Maximum concurrent multiplexed streams for this listener (1-4096)"`
	GenerateAuth         *bool  `json:"generate_auth,omitempty" jsonschema:"Auto-generate plaintext SOCKS5/HTTP proxy username and password credentials"`
	ProxyUsername        string `json:"proxy_username,omitempty" jsonschema:"Explicit plaintext proxy username (paired with proxy_password)"`
	ProxyPassword        string `json:"proxy_password,omitempty" jsonschema:"Explicit plaintext proxy password (paired with proxy_username)"`
}

func (a tunnelProxyManageArgs) opsecOperationID() string {
	if strings.EqualFold(strings.TrimSpace(a.Action), "list") {
		return ""
	}
	return opsec.OperationTunnelProxyManage
}

type reverseTunnelManageArgs struct {
	Action          string `json:"action" jsonschema:"Management action: list, create, delete, start, or stop"`
	ID              string `json:"id,omitempty" jsonschema:"Reverse tunnel ID (required for delete, start, and stop)"`
	Name            string `json:"name,omitempty" jsonschema:"Rule display name (required for create)"`
	SiteID          string `json:"site_id,omitempty" jsonschema:"Target site ID whose endpoint opens the remote bind listener (required for create)"`
	RemoteBindHost  string `json:"remote_bind_host,omitempty" jsonschema:"Bind IP on the target host (default 0.0.0.0)"`
	RemoteBindPort  int    `json:"remote_bind_port,omitempty" jsonschema:"Listening TCP port on the target host (1-65535, required for create)"`
	LocalTargetHost string `json:"local_target_host,omitempty" jsonschema:"Operator-side destination host forwarded through the site session (required for create)"`
	LocalTargetPort int    `json:"local_target_port,omitempty" jsonschema:"Operator-side destination TCP port (1-65535, required for create)"`
	Enabled         *bool  `json:"enabled,omitempty" jsonschema:"Whether the reverse tunnel starts automatically (default true on create)"`
}

func (a reverseTunnelManageArgs) opsecOperationID() string {
	if strings.EqualFold(strings.TrimSpace(a.Action), "list") {
		return ""
	}
	return opsec.OperationReverseTunnel
}

type listSnapshotsArgs struct {
	SiteID string `json:"site_id" jsonschema:"Target site ID"`
	Limit  int    `json:"limit,omitempty" jsonschema:"Maximum snapshots to return (default 20)"`
}

type getSnapshotArgs struct {
	SiteID     string `json:"site_id" jsonschema:"Target site ID"`
	SnapshotID string `json:"snapshot_id,omitempty" jsonschema:"Optional snapshot run_id; defaults to latest succeeded snapshot"`
	Format     string `json:"format,omitempty" jsonschema:"summary (<=2048B default) or full"`
}

type collectSnapshotArgs struct {
	SiteID         string `json:"site_id" jsonschema:"Target site ID (requires per-site diag:read authorization)"`
	IdempotencyKey string `json:"idempotency_key,omitempty" jsonschema:"Optional idempotency key for deduplication"`
}

type scanRiskPortsArgs struct {
	SiteID                 string `json:"site_id" jsonschema:"Target site ID (requires per-site port:scan authorization)"`
	IP                     string `json:"ip,omitempty" jsonschema:"Target IP address or host to probe from the site (default 127.0.0.1)"`
	Ports                  []int  `json:"ports,omitempty" jsonschema:"Optional explicit TCP port list (1-65535); defaults to common high-risk ports when omitted"`
	PortsExpr              string `json:"ports_expr,omitempty" jsonschema:"Optional comma-separated ports or ranges such as '22,80,8000-8010'"`
	IncludeCommonRiskPorts bool   `json:"include_common_risk_ports,omitempty" jsonschema:"Include built-in common high-risk ports in addition to explicit ports"`
	TimeoutMS              int    `json:"timeout_ms,omitempty" jsonschema:"Per-port TCP connect timeout in milliseconds (100-5000, default 800)"`
	Concurrency            int    `json:"concurrency,omitempty" jsonschema:"Maximum concurrent TCP probes (1-128, default 64)"`
	GrabBanners            bool   `json:"grab_banners,omitempty" jsonschema:"Capture TCP service banners from open ports after the port scan"`
	Fingerprint            bool   `json:"fingerprint,omitempty" jsonschema:"Identify service product and version fingerprints from open ports and banners"`
	BannerTimeoutMS        int    `json:"banner_timeout_ms,omitempty" jsonschema:"Banner capture timeout per open port in milliseconds (100-5000)"`
	BannerMaxBytes         int    `json:"banner_max_bytes,omitempty" jsonschema:"Maximum banner bytes to read per open port (64-8192)"`
	UDPProbePorts          []int  `json:"udp_probe_ports,omitempty" jsonschema:"Optional UDP ports to probe from the site after the TCP scan (max 256)"`
	UDPPayloadHex          string `json:"udp_payload_hex,omitempty" jsonschema:"Optional hexadecimal UDP probe payload, mutually exclusive with udp_payload_text"`
	UDPPayloadText         string `json:"udp_payload_text,omitempty" jsonschema:"Optional UTF-8 UDP probe payload, mutually exclusive with udp_payload_hex"`
	UDPTimeoutMS           int    `json:"udp_timeout_ms,omitempty" jsonschema:"UDP probe response timeout in milliseconds (100-10000)"`
	UDPMaxBytes            int    `json:"udp_max_bytes,omitempty" jsonschema:"Maximum UDP response bytes to capture (64-65536)"`
	EnhancedBudgetMS       int    `json:"enhanced_budget_ms,omitempty" jsonschema:"Overall time budget for banner, fingerprint, and UDP enhancement in milliseconds (300-15000)"`
}

type reconDNSBulkArgs struct {
	SiteID       string   `json:"site_id" jsonschema:"Target site ID (requires per-site port:scan authorization)"`
	Names        []string `json:"names" jsonschema:"DNS names to resolve in bulk (1-256 entries)"`
	RecordType   string   `json:"record_type,omitempty" jsonschema:"DNS record type: A (default), AAAA, CNAME, MX, TXT, NS, PTR, SRV, CAA, SOA, or ANY"`
	ResolverMode string   `json:"resolver_mode,omitempty" jsonschema:"DNS resolution mode: dns (default, query server over UDP/TCP) or system (target OS system resolver; omit server and server_port)"`
	Server       string   `json:"server,omitempty" jsonschema:"Optional DNS resolver IP or host; empty uses the target host resolver in dns mode"`
	ServerPort   int      `json:"server_port,omitempty" jsonschema:"DNS resolver port (default 53, dns mode only)"`
	TimeoutMS    int      `json:"timeout_ms,omitempty" jsonschema:"Per-name DNS timeout in milliseconds (100-10000, default 3000)"`
	Concurrency  int      `json:"concurrency,omitempty" jsonschema:"Concurrent DNS query count (1-32, default 8)"`
}

type reconDNSQueryArgs struct {
	SiteID       string `json:"site_id" jsonschema:"Target site ID (requires per-site port:scan authorization)"`
	Name         string `json:"name" jsonschema:"DNS name to query"`
	RecordType   string `json:"record_type,omitempty" jsonschema:"DNS record type: A (default), AAAA, CNAME, MX, TXT, NS, PTR, SRV, CAA, SOA, or ANY"`
	ResolverMode string `json:"resolver_mode,omitempty" jsonschema:"DNS resolution mode: dns (default, query server over UDP/TCP) or system (target OS system resolver; omit server and server_port)"`
	Server       string `json:"server,omitempty" jsonschema:"Optional DNS resolver IP or host; empty uses the target host resolver in dns mode"`
	ServerPort   int    `json:"server_port,omitempty" jsonschema:"DNS resolver port (default 53, dns mode only)"`
	TimeoutMS    int    `json:"timeout_ms,omitempty" jsonschema:"DNS query timeout in milliseconds (100-10000, default 3000)"`
}

type reconTCPProbeArgs struct {
	SiteID       string `json:"site_id" jsonschema:"Target site ID (requires per-site port:scan authorization)"`
	Host         string `json:"host" jsonschema:"Target host or IP address for the TCP probe"`
	Port         int    `json:"port" jsonschema:"Target TCP port (1-65535)"`
	PayloadHex   string `json:"payload_hex,omitempty" jsonschema:"Optional hexadecimal TCP payload, mutually exclusive with payload_text"`
	PayloadText  string `json:"payload_text,omitempty" jsonschema:"Optional UTF-8 TCP payload, mutually exclusive with payload_hex"`
	ReadResponse *bool  `json:"read_response,omitempty" jsonschema:"Whether to read a TCP response after connecting and sending the payload (default true)"`
	TimeoutMS    int    `json:"timeout_ms,omitempty" jsonschema:"Connect and read timeout in milliseconds (100-15000, default 3000)"`
	MaxBytes     int    `json:"max_bytes,omitempty" jsonschema:"Maximum response bytes to capture (64-65536, default 8192)"`
}

type reconICMPProbeArgs struct {
	SiteID    string `json:"site_id" jsonschema:"Target site ID (requires per-site port:scan authorization)"`
	Host      string `json:"host" jsonschema:"Target host or IP address for the ICMP echo probe"`
	TimeoutMS int    `json:"timeout_ms,omitempty" jsonschema:"Probe timeout in milliseconds (100-15000, default 3000)"`
}

type reconUDPProbeArgs struct {
	SiteID         string `json:"site_id" jsonschema:"Target site ID (requires per-site port:scan authorization)"`
	Host           string `json:"host" jsonschema:"Target host or IP address for the UDP datagram"`
	Port           int    `json:"port" jsonschema:"Target UDP port (1-65535)"`
	PayloadHex     string `json:"payload_hex,omitempty" jsonschema:"Optional hexadecimal UDP payload, mutually exclusive with payload_text"`
	PayloadText    string `json:"payload_text,omitempty" jsonschema:"Optional UTF-8 UDP payload, mutually exclusive with payload_hex"`
	ExpectResponse *bool  `json:"expect_response,omitempty" jsonschema:"Whether to wait for a UDP response (default true); false returns status sent after transmitting the datagram"`
	TimeoutMS      int    `json:"timeout_ms,omitempty" jsonschema:"Response timeout in milliseconds (100-10000, default 1500)"`
	MaxBytes       int    `json:"max_bytes,omitempty" jsonschema:"Maximum response bytes to capture (64-65536, default 4096)"`
}

type reconHostPortProbeArgs struct {
	SiteID    string `json:"site_id" jsonschema:"Target site ID (requires per-site port:scan authorization)"`
	Host      string `json:"host" jsonschema:"Target host or IP address for the protocol probe"`
	Port      int    `json:"port,omitempty" jsonschema:"Optional target port; defaults to the protocol standard port"`
	TimeoutMS int    `json:"timeout_ms,omitempty" jsonschema:"Probe timeout in milliseconds (200-15000)"`
}

type inspectProcessPortsArgs struct {
	SiteID    string `json:"site_id" jsonschema:"Target site ID (requires per-site proc:read authorization)"`
	Mode      string `json:"mode,omitempty" jsonschema:"Collection mode: all (default), proc, or net"`
	TimeoutMS int    `json:"timeout_ms,omitempty" jsonschema:"Command timeout in milliseconds (1000-20000, default 8000)"`
}

type sendHTTPRequestArgs struct {
	SiteID          string                      `json:"site_id" jsonschema:"Target site ID (requires per-site http:send authorization)"`
	Method          string                      `json:"method,omitempty" jsonschema:"HTTP method: GET (default), POST, PUT, DELETE, PATCH, HEAD, or OPTIONS"`
	URL             string                      `json:"url" jsonschema:"Target HTTP or HTTPS URL (defaults to http:// scheme when omitted)"`
	QueryParams     []httprepeater.KeyValue     `json:"query_params,omitempty" jsonschema:"Optional query parameters replacing any URL query string"`
	Headers         []httprepeater.KeyValue     `json:"headers,omitempty" jsonschema:"Optional HTTP request headers"`
	BodyType        string                      `json:"body_type,omitempty" jsonschema:"Request body format: none (default), json, form_data, urlencoded, raw, or xml"`
	BodyText        string                      `json:"body_text,omitempty" jsonschema:"Request body text when body_type is json, xml, or raw"`
	FormData        []httprepeater.FormDataItem `json:"form_data,omitempty" jsonschema:"Multipart form-data items when body_type is form_data"`
	URLEncoded      []httprepeater.KeyValue     `json:"urlencoded,omitempty" jsonschema:"URL-encoded form fields when body_type is urlencoded"`
	Auth            *httprepeater.AuthConfig    `json:"auth,omitempty" jsonschema:"Optional request authentication (none, basic, bearer, or api_key)"`
	TimeoutMS       int                         `json:"timeout_ms,omitempty" jsonschema:"Request timeout in milliseconds (500-25000, default 10000)"`
	FollowRedirects bool                        `json:"follow_redirects,omitempty" jsonschema:"Whether to follow HTTP 3xx redirects (default false)"`
	InsecureTLS     *bool                       `json:"insecure_tls,omitempty" jsonschema:"Skip TLS certificate verification for HTTPS requests (default true)"`
	MaxBodyBytes    int                         `json:"max_body_bytes,omitempty" jsonschema:"Maximum response body bytes to capture (1024-4194304, default 2097152)"`
}

func resolveMCPHTTPRepeaterRequest(args sendHTTPRequestArgs) httprepeater.SendRequest {
	method := strings.TrimSpace(args.Method)
	if method == "" {
		method = "GET"
	}
	rawURL := strings.TrimSpace(args.URL)
	if rawURL != "" && !strings.Contains(rawURL, "://") {
		rawURL = "http://" + rawURL
	}
	timeoutMS := args.TimeoutMS
	if timeoutMS <= 0 {
		timeoutMS = httprepeater.DefaultTimeoutMS
	}
	timeoutMS = max(httprepeater.MinTimeoutMS, min(httprepeater.MaxTimeoutMS, timeoutMS))

	maxBodyBytes := args.MaxBodyBytes
	if maxBodyBytes <= 0 {
		maxBodyBytes = httprepeater.DefaultMaxBodyBytes
	}
	maxBodyBytes = max(httprepeater.MinMaxBodyBytes, min(httprepeater.MaxBodyBytesLimit, maxBodyBytes))

	insecureTLS := true
	if args.InsecureTLS != nil {
		insecureTLS = *args.InsecureTLS
	}
	var auth httprepeater.AuthConfig
	if args.Auth != nil {
		auth = *args.Auth
	}

	return httprepeater.SendRequest{
		Method:          method,
		URL:             rawURL,
		QueryParams:     args.QueryParams,
		Headers:         args.Headers,
		BodyType:        args.BodyType,
		BodyText:        args.BodyText,
		FormData:        args.FormData,
		URLEncoded:      args.URLEncoded,
		Auth:            auth,
		TimeoutMS:       timeoutMS,
		FollowRedirects: args.FollowRedirects,
		InsecureTLS:     &insecureTLS,
		MaxBodyBytes:    maxBodyBytes,
	}
}

func (s *Server) verifyMCPProxyChain(ctx context.Context, actor app.Actor, toolName, siteID string) *mcp.CallToolResult {
	st, err := s.app.GetSite(ctx, siteID)
	if err != nil || st == nil {
		return nil
	}
	proxySiteID := strings.TrimSpace(st.ProxySiteID)
	if proxySiteID == "" {
		return nil
	}
	if chainErr := s.app.VerifyMCPProxyChainForPrincipal(ctx, proxySiteID); chainErr != nil {
		code := mcpProxyChainErrorCode(chainErr)
		s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp."+toolName, siteID, proxySiteID, code)
		return errToolResult(chainErr)
	}
	return nil
}

func (s *Server) diagTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"upgrade_site_transport",
			"Stage the site's embedded stream extension and explicitly negotiate the best available persistent transport.",
			"diagnostics",
			app.ScopeSiteConnect,
			[]string{"site.transport.upgrade", "mcp.upgrade_site_transport"},
			func(ctx context.Context, req *mcp.CallToolRequest, args upgradeTransportArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				curSite, denied := s.authorizeControlTool(ctx, actor, "upgrade_site_transport", args.SiteID, app.ScopeSiteConnect, false)
				if denied != nil {
					return denied, nil, nil
				}
				if curSite == nil {
					s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp.upgrade_site_transport", "", "", "access_denied")
					return errToolResult(app.ErrAccessDenied), nil, nil
				}
				if denied := s.verifyMCPProxyChain(ctx, actor, "upgrade_site_transport", args.SiteID); denied != nil {
					return denied, nil, nil
				}
				result, err := s.app.UpgradeSiteTransport(ctx, actor, args.SiteID, args.Preferred)
				if err != nil {
					return mapToolError(err), nil, nil
				}
				out := map[string]any{
					"site_id":              args.SiteID,
					"active_transport":     result.ActiveTransport,
					"candidate_transports": result.CandidateTransports,
				}
				if s.app.HasMCPControlScope(ctx, app.ScopeSiteRead) && result.Site != nil {
					out["site"] = s.enrichMCPSite(ctx, *result.Site)
				}
				return nil, out, nil
			},
		),
		newToolSpec(
			"downgrade_site_transport",
			"Close the site's persistent transport, unload its stream extension, and return to unary HTTP.",
			"diagnostics",
			app.ScopeSiteConnect,
			[]string{"site.transport.downgrade", "mcp.downgrade_site_transport"},
			func(ctx context.Context, req *mcp.CallToolRequest, args siteIDArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				curSite, denied := s.authorizeControlTool(ctx, actor, "downgrade_site_transport", args.SiteID, app.ScopeSiteConnect, false)
				if denied != nil {
					return denied, nil, nil
				}
				if curSite == nil {
					s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp.downgrade_site_transport", "", "", "access_denied")
					return errToolResult(app.ErrAccessDenied), nil, nil
				}
				if denied := s.verifyMCPProxyChain(ctx, actor, "downgrade_site_transport", args.SiteID); denied != nil {
					return denied, nil, nil
				}
				result, err := s.app.DowngradeSiteTransport(ctx, actor, args.SiteID)
				if err != nil {
					return mapToolError(err), nil, nil
				}
				out := map[string]any{
					"site_id":              args.SiteID,
					"active_transport":     result.ActiveTransport,
					"candidate_transports": result.CandidateTransports,
				}
				if s.app.HasMCPControlScope(ctx, app.ScopeSiteRead) && result.Site != nil {
					out["site"] = s.enrichMCPSite(ctx, *result.Site)
				}
				return nil, out, nil
			},
		),
		newToolSpec(
			"connect_site",
			"Verify connectivity via authenticated NNEP handshake and, on first successful connection (when no snapshot exists yet), automatically collect and save the initial diag.sys_info diagnostic snapshot.",
			"diagnostics",
			app.ScopeSiteConnect,
			[]string{"site.check_connection", "diag.collect", "mcp.connect_site"},
			func(ctx context.Context, req *mcp.CallToolRequest, args siteIDArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				curSite, denied := s.authorizeControlTool(ctx, actor, "connect_site", args.SiteID, app.ScopeSiteConnect, false)
				if denied != nil {
					return denied, nil, nil
				}
				if curSite == nil {
					s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp.connect_site", "", "", "access_denied")
					return errToolResult(app.ErrAccessDenied), nil, nil
				}
				if denied := s.verifyMCPProxyChain(ctx, actor, "connect_site", args.SiteID); denied != nil {
					return denied, nil, nil
				}
				res, err := s.app.ConnectSite(ctx, actor, args.SiteID)
				if err != nil {
					return mapToolError(err), nil, nil
				}
				out := map[string]any{
					"ok":               true,
					"site_id":          args.SiteID,
					"runtime_reported": res.RuntimeReported,
					"auto_collected":   res.AutoCollected,
				}
				if res.AutoCollectErr != "" {
					out["auto_collect_error"] = res.AutoCollectErr
				}
				if res.InitialSnapshot != nil {
					out["initial_snapshot"] = map[string]any{
						"snapshot_id": res.InitialSnapshot.RunID,
						"observed_at": res.InitialSnapshot.ObservedAt,
						"received_at": res.InitialSnapshot.ReceivedAt,
						"runtime":     res.InitialSnapshot.Runtime,
						"summary":     res.InitialSnapshot.SummaryText,
					}
				}
				return nil, out, nil
			},
		),
		newToolSpec(
			"check_connection",
			"Check connectivity to a website via authenticated NNEP ping without triggering snapshot collection.",
			"diagnostics",
			app.ScopeSiteConnect,
			[]string{"site.check_connection", "mcp.check_connection"},
			func(ctx context.Context, req *mcp.CallToolRequest, args siteIDArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				curSite, denied := s.authorizeControlTool(ctx, actor, "check_connection", args.SiteID, app.ScopeSiteConnect, false)
				if denied != nil {
					return denied, nil, nil
				}
				if curSite == nil {
					s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp.check_connection", "", "", "access_denied")
					return errToolResult(app.ErrAccessDenied), nil, nil
				}
				if denied := s.verifyMCPProxyChain(ctx, actor, "check_connection", args.SiteID); denied != nil {
					return denied, nil, nil
				}
				rt, err := s.app.CheckConnection(ctx, actor, args.SiteID)
				if err != nil {
					return mapToolError(err), nil, nil
				}
				return nil, map[string]any{"ok": true, "site_id": args.SiteID, "runtime": rt, "runtime_reported": rt}, nil
			},
		),
		newToolSpec(
			"list_snapshots",
			"List historical diagnostic snapshots for a website.",
			"diagnostics",
			app.ScopeSiteRead,
			nil,
			func(ctx context.Context, _ *mcp.CallToolRequest, args listSnapshotsArgs) (*mcp.CallToolResult, map[string]any, error) {
				actor := actorFromCtx(ctx)
				curSite, denied := s.authorizeControlTool(ctx, actor, "list_snapshots", args.SiteID, app.ScopeSiteRead, true)
				if denied != nil {
					return denied, nil, nil
				}
				if curSite == nil {
					s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp.list_snapshots", "", "", "access_denied")
					return errToolResult(app.ErrAccessDenied), nil, nil
				}
				limit := args.Limit
				if limit <= 0 {
					limit = 20
				}
				snaps, err := s.app.ListSnapshotMetas(ctx, args.SiteID, limit)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				items := make([]map[string]any, 0, len(snaps))
				for _, sn := range snaps {
					items = append(items, map[string]any{
						"snapshot_id":       sn.RunID,
						"site_id":           sn.SiteID,
						"observed_at":       sn.ObservedAt,
						"received_at":       sn.ReceivedAt,
						"schema_version":    sn.SchemaVersion,
						"collector_version": sn.CollectorVersion,
						"runtime":           sn.Runtime,
					})
				}
				return nil, map[string]any{"snapshots": items}, nil
			},
		),
		newToolSpec(
			"get_snapshot",
			"Get a diagnostic snapshot (defaults to latest succeeded snapshot in compact summary format <= 2048B).",
			"diagnostics",
			app.ScopeSiteRead,
			nil,
			func(ctx context.Context, _ *mcp.CallToolRequest, args getSnapshotArgs) (*mcp.CallToolResult, map[string]any, error) {
				actor := actorFromCtx(ctx)
				curSite, denied := s.authorizeControlTool(ctx, actor, "get_snapshot", args.SiteID, app.ScopeSiteRead, true)
				if denied != nil {
					return denied, nil, nil
				}
				if curSite == nil {
					s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp.get_snapshot", "", "", "access_denied")
					return errToolResult(app.ErrAccessDenied), nil, nil
				}
				sn, err := s.app.GetSnapshot(ctx, args.SiteID, args.SnapshotID)
				if err != nil {
					return errToolResult(app.ErrAccessDenied), nil, nil //nolint:nilerr // missing snapshot denies uniformly as MCP tool error result
				}
				format := strings.ToLower(strings.TrimSpace(args.Format))
				if format == "" {
					format = "summary"
				}
				out := map[string]any{
					"snapshot_id":       sn.RunID,
					"site_id":           sn.SiteID,
					"observed_at":       sn.ObservedAt,
					"received_at":       sn.ReceivedAt,
					"schema_version":    sn.SchemaVersion,
					"collector_version": sn.CollectorVersion,
					"runtime":           sn.Runtime,
					"summary":           sn.SummaryText,
				}
				if format == "full" {
					var body any
					if err := json.Unmarshal([]byte(sn.BodyJSON), &body); err != nil {
						return errToolResult(err), nil, nil
					}
					out["body"] = body
				}
				return nil, out, nil
			},
		),
	}
}

func (s *Server) diagPluginTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"collect_snapshot",
			"Trigger live diagnostic snapshot collection (diag.sys_info plugin; denied by default unless diag:read is authorized for this site in NoOne Desktop).",
			"diag_sys_info",
			app.ScopeDiagRead,
			[]string{"diag.collect", "mcp.collect_snapshot"},
			func(ctx context.Context, req *mcp.CallToolRequest, args collectSnapshotArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "collect_snapshot", args.SiteID, "", app.ScopeDiagRead); denied != nil {
					return denied, nil, nil
				}
				snap, run, err := s.app.CollectSnapshot(ctx, actor, args.SiteID, args.IdempotencyKey)
				if err != nil {
					return mapToolError(err), nil, nil
				}
				out := map[string]any{
					"run_id":  run.ID,
					"site_id": args.SiteID,
					"status":  run.Status,
				}
				if snap != nil {
					out["snapshot_id"] = snap.RunID
					out["observed_at"] = snap.ObservedAt
					out["received_at"] = snap.ReceivedAt
					out["summary"] = snap.SummaryText
				}
				return nil, out, nil
			},
		),
	}
}

func (s *Server) portScanTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"scan_risk_ports",
			"Scan target IP and specified or common high-risk TCP ports from a site (net.port_scan plugin; denied by default unless port:scan is authorized for this site in NoOne Desktop).",
			"port_scan",
			app.ScopePortScan,
			[]string{"net.port_scan", "mcp.scan_risk_ports"},
			func(ctx context.Context, req *mcp.CallToolRequest, args scanRiskPortsArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "scan_risk_ports", args.SiteID, strings.TrimSpace(args.IP), app.ScopePortScan); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.ScanPorts(ctx, actor, args.SiteID, portscan.ScanRequest{
					IP:                     args.IP,
					Ports:                  args.Ports,
					PortsExpr:              args.PortsExpr,
					IncludeCommonRiskPorts: args.IncludeCommonRiskPorts,
					TimeoutMS:              args.TimeoutMS,
					Concurrency:            args.Concurrency,
					GrabBanners:            args.GrabBanners,
					Fingerprint:            args.Fingerprint,
					BannerTimeoutMS:        args.BannerTimeoutMS,
					BannerMaxBytes:         args.BannerMaxBytes,
					UDPProbePorts:          args.UDPProbePorts,
					UDPPayloadHex:          args.UDPPayloadHex,
					UDPPayloadText:         args.UDPPayloadText,
					UDPTimeoutMS:           args.UDPTimeoutMS,
					UDPMaxBytes:            args.UDPMaxBytes,
					EnhancedBudgetMS:       args.EnhancedBudgetMS,
				})
				return toolResultOrErr(resp, err)
			},
		),
	}
}

func reconHostPortProbeTool[Res any](
	s *Server,
	name string,
	description string,
	probe func(context.Context, app.Actor, string, recon.HostPortRequest) (Res, error),
) ToolSpec {
	return newToolSpec[reconHostPortProbeArgs](
		name,
		description,
		"recon",
		app.ScopePortScan,
		[]string{"net." + name, "mcp." + name},
		func(ctx context.Context, req *mcp.CallToolRequest, args reconHostPortProbeArgs) (*mcp.CallToolResult, map[string]any, error) {
			ctx, cleanup := withToolContext(ctx, req)
			defer cleanup()
			actor := actorFromCtx(ctx)
			if _, denied := s.authorizePluginTool(ctx, actor, name, args.SiteID, strings.TrimSpace(args.Host), app.ScopePortScan); denied != nil {
				return denied, nil, nil
			}
			resp, err := probe(ctx, actor, args.SiteID, recon.HostPortRequest{
				Host:      args.Host,
				Port:      args.Port,
				TimeoutMS: args.TimeoutMS,
			})
			return toolResultOrErr(resp, err)
		},
	)
}

func (s *Server) reconTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"dns_bulk",
			"Resolve multiple DNS names from a target site in bulk with a selected record type via the net.recon plugin (requires per-site port:scan authorization).",
			"recon",
			app.ScopePortScan,
			[]string{"net.dns_bulk", "mcp.dns_bulk"},
			func(ctx context.Context, req *mcp.CallToolRequest, args reconDNSBulkArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				target := ""
				if len(args.Names) > 0 {
					target = strings.TrimSpace(args.Names[0])
				}
				if _, denied := s.authorizePluginTool(ctx, actor, "dns_bulk", args.SiteID, target, app.ScopePortScan); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.ReconDNSBulk(ctx, actor, args.SiteID, recon.DNSBulkRequest{
					Names:        recon.StringList(args.Names),
					RecordType:   args.RecordType,
					ResolverMode: args.ResolverMode,
					Server:       args.Server,
					ServerPort:   args.ServerPort,
					TimeoutMS:    args.TimeoutMS,
					Concurrency:  args.Concurrency,
				})
				return toolResultOrErr(resp, err)
			},
		),
		newToolSpec(
			"dns_query",
			"Query a single DNS name for a specific record type from a target site via the net.recon plugin (requires per-site port:scan authorization).",
			"recon",
			app.ScopePortScan,
			[]string{"net.dns_query", "mcp.dns_query"},
			func(ctx context.Context, req *mcp.CallToolRequest, args reconDNSQueryArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "dns_query", args.SiteID, strings.TrimSpace(args.Name), app.ScopePortScan); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.ReconDNSQuery(ctx, actor, args.SiteID, recon.DNSQueryRequest{
					Name:         args.Name,
					RecordType:   args.RecordType,
					ResolverMode: args.ResolverMode,
					Server:       args.Server,
					ServerPort:   args.ServerPort,
					TimeoutMS:    args.TimeoutMS,
				})
				return toolResultOrErr(resp, err)
			},
		),
		newToolSpec(
			"tcp_probe",
			"Open a TCP connection to a target host and port from a site, optionally send a payload and capture response bytes via the net.recon plugin (requires per-site port:scan authorization).",
			"recon",
			app.ScopePortScan,
			[]string{"net.tcp_probe", "mcp.tcp_probe"},
			func(ctx context.Context, req *mcp.CallToolRequest, args reconTCPProbeArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "tcp_probe", args.SiteID, strings.TrimSpace(args.Host), app.ScopePortScan); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.ReconTCPProbe(ctx, actor, args.SiteID, recon.TCPProbeRequest{
					Host:         args.Host,
					Port:         args.Port,
					PayloadHex:   args.PayloadHex,
					PayloadText:  args.PayloadText,
					ReadResponse: args.ReadResponse,
					TimeoutMS:    args.TimeoutMS,
					MaxBytes:     args.MaxBytes,
				})
				return toolResultOrErr(resp, err)
			},
		),
		newToolSpec(
			"icmp_probe",
			"Probe host reachability from a site using the system ping command or runtime fallback via the net.recon plugin (requires per-site port:scan authorization).",
			"recon",
			app.ScopePortScan,
			[]string{"net.icmp_probe", "mcp.icmp_probe"},
			func(ctx context.Context, req *mcp.CallToolRequest, args reconICMPProbeArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "icmp_probe", args.SiteID, strings.TrimSpace(args.Host), app.ScopePortScan); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.ReconICMPProbe(ctx, actor, args.SiteID, recon.ICMPProbeRequest{
					Host:      args.Host,
					TimeoutMS: args.TimeoutMS,
				})
				return toolResultOrErr(resp, err)
			},
		),
		newToolSpec(
			"udp_probe",
			"Send a UDP datagram to a target port from a site, optionally wait for and capture response bytes via the net.recon plugin (requires per-site port:scan authorization).",
			"recon",
			app.ScopePortScan,
			[]string{"net.udp_probe", "mcp.udp_probe"},
			func(ctx context.Context, req *mcp.CallToolRequest, args reconUDPProbeArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "udp_probe", args.SiteID, strings.TrimSpace(args.Host), app.ScopePortScan); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.ReconUDPProbe(ctx, actor, args.SiteID, recon.UDPProbeRequest{
					Host:           args.Host,
					Port:           args.Port,
					PayloadHex:     args.PayloadHex,
					PayloadText:    args.PayloadText,
					ExpectResponse: args.ExpectResponse,
					TimeoutMS:      args.TimeoutMS,
					MaxBytes:       args.MaxBytes,
				})
				return toolResultOrErr(resp, err)
			},
		),
		reconHostPortProbeTool(
			s,
			"smb_probe",
			"Negotiate SMB and inspect dialect, signing, capabilities, and security blob from a target site via the net.recon plugin (requires per-site port:scan authorization).",
			s.app.ReconSMBProbe,
		),
		reconHostPortProbeTool(
			s,
			"netbios_probe",
			"Query NetBIOS node status for names, workgroup, and MAC address from a target site via the net.recon plugin (requires per-site port:scan authorization).",
			s.app.ReconNetBIOSProbe,
		),
		reconHostPortProbeTool(
			s,
			"oxid_probe",
			"Resolve DCOM OXID endpoint bindings through the target IRemoteSCMActivator interface via the net.recon plugin (requires per-site port:scan authorization).",
			s.app.ReconOXIDProbe,
		),
		reconHostPortProbeTool(
			s,
			"ms17_probe",
			"Inspect SMB extended security and named pipe state for MS17-010 exposure from a target site via the net.recon plugin (requires per-site port:scan authorization).",
			s.app.ReconMS17Probe,
		),
	}
}

func (s *Server) procNetTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"inspect_process_ports",
			"Collect running processes and listening/active network ports correlated by PID (sys.proc_net plugin; denied by default unless proc:read is authorized for this site in NoOne Desktop).",
			"proc_net",
			app.ScopeProcNet,
			[]string{"sys.proc_net", "mcp.inspect_process_ports"},
			func(ctx context.Context, req *mcp.CallToolRequest, args inspectProcessPortsArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "inspect_process_ports", args.SiteID, strings.TrimSpace(args.Mode), app.ScopeProcNet); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.CollectProcNet(ctx, actor, args.SiteID, procnet.SnapshotRequest{
					Mode:      args.Mode,
					TimeoutMS: args.TimeoutMS,
				})
				return toolResultOrErr(resp, err)
			},
		),
	}
}

func (s *Server) httpRepeaterTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"send_http_request",
			"Send and replay an HTTP/HTTPS request from a target site (net.http_repeater plugin; denied by default unless http:send is authorized for this site in NoOne Desktop).",
			"http_repeater",
			app.ScopeHTTPRepeater,
			[]string{"net.http_repeater", "mcp.send_http_request"},
			func(ctx context.Context, req *mcp.CallToolRequest, args sendHTTPRequestArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "send_http_request", args.SiteID, strings.TrimSpace(args.URL), app.ScopeHTTPRepeater); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.SendHTTPRequest(ctx, actor, args.SiteID, resolveMCPHTTPRepeaterRequest(args))
				return toolResultOrErr(resp, err)
			},
		),
	}
}

type runTargetToolkitArgs struct {
	SiteID    string            `json:"site_id" jsonschema:"Target Java site ID (requires per-site plugin:manage authorization)"`
	PluginID  string            `json:"plugin_id" jsonschema:"Toolkit plugin: archive.pack, java.memory_dump, java.bytecode, or java.shiro_key"`
	Args      map[string]string `json:"args,omitempty" jsonschema:"Plugin-specific string arguments; see the plugin documentation and default argument templates in the Plugins view"`
	TimeoutMS uint32            `json:"timeout_ms,omitempty" jsonschema:"Optional timeout in milliseconds (defaults per plugin, up to the normal session maximum)"`
}

var targetToolkitPluginIDs = map[string]bool{
	assets.PluginIDArchivePack:    true,
	assets.PluginIDMemoryDump:     true,
	assets.PluginIDBytecodeLoader: true,
	assets.PluginIDShiroKey:       true,
}

func enforceBuiltinPluginAllowedRoots(pluginID string, rawArgs map[string]string, roots []string) (map[string]string, string, error) {
	if len(roots) == 0 {
		return rawArgs, "", nil
	}
	pid := strings.ToLower(strings.TrimSpace(pluginID))
	if pid != assets.PluginIDArchivePack && pid != assets.PluginIDMemoryDump &&
		pid != assets.PluginIDBytecodeLoader && pid != assets.PluginIDHTTPDownload &&
		pid != assets.PluginIDDesktopScreenshot && pid != assets.PluginIDDotNetConfigAudit &&
		pid != fsmanager.PluginID &&
		pid != assets.PluginIDDBInspector && pid != dbmanager.PluginID {
		return rawArgs, "", nil
	}
	effective := make(map[string]string, len(rawArgs)+1)
	maps.Copy(effective, rawArgs)
	effective["allowed_roots"] = strings.Join(roots, "\n")

	checkPath := func(candidate string) error {
		trimmed := strings.TrimSpace(candidate)
		if trimmed == "" {
			return nil
		}
		if err := fsmanager.CheckAllowedRoots(trimmed, roots); err != nil {
			return err
		}
		return nil
	}

	switch pid {
	case assets.PluginIDArchivePack:
		for _, key := range []string{"archive", "output", "dest", "path"} {
			if target := strings.TrimSpace(effective[key]); target != "" {
				if err := checkPath(target); err != nil {
					return nil, target, err
				}
			}
		}
		if multi := strings.TrimSpace(effective["paths"]); multi != "" {
			for line := range strings.SplitSeq(multi, "\n") {
				item := strings.TrimSpace(line)
				if item == "" {
					continue
				}
				if err := checkPath(item); err != nil {
					return nil, item, err
				}
				if strings.Contains(item, ",") {
					for part := range strings.SplitSeq(item, ",") {
						sub := strings.TrimSpace(part)
						if sub == "" {
							continue
						}
						if err := checkPath(sub); err != nil {
							return nil, sub, err
						}
					}
				}
			}
		}
	case assets.PluginIDMemoryDump:
		action := strings.ToLower(strings.TrimSpace(effective["action"]))
		if action == "" || action == "dump" {
			if target := strings.TrimSpace(effective["path"]); target != "" {
				if err := checkPath(target); err != nil {
					return nil, target, err
				}
			}
		}
	case assets.PluginIDHTTPDownload:
		action := strings.ToLower(strings.TrimSpace(effective["action"]))
		if action == "" {
			action = httpdownload.ActionStart
		}
		isWindows := slices.ContainsFunc(roots, httpdownload.IsWindowsAbsolutePath)
		target := strings.TrimSpace(effective["dest_path"])
		if target == "" {
			if action == httpdownload.ActionStart || action == httpdownload.ActionStatus || action == httpdownload.ActionCancel {
				return nil, "", httpdownload.NewError(httpdownload.CodeInvalidPath, "dest_path is required when allowed_roots is configured")
			}
		} else {
			if httpdownload.IsWindowsAbsolutePath(target) {
				isWindows = true
			}
			if err := httpdownload.ValidateDestPathForOS(target, isWindows); err != nil {
				return nil, target, err
			}
			if err := httpdownload.ValidateDestAllowedRootsForOS(target, roots, isWindows); err != nil {
				return nil, target, err
			}
		}
	case assets.PluginIDDesktopScreenshot:
		target := strings.TrimSpace(effective["output_path"])
		if err := desktopscreenshot.ValidateCaptureAllowedRoots(effective["action"], target, roots); err != nil {
			return nil, target, err
		}
	case assets.PluginIDDotNetConfigAudit:
		if target := strings.TrimSpace(effective["config_path"]); target != "" {
			if err := checkPath(target); err != nil {
				return nil, target, err
			}
		}
	case fsmanager.PluginID:
		for _, key := range []string{"path", "new_path", "dest_path"} {
			if target := strings.TrimSpace(effective[key]); target != "" {
				if err := checkPath(target); err != nil {
					return nil, target, err
				}
			}
		}
	case assets.PluginIDDBInspector:
		for _, key := range []string{"scan_roots", "roots", "paths", "path"} {
			if multi := strings.TrimSpace(effective[key]); multi != "" {
				for line := range strings.SplitSeq(multi, "\n") {
					item := strings.TrimSpace(line)
					if item == "" {
						continue
					}
					if err := checkPath(item); err != nil {
						return nil, item, err
					}
				}
			}
		}
	case dbmanager.PluginID:
		for _, key := range []string{"file", "path", "db_path"} {
			if target := strings.TrimSpace(effective[key]); target != "" {
				if err := checkPath(target); err != nil {
					return nil, target, err
				}
			}
		}
		for _, key := range []string{"libs", "provider_paths"} {
			if multi := strings.TrimSpace(effective[key]); multi != "" {
				parts := strings.FieldsFunc(multi, func(r rune) bool {
					return r == '\n' || r == '\r' || r == ';' || r == ','
				})
				for _, part := range parts {
					item := strings.TrimSpace(part)
					if item == "" {
						continue
					}
					if err := checkPath(item); err != nil {
						return nil, item, err
					}
				}
			}
		}
	}
	return effective, "", nil
}

func (s *Server) denyBuiltinPluginPath(ctx context.Context, actor app.Actor, toolName, siteID, requiredScope, pluginID, deniedPath string, err error) *mcp.CallToolResult {
	scopes, effectiveRoots, expiresAt, expired := s.app.EffectiveSitePluginPermission(ctx, siteID)
	authScope := &store.ActivityAuthScope{
		RequiredScope: requiredScope,
		Scopes:        scopes,
		AllowedRoots:  effectiveRoots,
		Expired:       expired,
	}
	if expiresAt != nil {
		authScope.ExpiresAt = *expiresAt
	}
	reasonCode := desktopscreenshot.ReasonCodeOf(err)
	params := map[string]any{
		"tool":      toolName,
		"plugin_id": pluginID,
		"path":      deniedPath,
	}
	result := map[string]any{
		"error_code":    "permission_denied",
		"error_message": err.Error(),
	}
	if reasonCode != "" {
		params["reason_code"] = reasonCode
		result["reason_code"] = reasonCode
	}
	s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp."+toolName, siteID, deniedPath, "permission_denied", &store.ActivityDetails{
		Summary:    "Plugin path outside site allowed_roots",
		Params:     params,
		TargetPath: deniedPath,
		AuthScope:  authScope,
		Result:     result,
		HighRisk:   true,
	})
	deniedMessage := err.Error()
	if de, ok := errors.AsType[*desktopscreenshot.Error](err); ok {
		deniedMessage = strings.TrimSpace(de.Message)
		if de.ReasonCode != "" {
			deniedMessage = de.ReasonCode + ": " + deniedMessage
		}
	}
	return errToolResult(&fsmanager.Error{Code: "permission_denied", Message: deniedMessage})
}

func (s *Server) targetToolkitTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"run_target_toolkit",
			"Run an advanced Java target toolkit plugin in one authorized call: archive.pack (zip one or more target paths), java.memory_dump (heap dump to hprof), java.bytecode (load supplied class bytes and invoke a method, returning the result), or java.shiro_key (read or replace the live Shiro rememberMe cipher key). Requires per-site plugin:manage authorization.",
			"target_toolkit",
			app.ScopePluginManage,
			[]string{"archive.pack.compress", "java.memory_dump.dump", "java.bytecode.invoke", "java.shiro_key.show", "java.shiro_key.set", "mcp.run_target_toolkit"},
			func(ctx context.Context, req *mcp.CallToolRequest, args runTargetToolkitArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				pluginID := strings.TrimSpace(args.PluginID)
				roots, denied := s.authorizePluginTool(ctx, actor, "run_target_toolkit", args.SiteID, pluginID, app.ScopePluginManage)
				if denied != nil {
					return denied, nil, nil
				}
				if !targetToolkitPluginIDs[pluginID] {
					return errToolResult(fmt.Errorf("invalid_input: unsupported toolkit plugin_id %q", pluginID)), nil, nil
				}
				effectiveArgs, deniedPath, pathErr := enforceBuiltinPluginAllowedRoots(pluginID, args.Args, roots)
				if pathErr != nil {
					return s.denyBuiltinPluginPath(ctx, actor, "run_target_toolkit", args.SiteID, app.ScopePluginManage, pluginID, deniedPath, pathErr), nil, nil
				}
				resp, err := s.app.ExecBuiltinPlugin(ctx, actor, args.SiteID, pluginID, effectiveArgs, args.TimeoutMS)
				return toolResultOrErr(resp, err)
			},
		),
	}
}

func mcpProxyChainErrorCode(err error) string {
	code := "mcp_proxy_site_unauthorized"
	if coded, ok := errors.AsType[interface {
		error
		ErrorCode() string
	}](err); ok {
		if errCode := strings.TrimSpace(coded.ErrorCode()); errCode != "" {
			code = errCode
		}
	}
	return code
}

func (s *Server) tunnelProxyTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"tunnel_proxy_manage",
			"List, create, update, start, stop, or delete local dual-protocol SOCKS5/HTTP tunnel proxy listeners routed through a managed outlet site via NoOneMux/4.0.",
			"tunnel",
			app.ScopeTunnelManage,
			[]string{"tunnel_proxy.create", "tunnel_proxy.update", "tunnel_proxy.delete", "tunnel_proxy.start", "tunnel_proxy.stop", "mcp.tunnel_proxy_manage"},
			func(ctx context.Context, req *mcp.CallToolRequest, args tunnelProxyManageArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizeControlTool(ctx, actor, "tunnel_proxy_manage", "", app.ScopeTunnelManage, false); denied != nil {
					return denied, nil, nil
				}
				action := strings.ToLower(strings.TrimSpace(args.Action))
				switch action {
				case "list":
					items, err := s.app.ListTunnelProxies(ctx)
					if err != nil {
						return errToolResult(err), nil, nil
					}
					filtered := make([]app.TunnelProxyView, 0, len(items))
					for _, item := range items {
						if _, accessErr := s.app.IsSiteAccessibleToMCP(ctx, item.OutletSiteID); accessErr == nil &&
							s.app.VerifyMCPProxyChainForPrincipal(ctx, item.OutletSiteID) == nil {
							filtered = append(filtered, item)
						}
					}
					anyItems, err := toAnySliceChecked(filtered)
					if err != nil {
						return errToolResult(fmt.Errorf("marshal tool output: %w", err)), nil, nil
					}
					return nil, map[string]any{"proxies": anyItems}, nil
				case "create":
					outletSiteID := strings.TrimSpace(args.OutletSiteID)
					if outletSiteID != "" {
						if _, siteDenied := s.authorizeControlTool(ctx, actor, "tunnel_proxy_manage", outletSiteID, app.ScopeTunnelManage, false); siteDenied != nil {
							return siteDenied, nil, nil
						}
					}
					if permErr := s.app.VerifyMCPProxyChainForPrincipal(ctx, outletSiteID); permErr != nil {
						s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp.tunnel_proxy_manage", outletSiteID, "", mcpProxyChainErrorCode(permErr))
						return errToolResult(permErr), nil, nil
					}
					var ownerTokenID string
					if p := app.MCPPrincipalFromContext(ctx); p != nil && !p.IsPrimary {
						ownerTokenID = p.ID
					}
					autoStart := true
					if args.AutoStart != nil {
						autoStart = *args.AutoStart
					}
					listenPort := 0
					if args.ListenPort != nil {
						listenPort = *args.ListenPort
					}
					genAuth := false
					if args.GenerateAuth != nil {
						genAuth = *args.GenerateAuth
					}
					created, err := s.app.CreateTunnelProxy(ctx, actor, app.TunnelProxyInput{
						Name:                 args.Name,
						OutletSiteID:         outletSiteID,
						ListenHost:           args.ListenHost,
						ListenPort:           listenPort,
						AutoStart:            autoStart,
						ConnectTimeoutMS:     args.ConnectTimeoutMS,
						IdleTimeoutMS:        args.IdleTimeoutMS,
						MaxConcurrentStreams: args.MaxConcurrentStreams,
						ProxyUsername:        args.ProxyUsername,
						ProxyPassword:        args.ProxyPassword,
						GenerateAuth:         genAuth,
						OwnerTokenID:         ownerTokenID,
					})
					if err != nil {
						return errToolResult(err), nil, nil
					}
					m, err := toMapChecked(created)
					if err != nil {
						return errToolResult(fmt.Errorf("marshal tool output: %w", err)), nil, nil
					}
					return nil, map[string]any{"proxy": m}, nil
				case "update", "start", "stop", "delete":
					proxyID := strings.TrimSpace(args.ID)
					existing, err := s.app.GetTunnelProxy(ctx, proxyID)
					if err != nil || existing == nil {
						s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp.tunnel_proxy_manage", "", proxyID, "access_denied")
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					if _, denied := s.authorizeControlTool(ctx, actor, "tunnel_proxy_manage", existing.OutletSiteID, app.ScopeTunnelManage, false); denied != nil {
						return denied, nil, nil
					}
					if permErr := s.app.VerifyMCPProxyChainForPrincipal(ctx, existing.OutletSiteID); permErr != nil {
						s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp.tunnel_proxy_manage", existing.OutletSiteID, proxyID, mcpProxyChainErrorCode(permErr))
						return errToolResult(permErr), nil, nil
					}
					if p := app.MCPPrincipalFromContext(ctx); p != nil && p.ParentTokenID != nil && strings.TrimSpace(*p.ParentTokenID) != "" && existing.OwnerTokenID != p.ID {
						s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp.tunnel_proxy_manage", existing.OutletSiteID, proxyID, "access_denied")
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					switch action {
					case "update":
						name := strings.TrimSpace(args.Name)
						if name == "" {
							name = existing.Name
						}
						targetOutlet := strings.TrimSpace(args.OutletSiteID)
						if targetOutlet == "" {
							targetOutlet = existing.OutletSiteID
						}
						if targetOutlet != existing.OutletSiteID {
							if _, denied := s.authorizeControlTool(ctx, actor, "tunnel_proxy_manage", targetOutlet, app.ScopeTunnelManage, false); denied != nil {
								return denied, nil, nil
							}
							if permErr := s.app.VerifyMCPProxyChainForPrincipal(ctx, targetOutlet); permErr != nil {
								s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp.tunnel_proxy_manage", targetOutlet, proxyID, mcpProxyChainErrorCode(permErr))
								return errToolResult(permErr), nil, nil
							}
						}
						listenHost := strings.TrimSpace(args.ListenHost)
						if listenHost == "" {
							listenHost = existing.ListenHost
						}
						listenPort := existing.ListenPort
						if args.ListenPort != nil {
							listenPort = *args.ListenPort
						}
						autoStart := existing.AutoStart
						if args.AutoStart != nil {
							autoStart = *args.AutoStart
						}
						connectTimeoutMS := args.ConnectTimeoutMS
						if connectTimeoutMS == 0 {
							connectTimeoutMS = existing.ConnectTimeoutMS
						}
						idleTimeoutMS := args.IdleTimeoutMS
						if idleTimeoutMS == 0 {
							idleTimeoutMS = existing.IdleTimeoutMS
						}
						maxStreams := args.MaxConcurrentStreams
						if maxStreams == 0 {
							maxStreams = existing.MaxConcurrentStreams
						}
						genAuth := false
						if args.GenerateAuth != nil {
							genAuth = *args.GenerateAuth
						}
						proxyUser := args.ProxyUsername
						proxyPass := args.ProxyPassword
						if args.GenerateAuth == nil && strings.TrimSpace(proxyUser) == "" && proxyPass == "" {
							proxyUser = existing.ProxyUsername
							proxyPass = existing.ProxyPassword
						}
						updated, err := s.app.UpdateTunnelProxy(ctx, actor, proxyID, app.TunnelProxyInput{
							Name:                 name,
							OutletSiteID:         targetOutlet,
							ListenHost:           listenHost,
							ListenPort:           listenPort,
							AutoStart:            autoStart,
							ConnectTimeoutMS:     connectTimeoutMS,
							IdleTimeoutMS:        idleTimeoutMS,
							MaxConcurrentStreams: maxStreams,
							ProxyUsername:        proxyUser,
							ProxyPassword:        proxyPass,
							GenerateAuth:         genAuth,
							OwnerTokenID:         existing.OwnerTokenID,
						})
						if err != nil {
							return errToolResult(err), nil, nil
						}
						m, err := toMapChecked(updated)
						if err != nil {
							return errToolResult(fmt.Errorf("marshal tool output: %w", err)), nil, nil
						}
						return nil, map[string]any{"proxy": m}, nil
					case "start":
						started, err := s.app.StartTunnelProxy(ctx, actor, proxyID)
						if err != nil {
							return errToolResult(err), nil, nil
						}
						m, err := toMapChecked(started)
						if err != nil {
							return errToolResult(fmt.Errorf("marshal tool output: %w", err)), nil, nil
						}
						return nil, map[string]any{"proxy": m}, nil
					case "stop":
						stopped, err := s.app.StopTunnelProxy(ctx, actor, proxyID)
						if err != nil {
							return errToolResult(err), nil, nil
						}
						m, err := toMapChecked(stopped)
						if err != nil {
							return errToolResult(fmt.Errorf("marshal tool output: %w", err)), nil, nil
						}
						return nil, map[string]any{"proxy": m}, nil
					case "delete":
						if err := s.app.DeleteTunnelProxy(ctx, actor, proxyID); err != nil {
							return errToolResult(err), nil, nil
						}
						return nil, map[string]any{"ok": true, "deleted": true}, nil
					}
				default:
					return errToolResult(fmt.Errorf("%w: action must be list, create, update, start, stop, or delete", app.ErrInvalidInput)), nil, nil
				}
				return errToolResult(fmt.Errorf("%w: action must be list, create, update, start, stop, or delete", app.ErrInvalidInput)), nil, nil
			},
		),
	}
}

func (s *Server) reverseTunnelTools() []ToolSpec {
	if s != nil && s.app != nil {
		s.app.SetProtectedControlPlanePortProvider("mcp", func() []int {
			st := s.Status()
			if !st.Running {
				return nil
			}
			_, portStr, err := net.SplitHostPort(strings.TrimSpace(st.Address))
			if err != nil {
				return nil
			}
			port, err := strconv.Atoi(portStr)
			if err != nil || port < 1 || port > 65535 {
				return nil
			}
			return []int{port}
		})
	}
	return []ToolSpec{
		newToolSpec(
			"reverse_tunnel_manage",
			"List, create, start, stop, or delete reverse port-forwarding rules bound on a managed site via NoOneMux/4.0.",
			"tunnel",
			app.ScopeTunnelManage,
			[]string{"reverse_tunnel.create", "reverse_tunnel.delete", "reverse_tunnel.start", "reverse_tunnel.stop", "mcp.reverse_tunnel_manage"},
			func(ctx context.Context, req *mcp.CallToolRequest, args reverseTunnelManageArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizeControlTool(ctx, actor, "reverse_tunnel_manage", "", app.ScopeTunnelManage, false); denied != nil {
					return denied, nil, nil
				}
				action := strings.ToLower(strings.TrimSpace(args.Action))
				switch action {
				case "list":
					items, err := s.app.ListReverseTunnels(ctx)
					if err != nil {
						return errToolResult(err), nil, nil
					}
					filtered := items[:0]
					for _, item := range items {
						if _, accessErr := s.app.IsSiteAccessibleToMCP(ctx, item.SiteID); accessErr == nil &&
							s.app.VerifyMCPProxyChainForPrincipal(ctx, item.SiteID) == nil {
							filtered = append(filtered, item)
						}
					}
					anyItems, err := toAnySliceChecked(filtered)
					if err != nil {
						return errToolResult(fmt.Errorf("marshal tool output: %w", err)), nil, nil
					}
					return nil, map[string]any{"reverse_tunnels": anyItems}, nil
				case "create":
					siteID := strings.TrimSpace(args.SiteID)
					if siteID != "" {
						if _, denied := s.authorizeControlTool(ctx, actor, "reverse_tunnel_manage", siteID, app.ScopeTunnelManage, false); denied != nil {
							return denied, nil, nil
						}
					}
					if permErr := s.app.VerifyMCPProxyChainForPrincipal(ctx, siteID); permErr != nil {
						s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp.reverse_tunnel_manage", siteID, "", mcpProxyChainErrorCode(permErr))
						return errToolResult(permErr), nil, nil
					}
					created, err := s.app.CreateReverseTunnel(ctx, actor, app.ReverseTunnelInput{
						Name:            args.Name,
						SiteID:          siteID,
						RemoteBindHost:  args.RemoteBindHost,
						RemoteBindPort:  args.RemoteBindPort,
						LocalTargetHost: args.LocalTargetHost,
						LocalTargetPort: args.LocalTargetPort,
						Enabled:         args.Enabled,
					})
					if err != nil {
						return errToolResult(err), nil, nil
					}
					m, err := toMapChecked(created)
					if err != nil {
						return errToolResult(fmt.Errorf("marshal tool output: %w", err)), nil, nil
					}
					return nil, map[string]any{"reverse_tunnel": m}, nil
				case "start", "stop", "delete":
					rtID := strings.TrimSpace(args.ID)
					rt, err := s.app.GetReverseTunnel(ctx, rtID)
					if err != nil || rt == nil {
						s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp.reverse_tunnel_manage", "", rtID, "access_denied")
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					if _, denied := s.authorizeControlTool(ctx, actor, "reverse_tunnel_manage", rt.SiteID, app.ScopeTunnelManage, false); denied != nil {
						return denied, nil, nil
					}
					if permErr := s.app.VerifyMCPProxyChainForPrincipal(ctx, rt.SiteID); permErr != nil {
						s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp.reverse_tunnel_manage", rt.SiteID, rtID, mcpProxyChainErrorCode(permErr))
						return errToolResult(permErr), nil, nil
					}
					switch action {
					case "start":
						started, err := s.app.StartReverseTunnel(ctx, actor, rtID)
						if err != nil {
							return errToolResult(err), nil, nil
						}
						m, err := toMapChecked(started)
						if err != nil {
							return errToolResult(fmt.Errorf("marshal tool output: %w", err)), nil, nil
						}
						return nil, map[string]any{"reverse_tunnel": m}, nil
					case "stop":
						stopped, err := s.app.StopReverseTunnel(ctx, actor, rtID)
						if err != nil {
							return errToolResult(err), nil, nil
						}
						m, err := toMapChecked(stopped)
						if err != nil {
							return errToolResult(fmt.Errorf("marshal tool output: %w", err)), nil, nil
						}
						return nil, map[string]any{"reverse_tunnel": m}, nil
					case "delete":
						if err := s.app.DeleteReverseTunnel(ctx, actor, rtID); err != nil {
							return errToolResult(err), nil, nil
						}
						return nil, map[string]any{"ok": true, "deleted": true}, nil
					}
				default:
					return errToolResult(fmt.Errorf("%w: action must be list, create, start, stop, or delete", app.ErrInvalidInput)), nil, nil
				}
				return errToolResult(fmt.Errorf("%w: action must be list, create, start, stop, or delete", app.ErrInvalidInput)), nil, nil
			},
		),
	}
}
