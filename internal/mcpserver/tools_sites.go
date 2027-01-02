package mcpserver

import (
	"context"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/cmdexec"
	"noone/internal/comm/traffic"
	"noone/internal/dbmanager"
	"noone/internal/fsmanager"
	"noone/internal/httpdownload"
	"noone/internal/httprepeater"
	"noone/internal/javagen"
	"noone/internal/opsec"
	"noone/internal/portscan"
	"noone/internal/privilege"
	"noone/internal/procnet"
	"noone/internal/recon"
	"noone/internal/scriptgen"
	"noone/internal/store"
)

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
	RelayPipelineID   string                  `json:"relay_pipeline_id,omitempty" jsonschema:"Optional ID of a relay pipeline for pre-request token fetch, cookie sync, or request signing"`
	RelayVars         map[string]string       `json:"relay_vars,omitempty" jsonschema:"Optional key-value input variables for the bound relay pipeline"`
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
	RelayPipelineID   *string                 `json:"relay_pipeline_id,omitempty" jsonschema:"Optional relay pipeline library ID (empty string clears binding; omit to preserve existing)"`
	RelayVars         map[string]string       `json:"relay_vars,omitempty" jsonschema:"Optional relay pipeline input variables (pass {} to clear; omit to preserve existing)"`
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

type mcpSubtokenManageArgs struct {
	Action               string   `json:"action" jsonschema:"Management action: list, create, or revoke"`
	TokenID              string   `json:"token_id,omitempty" jsonschema:"Sub-token ID to revoke (required when action is revoke)"`
	Name                 string   `json:"name,omitempty" jsonschema:"Human-readable sub-token name (required when action is create)"`
	AllowedSiteIDs       []string `json:"allowed_site_ids,omitempty" jsonschema:"Non-empty subset of site IDs accessible to the parent token (required when action is create)"`
	ControlScopes        []string `json:"control_scopes,omitempty" jsonschema:"Optional attenuated subset of parent control_scopes (cannot include mcp:token_issue)"`
	PluginScopes         []string `json:"plugin_scopes,omitempty" jsonschema:"Optional attenuated subset of plugin scopes authorized for worker execution"`
	AllowedRoots         []string `json:"allowed_roots,omitempty" jsonschema:"Optional filesystem root prefixes; required and must be within parent allowed_roots when parent has non-empty allowed_roots"`
	TTLSeconds           int      `json:"ttl_seconds,omitempty" jsonschema:"Sub-token time-to-live in seconds (60-86400, default 1800; capped to parent expires_at)"`
	AutoBindCreatedSites bool     `json:"auto_bind_created_sites,omitempty" jsonschema:"Automatically bind newly created or imported sites to this sub-token when site:manage is granted"`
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
			app.ScopeSiteRead,
			nil,
			func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyArgs) (*mcp.CallToolResult, map[string]any, error) {
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizeControlTool(ctx, actor, "list_sites", "", app.ScopeSiteRead, true); denied != nil {
					return denied, nil, nil
				}
				sites, err := s.app.ListSites(ctx, false)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				out := make([]map[string]any, 0, len(sites))
				for _, st := range sites {
					if _, accessErr := s.app.IsSiteAccessibleToMCP(ctx, st.ID); accessErr == nil {
						out = append(out, s.enrichMCPSite(ctx, st))
					}
				}
				return nil, map[string]any{"sites": out}, nil
			},
		),
		newToolSpec(
			"get_site",
			"Get metadata and current plugin authorizations for a single website.",
			"site_onboarding",
			app.ScopeSiteRead,
			nil,
			func(ctx context.Context, _ *mcp.CallToolRequest, args siteIDArgs) (*mcp.CallToolResult, map[string]any, error) {
				actor := actorFromCtx(ctx)
				site, denied := s.authorizeControlTool(ctx, actor, "get_site", args.SiteID, app.ScopeSiteRead, true)
				if denied != nil {
					return denied, nil, nil
				}
				if site == nil {
					s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp.get_site", "", "", "access_denied")
					return errToolResult(app.ErrAccessDenied), nil, nil
				}
				return nil, map[string]any{"site": s.enrichMCPSite(ctx, *site)}, nil
			},
		),
		newToolSpec(
			"create_site",
			"Create a new managed website (java, php, dotnet, nodejs, or asp) paired with a traffic profile (traffic_profile_id, defaulting to nnep-http-raw-v1). The site inherits the profile's connection password/PSK and HTTP contract from the local workspace database. Supports optional custom_headers and custom_query_params for traffic gates.",
			"site_onboarding",
			app.ScopeSiteManage,
			[]string{"site.create", "mcp.create_site"},
			func(ctx context.Context, _ *mcp.CallToolRequest, args createSiteArgs) (*mcp.CallToolResult, map[string]any, error) {
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizeControlTool(ctx, actor, "create_site", "", app.ScopeSiteManage, false); denied != nil {
					return denied, nil, nil
				}
				if proxySiteID := strings.TrimSpace(args.ProxySiteID); proxySiteID != "" {
					if permErr := s.app.VerifyMCPProxyChainForPrincipal(ctx, proxySiteID); permErr != nil {
						s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp.create_site", proxySiteID, "", mcpProxyChainErrorCode(permErr))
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
					RelayPipelineID:   args.RelayPipelineID,
					RelayVars:         args.RelayVars,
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
			app.ScopeSiteManage,
			[]string{"site.update", "mcp.update_site"},
			func(ctx context.Context, _ *mcp.CallToolRequest, args updateSiteArgs) (*mcp.CallToolResult, map[string]any, error) {
				actor := actorFromCtx(ctx)
				curSite, denied := s.authorizeControlTool(ctx, actor, "update_site", args.SiteID, app.ScopeSiteManage, false)
				if denied != nil {
					return denied, nil, nil
				}
				if curSite == nil {
					s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp.update_site", "", "", "access_denied")
					return errToolResult(app.ErrAccessDenied), nil, nil
				}
				var checkProxySiteID string
				if args.ProxySiteID != nil {
					checkProxySiteID = strings.TrimSpace(*args.ProxySiteID)
				} else if args.ProxyMode != nil {
					mode := strings.ToLower(strings.TrimSpace(*args.ProxyMode))
					if mode == "site_proxy" || mode == "site" {
						checkProxySiteID = strings.TrimSpace(curSite.ProxySiteID)
					}
				}
				if checkProxySiteID != "" {
					if permErr := s.app.VerifyMCPProxyChainForPrincipal(ctx, checkProxySiteID); permErr != nil {
						s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp.update_site", checkProxySiteID, "", mcpProxyChainErrorCode(permErr))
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
				in.RelayPipelineID = args.RelayPipelineID
				if args.RelayVars != nil {
					rv := args.RelayVars
					in.RelayVars = &rv
				}
				site, err := s.app.UpdateSiteAs(ctx, actor, args.SiteID, in)
				if err != nil {
					return mapToolError(err), nil, nil
				}
				return nil, map[string]any{"site": s.enrichMCPSite(ctx, *site)}, nil
			},
		),
		newToolSpec(
			"download_script",
			"Compile only the requested deployment script with an optional traffic profile and save it in the workspace. The operation updates pending_hash and does not change the site's online connection profile or deployed hash.",
			"site_onboarding",
			app.ScopeSiteManage,
			[]string{"site.download_script", "mcp.download_script"},
			func(ctx context.Context, _ *mcp.CallToolRequest, args downloadScriptArgs) (*mcp.CallToolResult, map[string]any, error) {
				actor := actorFromCtx(ctx)
				curSite, denied := s.authorizeControlTool(ctx, actor, "download_script", args.SiteID, app.ScopeSiteManage, false)
				if denied != nil {
					return denied, nil, nil
				}
				if curSite == nil {
					s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp.download_script", "", "", "access_denied")
					return errToolResult(app.ErrAccessDenied), nil, nil
				}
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
					return mapToolError(err), nil, nil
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
			app.ScopeSiteManage,
			[]string{"site.deployment.confirm", "mcp.confirm_deployment"},
			func(ctx context.Context, _ *mcp.CallToolRequest, args confirmDeploymentArgs) (*mcp.CallToolResult, map[string]any, error) {
				actor := actorFromCtx(ctx)
				curSite, denied := s.authorizeControlTool(ctx, actor, "confirm_deployment", args.SiteID, app.ScopeSiteManage, false)
				if denied != nil {
					return denied, nil, nil
				}
				if curSite == nil {
					s.app.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "mcp.confirm_deployment", "", "", "access_denied")
					return errToolResult(app.ErrAccessDenied), nil, nil
				}
				site, err := s.app.ConfirmDeployment(ctx, actor, args.SiteID, args.TrafficProfileHash)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return nil, map[string]any{"site": s.enrichMCPSite(ctx, *site)}, nil
			},
		),
		newToolSpec(
			"export_site_share_links",
			"Export one or more active sites as self-contained noone://site/v1/... share links containing full NNEP/5.0 connection credentials, inline traffic profile, headers, query parameters, TLS settings, and optional proxy URL.",
			"site_onboarding",
			app.ScopeSiteShare,
			[]string{"site.share", "mcp.export_site_share_links"},
			func(ctx context.Context, _ *mcp.CallToolRequest, args exportSiteShareLinksArgs) (*mcp.CallToolResult, map[string]any, error) {
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizeControlTool(ctx, actor, "export_site_share_links", "", app.ScopeSiteShare, false); denied != nil {
					return denied, nil, nil
				}
				for _, rawID := range args.SiteIDs {
					sid := strings.TrimSpace(rawID)
					if sid == "" {
						continue
					}
					if _, denied := s.authorizeControlTool(ctx, actor, "export_site_share_links", sid, app.ScopeSiteShare, false); denied != nil {
						return denied, nil, nil
					}
				}
				includeProxy := true
				if args.IncludeProxy != nil {
					includeProxy = *args.IncludeProxy
				}
				items, err := s.app.BuildSiteShareLinksAs(ctx, actor, app.CreateSiteShareLinksInput{
					SiteIDs:      args.SiteIDs,
					IncludeProxy: includeProxy,
				})
				if err != nil {
					return mapToolError(err), nil, nil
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
			app.ScopeSiteManage,
			[]string{"site.import", "mcp.import_site_share_links"},
			func(ctx context.Context, _ *mcp.CallToolRequest, args importSiteShareLinksArgs) (*mcp.CallToolResult, map[string]any, error) {
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizeControlTool(ctx, actor, "import_site_share_links", "", app.ScopeSiteManage, false); denied != nil {
					return denied, nil, nil
				}
				conflictPolicy := strings.TrimSpace(args.ConflictPolicy)
				if conflictPolicy == "" {
					conflictPolicy = app.ShareConflictUpdateExisting
				}
				proxyMode := strings.TrimSpace(args.ProxyMode)
				if proxyMode == "" {
					proxyMode = app.ShareProxyKeep
				}
				res, err := s.app.ImportSiteShareLinksAs(ctx, actor, app.ImportSiteShareInput{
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
			app.ScopeTrafficRead,
			nil,
			func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyArgs) (*mcp.CallToolResult, map[string]any, error) {
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizeControlTool(ctx, actor, "list_traffic_profiles", "", app.ScopeTrafficRead, true); denied != nil {
					return denied, nil, nil
				}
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
			app.ScopeTrafficRead,
			nil,
			func(ctx context.Context, _ *mcp.CallToolRequest, args previewTrafficProfileArgs) (*mcp.CallToolResult, map[string]any, error) {
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizeControlTool(ctx, actor, "preview_traffic_profile", "", app.ScopeTrafficRead, true); denied != nil {
					return denied, nil, nil
				}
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

func (s *Server) mcpAdminTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"mcp_subtoken_manage",
			"List, issue, or revoke short-lived attenuated worker MCP sub-tokens scoped to specific sites, scopes, and filesystem roots.",
			"mcp_admin",
			app.ScopeMCPTokenIssue,
			[]string{"mcp_subtoken.create", "mcp_subtoken.revoke", "mcp.mcp_subtoken_manage"},
			func(ctx context.Context, req *mcp.CallToolRequest, args mcpSubtokenManageArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizeControlTool(ctx, actor, "mcp_subtoken_manage", "", app.ScopeMCPTokenIssue, true); denied != nil {
					return denied, nil, nil
				}
				switch strings.ToLower(strings.TrimSpace(args.Action)) {
				case "list":
					items, err := s.app.ListMCPSubTokensForPrincipal(ctx)
					if err != nil {
						return errToolResult(err), nil, nil
					}
					anyItems, err := toAnySliceChecked(items)
					if err != nil {
						return errToolResult(fmt.Errorf("marshal tool output: %w", err)), nil, nil
					}
					return nil, map[string]any{"subtokens": anyItems}, nil
				case "create":
					issued, err := s.app.IssueMCPSubToken(ctx, actor, app.IssueMCPSubTokenInput{
						Name:                 args.Name,
						AllowedSiteIDs:       args.AllowedSiteIDs,
						ControlScopes:        args.ControlScopes,
						PluginScopes:         args.PluginScopes,
						AllowedRoots:         args.AllowedRoots,
						TTLSeconds:           args.TTLSeconds,
						AutoBindCreatedSites: args.AutoBindCreatedSites,
					})
					if err != nil {
						return errToolResult(err), nil, nil
					}
					m, err := toMapChecked(issued)
					if err != nil {
						return errToolResult(fmt.Errorf("marshal tool output: %w", err)), nil, nil
					}
					return nil, map[string]any{
						"subtoken": m,
						"token":    issued.Token,
					}, nil
				case "revoke":
					if err := s.app.RevokeMCPSubTokenForPrincipal(ctx, actor, args.TokenID); err != nil {
						return errToolResult(err), nil, nil
					}
					return nil, map[string]any{
						"ok":       true,
						"revoked":  true,
						"token_id": strings.TrimSpace(args.TokenID),
					}, nil
				default:
					return errToolResult(fmt.Errorf("%w: action must be list, create, or revoke", app.ErrInvalidInput)), nil, nil
				}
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
				return okToolResult(resp)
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
				return okToolResult(resp)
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
				return okToolResult(resp)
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
				return okToolResult(resp)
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
				return okToolResult(resp)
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
				return okToolResult(resp)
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
				return okToolResult(resp)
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
				result, err := toMapChecked(resp)
				if err != nil {
					return errToolResult(fmt.Errorf("marshal tool output: %w", err)), nil, nil
				}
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
			Message: "OPSEC mode blocked command execution; disable OPSEC in the warning or while creating the site connection to continue",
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
