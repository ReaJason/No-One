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
	{ID: OperationCommandExec, Title: "Command execution", Warning: "Spawns child shell; leaves process, audit, and history logs.", NoOpsec: true},
	{ID: OperationCmdPTY, Title: "Interactive PTY terminal", Warning: "Spawns persistent PTY shell streaming over WebSocket.", NoOpsec: true},
	{ID: OperationLinuxPrivAudit, Title: "Linux privilege and escape audit", Warning: "Reads /proc, SUID, sudoers, K8s tokens, and IMDS.", NoOpsec: true},
	{ID: OperationFileWrite, Title: "Remote file write", Warning: "Writes file on disk; updates mtime, triggers EDR.", NoOpsec: true},
	{ID: OperationFileUpload, Title: "Remote file upload", Warning: "Writes uploaded file chunks to disk; logs creates.", NoOpsec: true},
	{ID: OperationFileDelete, Title: "Remote file delete", Warning: "Deletes file or dir; updates parent mtime and audit.", NoOpsec: true},
	{ID: OperationFileMkdir, Title: "Remote directory creation", Warning: "Creates directory entry and updates parent mtime.", NoOpsec: true},
	{ID: OperationFileRename, Title: "Remote file rename", Warning: "Moves path; alters source/target dirs and mtimes.", NoOpsec: true},
	{ID: OperationFileSetAttr, Title: "Remote file attribute change", Warning: "Runs chmod/utimes; updates inode ctime and audit.", NoOpsec: true},
	{ID: OperationFileTransfer, Title: "File transfer retry", Warning: "Resumes chunked transfer; writes staged upload data.", NoOpsec: true},
	{ID: OperationPortScan, Title: "Risk port scan", Warning: "Concurrent TCP probes visible to firewall/IDS.", NoOpsec: true},
	{ID: OperationDNSBulk, Title: "Bulk DNS resolution", Warning: "Bulk DNS queries; leaves resolver query logs.", NoOpsec: true},
	{ID: OperationDNSQuery, Title: "DNS record query", Warning: "Targeted DNS lookup; logs on authoritative NS.", NoOpsec: true},
	{ID: OperationTCPProbe, Title: "TCP connect probe", Warning: "Opens outbound TCP with payload; leaves service logs.", NoOpsec: true},
	{ID: OperationICMPProbe, Title: "ICMP echo probe", Warning: "Sends ICMP echo; creates traffic, may spawn ping.", NoOpsec: true},
	{ID: OperationUDPProbe, Title: "UDP datagram probe", Warning: "Sends outbound UDP datagrams logged by IDS.", NoOpsec: true},
	{ID: OperationSMBProbe, Title: "SMB negotiation probe", Warning: "Negotiates SMB dialect over TCP; leaves SMB logs.", NoOpsec: true},
	{ID: OperationNetBIOSProbe, Title: "NetBIOS node status probe", Warning: "Sends UDP NetBIOS probe; leaves NBNS records.", NoOpsec: true},
	{ID: OperationOXIDProbe, Title: "DCOM OXID resolver probe", Warning: "Queries DCOM OXID; logs RPC endpoint mapper.", NoOpsec: true},
	{ID: OperationMS17Probe, Title: "MS17 SMB pipe probe", Warning: "Probes SMB pipe for MS17-010; logs SMB session.", NoOpsec: true},
	{ID: OperationProcNet, Title: "Network connection table inspection", Warning: "Reads /proc or Win32; may spawn ps/lsof/netstat.", NoOpsec: true},
	{ID: OperationHTTPRepeater, Title: "HTTP request replay", Warning: "Outbound HTTP/HTTPS; leaves DNS and access logs.", NoOpsec: true},
	{ID: OperationHTTPDownload, Title: "HTTP file download", Warning: "Downloads URL to disk; egress, disk, access logs.", NoOpsec: true},
	{ID: OperationTransportUpgrade, Title: "Stream transport upgrade", Warning: "Loads stream bridge for WS/duplex; alters traffic.", NoOpsec: true},
	{ID: OperationContainerList, Title: "Java container enumeration", Warning: "Reflects Java contexts, pipelines, agents, bytecode.", NoOpsec: true},
	{ID: OperationContainerRemove, Title: "Java container component removal", Warning: "Unregisters live Java component; alters routing.", NoOpsec: true},
	{ID: OperationDotNetContainerList, Title: ".NET container enumeration", Warning: "Reflects live IIS/ASP.NET host and assemblies.", NoOpsec: true},
	{ID: OperationDotNetContainerRemove, Title: ".NET container component removal", Warning: "Mutates live .NET pipeline, route, or module.", NoOpsec: true},
	{ID: OperationDotNetNativeRead, Title: ".NET native helper probe", Warning: "Stages .NET helper; probes arch, staging, noexec.", NoOpsec: true},
	{ID: OperationDotNetNativePay, Title: ".NET native payload execution", Warning: "Stages helper; runs shellcode/PE in .NET child.", NoOpsec: true},
	{ID: OperationDotNetCodeExecInspect, Title: ".NET code execution inspection", Warning: "Reads .NET assemblies, Roslyn, interop metadata.", NoOpsec: true},
	{ID: OperationDotNetCodeExecAssembly, Title: ".NET managed assembly execution", Warning: "Loads IL assembly in memory (blob_stage >512 KiB).", NoOpsec: true},
	{ID: OperationDotNetCodeExecSnippet, Title: ".NET C# snippet compilation & execution", Warning: "Compiles C# via CodeDom/Roslyn; runs in memory.", NoOpsec: true},
	{ID: OperationDotNetCodeExecCompilerInstall, Title: ".NET Roslyn compiler pack management", Warning: "Stages/unloads Roslyn ZIP in collectible net8 ALC.", NoOpsec: true},
	{ID: OperationDotNetCodeExecInteropRuntime, Title: ".NET interop handle & lease management", Warning: "Loads/releases native libs & tools:interop leases.", NoOpsec: true},
	{ID: OperationDotNetCodeExecNativeLibrary, Title: ".NET native library EmitCalli & memory access", Warning: "Calls C-ABI via EmitCalli; bad pointers crash host.", NoOpsec: true},
	{ID: OperationDotNetCodeExecBundleLoad, Title: ".NET bundle load", Warning: "Mounts DLL/ZIP/NuPkg into ALC or AppDomain.", NoOpsec: true},
	{ID: OperationDotNetCodeExecBundleInvoke, Title: ".NET bundle invocation", Warning: "Invokes method in .NET bundle with full host privs.", NoOpsec: true},
	{ID: OperationDotNetCodeExecBundleUnload, Title: ".NET bundle unload", Warning: "Unloads .NET bundle; frees ALC/AppDomain resolver.", NoOpsec: true},
	{ID: OperationJavaCodeExecRead, Title: "Java code execution probe", Warning: "Stages Java exec host; probes JVM and noexec.", NoOpsec: true},
	{ID: OperationJavaCodeExecBytecode, Title: "Java bytecode execution", Warning: "Runs bytecode in memory with full JVM privileges.", NoOpsec: true},
	{ID: OperationJavaCodeExecSnippet, Title: "Java snippet execution", Warning: "Compiles via ECJ; runs in memory on JVM thread.", NoOpsec: true},
	{ID: OperationJavaCodeExecJNA, Title: "JNA runtime management", Warning: "Extracts jnidispatch to disk; loads JNA in JVM.", NoOpsec: true},
	{ID: OperationJavaCodeExecNativeLib, Title: "Native library invocation", Warning: "Calls C-ABI in JVM; invalid pointers crash JVM.", NoOpsec: true},
	{ID: OperationJavaCodeExecJARLoad, Title: "Java JAR load", Warning: "Mounts disk/memory JAR into exec ClassLoader.", NoOpsec: true},
	{ID: OperationJavaCodeExecJARInvoke, Title: "Java JAR execution", Warning: "Runs JAR method/main() on JVM with full privs.", NoOpsec: true},
	{ID: OperationJavaCodeExecJARUnload, Title: "Java JAR unload", Warning: "Unloads JAR handle and closes its ClassLoader.", NoOpsec: true},
	{ID: OperationJavaCodeExecNativePay, Title: "Native payload execution", Warning: "Runs shellcode/PE via helper; in-process crashes JVM.", NoOpsec: true},
	{ID: OperationJavaExecNativeBOF, Title: "Native COFF/BOF execution", Warning: "Runs COFF BOF in isolated helper (mem/disk stage).", NoOpsec: true},
	{ID: OperationJavaCodeExecInstrument, Title: "JVM instrumentation and HotSwap", Warning: "Attaches JVMTI (writes temp JAR), redefines classes.", NoOpsec: true},
	{ID: OperationJavaCodeExecSecretsRead, Title: "JVM memory credential harvest", Warning: "Reflects Spring/Nacos/cloud/Redis for plaintext.", NoOpsec: true},
	{ID: OperationJavaCodeExecRedisRead, Title: "JVM Redis read inspection", Warning: "Reuses handle or opens RESP2 for Redis reads.", NoOpsec: true},
	{ID: OperationJavaCodeExecRedisExec, Title: "JVM Redis command execution", Warning: "Reuses handle or opens RESP2 for write/admin Redis.", NoOpsec: true},
	{ID: OperationJavaInspectorRead, Title: "Java runtime inspection", Warning: "Reflects live JVM threads, objects, and classes.", NoOpsec: true},
	{ID: OperationJavaInspectorThreadInterrupt, Title: "Java thread interrupt", Warning: "Calls Thread.interrupt(); may log InterruptedException.", NoOpsec: true},
	{ID: OperationJavaInspectorHeapHistogram, Title: "Java heap class histogram", Warning: "Safepoint gcClassHistogram; Full GC if all_objects=false.", NoOpsec: true},
	{ID: OperationJavaInspectorHeapDump, Title: "Java HPROF heap dump", Warning: "dumpHeap: Stop-The-World pause, writes HPROF to disk.", NoOpsec: true},
	{ID: OperationPrivilegeElev, Title: "Privilege elevation", Warning: "Runs Windows RPC/pipe chains (EFS/Print/AppX).", NoOpsec: true},
	{ID: OperationPrivilegeUnelev, Title: "Privilege restore", Warning: "Releases elevated token; restores original identity.", NoOpsec: true},
	{ID: OperationPluginLoad, Title: "Plugin load", Warning: "Stages plugin bytecode/assembly into target cache.", NoOpsec: true},
	{ID: OperationPluginUnload, Title: "Plugin unload", Warning: "Evicts cached plugins from memory via NNEP.", NoOpsec: true},
	{ID: OperationPluginExec, Title: "Plugin execution", Warning: "Runs plugin (ZIP/dump/Shiro/desktop); writes PNG file, macOS Dock/TCC risk.", NoOpsec: true},
	{ID: OperationDatabaseQuery, Title: "Database query", Warning: "Outbound DB session or DB file read; leaves logs.", NoOpsec: true},
	{ID: OperationDatabaseExec, Title: "Database mutation", Warning: "Runs write SQL/DDL/tx; mutates DB and logs.", NoOpsec: true},
	{ID: OperationTunnelPolicyManage, Title: "Tunnel policy management", Warning: "Edits outbound tunnel policy or global settings.", NoOpsec: true},
	{ID: OperationTunnelProxyManage, Title: "Local tunnel proxy listener", Warning: "Starts, stops, or edits local loopback proxy.", NoOpsec: true},
	{ID: OperationReverseTunnel, Title: "Reverse tunnel listener", Warning: "Opens remote listening port forwarding locally.", NoOpsec: true},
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
	"tunnel_proxy_manage":             OperationTunnelProxyManage,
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
