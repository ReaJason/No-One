package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/httpdownload"
	"noone/internal/opsec"
	"noone/internal/store"
)

type httpDownloadRequestFields struct {
	URL              string `json:"url" jsonschema:"Absolute http:// or https:// URL to download"`
	Headers          string `json:"headers,omitempty" jsonschema:"Optional request headers, one Name: Value per line"`
	FollowRedirects  *bool  `json:"follow_redirects,omitempty" jsonschema:"Whether to follow HTTP 3xx redirects (default true)"`
	MaxRedirects     *int   `json:"max_redirects,omitempty" jsonschema:"Maximum redirect hops when follow_redirects is enabled (0-10, default 5)"`
	ConnectTimeoutMS *int   `json:"connect_timeout_ms,omitempty" jsonschema:"TCP/TLS connect timeout in milliseconds (500-30000, default 10000)"`
	ReadTimeoutMS    *int   `json:"read_timeout_ms,omitempty" jsonschema:"Socket read timeout in milliseconds (500-30000, default 30000)"`
	VerifyTLS        *bool  `json:"verify_tls,omitempty" jsonschema:"Verify TLS certificates for HTTPS downloads (default true)"`
	ProxyURL         string `json:"proxy_url,omitempty" jsonschema:"Optional HTTP proxy URL (http://host:port; absolute-form for HTTP and CONNECT for HTTPS)"`
	ProxyUsername    string `json:"proxy_username,omitempty" jsonschema:"Optional HTTP proxy Basic authentication username"`
	ProxyPassword    string `json:"proxy_password,omitempty" jsonschema:"Optional HTTP proxy Basic authentication password"`
}

type startHTTPDownloadArgs struct {
	SiteID string `json:"site_id" jsonschema:"Target site ID (requires per-site file:write authorization)"`
	httpDownloadRequestFields
	DestPath       string `json:"dest_path" jsonschema:"Absolute destination file path on the target host"`
	Overwrite      *bool  `json:"overwrite,omitempty" jsonschema:"Overwrite an existing regular file at dest_path (default false)"`
	CreateParents  *bool  `json:"create_parents,omitempty" jsonschema:"Create missing parent directories inside allowed_roots (default false)"`
	MaxBytes       *int64 `json:"max_bytes,omitempty" jsonschema:"Maximum bytes to download; 0 means unlimited (0 to 2^53-1)"`
	ExpectedSHA256 string `json:"expected_sha256,omitempty" jsonschema:"Optional 64-character hexadecimal SHA-256 digest verified after completion"`
}

type probeHTTPDownloadArgs struct {
	SiteID string `json:"site_id" jsonschema:"Target site ID (requires per-site plugin:manage authorization)"`
	httpDownloadRequestFields
}

type manageHTTPDownloadArgs struct {
	SiteID   string `json:"site_id" jsonschema:"Target site ID"`
	Action   string `json:"action" jsonschema:"Management action: list, get, cancel, or retry"`
	TaskID   string `json:"task_id,omitempty" jsonschema:"Download task ID (required for get, cancel, and retry)"`
	Status   string `json:"status,omitempty" jsonschema:"Optional status filter for list: queued, running, canceling, completed, failed, or canceled"`
	Limit    int    `json:"limit,omitempty" jsonschema:"Optional list page size (default 200, maximum 500)"`
	Offset   int    `json:"offset,omitempty" jsonschema:"Optional list page offset (default 0)"`
	Restart  *bool  `json:"restart,omitempty" jsonschema:"For retry: restart from byte zero instead of resuming .part data"`
	MaxBytes *int64 `json:"max_bytes,omitempty" jsonschema:"For retry: override the maximum download size; 0 means unlimited"`
}

func (a manageHTTPDownloadArgs) opsecOperationID() string {
	switch strings.ToLower(strings.TrimSpace(a.Action)) {
	case "cancel", "retry":
		return opsec.OperationHTTPDownload
	default:
		return ""
	}
}

func setOptionalBoolArg(args map[string]string, key string, value *bool) {
	if value != nil {
		args[key] = httpdownload.BoolArg(*value)
	}
}

func setOptionalIntArg(args map[string]string, key string, value *int) {
	if value != nil {
		args[key] = strconv.Itoa(*value)
	}
}

func setOptionalInt64Arg(args map[string]string, key string, value *int64) {
	if value != nil {
		args[key] = strconv.FormatInt(*value, 10)
	}
}

func (f httpDownloadRequestFields) applyTo(args map[string]string) {
	args["url"] = f.URL
	if f.Headers != "" {
		args["headers"] = f.Headers
	}
	setOptionalBoolArg(args, "follow_redirects", f.FollowRedirects)
	setOptionalIntArg(args, "max_redirects", f.MaxRedirects)
	setOptionalIntArg(args, "connect_timeout_ms", f.ConnectTimeoutMS)
	setOptionalIntArg(args, "read_timeout_ms", f.ReadTimeoutMS)
	setOptionalBoolArg(args, "verify_tls", f.VerifyTLS)
	if f.ProxyURL != "" {
		args["proxy_url"] = f.ProxyURL
	}
	if f.ProxyUsername != "" {
		args["proxy_username"] = f.ProxyUsername
	}
	if f.ProxyPassword != "" {
		args["proxy_password"] = f.ProxyPassword
	}
}

func startHTTPDownloadRawArgs(args startHTTPDownloadArgs) map[string]string {
	raw := map[string]string{"action": httpdownload.ActionStart, "dest_path": args.DestPath}
	args.applyTo(raw)
	setOptionalBoolArg(raw, "overwrite", args.Overwrite)
	setOptionalBoolArg(raw, "create_parents", args.CreateParents)
	setOptionalInt64Arg(raw, "max_bytes", args.MaxBytes)
	if args.ExpectedSHA256 != "" {
		raw["expected_sha256"] = args.ExpectedSHA256
	}
	return raw
}

func probeHTTPDownloadRawArgs(args probeHTTPDownloadArgs) map[string]string {
	raw := map[string]string{"action": httpdownload.ActionProbe}
	args.applyTo(raw)
	return raw
}

func (s *Server) httpDownloadTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"start_http_download",
			"Start an asynchronous HTTP/HTTPS file download on a target site via the net.http_download plugin. Requires per-site file:write authorization and enforces allowed_roots on dest_path.",
			"http_download",
			app.ScopeFileWrite,
			[]string{"net.http_download", "mcp.start_http_download"},
			s.startHTTPDownloadTool,
		),
		newToolSpec(
			"probe_http_download",
			"Probe an HTTP/HTTPS URL from a target site (HEAD with GET Range fallback) via the net.http_download plugin. Requires per-site plugin:manage authorization.",
			"http_download",
			app.ScopePluginManage,
			[]string{"net.http_download", "mcp.probe_http_download"},
			s.probeHTTPDownloadTool,
		),
		newToolSpec(
			"manage_http_download",
			"List, inspect, cancel, or retry net.http_download tasks on a target site. list/get require file:read; cancel/retry require file:write and enforce allowed_roots.",
			"http_download",
			app.ScopeFileRead,
			[]string{"net.http_download", "mcp.manage_http_download"},
			s.manageHTTPDownloadTool,
		),
	}
}

func (s *Server) startHTTPDownloadTool(ctx context.Context, req *mcp.CallToolRequest, args startHTTPDownloadArgs) (*mcp.CallToolResult, map[string]any, error) {
	ctx, cleanup := withToolContext(ctx, req)
	defer cleanup()
	actor := actorFromCtx(ctx)
	roots, denied := s.authorizePluginTool(ctx, actor, "start_http_download", args.SiteID, strings.TrimSpace(args.DestPath), app.ScopeFileWrite)
	if denied != nil {
		return denied, nil, nil
	}
	raw := startHTTPDownloadRawArgs(args)
	effective, deniedPath, pathErr := enforceBuiltinPluginAllowedRoots(assets.PluginIDHTTPDownload, raw, roots)
	if pathErr != nil {
		return s.denyBuiltinPluginPath(ctx, actor, "start_http_download", args.SiteID, app.ScopeFileWrite, assets.PluginIDHTTPDownload, deniedPath, pathErr), nil, nil
	}
	if len(roots) > 0 {
		pathOS, osErr := s.app.HTTPDownloadPathOS(ctx, args.SiteID)
		if osErr != nil {
			return s.httpDownloadToolError(osErr), nil, nil
		}
		isWindows := httpdownload.PathOSIsWindows(pathOS)
		if err := httpdownload.ValidateDestAllowedRootsForOS(strings.TrimSpace(args.DestPath), roots, isWindows); err != nil {
			return s.denyBuiltinPluginPath(ctx, actor, "start_http_download", args.SiteID, app.ScopeFileWrite, assets.PluginIDHTTPDownload, strings.TrimSpace(args.DestPath), err), nil, nil
		}
	}
	task, err := s.app.StartHTTPDownload(ctx, actor, args.SiteID, effective)
	if err != nil {
		return s.httpDownloadToolError(err), nil, nil
	}
	return nil, map[string]any{"task": toMap(task)}, nil
}

func (s *Server) probeHTTPDownloadTool(ctx context.Context, req *mcp.CallToolRequest, args probeHTTPDownloadArgs) (*mcp.CallToolResult, map[string]any, error) {
	ctx, cleanup := withToolContext(ctx, req)
	defer cleanup()
	actor := actorFromCtx(ctx)
	if _, denied := s.authorizePluginTool(ctx, actor, "probe_http_download", args.SiteID, strings.TrimSpace(args.URL), app.ScopePluginManage); denied != nil {
		return denied, nil, nil
	}
	result, err := s.app.ProbeHTTPDownload(ctx, actor, args.SiteID, probeHTTPDownloadRawArgs(args))
	if err != nil {
		return s.httpDownloadToolError(err), nil, nil
	}
	return nil, toMap(result), nil
}

func (s *Server) manageHTTPDownloadTool(ctx context.Context, req *mcp.CallToolRequest, args manageHTTPDownloadArgs) (*mcp.CallToolResult, map[string]any, error) {
	ctx, cleanup := withToolContext(ctx, req)
	defer cleanup()
	actor := actorFromCtx(ctx)
	action := strings.ToLower(strings.TrimSpace(args.Action))
	taskID := strings.TrimSpace(args.TaskID)
	switch action {
	case "list":
		return s.listHTTPDownloadsForTool(ctx, actor, args)
	case "get":
		return s.getHTTPDownloadForTool(ctx, actor, args.SiteID, taskID)
	case "cancel", "retry":
		if taskID == "" {
			return errToolResult(fmt.Errorf("invalid_input: task_id is required for action %q", action)), nil, nil
		}
		if action == "cancel" {
			return s.cancelHTTPDownloadForTool(ctx, actor, args.SiteID, taskID)
		}
		return s.retryHTTPDownloadForTool(ctx, actor, args)
	default:
		return errToolResult(fmt.Errorf("invalid_input: unsupported action %q", args.Action)), nil, nil
	}
}

func (s *Server) listHTTPDownloadsForTool(ctx context.Context, actor app.Actor, args manageHTTPDownloadArgs) (*mcp.CallToolResult, map[string]any, error) {
	roots, denied := s.authorizePluginTool(ctx, actor, "manage_http_download", args.SiteID, "", app.ScopeFileRead)
	if denied != nil {
		return denied, nil, nil
	}
	if len(roots) == 0 {
		list, err := s.app.ListHTTPDownloads(ctx, args.SiteID, args.Status, args.Limit, args.Offset)
		if err != nil {
			return s.httpDownloadToolError(err), nil, nil
		}
		return nil, toMap(list), nil
	}
	statusFilter := strings.ToLower(strings.TrimSpace(args.Status))
	switch statusFilter {
	case "", httpdownload.StatusQueued, httpdownload.StatusRunning, httpdownload.StatusCompleted,
		httpdownload.StatusFailed, httpdownload.StatusCanceling, httpdownload.StatusCanceled:
	default:
		return s.httpDownloadToolError(httpdownload.Errorf(httpdownload.CodeInvalidArgument, "unsupported status filter %q", statusFilter)), nil, nil
	}
	pathOS, pathErr := s.app.HTTPDownloadPathOS(ctx, args.SiteID)
	if pathErr != nil {
		return s.httpDownloadToolError(pathErr), nil, nil
	}
	allList, err := s.app.ListHTTPDownloads(ctx, args.SiteID, "", store.MaxHTTPDownloadListLimit, 0)
	if err != nil {
		return s.httpDownloadToolError(err), nil, nil
	}
	limit := args.Limit
	if limit <= 0 {
		limit = store.DefaultHTTPDownloadListLimit
	}
	if limit > store.MaxHTTPDownloadListLimit {
		limit = store.MaxHTTPDownloadListLimit
	}
	offset := max(args.Offset, 0)
	list := filterHTTPDownloadTaskList(allList, roots, httpdownload.PathOSIsWindows(pathOS), statusFilter, limit, offset)
	return nil, toMap(list), nil
}

func (s *Server) getHTTPDownloadForTool(ctx context.Context, actor app.Actor, siteID, taskID string) (*mcp.CallToolResult, map[string]any, error) {
	if taskID == "" {
		return errToolResult(fmt.Errorf("invalid_input: task_id is required for action %q", "get")), nil, nil
	}
	roots, denied := s.authorizePluginTool(ctx, actor, "manage_http_download", siteID, taskID, app.ScopeFileRead)
	if denied != nil {
		return denied, nil, nil
	}
	task, err := s.app.GetHTTPDownload(ctx, siteID, taskID)
	if err != nil {
		return s.httpDownloadToolError(err), nil, nil
	}
	if denied := s.checkHTTPDownloadTaskPath(ctx, actor, "manage_http_download", siteID, app.ScopeFileRead, task, roots); denied != nil {
		return denied, nil, nil
	}
	return nil, map[string]any{"task": toMap(task)}, nil
}

func (s *Server) cancelHTTPDownloadForTool(ctx context.Context, actor app.Actor, siteID, taskID string) (*mcp.CallToolResult, map[string]any, error) {
	roots, denied := s.authorizePluginTool(ctx, actor, "manage_http_download", siteID, taskID, app.ScopeFileWrite)
	if denied != nil {
		return denied, nil, nil
	}
	task, err := s.app.GetHTTPDownload(ctx, siteID, taskID)
	if err != nil {
		return s.httpDownloadToolError(err), nil, nil
	}
	if denied := s.checkHTTPDownloadTaskPath(ctx, actor, "manage_http_download", siteID, app.ScopeFileWrite, task, roots); denied != nil {
		return denied, nil, nil
	}
	updated, err := s.app.CancelHTTPDownloadWithRoots(ctx, actor, siteID, taskID, roots)
	if err != nil {
		return s.httpDownloadToolError(err), nil, nil
	}
	return nil, map[string]any{"task": toMap(updated)}, nil
}

func (s *Server) retryHTTPDownloadForTool(ctx context.Context, actor app.Actor, args manageHTTPDownloadArgs) (*mcp.CallToolResult, map[string]any, error) {
	roots, denied := s.authorizePluginTool(ctx, actor, "manage_http_download", args.SiteID, strings.TrimSpace(args.TaskID), app.ScopeFileWrite)
	if denied != nil {
		return denied, nil, nil
	}
	task, err := s.app.GetHTTPDownload(ctx, args.SiteID, strings.TrimSpace(args.TaskID))
	if err != nil {
		return s.httpDownloadToolError(err), nil, nil
	}
	if denied := s.checkHTTPDownloadTaskPath(ctx, actor, "manage_http_download", args.SiteID, app.ScopeFileWrite, task, roots); denied != nil {
		return denied, nil, nil
	}
	restart := args.Restart != nil && *args.Restart
	updated, err := s.app.RetryHTTPDownload(ctx, actor, args.SiteID, strings.TrimSpace(args.TaskID), app.HTTPDownloadRetryInput{
		Restart:      restart,
		MaxBytes:     args.MaxBytes,
		AllowedRoots: roots,
	})
	if err != nil {
		return s.httpDownloadToolError(err), nil, nil
	}
	return nil, map[string]any{"task": toMap(updated)}, nil
}

func (s *Server) checkHTTPDownloadTaskPath(ctx context.Context, actor app.Actor, toolName, siteID, requiredScope string, task *httpdownload.TaskState, roots []string) *mcp.CallToolResult {
	if task == nil || len(roots) == 0 {
		return nil
	}
	pathOS, err := s.app.HTTPDownloadPathOS(ctx, siteID)
	if err != nil {
		return s.httpDownloadToolError(err)
	}
	destPath := task.Request.DestPath
	if httpdownload.PathWithinAnyRoot(destPath, roots, httpdownload.PathOSIsWindows(pathOS)) {
		return nil
	}
	pathErr := httpdownload.Errorf(httpdownload.CodePathOutsideRoots, "destination path %q is outside allowed_roots", destPath)
	return s.denyBuiltinPluginPath(ctx, actor, toolName, siteID, requiredScope, assets.PluginIDHTTPDownload, destPath, pathErr)
}

func filterHTTPDownloadTaskList(
	list *httpdownload.TaskListResponse,
	roots []string,
	isWindows bool,
	statusFilter string,
	limit int,
	offset int,
) *httpdownload.TaskListResponse {
	if list == nil || len(roots) == 0 {
		return list
	}
	inRoot := make([]httpdownload.TaskState, 0, len(list.Tasks))
	for _, task := range list.Tasks {
		if httpdownload.PathWithinAnyRoot(task.Request.DestPath, roots, isWindows) {
			inRoot = append(inRoot, task)
		}
	}
	summary := httpdownload.SummarizeTasks(inRoot)
	matched := inRoot
	if statusFilter != "" {
		matched = make([]httpdownload.TaskState, 0, len(inRoot))
		for _, task := range inRoot {
			if task.Status == statusFilter {
				matched = append(matched, task)
			}
		}
	}
	start := min(max(offset, 0), len(matched))
	end := min(start+limit, len(matched))
	filtered := *list
	filtered.Tasks = matched[start:end]
	filtered.Summary = summary
	filtered.Total = summary.Total
	filtered.Limit = limit
	filtered.Offset = start
	return &filtered
}

func (s *Server) authorizeHTTPDownloadExecPlugin(
	ctx context.Context,
	actor app.Actor,
	siteID string,
	pluginID string,
	args map[string]string,
) *mcp.CallToolResult {
	if pluginID != assets.PluginIDHTTPDownload {
		return nil
	}
	action := strings.ToLower(strings.TrimSpace(args["action"]))
	if action == "" {
		action = httpdownload.ActionStart
	}
	var extraScope string
	switch action {
	case httpdownload.ActionStart, httpdownload.ActionCancel:
		extraScope = app.ScopeFileWrite
	case httpdownload.ActionStatus, httpdownload.ActionList:
		extraScope = app.ScopeFileRead
	default:
		return nil
	}
	if _, err := s.app.AuthorizeMCPPlugin(ctx, siteID, extraScope); err != nil {
		return s.denyBuiltinPluginPath(ctx, actor, "exec_plugin", siteID, extraScope, pluginID, strings.TrimSpace(args["dest_path"]), err)
	}
	return nil
}

func (s *Server) filterHTTPDownloadExecPluginResult(
	ctx context.Context,
	siteID string,
	pluginID string,
	args map[string]string,
	roots []string,
	resp *app.ExecSitePluginResponse,
) {
	if pluginID != assets.PluginIDHTTPDownload || len(roots) == 0 || resp == nil || resp.Result == nil {
		return
	}
	action := strings.ToLower(strings.TrimSpace(args["action"]))
	if action != httpdownload.ActionList {
		return
	}
	rawTasks := strings.TrimSpace(resp.Result["tasks_json"])
	if rawTasks == "" {
		return
	}
	var tasks []httpdownload.TaskState
	if err := json.Unmarshal([]byte(rawTasks), &tasks); err != nil {
		return
	}
	pathOS, err := s.app.HTTPDownloadPathOS(ctx, siteID)
	isWindows := err == nil && httpdownload.PathOSIsWindows(pathOS)
	if err != nil {
		isWindows = slices.ContainsFunc(roots, httpdownload.IsWindowsAbsolutePath)
	}
	filtered := make([]httpdownload.TaskState, 0, len(tasks))
	for _, task := range tasks {
		if httpdownload.PathWithinAnyRoot(task.Request.DestPath, roots, isWindows) {
			filtered = append(filtered, task)
		}
	}
	if encoded, encErr := json.Marshal(filtered); encErr == nil {
		resp.Result["tasks_json"] = string(encoded)
	}
	summary := httpdownload.SummarizeTasks(filtered)
	if stateEncoded, stateErr := json.Marshal(map[string]any{
		"tasks":   filtered,
		"summary": summary,
	}); stateErr == nil {
		resp.Result["state_json"] = string(stateEncoded)
	}
}

func (s *Server) httpDownloadToolError(err error) *mcp.CallToolResult {
	if err == nil {
		return nil
	}
	if errors.Is(err, store.ErrNotFound) {
		return errToolResult(app.ErrAccessDenied)
	}
	return errToolResult(err)
}
