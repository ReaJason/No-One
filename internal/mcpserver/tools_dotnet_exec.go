package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/dotnetexec"
	"noone/internal/fsmanager"
	"noone/internal/opsec"
	"noone/internal/store"
)

func checkMCPAllowedRoots(candidate string, allowedRoots []string) error {
	if len(allowedRoots) == 0 {
		return nil
	}
	if err := dotnetexec.CheckAllowedRoots(candidate, allowedRoots); err != nil {
		return err
	}
	hasUNCRoot := slices.ContainsFunc(allowedRoots, func(r string) bool {
		return strings.HasPrefix(strings.TrimSpace(r), `\\`)
	})
	if !hasUNCRoot {
		if err := fsmanager.CheckAllowedRoots(candidate, allowedRoots); err != nil {
			return dotnetexec.NewError("path_not_allowed", "path outside allowed_roots: "+err.Error())
		}
	}
	return nil
}

type inspectDotNetCodeExecArgs struct {
	SiteID         string `json:"site_id" jsonschema:"Target .NET site ID (requires codeexec:read authorization)"`
	IncludeHistory bool   `json:"include_history,omitempty" jsonschema:"Include recent local SQLite .NET code execution history entries"`
	Panel          string `json:"panel,omitempty" jsonschema:"Optional history panel filter when include_history is true: assembly, snippet, interop, bundle, or native"`
	Limit          int    `json:"limit,omitempty" jsonschema:"Maximum history entries to return when include_history is true (default 20, max 200)"`
	ProbeLive      bool   `json:"probe_live,omitempty" jsonschema:"When true, query live remote compiler, assembly, bundle, and interop handle counts (default false)"`
}

type inspectDotNetAssemblyArgs struct {
	SiteID          string                 `json:"site_id" jsonschema:"Target .NET site ID (requires codeexec:read authorization)"`
	Action          string                 `json:"action,omitempty" jsonschema:"Action: inspect (default) or list_handles"`
	AsmID           string                 `json:"asm_id,omitempty" jsonschema:"Loaded assembly handle ID (asm_*) for inspect"`
	PayloadBase64   string                 `json:"payload_base64,omitempty" jsonschema:"Base64-encoded IL assembly bytes (max 512 KiB inline under codeexec:read; net8 collectible ALC only)"`
	PayloadHex      string                 `json:"payload_hex,omitempty" jsonschema:"Hex-encoded IL assembly bytes (max 512 KiB inline under codeexec:read; net8 collectible ALC only)"`
	ArtifactID      string                 `json:"artifact_id,omitempty" jsonschema:"Cached snippet artifact ID (dna_*) returned by run_dotnet_snippet"`
	Parent          *dotnetexec.ParentSpec `json:"parent,omitempty" jsonschema:"Structured parent load context spec (target_default, bcl_only, or bundle)"`
	ParentKind      string                 `json:"parent_kind,omitempty" jsonschema:"Parent load context policy: target_default (default), bcl_only, or bundle"`
	ParentBundleID  string                 `json:"parent_bundle_id,omitempty" jsonschema:"Parent bundle ID when parent_kind is bundle"`
	ParentBundleIDs []string               `json:"parent_bundle_ids,omitempty" jsonschema:"Parent bundle IDs when parent_kind is bundle"`
	Offset          int                    `json:"offset,omitempty" jsonschema:"Pagination offset for returned types"`
	Limit           int                    `json:"limit,omitempty" jsonschema:"Pagination limit for returned types (max 500)"`
	Query           string                 `json:"query,omitempty" jsonschema:"Optional substring filter for assembly types"`
	IncludeMethods  *bool                  `json:"include_methods,omitempty" jsonschema:"Include method names per type"`
}

type runDotNetAssemblyArgs struct {
	SiteID          string                 `json:"site_id" jsonschema:"Target .NET site ID (requires codeexec:manage authorization)"`
	Action          string                 `json:"action,omitempty" jsonschema:"Action: invoke (default), run_main, or unload"`
	AsmID           string                 `json:"asm_id,omitempty" jsonschema:"Loaded assembly handle ID (asm_*) for invoke, run_main, or unload"`
	PayloadBase64   string                 `json:"payload_base64,omitempty" jsonschema:"Base64-encoded IL assembly bytes (max 16 MiB; auto-chunked via blob_stage above 512 KiB)"`
	PayloadHex      string                 `json:"payload_hex,omitempty" jsonschema:"Hex-encoded IL assembly bytes (max 16 MiB)"`
	ArtifactID      string                 `json:"artifact_id,omitempty" jsonschema:"Cached snippet artifact ID (dna_*)"`
	TypeName        string                 `json:"type_name,omitempty" jsonschema:"Target type full name or simple name to invoke"`
	Method          string                 `json:"method,omitempty" jsonschema:"Method name to invoke (defaults to EntryPoint/Main when run_main)"`
	Args            []string               `json:"args,omitempty" jsonschema:"String arguments converted to method parameter types or passed to Main(string[])"`
	Parent          *dotnetexec.ParentSpec `json:"parent,omitempty" jsonschema:"Structured parent load context spec (target_default, bcl_only, or bundle)"`
	ParentKind      string                 `json:"parent_kind,omitempty" jsonschema:"Parent load context policy: target_default (default), bcl_only, or bundle"`
	ParentBundleID  string                 `json:"parent_bundle_id,omitempty" jsonschema:"Parent bundle ID when parent_kind is bundle"`
	ParentBundleIDs []string               `json:"parent_bundle_ids,omitempty" jsonschema:"Parent bundle IDs when parent_kind is bundle"`
	CaptureConsole  *bool                  `json:"capture_console,omitempty" jsonschema:"Capture Console.Out and Console.Error during invocation (default true)"`
	TimeoutMS       uint32                 `json:"timeout_ms,omitempty" jsonschema:"Execution timeout in milliseconds (default 30000, max 180000)"`
	Force           bool                   `json:"force,omitempty" jsonschema:"Force unload when action is unload"`
}

type runDotNetSnippetArgs struct {
	SiteID               string            `json:"site_id" jsonschema:"Target .NET site ID (requires codeexec:manage authorization)"`
	Mode                 string            `json:"mode,omitempty" jsonschema:"Snippet mode: body (default) or class"`
	Source               string            `json:"source,omitempty" jsonschema:"C# source code or full class compilation unit"`
	Body                 string            `json:"body,omitempty" jsonschema:"C# method body when mode is body and source is omitted"`
	Imports              []string          `json:"imports,omitempty" jsonschema:"Additional C# using namespaces"`
	References           []string          `json:"references,omitempty" jsonschema:"Bundle IDs (bnd_*) or target assembly paths (checked against allowed_roots)"`
	IncludeAppReferences *bool             `json:"include_app_references,omitempty" jsonschema:"Include target AppDomain/ALC loaded assembly references during compilation"`
	ClassName            string            `json:"class_name,omitempty" jsonschema:"Optional entry class name for class mode"`
	Method               string            `json:"method,omitempty" jsonschema:"Optional method name for class mode"`
	Args                 []string          `json:"args,omitempty" jsonschema:"String[] Args injected into snippet"`
	Params               map[string]string `json:"params,omitempty" jsonschema:"Dictionary<string,string> Params injected into snippet"`
	AllowDefaultToString bool              `json:"allow_default_to_string,omitempty" jsonschema:"Allow class mode snippets that do not override Object.ToString()"`
	CaptureConsole       *bool             `json:"capture_console,omitempty" jsonschema:"Capture Console.Out and Console.Error (default false for body mode, true for class mode)"`
	CompileOnly          bool              `json:"compile_only,omitempty" jsonschema:"Compile without executing and cache artifact ID"`
	TimeoutMS            uint32            `json:"timeout_ms,omitempty" jsonschema:"Compile timeout in milliseconds (default 10000, max 30000)"`
	ExecTimeoutMS        uint32            `json:"exec_timeout_ms,omitempty" jsonschema:"Execution timeout in milliseconds (default 10000, max 60000)"`
}

type manageDotNetCompilerArgs struct {
	SiteID     string `json:"site_id" jsonschema:"Target .NET site ID (status requires codeexec:read; install/uninstall require codeexec:manage)"`
	Action     string `json:"action" jsonschema:"Action: status, install, or uninstall"`
	PackBase64 string `json:"pack_base64,omitempty" jsonschema:"Optional base64-encoded Roslyn compiler pack ZIP (defaults to control-plane NOONE_DOTNET_ROSLYN_PACK or ~/.noone/assets/dotnet-code-exec/roslyn-net8/roslyn-net8.zip)"`
	Force      bool   `json:"force,omitempty" jsonschema:"Force reinstall or unload"`
}

func (a manageDotNetCompilerArgs) opsecOperationID() string {
	switch strings.ToLower(strings.TrimSpace(a.Action)) {
	case "status", "compiler_status":
		return opsec.OperationDotNetCodeExecInspect
	default:
		return opsec.OperationDotNetCodeExecCompilerInstall
	}
}

type manageDotNetInteropToolArgs struct {
	SiteID   string `json:"site_id" jsonschema:"Target .NET site ID (requires codeexec:manage authorization)"`
	Action   string `json:"action" jsonschema:"Action: status, list_handles, list_leases, bridge_status, bridge_release, release_handle, or cleanup"`
	LibID    string `json:"lib_id,omitempty" jsonschema:"Loaded native library handle ID (lib_*)"`
	HandleID string `json:"handle_id,omitempty" jsonschema:"Handle ID (lib_* or mem_*) for release_handle"`
	LeaseID  string `json:"lease_id,omitempty" jsonschema:"Cross-plugin tools:interop lease ID"`
	Force    bool   `json:"force,omitempty" jsonschema:"Force release even when active leases exist"`
}

type invokeDotNetNativeArgs struct {
	SiteID           string                     `json:"site_id" jsonschema:"Target .NET site ID (requires native:execute authorization)"`
	Action           string                     `json:"action" jsonschema:"Action: call, invoke, load_library, get_export, release_library, unload_library, release_handle, alloc, free, alloc_string, read_memory, write_memory, read_string, write_string, read_cstring, write_cstring, get_last_error, list_handles, or list_leases"`
	Library          string                     `json:"library,omitempty" jsonschema:"Native library name or target path (paths and .dll/.so/.dylib filenames checked against allowed_roots)"`
	LibID            string                     `json:"lib_id,omitempty" jsonschema:"Loaded library handle ID (lib_*)"`
	Symbol           string                     `json:"symbol,omitempty" jsonschema:"Exported native symbol name"`
	FnPtr            string                     `json:"fn_ptr,omitempty" jsonschema:"Hex function pointer address"`
	CallingConv      string                     `json:"calling_conv,omitempty" jsonschema:"Calling convention: cdecl (default) or stdcall (Windows x86)"`
	ReturnType       string                     `json:"return_type,omitempty" jsonschema:"Return ABI type: void, int32, int64, pointer, cstring, wide_string, bool, bool32/winbool, float, double, etc."`
	Args             []app.DotNetInteropArgSpec `json:"args,omitempty" jsonschema:"Typed C-ABI call arguments [{type, value}] (supports bool32/winbool)"`
	CaptureLastError bool                       `json:"capture_last_error,omitempty" jsonschema:"Capture Marshal.GetLastWin32Error / errno immediately after call"`
	Size             int                        `json:"size,omitempty" jsonschema:"Byte size for alloc"`
	Wide             bool                       `json:"wide,omitempty" jsonschema:"Use UTF-16LE wide string instead of UTF-8"`
	Value            string                     `json:"value,omitempty" jsonschema:"String value for alloc_string, write_string, or write_cstring"`
	HandleID         string                     `json:"handle_id,omitempty" jsonschema:"Memory or library handle ID"`
	MemID            string                     `json:"mem_id,omitempty" jsonschema:"Allocated memory block handle ID (mem_*)"`
	Address          string                     `json:"address,omitempty" jsonschema:"Hex memory address"`
	Offset           int                        `json:"offset,omitempty" jsonschema:"Byte offset within memory allocation"`
	Length           int                        `json:"length,omitempty" jsonschema:"Byte length for read_memory or string read"`
	DataB64          string                     `json:"data_b64,omitempty" jsonschema:"Base64 bytes for write_memory"`
	Hex              string                     `json:"hex,omitempty" jsonschema:"Hex bytes for write_memory"`
	Force            bool                       `json:"force,omitempty" jsonschema:"Force release"`
}

type loadDotNetBundleArgs struct {
	SiteID          string                 `json:"site_id" jsonschema:"Target .NET site ID (requires codeexec:manage authorization)"`
	Mode            string                 `json:"mode" jsonschema:"Load mode: disk or memory"`
	Path            string                 `json:"path,omitempty" jsonschema:"Target .dll, .zip, or .nupkg file path when mode is disk (checked against allowed_roots)"`
	BundleBytesB64  string                 `json:"bundle_bytes_b64,omitempty" jsonschema:"Base64-encoded bundle archive or assembly bytes when mode is memory (chunked via blob_stage above 256 KiB)"`
	ArtifactID      string                 `json:"artifact_id,omitempty" jsonschema:"Cached snippet artifact ID (dna_*) when mode is memory"`
	Label           string                 `json:"label,omitempty" jsonschema:"Human-readable bundle label"`
	TFM             string                 `json:"tfm,omitempty" jsonschema:"Optional preferred target framework moniker for .nupkg selection (e.g. net8.0, net45)"`
	Parent          *dotnetexec.ParentSpec `json:"parent,omitempty" jsonschema:"Structured parent load context spec"`
	ParentKind      string                 `json:"parent_kind,omitempty" jsonschema:"Parent context policy: target_default, bcl_only, or bundle"`
	ParentBundleID  string                 `json:"parent_bundle_id,omitempty" jsonschema:"Parent bundle ID when parent_kind is bundle"`
	ParentBundleIDs []string               `json:"parent_bundle_ids,omitempty" jsonschema:"Parent bundle IDs when parent_kind is bundle"`
}

type inspectDotNetBundleArgs struct {
	SiteID       string `json:"site_id" jsonschema:"Target .NET site ID (requires codeexec:read authorization)"`
	Action       string `json:"action" jsonschema:"Action: list_bundles, inspect, list_assemblies, list_types, list_resources, or describe"`
	BundleID     string `json:"bundle_id,omitempty" jsonschema:"Mounted bundle handle ID (bnd_*)"`
	AssemblyName string `json:"assembly_name,omitempty" jsonschema:"Assembly name filter inside bundle"`
	TypeName     string `json:"type_name,omitempty" jsonschema:"Type full name for describe"`
	ResourceName string `json:"resource_name,omitempty" jsonschema:"Resource name for describe"`
	Query        string `json:"query,omitempty" jsonschema:"Substring filter for list_types"`
	Offset       int    `json:"offset,omitempty" jsonschema:"Pagination offset for list_types"`
	Limit        int    `json:"limit,omitempty" jsonschema:"Pagination limit for list_types (max 500)"`
}

type invokeDotNetBundleArgs struct {
	SiteID         string   `json:"site_id" jsonschema:"Target .NET site ID (requires codeexec:manage authorization)"`
	Action         string   `json:"action,omitempty" jsonschema:"Action: invoke (default) or run_main"`
	BundleID       string   `json:"bundle_id" jsonschema:"Mounted bundle handle ID (bnd_*)"`
	AssemblyName   string   `json:"assembly_name,omitempty" jsonschema:"Target assembly simple name inside bundle"`
	TypeName       string   `json:"type_name,omitempty" jsonschema:"Target type name to invoke"`
	Method         string   `json:"method,omitempty" jsonschema:"Target method name"`
	Args           []string `json:"args,omitempty" jsonschema:"String arguments converted to method parameter types or passed to Main(string[])"`
	CaptureConsole *bool    `json:"capture_console,omitempty" jsonschema:"Capture Console.Out and Console.Error (default true)"`
	TimeoutMS      uint32   `json:"timeout_ms,omitempty" jsonschema:"Execution timeout in milliseconds (default 30000, max 180000)"`
}

type unloadDotNetBundleArgs struct {
	SiteID   string `json:"site_id" jsonschema:"Target .NET site ID (requires codeexec:manage authorization)"`
	BundleID string `json:"bundle_id" jsonschema:"Mounted bundle handle ID (bnd_*) or '*' to unload all"`
	Force    bool   `json:"force,omitempty" jsonschema:"Force unload even when active leases exist"`
}

func (s *Server) dotNetCodeExecTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"inspect_dotnet_code_exec",
			"Inspect local .NET code execution readiness, connector primitives (host_ctx/blob_stage/plugin_pin), Roslyn/CodeDom compiler state, active assemblies/bundles/interop handles, optional local SQLite history (include_history), and optional live remote counts (probe_live). Snapshot summary is included only with diag:read scope (otherwise snapshot_omitted=true).",
			"dotnet_code_exec",
			app.ScopeCodeExecRead,
			[]string{"dotnet.code_exec.inspect", "mcp.inspect_dotnet_code_exec"},
			func(ctx context.Context, req *mcp.CallToolRequest, args inspectDotNetCodeExecArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				_, denied := s.authorizePluginTool(ctx, actor, "inspect_dotnet_code_exec", args.SiteID, "", app.ScopeCodeExecRead)
				if denied != nil {
					return denied, nil, nil
				}
				scopes, _, _, expired := s.app.EffectiveSitePluginPermission(ctx, args.SiteID)
				hasDiagRead := !expired && slices.Contains(scopes, app.ScopeDiagRead)
				var (
					status *app.DotNetExecStatusData
					err    error
				)
				if args.ProbeLive {
					status, err = s.app.ProbeDotNetExecLiveStatus(ctx, actor, args.SiteID, hasDiagRead)
				} else {
					status, err = s.app.GetDotNetExecStatusWithOptions(ctx, actor, args.SiteID, hasDiagRead)
				}
				if err != nil {
					return toolResultOrErr(nil, err)
				}
				if args.IncludeHistory {
					limit := args.Limit
					if limit <= 0 {
						limit = 20
					}
					entries, herr := s.app.ListDotNetExecHistory(ctx, actor, args.SiteID, store.DotNetExecHistoryQuery{
						Panel:           strings.TrimSpace(args.Panel),
						Limit:           limit,
						IncludeResponse: "none",
					})
					if herr != nil {
						return toolResultOrErr(nil, herr)
					}
					status.History = entries
				}
				return toolResultOrErr(status, nil)
			},
		),
		newToolSpec(
			"inspect_dotnet_assembly",
			"Inspect an inline (<= 512 KiB on net8 collectible ALC), cached artifact, or loaded .NET assembly's metadata and types, or list active assembly handles (asm_*) on a .NET target site. Requires codeexec:read authorization.",
			"dotnet_code_exec",
			app.ScopeCodeExecRead,
			[]string{"dotnet.code_exec.inspect", "mcp.inspect_dotnet_assembly"},
			func(ctx context.Context, req *mcp.CallToolRequest, args inspectDotNetAssemblyArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				_, denied := s.authorizePluginTool(ctx, actor, "inspect_dotnet_assembly", args.SiteID, "", app.ScopeCodeExecRead)
				if denied != nil {
					return denied, nil, nil
				}
				act := strings.ToLower(strings.TrimSpace(args.Action))
				if act != "" && act != "inspect" && act != "list_handles" {
					return errToolResult(dotnetexec.NewError("invalid_input", fmt.Sprintf("action %q is not permitted on inspect_dotnet_assembly; allowed actions are inspect and list_handles (use run_dotnet_assembly for unload)", args.Action))), nil, nil
				}
				resp, err := s.app.InspectDotNetAssembly(ctx, actor, args.SiteID, app.DotNetAssemblyInspectInput{
					Action:          args.Action,
					AsmID:           args.AsmID,
					PayloadBase64:   args.PayloadBase64,
					PayloadHex:      args.PayloadHex,
					ArtifactID:      args.ArtifactID,
					Parent:          args.Parent,
					ParentKind:      args.ParentKind,
					ParentBundleID:  args.ParentBundleID,
					ParentBundleIDs: args.ParentBundleIDs,
					Offset:          args.Offset,
					Limit:           args.Limit,
					Query:           args.Query,
					IncludeMethods:  args.IncludeMethods,
				})
				return toolResultOrErr(resp, err)
			},
		),
		newToolSpec(
			"run_dotnet_assembly",
			"Load an IL-only .NET assembly in memory (auto-chunking via blob_stage above 512 KiB) and invoke a method or Main entry point with Console capture, or unload an assembly handle on a .NET target site. Requires codeexec:manage authorization.",
			"dotnet_code_exec",
			app.ScopeCodeExecManage,
			[]string{"dotnet.code_exec.assembly", "mcp.run_dotnet_assembly"},
			func(ctx context.Context, req *mcp.CallToolRequest, args runDotNetAssemblyArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				_, denied := s.authorizePluginTool(ctx, actor, "run_dotnet_assembly", args.SiteID, "", app.ScopeCodeExecManage)
				if denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.InvokeDotNetAssembly(ctx, actor, args.SiteID, app.DotNetAssemblyInvokeInput{
					Action:          args.Action,
					AsmID:           args.AsmID,
					PayloadBase64:   args.PayloadBase64,
					PayloadHex:      args.PayloadHex,
					ArtifactID:      args.ArtifactID,
					TypeName:        args.TypeName,
					Method:          args.Method,
					Args:            args.Args,
					Parent:          args.Parent,
					ParentKind:      args.ParentKind,
					ParentBundleID:  args.ParentBundleID,
					ParentBundleIDs: args.ParentBundleIDs,
					CaptureConsole:  args.CaptureConsole,
					TimeoutMS:       args.TimeoutMS,
					Force:           args.Force,
				})
				return toolResultOrErr(resp, err)
			},
		),
		newToolSpec(
			"run_dotnet_snippet",
			"Compile and optionally execute a C# snippet via CodeDom (net35/net45) or Roslyn (net8) in memory on a .NET target site, returning structured diagnostics, buffered Print/Println output, and cached artifact_id. Requires codeexec:manage authorization.",
			"dotnet_code_exec",
			app.ScopeCodeExecManage,
			[]string{"dotnet.code_exec.snippet", "mcp.run_dotnet_snippet"},
			func(ctx context.Context, req *mcp.CallToolRequest, args runDotNetSnippetArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "run_dotnet_snippet", args.SiteID, "", app.ScopeCodeExecManage)
				if denied != nil {
					return denied, nil, nil
				}
				for _, ref := range args.References {
					r := strings.TrimSpace(ref)
					if r != "" && !strings.HasPrefix(strings.ToLower(r), "bnd_") && len(allowedRoots) > 0 {
						if err := checkMCPAllowedRoots(r, allowedRoots); err != nil {
							s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.run_dotnet_snippet", args.SiteID, r, "path_not_allowed", &store.ActivityDetails{
								Summary:    "MCP .NET snippet reference denied outside allowed_roots",
								TargetPath: r,
								Params:     map[string]any{"reference": r},
								AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeCodeExecManage, AllowedRoots: allowedRoots},
								Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
								HighRisk:   true,
							})
							return errToolResult(err), nil, nil
						}
					}
				}
				var (
					resp *app.DotNetExecEnvelope
					err  error
				)
				if args.CompileOnly {
					resp, err = s.app.CompileDotNetSnippet(ctx, actor, args.SiteID, app.DotNetSnippetCompileInput{
						Mode:                 args.Mode,
						Source:               args.Source,
						Body:                 args.Body,
						Imports:              args.Imports,
						References:           args.References,
						IncludeAppReferences: args.IncludeAppReferences,
						ClassName:            args.ClassName,
						TimeoutMS:            args.TimeoutMS,
					})
				} else {
					resp, err = s.app.RunDotNetSnippet(ctx, actor, args.SiteID, app.DotNetSnippetRunInput{
						Mode:                 args.Mode,
						Source:               args.Source,
						Body:                 args.Body,
						Imports:              args.Imports,
						References:           args.References,
						IncludeAppReferences: args.IncludeAppReferences,
						ClassName:            args.ClassName,
						TimeoutMS:            args.TimeoutMS,
						Method:               args.Method,
						Args:                 args.Args,
						Params:               args.Params,
						AllowDefaultToString: args.AllowDefaultToString,
						CaptureConsole:       args.CaptureConsole,
						ExecTimeoutMS:        args.ExecTimeoutMS,
					})
				}
				return toolResultOrErr(resp, err)
			},
		),
		newToolSpec(
			"manage_dotnet_compiler",
			"Inspect (codeexec:read), stage/install via blob_stage, or uninstall (codeexec:manage) the Roslyn C# compiler pack on a net8 .NET target site (dotnet.snippet).",
			"dotnet_code_exec",
			app.ScopeCodeExecManage,
			[]string{"dotnet.code_exec.inspect", "dotnet.code_exec.compiler_install", "mcp.manage_dotnet_compiler"},
			func(ctx context.Context, req *mcp.CallToolRequest, args manageDotNetCompilerArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				act := strings.ToLower(strings.TrimSpace(args.Action))
				if act == "" || act == "status" || act == "compiler_status" {
					if _, denied := s.authorizePluginTool(ctx, actor, "manage_dotnet_compiler", args.SiteID, "", app.ScopeCodeExecRead); denied != nil {
						return denied, nil, nil
					}
				} else {
					if _, denied := s.authorizePluginTool(ctx, actor, "manage_dotnet_compiler", args.SiteID, "", app.ScopeCodeExecManage); denied != nil {
						return denied, nil, nil
					}
				}
				resp, err := s.app.ManageDotNetCompiler(ctx, actor, args.SiteID, app.DotNetCompilerManageInput{
					Action:     args.Action,
					PackBase64: args.PackBase64,
					Force:      args.Force,
				})
				return toolResultOrErr(resp, err)
			},
		),
		newToolSpec(
			"manage_dotnet_interop_tool",
			"Inspect interop status/handles/leases, manage cross-plugin tools:interop bridge leases (bridge_status/bridge_release), release handles, and run cleanup on a .NET target site (dotnet.interop). Use invoke_dotnet_native for load_library/release_library. Requires codeexec:manage authorization.",
			"dotnet_code_exec",
			app.ScopeCodeExecManage,
			[]string{"dotnet.code_exec.interop_runtime", "mcp.manage_dotnet_interop_tool"},
			func(ctx context.Context, req *mcp.CallToolRequest, args manageDotNetInteropToolArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				_, denied := s.authorizePluginTool(ctx, actor, "manage_dotnet_interop_tool", args.SiteID, "", app.ScopeCodeExecManage)
				if denied != nil {
					return denied, nil, nil
				}
				act := strings.ToLower(strings.TrimSpace(args.Action))
				switch act {
				case "", "status", "list_handles", "list_leases", "bridge_status", "bridge_release", "release_handle", "cleanup":
				default:
					return errToolResult(dotnetexec.NewError("invalid_input", fmt.Sprintf("action %q is not permitted on manage_dotnet_interop_tool; use invoke_dotnet_native for load_library/release_library", args.Action))), nil, nil
				}
				resp, err := s.app.ManageDotNetInteropRuntime(ctx, actor, args.SiteID, app.DotNetInteropRuntimeInput{
					Action:   args.Action,
					LibID:    args.LibID,
					HandleID: args.HandleID,
					LeaseID:  args.LeaseID,
					Force:    args.Force,
				})
				return toolResultOrErr(resp, err)
			},
		),
		newToolSpec(
			"invoke_dotnet_native",
			"Load/release native libraries, resolve symbols, call C-ABI functions via DynamicMethod EmitCalli, and allocate or read/write unmanaged memory inside a .NET target process (dotnet.interop). Requires native:execute authorization.",
			"dotnet_code_exec",
			app.ScopeNativeExecute,
			[]string{"dotnet.code_exec.native_library", "mcp.invoke_dotnet_native"},
			func(ctx context.Context, req *mcp.CallToolRequest, args invokeDotNetNativeArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				lib := strings.TrimSpace(args.Library)
				checkPath := ""
				if lib != "" && dotnetexec.InteropLibraryNeedsAllowedRoots(lib) {
					checkPath = lib
				}
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "invoke_dotnet_native", args.SiteID, checkPath, app.ScopeNativeExecute)
				if denied != nil {
					return denied, nil, nil
				}
				if checkPath != "" && len(allowedRoots) > 0 {
					if err := checkMCPAllowedRoots(checkPath, allowedRoots); err != nil {
						s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.invoke_dotnet_native", args.SiteID, checkPath, "path_not_allowed", &store.ActivityDetails{
							Summary:    "MCP .NET native library path denied outside allowed_roots",
							TargetPath: checkPath,
							Params:     map[string]any{"action": args.Action, "library": checkPath},
							AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeNativeExecute, AllowedRoots: allowedRoots},
							Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
							HighRisk:   true,
						})
						return errToolResult(err), nil, nil
					}
				}
				resp, err := s.app.InvokeDotNetInteropNative(ctx, actor, args.SiteID, app.DotNetInteropNativeInput{
					Action:           args.Action,
					Library:          lib,
					LibID:            args.LibID,
					Symbol:           args.Symbol,
					FnPtr:            args.FnPtr,
					CallingConv:      args.CallingConv,
					ReturnType:       args.ReturnType,
					Args:             args.Args,
					CaptureLastError: args.CaptureLastError,
					Size:             args.Size,
					Wide:             args.Wide,
					Value:            args.Value,
					HandleID:         args.HandleID,
					MemID:            args.MemID,
					Address:          args.Address,
					Offset:           args.Offset,
					Length:           args.Length,
					DataB64:          args.DataB64,
					Hex:              args.Hex,
					Force:            args.Force,
				})
				return toolResultOrErr(resp, err)
			},
		),
		newToolSpec(
			"load_dotnet_bundle",
			"Mount a disk (allowed_roots checked) or in-memory .dll, .zip, or .nupkg bundle handle into a collectible net8 AssemblyLoadContext or AppDomain resolver (dotnet.bundle). Requires codeexec:manage authorization.",
			"dotnet_code_exec",
			app.ScopeCodeExecManage,
			[]string{"dotnet.code_exec.bundle_load", "mcp.load_dotnet_bundle"},
			func(ctx context.Context, req *mcp.CallToolRequest, args loadDotNetBundleArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				checkPath := ""
				if strings.EqualFold(strings.TrimSpace(args.Mode), "disk") {
					checkPath = strings.TrimSpace(args.Path)
				}
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "load_dotnet_bundle", args.SiteID, checkPath, app.ScopeCodeExecManage)
				if denied != nil {
					return denied, nil, nil
				}
				if checkPath != "" && len(allowedRoots) > 0 {
					if err := checkMCPAllowedRoots(checkPath, allowedRoots); err != nil {
						s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.load_dotnet_bundle", args.SiteID, checkPath, "path_not_allowed", &store.ActivityDetails{
							Summary:    "MCP .NET bundle path denied outside allowed_roots",
							TargetPath: checkPath,
							Params:     map[string]any{"mode": args.Mode, "path": checkPath},
							AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeCodeExecManage, AllowedRoots: allowedRoots},
							Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
							HighRisk:   true,
						})
						return errToolResult(err), nil, nil
					}
				}
				resp, err := s.app.LoadDotNetBundle(ctx, actor, args.SiteID, app.DotNetBundleLoadInput{
					Mode:            args.Mode,
					Path:            args.Path,
					BundleBytesB64:  args.BundleBytesB64,
					ArtifactID:      args.ArtifactID,
					Label:           args.Label,
					TFM:             args.TFM,
					Parent:          args.Parent,
					ParentKind:      args.ParentKind,
					ParentBundleID:  args.ParentBundleID,
					ParentBundleIDs: args.ParentBundleIDs,
				})
				return toolResultOrErr(resp, err)
			},
		),
		newToolSpec(
			"inspect_dotnet_bundle",
			"List mounted .NET bundles or inspect bundle assemblies, types, resources, and member signatures (dotnet.bundle). Requires codeexec:read authorization.",
			"dotnet_code_exec",
			app.ScopeCodeExecRead,
			[]string{"dotnet.code_exec.inspect", "mcp.inspect_dotnet_bundle"},
			func(ctx context.Context, req *mcp.CallToolRequest, args inspectDotNetBundleArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				_, denied := s.authorizePluginTool(ctx, actor, "inspect_dotnet_bundle", args.SiteID, "", app.ScopeCodeExecRead)
				if denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.InspectDotNetBundle(ctx, actor, args.SiteID, app.DotNetBundleInspectInput{
					Action:       args.Action,
					BundleID:     args.BundleID,
					AssemblyName: args.AssemblyName,
					TypeName:     args.TypeName,
					ResourceName: args.ResourceName,
					Query:        args.Query,
					Offset:       args.Offset,
					Limit:        args.Limit,
				})
				return toolResultOrErr(resp, err)
			},
		),
		newToolSpec(
			"invoke_dotnet_bundle",
			"Invoke a method or Main entry point inside a mounted .NET bundle handle with Console capture (dotnet.bundle). Requires codeexec:manage authorization.",
			"dotnet_code_exec",
			app.ScopeCodeExecManage,
			[]string{"dotnet.code_exec.bundle_invoke", "mcp.invoke_dotnet_bundle"},
			func(ctx context.Context, req *mcp.CallToolRequest, args invokeDotNetBundleArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				_, denied := s.authorizePluginTool(ctx, actor, "invoke_dotnet_bundle", args.SiteID, "", app.ScopeCodeExecManage)
				if denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.InvokeDotNetBundle(ctx, actor, args.SiteID, app.DotNetBundleInvokeInput{
					Action:         args.Action,
					BundleID:       args.BundleID,
					AssemblyName:   args.AssemblyName,
					TypeName:       args.TypeName,
					Method:         args.Method,
					Args:           args.Args,
					CaptureConsole: args.CaptureConsole,
					TimeoutMS:      args.TimeoutMS,
				})
				return toolResultOrErr(resp, err)
			},
		),
		newToolSpec(
			"unload_dotnet_bundle",
			"Unload a mounted .NET bundle handle (releasing its collectible AssemblyLoadContext on net8 or AppDomain resolver on net35/net45). Requires codeexec:manage authorization.",
			"dotnet_code_exec",
			app.ScopeCodeExecManage,
			[]string{"dotnet.code_exec.bundle_unload", "mcp.unload_dotnet_bundle"},
			func(ctx context.Context, req *mcp.CallToolRequest, args unloadDotNetBundleArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				_, denied := s.authorizePluginTool(ctx, actor, "unload_dotnet_bundle", args.SiteID, "", app.ScopeCodeExecManage)
				if denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.UnloadDotNetBundle(ctx, actor, args.SiteID, app.DotNetBundleUnloadInput{
					BundleID: args.BundleID,
					Force:    args.Force,
				})
				return toolResultOrErr(resp, err)
			},
		),
	}
}
