// Package opsec defines the workspace OPSEC policy catalogue: which
// operations are considered NO OPSEC (likely to leave observable target-side
// traces) and how WebAPI routes / MCP tools map to those operations.
package opsec

import "strings"

const (
	HeaderOpsec               = "X-NoOne-OPSEC"
	HeaderOpsecOperation      = "X-NoOne-OPSEC-Operation"
	HeaderValueNoOpsec        = "no-opsec"
	PolicyVersion             = 1
	OperationCommandExec      = "cmd.exec"
	OperationFileWrite        = "file.write"
	OperationFileUpload       = "file.upload"
	OperationFileDelete       = "file.delete"
	OperationFileMkdir        = "file.mkdir"
	OperationFileRename       = "file.rename"
	OperationFileSetAttr      = "file.setattr"
	OperationFileTransfer     = "file.transfer"
	OperationPortScan         = "net.port_scan"
	OperationProcNet          = "net.procnet"
	OperationHTTPRepeater     = "net.http_repeater"
	OperationTransportUpgrade = "transport.upgrade"
	OperationContainerList    = "java.container.list"
	OperationContainerRemove  = "java.container.remove"
	OperationPrivilegeElev    = "privilege.elevate"
	OperationPrivilegeUnelev  = "privilege.unelevate"
	OperationPluginLoad       = "plugin.load"
	OperationPluginUnload     = "plugin.unload"
	OperationPluginExec       = "plugin.exec"
)

type Operation struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Warning string `json:"warning"`
	NoOpsec bool   `json:"no_opsec"`
}

var catalog = []Operation{
	{ID: OperationCommandExec, Title: "Command execution", Warning: "Executes commands or spawns processes on the target; leaves OS logs, process records and shell history.", NoOpsec: true},
	{ID: OperationFileWrite, Title: "Remote file write", Warning: "Writes or replaces a file on the target and changes its metadata.", NoOpsec: true},
	{ID: OperationFileUpload, Title: "Remote file upload", Warning: "Uploads content to the target and creates or overwrites files there.", NoOpsec: true},
	{ID: OperationFileDelete, Title: "Remote file delete", Warning: "Deletes files or directories on the target.", NoOpsec: true},
	{ID: OperationFileMkdir, Title: "Remote directory creation", Warning: "Creates directories on the target filesystem.", NoOpsec: true},
	{ID: OperationFileRename, Title: "Remote file rename", Warning: "Renames or moves files on the target.", NoOpsec: true},
	{ID: OperationFileSetAttr, Title: "Remote file attribute change", Warning: "Changes permissions or timestamps of target files.", NoOpsec: true},
	{ID: OperationFileTransfer, Title: "File transfer retry", Warning: "Resumes a remote file transfer and may write more chunks on the target.", NoOpsec: true},
	{ID: OperationPortScan, Title: "Risk port scan", Warning: "Sends outbound connection attempts from the target; connection bursts are visible in network logs and IDS.", NoOpsec: true},
	{ID: OperationProcNet, Title: "Network connection table inspection", Warning: "Reads target socket and process network tables (such as /proc/net or netstat); may execute platform inspection utilities.", NoOpsec: true},
	{ID: OperationHTTPRepeater, Title: "HTTP request replay", Warning: "Sends an HTTP request from the target and contacts a remote service.", NoOpsec: true},
	{ID: OperationTransportUpgrade, Title: "Stream transport upgrade", Warning: "Attempts to upgrade the live session to WebSocket/gRPC/HTTP duplex streaming; changes connection behavior visible to network monitoring.", NoOpsec: true},
	{ID: OperationContainerList, Title: "Java container enumeration", Warning: "Actively traverses a live Java web container, reads contexts, components and attributes, and may trigger class loading or leave access trails.", NoOpsec: true},
	{ID: OperationContainerRemove, Title: "Java container component removal", Warning: "Modifies a live Java web container by removing a component; may disrupt the application.", NoOpsec: true},
	{ID: OperationPrivilegeElev, Title: "Privilege elevation", Warning: "Changes the target execution identity and manipulates the privilege runtime.", NoOpsec: true},
	{ID: OperationPrivilegeUnelev, Title: "Privilege restore", Warning: "Restores the original target execution identity and touches the privilege runtime.", NoOpsec: true},
	{ID: OperationPluginLoad, Title: "Plugin load", Warning: "Loads plugin bytecode into the target process; may be reflected in memory and classloader state.", NoOpsec: true},
	{ID: OperationPluginUnload, Title: "Plugin unload", Warning: "Unloads target-side plugin state and may leave runtime traces.", NoOpsec: true},
	{ID: OperationPluginExec, Title: "Plugin execution", Warning: "Runs a target-side plugin action (including Java toolkit, bytecode loading, memory dump and Shiro key changes) that may alter process state or create artifacts.", NoOpsec: true},
}

var byID = func() map[string]Operation {
	out := make(map[string]Operation, len(catalog))
	for _, op := range catalog {
		out[op.ID] = op
	}
	return out
}()

var routeOperations = map[string]string{
	"POST /api/sites/{id}/cmd/exec":                       OperationCommandExec,
	"POST /api/sites/{id}/files/write":                    OperationFileWrite,
	"POST /api/sites/{id}/files/upload":                   OperationFileUpload,
	"POST /api/sites/{id}/files/delete":                   OperationFileDelete,
	"POST /api/sites/{id}/files/mkdir":                    OperationFileMkdir,
	"POST /api/sites/{id}/files/rename":                   OperationFileRename,
	"POST /api/sites/{id}/files/attributes":               OperationFileSetAttr,
	"POST /api/sites/{id}/files/transfers/upload":         OperationFileUpload,
	"POST /api/sites/{id}/files/transfers/{taskId}/retry": OperationFileTransfer,
	"POST /api/sites/{id}/portscan":                       OperationPortScan,
	"POST /api/sites/{id}/procnet":                        OperationProcNet,
	"POST /api/sites/{id}/http-repeater":                  OperationHTTPRepeater,
	"POST /api/sites/{id}/transport/upgrade":              OperationTransportUpgrade,
	"POST /api/sites/{id}/java-container":                 OperationContainerList,
	"POST /api/sites/{id}/java-container/remove":          OperationContainerRemove,
	"POST /api/sites/{id}/privilege/elevate":              OperationPrivilegeElev,
	"POST /api/sites/{id}/privilege/unelevate":            OperationPrivilegeUnelev,
	"POST /api/sites/{id}/plugins/load":                   OperationPluginLoad,
	"POST /api/sites/{id}/plugins/unload":                 OperationPluginUnload,
	"POST /api/sites/{id}/plugins/exec":                   OperationPluginExec,
}

var toolOperations = map[string]string{
	"exec_command":           OperationCommandExec,
	"file_write":             OperationFileWrite,
	"file_upload":            OperationFileUpload,
	"file_delete":            OperationFileDelete,
	"scan_risk_ports":        OperationPortScan,
	"collect_proc_net":       OperationProcNet,
	"send_http_request":      OperationHTTPRepeater,
	"upgrade_site_transport": OperationTransportUpgrade,
	"list_java_components":   OperationContainerList,
	"remove_java_component":  OperationContainerRemove,
	"run_target_toolkit":     OperationPluginExec,
	"load_plugin":            OperationPluginLoad,
	"unload_plugin":          OperationPluginUnload,
	"exec_plugin":            OperationPluginExec,
	"elevate_site":           OperationPrivilegeElev,
	"unelevate_site":         OperationPrivilegeUnelev,
}

// Catalog returns a copy of the OPSEC operation catalogue.
func Catalog() []Operation {
	out := make([]Operation, len(catalog))
	copy(out, catalog)
	return out
}

func Lookup(id string) (Operation, bool) {
	op, ok := byID[strings.TrimSpace(id)]
	return op, ok
}

// RoutePatternOperation returns the OPSEC operation classified for a full
// ServeMux pattern such as "POST /api/sites/{id}/cmd/exec".
func RoutePatternOperation(pattern string) (Operation, bool) {
	id, ok := routeOperations[strings.TrimSpace(pattern)]
	if !ok {
		return Operation{}, false
	}
	return Lookup(id)
}

// RouteOperation returns the OPSEC operation classified for a WebAPI method and
// path-only pattern.
func RouteOperation(method, pattern string) (Operation, bool) {
	return RoutePatternOperation(strings.ToUpper(strings.TrimSpace(method)) + " " + strings.TrimSpace(pattern))
}

// ToolOperation returns the OPSEC operation classified for an MCP tool name.
func ToolOperation(toolName string) (Operation, bool) {
	id, ok := toolOperations[strings.TrimSpace(toolName)]
	if !ok {
		return Operation{}, false
	}
	return Lookup(id)
}
