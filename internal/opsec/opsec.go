// Package opsec defines the workspace OPSEC policy catalogue: which
// operations are considered NO OPSEC (likely to leave observable target-side
// traces) and how WebAPI routes / MCP tools map to those operations.
package opsec

import (
	"maps"
	"strings"
)

const (
	HeaderOpsec                            = "X-NoOne-OPSEC"
	HeaderOpsecOperation                   = "X-NoOne-OPSEC-Operation"
	HeaderValueNoOpsec                     = "no-opsec"
	PolicyVersion                          = 1
	OperationCommandExec                   = "cmd.exec"
	OperationCmdPTY                        = "cmd.pty"
	OperationLinuxPrivAudit                = "linux.priv_audit"
	OperationFileWrite                     = "file.write"
	OperationFileUpload                    = "file.upload"
	OperationFileDelete                    = "file.delete"
	OperationFileMkdir                     = "file.mkdir"
	OperationFileRename                    = "file.rename"
	OperationFileSetAttr                   = "file.setattr"
	OperationFileTransfer                  = "file.transfer"
	OperationPortScan                      = "net.port_scan"
	OperationDNSBulk                       = "net.dns_bulk"
	OperationDNSQuery                      = "net.dns_query"
	OperationTCPProbe                      = "net.tcp_probe"
	OperationICMPProbe                     = "net.icmp_probe"
	OperationUDPProbe                      = "net.udp_probe"
	OperationSMBProbe                      = "net.smb_probe"
	OperationNetBIOSProbe                  = "net.netbios_probe"
	OperationOXIDProbe                     = "net.oxid_probe"
	OperationMS17Probe                     = "net.ms17_probe"
	OperationProcNet                       = "net.procnet"
	OperationHTTPRepeater                  = "net.http_repeater"
	OperationHTTPDownload                  = "net.http_download"
	OperationTransportUpgrade              = "transport.upgrade"
	OperationContainerList                 = "java.container.list"
	OperationContainerRemove               = "java.container.remove"
	OperationDotNetContainerList           = "dotnet.container.list"
	OperationDotNetContainerRemove         = "dotnet.container.remove"
	OperationDotNetNativeRead              = "dotnet.native.read"
	OperationDotNetNativePay               = "dotnet.native.payload"
	OperationDotNetCodeExecInspect         = "dotnet.code_exec.inspect"
	OperationDotNetCodeExecAssembly        = "dotnet.code_exec.assembly"
	OperationDotNetCodeExecSnippet         = "dotnet.code_exec.snippet"
	OperationDotNetCodeExecCompilerInstall = "dotnet.code_exec.compiler_install"
	OperationDotNetCodeExecInteropRuntime  = "dotnet.code_exec.interop_runtime"
	OperationDotNetCodeExecNativeLibrary   = "dotnet.code_exec.native_library"
	OperationDotNetCodeExecBundleLoad      = "dotnet.code_exec.bundle_load"
	OperationDotNetCodeExecBundleInvoke    = "dotnet.code_exec.bundle_invoke"
	OperationDotNetCodeExecBundleUnload    = "dotnet.code_exec.bundle_unload"
	OperationJavaCodeExecRead              = "java.code_exec.read"
	OperationJavaCodeExecBytecode          = "java.code_exec.bytecode"
	OperationJavaCodeExecSnippet           = "java.code_exec.snippet"
	OperationJavaCodeExecJNA               = "java.code_exec.jna_runtime"
	OperationJavaCodeExecNativeLib         = "java.code_exec.native_library"
	OperationJavaCodeExecJARLoad           = "java.code_exec.jar_load"
	OperationJavaCodeExecJARInvoke         = "java.code_exec.jar_invoke"
	OperationJavaCodeExecJARUnload         = "java.code_exec.jar_unload"
	OperationJavaCodeExecNativePay         = "java.code_exec.native_payload"
	OperationJavaExecNativeBOF             = "java.code_exec.native_bof"
	OperationJavaCodeExecInstrument        = "java.code_exec.instrument"
	OperationJavaCodeExecSecretsRead       = "java.code_exec.secrets_read"
	OperationJavaCodeExecRedisRead         = "java.code_exec.redis_read"
	OperationJavaCodeExecRedisExec         = "java.code_exec.redis_exec"
	OperationJavaInspectorRead             = "java.inspector.read"
	OperationJavaInspectorThreadInterrupt  = "java.inspector.thread_interrupt"
	OperationJavaInspectorHeapHistogram    = "java.inspector.heap_histogram"
	OperationJavaInspectorHeapDump         = "java.inspector.heap_dump"
	OperationPrivilegeElev                 = "privilege.elevate"
	OperationPrivilegeUnelev               = "privilege.unelevate"
	OperationPluginLoad                    = "plugin.load"
	OperationPluginUnload                  = "plugin.unload"
	OperationPluginExec                    = "plugin.exec"
	OperationDatabaseQuery                 = "db.query"
	OperationDatabaseExec                  = "db.exec"
	OperationTunnelPolicyManage            = "tunnel.policy"
	OperationTunnelProxyManage             = "tunnel.proxy"
	OperationReverseTunnel                 = "tunnel.reverse"
)

type Operation struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Warning string `json:"warning"`
	NoOpsec bool   `json:"no_opsec"`
}

var catalog = []Operation{
	{ID: OperationCommandExec, Title: "Command execution", Warning: "Spawns child processes or shells on the target; produces process creation events, OS audit logs, and command history.", NoOpsec: true},
	{ID: OperationCmdPTY, Title: "Interactive PTY terminal", Warning: "Spawns a persistent interactive PTY/shell subprocess on the target host and streams bidirectional terminal I/O over WebSocket.", NoOpsec: true},
	{ID: OperationLinuxPrivAudit, Title: "Linux privilege and escape audit", Warning: "Inspects /proc/self/status, mountinfo, SUID binaries, /etc/sudoers, Kubernetes ServiceAccount tokens, and Cloud IMDS endpoints.", NoOpsec: true},
	{ID: OperationFileWrite, Title: "Remote file write", Warning: "Creates or overwrites file content on disk; updates file timestamps and triggers filesystem integrity or EDR write events.", NoOpsec: true},
	{ID: OperationFileUpload, Title: "Remote file upload", Warning: "Writes uploaded file data or staged chunks to the target filesystem; leaves disk artifacts and file creation events.", NoOpsec: true},
	{ID: OperationFileDelete, Title: "Remote file delete", Warning: "Unlinks files or directories on the target; updates parent directory timestamps and records filesystem deletion events.", NoOpsec: true},
	{ID: OperationFileMkdir, Title: "Remote directory creation", Warning: "Allocates new directory entries on the target filesystem and updates parent directory modification timestamps.", NoOpsec: true},
	{ID: OperationFileRename, Title: "Remote file rename", Warning: "Moves or renames target paths; alters source and destination directory entries and metadata timestamps.", NoOpsec: true},
	{ID: OperationFileSetAttr, Title: "Remote file attribute change", Warning: "Modifies target file permissions or timestamps via chmod/utimes; updates inode status-change metadata and audit events.", NoOpsec: true},
	{ID: OperationFileTransfer, Title: "File transfer retry", Warning: "Resumes or restarts an asynchronous file transfer; generates multi-chunk network traffic and writes staged data on upload tasks.", NoOpsec: true},
	{ID: OperationPortScan, Title: "Risk port scan", Warning: "Initiates concurrent outbound TCP connection probes from the target; connection bursts are observable in firewall logs and IDS.", NoOpsec: true},
	{ID: OperationDNSBulk, Title: "Bulk DNS resolution", Warning: "Sends DNS queries for multiple names from the target host; generates resolver traffic and upstream query logs.", NoOpsec: true},
	{ID: OperationDNSQuery, Title: "DNS record query", Warning: "Sends a targeted DNS record query from the target host; produces resolver lookups and authoritative server query logs.", NoOpsec: true},
	{ID: OperationTCPProbe, Title: "TCP connect probe", Warning: "Opens a TCP connection from the target host and optionally sends payload bytes and reads a response; produces connection and service logs.", NoOpsec: true},
	{ID: OperationICMPProbe, Title: "ICMP echo probe", Warning: "Sends ICMP echo requests from the target host via system ping or a runtime fallback; creates egress ICMP traffic and may spawn a ping subprocess.", NoOpsec: true},
	{ID: OperationUDPProbe, Title: "UDP datagram probe", Warning: "Transmits UDP datagrams to a target port from the target host; creates egress datagrams recorded by firewall and IDS sensors.", NoOpsec: true},
	{ID: OperationSMBProbe, Title: "SMB negotiation probe", Warning: "Opens a TCP connection and performs an SMB dialect negotiation on the target host; produces service connection and SMB negotiation logs.", NoOpsec: true},
	{ID: OperationNetBIOSProbe, Title: "NetBIOS node status probe", Warning: "Sends a NetBIOS node status request over UDP from the target host; generates egress datagrams and NBNS query records.", NoOpsec: true},
	{ID: OperationOXIDProbe, Title: "DCOM OXID resolver probe", Warning: "Binds to the DCOM session service and requests an OXID resolver response; generates endpoint mapper and RPC service audit events.", NoOpsec: true},
	{ID: OperationMS17Probe, Title: "MS17 SMB pipe probe", Warning: "Negotiates SMB extended security and inspects named pipe state for MS17-010 exposure; produces SMB session and pipe access logs.", NoOpsec: true},
	{ID: OperationProcNet, Title: "Network connection table inspection", Warning: "Enumerates processes and socket tables (/proc, Win32 process/token APIs, or fallback ps/lsof/tasklist/netstat subprocesses).", NoOpsec: true},
	{ID: OperationHTTPRepeater, Title: "HTTP request replay", Warning: "Originates outbound HTTP/HTTPS requests from the target process; leaves DNS lookups, egress connections, and upstream access logs.", NoOpsec: true},
	{ID: OperationHTTPDownload, Title: "HTTP file download", Warning: "Originates outbound HTTP/HTTPS downloads from the target host, writes files to target disk, and produces egress traffic, filesystem modification events, and upstream access logs.", NoOpsec: true},
	{ID: OperationTransportUpgrade, Title: "Stream transport upgrade", Warning: "Loads stream bridge extensions and upgrades the session to persistent WebSocket or HTTP duplex streaming, altering network traffic patterns.", NoOpsec: true},
	{ID: OperationContainerList, Title: "Java container enumeration", Warning: "Loads container inspection plugins and reflectively traverses live web contexts, pipelines, and JVM agents; reads class bytecode resources.", NoOpsec: true},
	{ID: OperationContainerRemove, Title: "Java container component removal", Warning: "Mutates a live Java container, framework mapping, or JVM agent at runtime to unregister a component; alters application routing behavior.", NoOpsec: true},
	{ID: OperationDotNetContainerList, Title: ".NET container enumeration", Warning: "Loads .NET container inspection plugins and reflectively traverses live IIS / ASP.NET Framework and ASP.NET Core host state; reads assembly metadata.", NoOpsec: true},
	{ID: OperationDotNetContainerRemove, Title: ".NET container component removal", Warning: "Mutates a live .NET host pipeline, route, endpoint, filter, module, handler, or provider registration at runtime; alters application routing behavior.", NoOpsec: true},
	{ID: OperationDotNetNativeRead, Title: ".NET native helper probe", Warning: "Stages the .NET native helper plugin and probes target OS/architecture, staging directory writability, and Linux noexec mount status.", NoOpsec: true},
	{ID: OperationDotNetNativePay, Title: ".NET native payload execution", Warning: "Stages an isolated native helper binary and executes raw shellcode or Windows PE payloads in a child process on the .NET target host.", NoOpsec: true},
	{ID: OperationDotNetCodeExecInspect, Title: ".NET code execution inspection", Warning: "Inspects loaded .NET assemblies, Roslyn compiler pack state, interop handles, or mounted bundle metadata without executing user code.", NoOpsec: true},
	{ID: OperationDotNetCodeExecAssembly, Title: ".NET managed assembly execution", Warning: "Loads caller-supplied IL-only .NET assemblies in memory (with blob_stage chunking above 512 KiB) and invokes target methods or entry points with full host privileges.", NoOpsec: true},
	{ID: OperationDotNetCodeExecSnippet, Title: ".NET C# snippet compilation & execution", Warning: "Compiles C# source via CodeDom on net35/net45 or Roslyn on net8 and executes the emitted assembly in memory inside the target .NET host.", NoOpsec: true},
	{ID: OperationDotNetCodeExecCompilerInstall, Title: ".NET Roslyn compiler pack management", Warning: "Stages and loads the Roslyn compiler pack ZIP into a collectible AssemblyLoadContext on net8 (or unloads it from memory).", NoOpsec: true},
	{ID: OperationDotNetCodeExecInteropRuntime, Title: ".NET interop handle & lease management", Warning: "Loads or releases native shared libraries and manages cross-plugin tools:interop leases inside the target .NET process.", NoOpsec: true},
	{ID: OperationDotNetCodeExecNativeLibrary, Title: ".NET native library EmitCalli & memory access", Warning: "Resolves native exports, invokes C-ABI functions via DynamicMethod EmitCalli, and allocates or mutates unmanaged memory inside the target .NET process; invalid pointers can terminate the process.", NoOpsec: true},
	{ID: OperationDotNetCodeExecBundleLoad, Title: ".NET bundle load", Warning: "Mounts a disk or in-memory .dll, .zip, or .nupkg bundle handle into a collectible AssemblyLoadContext (net8) or AppDomain resolver (net35/net45).", NoOpsec: true},
	{ID: OperationDotNetCodeExecBundleInvoke, Title: ".NET bundle invocation", Warning: "Invokes a method or entry point inside a mounted .NET bundle handle with Console capture and full target host privileges.", NoOpsec: true},
	{ID: OperationDotNetCodeExecBundleUnload, Title: ".NET bundle unload", Warning: "Unloads a mounted .NET bundle handle, releasing its collectible AssemblyLoadContext or detaching its AppDomain assembly resolver.", NoOpsec: true},
	{ID: OperationJavaCodeExecRead, Title: "Java code execution probe", Warning: "Stages the internal Java code execution host and probes JVM runtime metadata, staging directory writability, and noexec mount status.", NoOpsec: true},
	{ID: OperationJavaCodeExecBytecode, Title: "Java bytecode execution", Warning: "Loads caller-supplied JVM class bytecode in memory and invokes target methods with full target JVM permissions.", NoOpsec: true},
	{ID: OperationJavaCodeExecSnippet, Title: "Java snippet execution", Warning: "Compiles Java source locally via ECJ and executes the resulting classes in memory inside a target JVM worker thread.", NoOpsec: true},
	{ID: OperationJavaCodeExecJNA, Title: "JNA runtime management", Warning: "Extracts platform jnidispatch into target staging storage and loads the shared JNA runtime provider inside the JVM.", NoOpsec: true},
	{ID: OperationJavaCodeExecNativeLib, Title: "Native library invocation", Warning: "Loads native shared libraries and invokes C-ABI functions directly inside the target JVM process; invalid pointers or crashes can terminate the JVM.", NoOpsec: true},
	{ID: OperationJavaCodeExecJARLoad, Title: "Java JAR load", Warning: "Mounts a disk or in-memory JAR handle into the target code execution host ClassLoader namespace.", NoOpsec: true},
	{ID: OperationJavaCodeExecJARInvoke, Title: "Java JAR execution", Warning: "Invokes methods or main() inside a loaded JAR on a target JVM worker thread with full JVM privileges.", NoOpsec: true},
	{ID: OperationJavaCodeExecJARUnload, Title: "Java JAR unload", Warning: "Releases a loaded JAR handle and closes its ClassLoader resources on the target host.", NoOpsec: true},
	{ID: OperationJavaCodeExecNativePay, Title: "Native payload execution", Warning: "Stages an isolated native helper binary or executes raw shellcode / Windows PE payloads on the target host; in-process mode can crash the target JVM.", NoOpsec: true},
	{ID: OperationJavaExecNativeBOF, Title: "Native COFF/BOF execution", Warning: "Executes a Beacon Object File (COFF .o/.obj) in an isolated native helper process via memory or disk staging.", NoOpsec: true},
	{ID: OperationJavaCodeExecInstrument, Title: "JVM instrumentation and HotSwap", Warning: "Attaches to the local JVM or acquires a native JVMTI handle, writes a temporary agent JAR when bootstrapped, opens JPMS modules, removes ClassFileTransformers, or redefines live classes in memory.", NoOpsec: true},
	{ID: OperationJavaCodeExecSecretsRead, Title: "JVM memory credential harvest", Warning: "Reflectively traverses Spring, Nacos, Apollo, JWT, Session, cloud SDK, and Redis objects in target JVM memory to extract plaintext credentials and tokens.", NoOpsec: true},
	{ID: OperationJavaCodeExecRedisRead, Title: "JVM Redis read inspection", Warning: "Reuses live target Redis connections or opens an outbound RESP2 socket from the target JVM to execute read-only Redis inspection commands.", NoOpsec: true},
	{ID: OperationJavaCodeExecRedisExec, Title: "JVM Redis command execution", Warning: "Reuses live target Redis connections or opens an outbound RESP2 socket from the target JVM to execute mutating or administrative Redis commands.", NoOpsec: true},
	{ID: OperationJavaInspectorRead, Title: "Java runtime inspection", Warning: "Loads Java inspector bytecode in target memory and reflectively inspects live threads, object graphs, loaded classes, classpaths, or classloader hierarchies.", NoOpsec: true},
	{ID: OperationJavaInspectorThreadInterrupt, Title: "Java thread interrupt", Warning: "Invokes Thread.interrupt() on a live target JVM thread; wakes blocking waits/sleeps and may surface InterruptedException in application logs.", NoOpsec: true},
	{ID: OperationJavaInspectorHeapHistogram, Title: "Java heap class histogram", Warning: "Executes HotSpot DiagnosticCommand gcClassHistogram at a JVM safepoint (and triggers a Full GC pause when all_objects is false).", NoOpsec: true},
	{ID: OperationJavaInspectorHeapDump, Title: "Java HPROF heap dump", Warning: "Triggers HotSpotDiagnosticMXBean.dumpHeap, causing a Stop-The-World JVM pause and writing a full HPROF memory image to target disk.", NoOpsec: true},
	{ID: OperationPrivilegeElev, Title: "Privilege elevation", Warning: "Loads the Windows privilege runtime and executes RPC/named-pipe token return chains (EFS, Print, or AppX) to acquire an elevated primary token.", NoOpsec: true},
	{ID: OperationPrivilegeUnelev, Title: "Privilege restore", Warning: "Releases the cached elevated Windows token in the target privilege runtime and restores execution to the original process identity.", NoOpsec: true},
	{ID: OperationPluginLoad, Title: "Plugin load", Warning: "Stages plugin bytecode, assembly, or script payload into target process memory and runtime classloader/cache slots.", NoOpsec: true},
	{ID: OperationPluginUnload, Title: "Plugin unload", Warning: "Evicts loaded plugin instances from target runtime memory slots via control-plane NNEP traffic.", NoOpsec: true},
	{ID: OperationPluginExec, Title: "Plugin execution", Warning: "Invokes a target-side plugin action (such as ZIP archiving, heap dump, custom bytecode loading, Shiro key mutation, or desktop probing/screenshot capture). Desktop probing inspects graphical sessions and captures desktop pixels, writes PNG evidence files on the target, and may trigger macOS AWT Dock/TCC prompts or system audit events.", NoOpsec: true},
	{ID: OperationDatabaseQuery, Title: "Database query", Warning: "Opens outbound database connections or reads target database files from the target runtime; leaves database session, authentication, and query audit logs.", NoOpsec: true},
	{ID: OperationDatabaseExec, Title: "Database mutation", Warning: "Executes write SQL, DDL, transactions, or row mutations against a target-reachable database; alters remote database state and records transaction/query logs.", NoOpsec: true},
	{ID: OperationTunnelPolicyManage, Title: "Tunnel policy management", Warning: "Changes outbound tunnel policy or global tunnel settings for site-proxy routing.", NoOpsec: true},
	{ID: OperationTunnelProxyManage, Title: "Local tunnel proxy listener", Warning: "Starts, stops, or modifies a local loopback tunnel proxy listener.", NoOpsec: true},
	{ID: OperationReverseTunnel, Title: "Reverse tunnel listener", Warning: "Opens a listening port on the compromised remote target that forwards inbound traffic back to a local destination.", NoOpsec: true},
}

var byID = func() map[string]Operation {
	out := make(map[string]Operation, len(catalog))
	for _, op := range catalog {
		out[op.ID] = op
	}
	return out
}()

var routeOperations = map[string]string{
	"POST /api/sites/{id}/cmd/exec":                                  OperationCommandExec,
	"GET /api/sites/{id}/terminal/pty":                               OperationCmdPTY,
	"POST /api/sites/{id}/terminal/pty/{ptyId}/resize":               OperationCmdPTY,
	"DELETE /api/sites/{id}/terminal/pty/{ptyId}":                    OperationCmdPTY,
	"POST /api/sites/{id}/linux-audit":                               OperationLinuxPrivAudit,
	"POST /api/sites/{id}/files/write":                               OperationFileWrite,
	"POST /api/sites/{id}/files/upload":                              OperationFileUpload,
	"POST /api/sites/{id}/files/delete":                              OperationFileDelete,
	"POST /api/sites/{id}/files/mkdir":                               OperationFileMkdir,
	"POST /api/sites/{id}/files/rename":                              OperationFileRename,
	"POST /api/sites/{id}/files/copy":                                OperationFileWrite,
	"POST /api/sites/{id}/files/attributes":                          OperationFileSetAttr,
	"POST /api/sites/{id}/files/archive":                             OperationFileWrite,
	"POST /api/sites/{id}/files/archive/extract":                     OperationFileWrite,
	"POST /api/sites/{id}/files/transfers/upload":                    OperationFileUpload,
	"POST /api/sites/{id}/files/transfers/{taskId}/retry":            OperationFileTransfer,
	"POST /api/sites/{id}/portscan":                                  OperationPortScan,
	"POST /api/sites/{id}/portscan/cidr":                             OperationPortScan,
	"POST /api/sites/{id}/portscan/cidr/{taskId}/cancel":             OperationPortScan,
	"POST /api/sites/{id}/recon/dns-bulk":                            OperationDNSBulk,
	"POST /api/sites/{id}/recon/dns-query":                           OperationDNSQuery,
	"POST /api/sites/{id}/recon/tcp-probe":                           OperationTCPProbe,
	"POST /api/sites/{id}/recon/icmp-probe":                          OperationICMPProbe,
	"POST /api/sites/{id}/recon/udp-probe":                           OperationUDPProbe,
	"POST /api/sites/{id}/recon/smb-probe":                           OperationSMBProbe,
	"POST /api/sites/{id}/recon/netbios-probe":                       OperationNetBIOSProbe,
	"POST /api/sites/{id}/recon/oxid-probe":                          OperationOXIDProbe,
	"POST /api/sites/{id}/recon/ms17-probe":                          OperationMS17Probe,
	"POST /api/sites/{id}/procnet":                                   OperationProcNet,
	"POST /api/sites/{id}/http-repeater":                             OperationHTTPRepeater,
	"POST /api/sites/{id}/http-downloads":                            OperationHTTPDownload,
	"POST /api/sites/{id}/http-downloads/probe":                      OperationHTTPDownload,
	"POST /api/sites/{id}/http-downloads/{taskId}/cancel":            OperationHTTPDownload,
	"POST /api/sites/{id}/http-downloads/{taskId}/retry":             OperationHTTPDownload,
	"POST /api/sites/{id}/transport/upgrade":                         OperationTransportUpgrade,
	"POST /api/sites/{id}/java-container":                            OperationContainerList,
	"POST /api/sites/{id}/java-container/remove":                     OperationContainerRemove,
	"POST /api/sites/{id}/dotnet-container":                          OperationDotNetContainerList,
	"POST /api/sites/{id}/dotnet-container/remove":                   OperationDotNetContainerRemove,
	"POST /api/sites/{id}/dotnet-native/probe":                       OperationDotNetNativeRead,
	"POST /api/sites/{id}/dotnet-native/shellcode":                   OperationDotNetNativePay,
	"POST /api/sites/{id}/dotnet-native/pe":                          OperationDotNetNativePay,
	"POST /api/sites/{id}/dotnet-exec/assembly/inspect":              OperationDotNetCodeExecInspect,
	"POST /api/sites/{id}/dotnet-exec/assembly/invoke":               OperationDotNetCodeExecAssembly,
	"POST /api/sites/{id}/dotnet-exec/snippet/compile":               OperationDotNetCodeExecSnippet,
	"POST /api/sites/{id}/dotnet-exec/snippet/run":                   OperationDotNetCodeExecSnippet,
	"POST /api/sites/{id}/dotnet-exec/compiler/status":               OperationDotNetCodeExecInspect,
	"POST /api/sites/{id}/dotnet-exec/compiler/install":              OperationDotNetCodeExecCompilerInstall,
	"POST /api/sites/{id}/dotnet-exec/interop/inspect":               OperationDotNetCodeExecInspect,
	"POST /api/sites/{id}/dotnet-exec/interop/runtime":               OperationDotNetCodeExecInteropRuntime,
	"POST /api/sites/{id}/dotnet-exec/interop/native":                OperationDotNetCodeExecNativeLibrary,
	"POST /api/sites/{id}/dotnet-exec/bundle/load":                   OperationDotNetCodeExecBundleLoad,
	"POST /api/sites/{id}/dotnet-exec/bundle/inspect":                OperationDotNetCodeExecInspect,
	"POST /api/sites/{id}/dotnet-exec/bundle/invoke":                 OperationDotNetCodeExecBundleInvoke,
	"POST /api/sites/{id}/dotnet-exec/bundle/unload":                 OperationDotNetCodeExecBundleUnload,
	"POST /api/sites/{id}/java-exec/probe":                           OperationJavaCodeExecRead,
	"POST /api/sites/{id}/java-exec/bytecode":                        OperationJavaCodeExecBytecode,
	"POST /api/sites/{id}/java-exec/snippet/compile":                 OperationJavaCodeExecSnippet,
	"POST /api/sites/{id}/java-exec/snippet/run":                     OperationJavaCodeExecSnippet,
	"POST /api/sites/{id}/java-exec/script-plugins/{pluginId}/run":   OperationJavaCodeExecSnippet,
	"POST /api/sites/{id}/java-exec/jna/runtime":                     OperationJavaCodeExecJNA,
	"POST /api/sites/{id}/java-exec/jna/native":                      OperationJavaCodeExecNativeLib,
	"POST /api/sites/{id}/java-exec/jar/load":                        OperationJavaCodeExecJARLoad,
	"POST /api/sites/{id}/java-exec/jar/inspect":                     OperationJavaCodeExecRead,
	"POST /api/sites/{id}/java-exec/jar/invoke":                      OperationJavaCodeExecJARInvoke,
	"POST /api/sites/{id}/java-exec/jar/unload":                      OperationJavaCodeExecJARUnload,
	"POST /api/sites/{id}/java-exec/native/probe":                    OperationJavaCodeExecRead,
	"POST /api/sites/{id}/java-exec/native/shellcode":                OperationJavaCodeExecNativePay,
	"POST /api/sites/{id}/java-exec/native/pe":                       OperationJavaCodeExecNativePay,
	"POST /api/sites/{id}/java-exec/native/bof":                      OperationJavaExecNativeBOF,
	"POST /api/sites/{id}/java-exec/instrument/status":               OperationJavaCodeExecRead,
	"POST /api/sites/{id}/java-exec/instrument":                      OperationJavaCodeExecInstrument,
	"POST /api/sites/{id}/java-exec/secrets":                         OperationJavaCodeExecSecretsRead,
	"POST /api/sites/{id}/java-exec/redis/read":                      OperationJavaCodeExecRedisRead,
	"POST /api/sites/{id}/java-exec/redis/exec":                      OperationJavaCodeExecRedisExec,
	"POST /api/sites/{id}/java-inspector/probe":                      OperationJavaInspectorRead,
	"POST /api/sites/{id}/java-inspector/threads":                    OperationJavaInspectorRead,
	"POST /api/sites/{id}/java-inspector/threads/interrupt":          OperationJavaInspectorThreadInterrupt,
	"POST /api/sites/{id}/java-inspector/objects":                    OperationJavaInspectorRead,
	"POST /api/sites/{id}/java-inspector/classes":                    OperationJavaInspectorRead,
	"POST /api/sites/{id}/java-inspector/classloaders":               OperationJavaInspectorRead,
	"POST /api/sites/{id}/java-inspector/heap/info":                  OperationJavaInspectorRead,
	"POST /api/sites/{id}/java-inspector/heap/histogram":             OperationJavaInspectorHeapHistogram,
	"POST /api/sites/{id}/java-inspector/heap/dump":                  OperationJavaInspectorHeapDump,
	"POST /api/sites/{id}/privilege/elevate":                         OperationPrivilegeElev,
	"POST /api/sites/{id}/privilege/unelevate":                       OperationPrivilegeUnelev,
	"POST /api/sites/{id}/plugins/load":                              OperationPluginLoad,
	"POST /api/sites/{id}/plugins/unload":                            OperationPluginUnload,
	"POST /api/sites/{id}/plugins/exec":                              OperationPluginExec,
	"POST /api/sites/{id}/database/connections/{connId}/test":        OperationDatabaseQuery,
	"POST /api/sites/{id}/database/connections/{connId}/open":        OperationDatabaseQuery,
	"POST /api/sites/{id}/database/connections/{connId}/catalog":     OperationDatabaseQuery,
	"POST /api/sites/{id}/database/connections/{connId}/query":       OperationDatabaseQuery,
	"POST /api/sites/{id}/database/connections/{connId}/fetch":       OperationDatabaseQuery,
	"POST /api/sites/{id}/database/drivers/inspect":                  OperationDatabaseQuery,
	"POST /api/sites/{id}/database/inspect-site":                     OperationDatabaseQuery,
	"POST /api/sites/{id}/database/exports":                          OperationDatabaseQuery,
	"POST /api/sites/{id}/database/connections/{connId}/execute":     OperationDatabaseExec,
	"POST /api/sites/{id}/database/connections/{connId}/mutate":      OperationDatabaseExec,
	"POST /api/sites/{id}/database/connections/{connId}/transaction": OperationDatabaseExec,
	"PUT /api/tunnel/settings":                                       OperationTunnelPolicyManage,
	"PUT /api/sites/{id}/tunnel-policy":                              OperationTunnelPolicyManage,
	"DELETE /api/sites/{id}/tunnel-policy":                           OperationTunnelPolicyManage,
	"POST /api/tunnel-proxies":                                       OperationTunnelProxyManage,
	"PUT /api/tunnel-proxies/{id}":                                   OperationTunnelProxyManage,
	"DELETE /api/tunnel-proxies/{id}":                                OperationTunnelProxyManage,
	"POST /api/tunnel-proxies/{id}/start":                            OperationTunnelProxyManage,
	"POST /api/tunnel-proxies/{id}/stop":                             OperationTunnelProxyManage,
	"POST /api/reverse-tunnels":                                      OperationReverseTunnel,
	"DELETE /api/reverse-tunnels/{id}":                               OperationReverseTunnel,
	"POST /api/reverse-tunnels/{id}/start":                           OperationReverseTunnel,
	"POST /api/reverse-tunnels/{id}/stop":                            OperationReverseTunnel,
}

var toolOperations = map[string]string{
	"exec_command":                    OperationCommandExec,
	"file_write":                      OperationFileWrite,
	"file_upload":                     OperationFileUpload,
	"file_delete":                     OperationFileDelete,
	"file_copy":                       OperationFileWrite,
	"file_archive":                    OperationFileWrite,
	"file_archive_extract":            OperationFileWrite,
	"scan_risk_ports":                 OperationPortScan,
	"dns_bulk":                        OperationDNSBulk,
	"dns_query":                       OperationDNSQuery,
	"tcp_probe":                       OperationTCPProbe,
	"icmp_probe":                      OperationICMPProbe,
	"udp_probe":                       OperationUDPProbe,
	"smb_probe":                       OperationSMBProbe,
	"netbios_probe":                   OperationNetBIOSProbe,
	"oxid_probe":                      OperationOXIDProbe,
	"ms17_probe":                      OperationMS17Probe,
	"inspect_process_ports":           OperationProcNet,
	"send_http_request":               OperationHTTPRepeater,
	"start_http_download":             OperationHTTPDownload,
	"probe_http_download":             OperationHTTPDownload,
	"upgrade_site_transport":          OperationTransportUpgrade,
	"list_java_components":            OperationContainerList,
	"remove_java_component":           OperationContainerRemove,
	"list_dotnet_components":          OperationDotNetContainerList,
	"remove_dotnet_component":         OperationDotNetContainerRemove,
	"audit_dotnet_config":             OperationPluginExec,
	"inspect_dotnet_native":           OperationDotNetNativeRead,
	"execute_dotnet_native_shellcode": OperationDotNetNativePay,
	"execute_dotnet_native_pe":        OperationDotNetNativePay,
	"inspect_dotnet_code_exec":        OperationDotNetCodeExecInspect,
	"inspect_dotnet_assembly":         OperationDotNetCodeExecInspect,
	"run_dotnet_assembly":             OperationDotNetCodeExecAssembly,
	"run_dotnet_snippet":              OperationDotNetCodeExecSnippet,
	"manage_dotnet_compiler":          OperationDotNetCodeExecCompilerInstall,
	"manage_dotnet_interop_tool":      OperationDotNetCodeExecInteropRuntime,
	"invoke_dotnet_native":            OperationDotNetCodeExecNativeLibrary,
	"load_dotnet_bundle":              OperationDotNetCodeExecBundleLoad,
	"inspect_dotnet_bundle":           OperationDotNetCodeExecInspect,
	"invoke_dotnet_bundle":            OperationDotNetCodeExecBundleInvoke,
	"unload_dotnet_bundle":            OperationDotNetCodeExecBundleUnload,
	"run_target_toolkit":              OperationPluginExec,
	"load_plugin":                     OperationPluginLoad,
	"unload_plugin":                   OperationPluginUnload,
	"exec_plugin":                     OperationPluginExec,
	"capture_desktop":                 OperationPluginExec,
	"elevate_site":                    OperationPrivilegeElev,
	"unelevate_site":                  OperationPrivilegeUnelev,
	"db_inspect":                      OperationDatabaseQuery,
	"db_query":                        OperationDatabaseQuery,
	"db_execute":                      OperationDatabaseExec,
	"inspect_java_code_exec":          OperationJavaCodeExecRead,
	"run_java_bytecode":               OperationJavaCodeExecBytecode,
	"run_java_snippet":                OperationJavaCodeExecSnippet,
	"run_java_script_plugin":          OperationJavaCodeExecSnippet,
	"manage_java_jna_tool":            OperationJavaCodeExecJNA,
	"invoke_java_native":              OperationJavaCodeExecNativeLib,
	"load_java_jar":                   OperationJavaCodeExecJARLoad,
	"invoke_java_jar":                 OperationJavaCodeExecJARInvoke,
	"unload_java_jar":                 OperationJavaCodeExecJARUnload,
	"execute_native_shellcode":        OperationJavaCodeExecNativePay,
	"execute_native_pe":               OperationJavaCodeExecNativePay,
	"java_exec_native_bof":            OperationJavaExecNativeBOF,
	"linux_priv_audit":                OperationLinuxPrivAudit,
	"reverse_tunnel_manage":           OperationReverseTunnel,
	"inspect_java_instrumentation":    OperationJavaCodeExecRead,
	"manage_java_instrumentation":     OperationJavaCodeExecInstrument,
	"harvest_java_secrets":            OperationJavaCodeExecSecretsRead,
	"inspect_java_redis":              OperationJavaCodeExecRedisRead,
	"exec_java_redis":                 OperationJavaCodeExecRedisExec,
	"inspect_java_runtime":            OperationJavaInspectorRead,
	"inspect_java_threads":            OperationJavaInspectorRead,
	"interrupt_java_thread":           OperationJavaInspectorThreadInterrupt,
	"search_java_objects":             OperationJavaInspectorRead,
	"search_java_classes":             OperationJavaInspectorRead,
	"inspect_java_classloaders":       OperationJavaInspectorRead,
	"inspect_java_heap":               OperationJavaInspectorRead,
	"histogram_java_heap":             OperationJavaInspectorHeapHistogram,
	"dump_java_heap":                  OperationJavaInspectorHeapDump,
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

func RouteMappings() map[string]string {
	return maps.Clone(routeOperations)
}

func ToolMappings() map[string]string {
	return maps.Clone(toolOperations)
}
