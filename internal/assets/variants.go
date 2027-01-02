package assets

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

var ErrUnsupportedRuntime = errors.New("unsupported runtime")

const (
	PluginIDDiagSysInfo       = "diag.sys_info"
	PluginIDFsManager         = "fs.manager"
	PluginIDCmdExec           = "cmd.exec"
	PluginIDPortScan          = "net.port_scan"
	PluginIDRecon             = "net.recon"
	PluginIDProcNet           = "sys.proc_net"
	PluginIDHttpRepeater      = "net.http_repeater"
	PluginIDHTTPDownload      = "net.http_download"
	PluginIDJavaContainer     = "java.container"
	PluginIDDotNetContainer   = "dotnet.container"
	PluginIDDotNetConfigAudit = "dotnet.config_audit"
	PluginIDDotNetAssembly    = "dotnet.assembly"
	PluginIDDotNetSnippet     = "dotnet.snippet"
	PluginIDDotNetInterop     = "dotnet.interop"
	PluginIDDotNetBundle      = "dotnet.bundle"
	PluginIDJavaInspector     = "java.inspector"
	PluginIDArchivePack       = "archive.pack"
	PluginIDMemoryDump        = "java.memory_dump"
	PluginIDBytecodeLoader    = "java.bytecode"
	PluginIDShiroKey          = "java.shiro_key"
	PluginIDDesktopScreenshot = "desktop.screenshot"
	PluginIDPrivCore          = "priv.core"
	PluginIDLinuxPrivAudit    = "linux.priv_audit"
	PluginIDDBManager         = "db.manager"
	PluginIDDBInspector       = "db.inspector"
)

const (
	OSLinux   = "linux"
	OSWindows = "windows"
	OSDarwin  = "darwin"
	OSUnix    = "unix"
)

type TargetProfile struct {
	Runtime       string
	OSFamily      string
	LanguageVer   string
	MajorVersion  int
	MinorVersion  int
	IsDotNetCore  bool
	JavaContainer string
	JavaLayers    []string
}

type PluginVariantSpec struct {
	VariantID      string
	PluginID       string
	Runtime        string
	MinMajor       int
	MinMinor       int
	RequireCore    bool
	OSFamilies     []string
	JavaContainers []string
	DistPath       string
	SourcePath     string
	Entry          string
	BytecodeMajor  uint16
	Baseline       bool
}

type ResolvedPluginArtifact struct {
	Spec    PluginVariantSpec
	Payload []byte
}

func BuildTargetProfile(runtime, osName, pathSep, rawVersion, localCacheStore string) TargetProfile {
	rt := strings.ToLower(strings.TrimSpace(runtime))
	osFam := NormalizeOSFamily(osName, pathSep)
	major, minor, isCore := ParseRuntimeVersion(rt, rawVersion)
	if rt == "dotnet" && strings.EqualFold(strings.TrimSpace(localCacheStore), "collectible_alc") {
		isCore = true
	}
	return TargetProfile{
		Runtime:      rt,
		OSFamily:     osFam,
		LanguageVer:  strings.TrimSpace(rawVersion),
		MajorVersion: major,
		MinorVersion: minor,
		IsDotNetCore: isCore,
	}
}

func NormalizeOSFamily(osName, pathSep string) string {
	lower := strings.ToLower(strings.TrimSpace(osName))
	switch {
	case strings.Contains(lower, "darwin") || strings.Contains(lower, "mac") || strings.Contains(lower, "osx"):
		return OSDarwin
	case strings.Contains(lower, "win"):
		return OSWindows
	case strings.Contains(lower, "linux"):
		return OSLinux
	case strings.Contains(lower, "freebsd") || strings.Contains(lower, "openbsd") ||
		strings.Contains(lower, "netbsd") || strings.Contains(lower, "sunos") ||
		strings.Contains(lower, "solaris") || strings.Contains(lower, "aix") ||
		strings.Contains(lower, "unix"):
		return OSUnix
	}
	switch strings.TrimSpace(pathSep) {
	case `\`:
		return OSWindows
	case "/":
		return OSUnix
	default:
		return ""
	}
}

func ParseRuntimeVersion(runtime, raw string) (major, minor int, isDotNetCore bool) {
	rt := strings.ToLower(strings.TrimSpace(runtime))
	ver := strings.TrimSpace(raw)
	if ver == "" {
		return 0, 0, false
	}
	lower := strings.ToLower(ver)

	if rt == "dotnet" {
		if strings.Contains(lower, ".net framework") || strings.HasPrefix(lower, "mono") {
			maj, minorVer := parseLeadingTwoInts(ver)
			return maj, minorVer, false
		}
		if strings.Contains(lower, ".net core") {
			maj, minorVer := parseLeadingTwoInts(ver)
			return maj, minorVer, true
		}
		maj, minorVer := parseLeadingTwoInts(ver)
		if strings.HasPrefix(lower, ".net ") && maj >= 5 {
			return maj, minorVer, true
		}
		// Environment.Version reports 5.0+ directly on .NET 5+, while .NET Framework 2.0-4.8 reports 2.0.x or 4.0.30319.x.
		return maj, minorVer, maj >= 5
	}

	maj, minorVer := parseLeadingTwoInts(ver)
	if rt == "java" && maj == 1 && minorVer > 0 {
		return minorVer, 0, false
	}
	return maj, minorVer, false
}

func parseLeadingTwoInts(raw string) (int, int) {
	idx := 0
	for idx < len(raw) && (raw[idx] < '0' || raw[idx] > '9') {
		idx++
	}
	if idx >= len(raw) {
		return 0, 0
	}
	major, next := readDigitsInt(raw, idx)
	if next >= len(raw) || (raw[next] != '.' && raw[next] != '_') {
		return major, 0
	}
	minor, _ := readDigitsInt(raw, next+1)
	return major, minor
}

func readDigitsInt(s string, start int) (int, int) {
	val := 0
	i := start
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		d := int(s[i] - '0')
		if val <= 100000 {
			val = val*10 + d
		}
		i++
	}
	return val, i
}

var builtinPluginVariants = []PluginVariantSpec{
	// ==================== priv.core (internal privilege runtime) ====================
	{VariantID: "java5-windows", PluginID: PluginIDPrivCore, Runtime: "java", OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/PrivCorePlugin.class", SourcePath: "runtimes/plugins/priv_core/java/PrivCorePlugin.java", BytecodeMajor: 49, Baseline: true},
	{VariantID: "net35-universal", PluginID: PluginIDPrivCore, Runtime: "dotnet", OSFamilies: []string{OSWindows}, DistPath: "dist/priv/PrivCorePlugin.dll", SourcePath: "runtimes/plugins/priv_core/dotnet/PrivCorePlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-windows", PluginID: PluginIDPrivCore, Runtime: "dotnet", MinMajor: 8, RequireCore: true, OSFamilies: []string{OSWindows}, DistPath: "dist/priv/PrivCorePlugin_net8_win.dll", SourcePath: "runtimes/plugins/priv_core/dotnet/PrivCorePlugin.cs", Entry: "NoOnePlugin"},

	// ==================== linux.priv_audit ====================
	{VariantID: "java5-linux", PluginID: PluginIDLinuxPrivAudit, Runtime: "java", OSFamilies: []string{OSLinux}, DistPath: "dist/plugins/LinuxPrivAuditPlugin.class", SourcePath: "runtimes/plugins/linux_priv_audit/java/LinuxPrivAuditPlugin.java", BytecodeMajor: 49, Baseline: true},

	// ==================== diag.sys_info (always minimum-version universal baseline) ====================
	{VariantID: "java5-universal", PluginID: PluginIDDiagSysInfo, Runtime: "java", DistPath: "dist/plugins/DiagSysInfoPlugin.class", SourcePath: "runtimes/plugins/diag_sys_info/java/DiagSysInfoPlugin.java", BytecodeMajor: 49, Baseline: true},
	{VariantID: "net35-universal", PluginID: PluginIDDiagSysInfo, Runtime: "dotnet", DistPath: "dist/plugins/DiagSysInfoPlugin.dll", SourcePath: "runtimes/plugins/diag_sys_info/dotnet/DiagSysInfoPlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "php53-universal", PluginID: PluginIDDiagSysInfo, Runtime: "php", DistPath: "dist/plugins/diag_sys_info.php", SourcePath: "runtimes/plugins/diag_sys_info/php/diag_sys_info.php", Baseline: true},
	{VariantID: "node16-universal", PluginID: PluginIDDiagSysInfo, Runtime: "nodejs", DistPath: "dist/plugins/diag_sys_info.js", SourcePath: "runtimes/plugins/diag_sys_info/node/diag_sys_info.js", Baseline: true},
	{VariantID: "asp-universal", PluginID: PluginIDDiagSysInfo, Runtime: "asp", DistPath: "dist/plugins/diag_sys_info.asp.js", SourcePath: "runtimes/plugins/diag_sys_info/asp/diag_sys_info.asp.js", Baseline: true},

	// ==================== fs.manager ====================
	{VariantID: "java5-universal", PluginID: PluginIDFsManager, Runtime: "java", DistPath: "dist/plugins/FsManagerPlugin.class", SourcePath: "runtimes/plugins/fs_manager/java/FsManagerPlugin.java", BytecodeMajor: 49, Baseline: true},
	{VariantID: "java8-unix", PluginID: PluginIDFsManager, Runtime: "java", MinMajor: 8, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/FsManagerPlugin_j8_unix.class", SourcePath: "runtimes/plugins/fs_manager/java/FsManagerPlugin_j8_unix.java", BytecodeMajor: 52},
	{VariantID: "java8-windows", PluginID: PluginIDFsManager, Runtime: "java", MinMajor: 8, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/FsManagerPlugin_j8_win.class", SourcePath: "runtimes/plugins/fs_manager/java/FsManagerPlugin_j8_win.java", BytecodeMajor: 52},

	{VariantID: "net35-universal", PluginID: PluginIDFsManager, Runtime: "dotnet", DistPath: "dist/plugins/FsManagerPlugin.dll", SourcePath: "runtimes/plugins/fs_manager/dotnet/FsManagerPlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-unix", PluginID: PluginIDFsManager, Runtime: "dotnet", MinMajor: 8, RequireCore: true, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/FsManagerPlugin_net8_unix.dll", SourcePath: "runtimes/plugins/fs_manager/dotnet/FsManagerPluginModern.cs", Entry: "NoOnePlugin"},
	{VariantID: "net8-windows", PluginID: PluginIDFsManager, Runtime: "dotnet", MinMajor: 8, RequireCore: true, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/FsManagerPlugin_net8_win.dll", SourcePath: "runtimes/plugins/fs_manager/dotnet/FsManagerPluginModern.cs", Entry: "NoOnePlugin"},

	{VariantID: "php53-universal", PluginID: PluginIDFsManager, Runtime: "php", DistPath: "dist/plugins/fs_manager.php", SourcePath: "runtimes/plugins/fs_manager/php/fs_manager.php", Baseline: true},
	{VariantID: "php80-unix", PluginID: PluginIDFsManager, Runtime: "php", MinMajor: 8, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/fs_manager_php8_unix.php", SourcePath: "runtimes/plugins/fs_manager/php/fs_manager_php8_unix.php"},
	{VariantID: "php80-windows", PluginID: PluginIDFsManager, Runtime: "php", MinMajor: 8, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/fs_manager_php8_win.php", SourcePath: "runtimes/plugins/fs_manager/php/fs_manager_php8_win.php"},

	{VariantID: "node16-universal", PluginID: PluginIDFsManager, Runtime: "nodejs", DistPath: "dist/plugins/fs_manager.js", SourcePath: "runtimes/plugins/fs_manager/node/fs_manager.js", Baseline: true},
	{VariantID: "node20-unix", PluginID: PluginIDFsManager, Runtime: "nodejs", MinMajor: 20, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/fs_manager_node20_unix.js", SourcePath: "runtimes/plugins/fs_manager/node/fs_manager_node20_unix.js"},
	{VariantID: "node20-windows", PluginID: PluginIDFsManager, Runtime: "nodejs", MinMajor: 20, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/fs_manager_node20_win.js", SourcePath: "runtimes/plugins/fs_manager/node/fs_manager_node20_win.js"},

	// ==================== cmd.exec ====================
	{VariantID: "java5-universal", PluginID: PluginIDCmdExec, Runtime: "java", DistPath: "dist/plugins/CmdExecPlugin.class", SourcePath: "runtimes/plugins/cmd_exec/java/CmdExecPlugin.java", BytecodeMajor: 49, Baseline: true},
	{VariantID: "java8-unix", PluginID: PluginIDCmdExec, Runtime: "java", MinMajor: 8, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/CmdExecPlugin_j8_unix.class", SourcePath: "runtimes/plugins/cmd_exec/java/CmdExecPlugin_j8_unix.java", BytecodeMajor: 52},
	{VariantID: "java8-windows", PluginID: PluginIDCmdExec, Runtime: "java", MinMajor: 8, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/CmdExecPlugin_j8_win.class", SourcePath: "runtimes/plugins/cmd_exec/java/CmdExecPlugin_j8_win.java", BytecodeMajor: 52},
	{VariantID: "java11-unix", PluginID: PluginIDCmdExec, Runtime: "java", MinMajor: 11, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/CmdExecPlugin_j11_unix.class", SourcePath: "runtimes/plugins/cmd_exec/java/CmdExecPlugin_j11_unix.java", BytecodeMajor: 55},
	{VariantID: "java11-windows", PluginID: PluginIDCmdExec, Runtime: "java", MinMajor: 11, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/CmdExecPlugin_j11_win.class", SourcePath: "runtimes/plugins/cmd_exec/java/CmdExecPlugin_j11_win.java", BytecodeMajor: 55},

	{VariantID: "net35-universal", PluginID: PluginIDCmdExec, Runtime: "dotnet", DistPath: "dist/plugins/CmdExecPlugin.dll", SourcePath: "runtimes/plugins/cmd_exec/dotnet/CmdExecPlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-unix", PluginID: PluginIDCmdExec, Runtime: "dotnet", MinMajor: 8, RequireCore: true, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/CmdExecPlugin_net8_unix.dll", SourcePath: "runtimes/plugins/cmd_exec/dotnet/CmdExecPluginModern.cs", Entry: "NoOnePlugin"},
	{VariantID: "net8-windows", PluginID: PluginIDCmdExec, Runtime: "dotnet", MinMajor: 8, RequireCore: true, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/CmdExecPlugin_net8_win.dll", SourcePath: "runtimes/plugins/cmd_exec/dotnet/CmdExecPluginModern.cs", Entry: "NoOnePlugin"},

	{VariantID: "php53-universal", PluginID: PluginIDCmdExec, Runtime: "php", DistPath: "dist/plugins/cmd_exec.php", SourcePath: "runtimes/plugins/cmd_exec/php/cmd_exec.php", Baseline: true},
	{VariantID: "php80-unix", PluginID: PluginIDCmdExec, Runtime: "php", MinMajor: 8, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/cmd_exec_php8_unix.php", SourcePath: "runtimes/plugins/cmd_exec/php/cmd_exec_php8_unix.php"},
	{VariantID: "php80-windows", PluginID: PluginIDCmdExec, Runtime: "php", MinMajor: 8, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/cmd_exec_php8_win.php", SourcePath: "runtimes/plugins/cmd_exec/php/cmd_exec_php8_win.php"},

	{VariantID: "node16-universal", PluginID: PluginIDCmdExec, Runtime: "nodejs", DistPath: "dist/plugins/cmd_exec.js", SourcePath: "runtimes/plugins/cmd_exec/node/cmd_exec.js", Baseline: true},
	{VariantID: "node20-unix", PluginID: PluginIDCmdExec, Runtime: "nodejs", MinMajor: 20, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/cmd_exec_node20_unix.js", SourcePath: "runtimes/plugins/cmd_exec/node/cmd_exec_node20_unix.js"},
	{VariantID: "node20-windows", PluginID: PluginIDCmdExec, Runtime: "nodejs", MinMajor: 20, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/cmd_exec_node20_win.js", SourcePath: "runtimes/plugins/cmd_exec/node/cmd_exec_node20_win.js"},

	// ==================== net.port_scan ====================
	{VariantID: "java5-universal", PluginID: PluginIDPortScan, Runtime: "java", DistPath: "dist/plugins/PortScanPlugin.class", SourcePath: "runtimes/plugins/port_scan/java/PortScanPlugin.java", BytecodeMajor: 49, Baseline: true},

	{VariantID: "net35-universal", PluginID: PluginIDPortScan, Runtime: "dotnet", DistPath: "dist/plugins/PortScanPlugin.dll", SourcePath: "runtimes/plugins/port_scan/dotnet/PortScanPlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-universal", PluginID: PluginIDPortScan, Runtime: "dotnet", MinMajor: 8, RequireCore: true, DistPath: "dist/plugins/PortScanPlugin_net8.dll", SourcePath: "runtimes/plugins/port_scan/dotnet/PortScanPluginModern.cs", Entry: "NoOnePlugin"},

	{VariantID: "php53-universal", PluginID: PluginIDPortScan, Runtime: "php", DistPath: "dist/plugins/port_scan.php", SourcePath: "runtimes/plugins/port_scan/php/port_scan.php", Baseline: true},

	{VariantID: "node16-universal", PluginID: PluginIDPortScan, Runtime: "nodejs", DistPath: "dist/plugins/port_scan.js", SourcePath: "runtimes/plugins/port_scan/node/port_scan.js", Baseline: true},

	{VariantID: "asp-universal", PluginID: PluginIDPortScan, Runtime: "asp", DistPath: "dist/plugins/port_scan.asp.js", SourcePath: "runtimes/plugins/port_scan/asp/port_scan.asp.js", Baseline: true},
	{VariantID: "jscript58-windows", PluginID: PluginIDPortScan, Runtime: "asp", MinMajor: 5, MinMinor: 8, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/port_scan_js58_win.asp.js", SourcePath: "runtimes/plugins/port_scan/asp/port_scan_js58_win.asp.js"},

	// ==================== net.recon ====================
	{VariantID: "java5-universal", PluginID: PluginIDRecon, Runtime: "java", DistPath: "dist/plugins/ReconPlugin.class", SourcePath: "runtimes/plugins/recon/java/ReconPlugin.java", BytecodeMajor: 49, Baseline: true},

	{VariantID: "net35-universal", PluginID: PluginIDRecon, Runtime: "dotnet", DistPath: "dist/plugins/ReconPlugin.dll", SourcePath: "runtimes/plugins/recon/dotnet/ReconPlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-universal", PluginID: PluginIDRecon, Runtime: "dotnet", MinMajor: 8, RequireCore: true, DistPath: "dist/plugins/ReconPlugin_net8.dll", SourcePath: "runtimes/plugins/recon/dotnet/ReconPlugin.cs", Entry: "NoOnePlugin"},

	{VariantID: "php53-universal", PluginID: PluginIDRecon, Runtime: "php", DistPath: "dist/plugins/recon.php", SourcePath: "runtimes/plugins/recon/php/recon.php", Baseline: true},

	{VariantID: "node16-universal", PluginID: PluginIDRecon, Runtime: "nodejs", DistPath: "dist/plugins/recon.js", SourcePath: "runtimes/plugins/recon/node/recon.js", Baseline: true},

	{VariantID: "asp-universal", PluginID: PluginIDRecon, Runtime: "asp", DistPath: "dist/plugins/recon.asp.js", SourcePath: "runtimes/plugins/recon/asp/recon.asp.js", Baseline: true},
	{VariantID: "jscript58-windows", PluginID: PluginIDRecon, Runtime: "asp", MinMajor: 5, MinMinor: 8, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/recon_js58_win.asp.js", SourcePath: "runtimes/plugins/recon/asp/recon_js58_win.asp.js"},

	// ==================== sys.proc_net ====================
	{VariantID: "java5-universal", PluginID: PluginIDProcNet, Runtime: "java", DistPath: "dist/plugins/ProcNetPlugin.class", SourcePath: "runtimes/plugins/proc_net/java/ProcNetPlugin.java", BytecodeMajor: 49, Baseline: true},
	{VariantID: "java8-linux", PluginID: PluginIDProcNet, Runtime: "java", MinMajor: 8, OSFamilies: []string{OSLinux}, DistPath: "dist/plugins/ProcNetPlugin_j8_linux.class", SourcePath: "runtimes/plugins/proc_net/java/ProcNetPlugin_j8_linux.java", BytecodeMajor: 52},
	{VariantID: "java8-unix", PluginID: PluginIDProcNet, Runtime: "java", MinMajor: 8, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/ProcNetPlugin_j8_unix.class", SourcePath: "runtimes/plugins/proc_net/java/ProcNetPlugin_j8_unix.java", BytecodeMajor: 52},
	{VariantID: "java8-windows", PluginID: PluginIDProcNet, Runtime: "java", MinMajor: 8, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/ProcNetPlugin_j8_win.class", SourcePath: "runtimes/plugins/proc_net/java/ProcNetPlugin_j8_win.java", BytecodeMajor: 52},
	{VariantID: "java11-linux", PluginID: PluginIDProcNet, Runtime: "java", MinMajor: 11, OSFamilies: []string{OSLinux}, DistPath: "dist/plugins/ProcNetPlugin_j11_linux.class", SourcePath: "runtimes/plugins/proc_net/java/ProcNetPlugin_j11_linux.java", BytecodeMajor: 55},
	{VariantID: "java11-unix", PluginID: PluginIDProcNet, Runtime: "java", MinMajor: 11, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/ProcNetPlugin_j11_unix.class", SourcePath: "runtimes/plugins/proc_net/java/ProcNetPlugin_j11_unix.java", BytecodeMajor: 55},
	{VariantID: "java11-windows", PluginID: PluginIDProcNet, Runtime: "java", MinMajor: 11, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/ProcNetPlugin_j11_win.class", SourcePath: "runtimes/plugins/proc_net/java/ProcNetPlugin_j11_win.java", BytecodeMajor: 55},

	{VariantID: "net35-universal", PluginID: PluginIDProcNet, Runtime: "dotnet", DistPath: "dist/plugins/ProcNetPlugin.dll", SourcePath: "runtimes/plugins/proc_net/dotnet/ProcNetPlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-linux", PluginID: PluginIDProcNet, Runtime: "dotnet", MinMajor: 8, RequireCore: true, OSFamilies: []string{OSLinux}, DistPath: "dist/plugins/ProcNetPlugin_net8_linux.dll", SourcePath: "runtimes/plugins/proc_net/dotnet/ProcNetPluginModern.cs", Entry: "NoOnePlugin"},
	{VariantID: "net8-unix", PluginID: PluginIDProcNet, Runtime: "dotnet", MinMajor: 8, RequireCore: true, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/ProcNetPlugin_net8_unix.dll", SourcePath: "runtimes/plugins/proc_net/dotnet/ProcNetPluginModern.cs", Entry: "NoOnePlugin"},
	{VariantID: "net8-windows", PluginID: PluginIDProcNet, Runtime: "dotnet", MinMajor: 8, RequireCore: true, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/ProcNetPlugin_net8_win.dll", SourcePath: "runtimes/plugins/proc_net/dotnet/ProcNetPluginModern.cs", Entry: "NoOnePlugin"},

	{VariantID: "php53-universal", PluginID: PluginIDProcNet, Runtime: "php", DistPath: "dist/plugins/proc_net.php", SourcePath: "runtimes/plugins/proc_net/php/proc_net.php", Baseline: true},
	{VariantID: "php80-linux", PluginID: PluginIDProcNet, Runtime: "php", MinMajor: 8, OSFamilies: []string{OSLinux}, DistPath: "dist/plugins/proc_net_php8_linux.php", SourcePath: "runtimes/plugins/proc_net/php/proc_net_php8_linux.php"},
	{VariantID: "php80-unix", PluginID: PluginIDProcNet, Runtime: "php", MinMajor: 8, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/proc_net_php8_unix.php", SourcePath: "runtimes/plugins/proc_net/php/proc_net_php8_unix.php"},
	{VariantID: "php80-windows", PluginID: PluginIDProcNet, Runtime: "php", MinMajor: 8, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/proc_net_php8_win.php", SourcePath: "runtimes/plugins/proc_net/php/proc_net_php8_win.php"},

	{VariantID: "node16-universal", PluginID: PluginIDProcNet, Runtime: "nodejs", DistPath: "dist/plugins/proc_net.js", SourcePath: "runtimes/plugins/proc_net/node/proc_net.js", Baseline: true},
	{VariantID: "node20-linux", PluginID: PluginIDProcNet, Runtime: "nodejs", MinMajor: 20, OSFamilies: []string{OSLinux}, DistPath: "dist/plugins/proc_net_node20_linux.js", SourcePath: "runtimes/plugins/proc_net/node/proc_net_node20_linux.js"},
	{VariantID: "node20-unix", PluginID: PluginIDProcNet, Runtime: "nodejs", MinMajor: 20, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/proc_net_node20_unix.js", SourcePath: "runtimes/plugins/proc_net/node/proc_net_node20_unix.js"},
	{VariantID: "node20-windows", PluginID: PluginIDProcNet, Runtime: "nodejs", MinMajor: 20, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/proc_net_node20_win.js", SourcePath: "runtimes/plugins/proc_net/node/proc_net_node20_win.js"},

	{VariantID: "asp-universal", PluginID: PluginIDProcNet, Runtime: "asp", DistPath: "dist/plugins/proc_net.asp.js", SourcePath: "runtimes/plugins/proc_net/asp/proc_net.asp.js", Baseline: true},
	{VariantID: "jscript58-windows", PluginID: PluginIDProcNet, Runtime: "asp", MinMajor: 5, MinMinor: 8, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/proc_net_js58_win.asp.js", SourcePath: "runtimes/plugins/proc_net/asp/proc_net_js58_win.asp.js"},

	// ==================== net.http_repeater ====================
	{VariantID: "java5-universal", PluginID: PluginIDHttpRepeater, Runtime: "java", DistPath: "dist/plugins/HttpRepeaterPlugin.class", SourcePath: "runtimes/plugins/http_repeater/java/HttpRepeaterPlugin.java", BytecodeMajor: 49, Baseline: true},
	{VariantID: "java8-universal", PluginID: PluginIDHttpRepeater, Runtime: "java", MinMajor: 8, DistPath: "dist/plugins/HttpRepeaterPlugin_j8.class", SourcePath: "runtimes/plugins/http_repeater/java/HttpRepeaterPlugin_j8.java", BytecodeMajor: 52},

	{VariantID: "net35-universal", PluginID: PluginIDHttpRepeater, Runtime: "dotnet", DistPath: "dist/plugins/HttpRepeaterPlugin.dll", SourcePath: "runtimes/plugins/http_repeater/dotnet/HttpRepeaterPlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-universal", PluginID: PluginIDHttpRepeater, Runtime: "dotnet", MinMajor: 8, RequireCore: true, DistPath: "dist/plugins/HttpRepeaterPlugin_net8.dll", SourcePath: "runtimes/plugins/http_repeater/dotnet/HttpRepeaterPluginModern.cs", Entry: "NoOnePlugin"},

	{VariantID: "php53-universal", PluginID: PluginIDHttpRepeater, Runtime: "php", DistPath: "dist/plugins/http_repeater.php", SourcePath: "runtimes/plugins/http_repeater/php/http_repeater.php", Baseline: true},

	{VariantID: "node16-universal", PluginID: PluginIDHttpRepeater, Runtime: "nodejs", DistPath: "dist/plugins/http_repeater.js", SourcePath: "runtimes/plugins/http_repeater/node/http_repeater.js", Baseline: true},

	{VariantID: "asp-universal", PluginID: PluginIDHttpRepeater, Runtime: "asp", DistPath: "dist/plugins/http_repeater.asp.js", SourcePath: "runtimes/plugins/http_repeater/asp/http_repeater.asp.js", Baseline: true},

	// ==================== java.container (split per-middleware & per-framework single-class Java 1.5 plugins) ====================
	{VariantID: "java5-universal", PluginID: PluginIDJavaContainer, Runtime: "java", DistPath: "dist/plugins/JavaContainerProbePlugin.class", SourcePath: "runtimes/plugins/java_container/java/JavaContainerProbePlugin.java", BytecodeMajor: 49, Baseline: true},
	{VariantID: "java5-tomcat", PluginID: PluginIDJavaContainer, Runtime: "java", JavaContainers: []string{"tomcat"}, DistPath: "dist/plugins/TomcatContainerPlugin.class", SourcePath: "runtimes/plugins/java_container/java/TomcatContainerPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-glassfish", PluginID: PluginIDJavaContainer, Runtime: "java", JavaContainers: []string{"glassfish"}, DistPath: "dist/plugins/GlassFishContainerPlugin.class", SourcePath: "runtimes/plugins/java_container/java/GlassFishContainerPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-inforsuite", PluginID: PluginIDJavaContainer, Runtime: "java", JavaContainers: []string{"inforsuite"}, DistPath: "dist/plugins/InforSuiteContainerPlugin.class", SourcePath: "runtimes/plugins/java_container/java/InforSuiteContainerPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-tongweb", PluginID: PluginIDJavaContainer, Runtime: "java", JavaContainers: []string{"tongweb"}, DistPath: "dist/plugins/TongWebContainerPlugin.class", SourcePath: "runtimes/plugins/java_container/java/TongWebContainerPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-bes", PluginID: PluginIDJavaContainer, Runtime: "java", JavaContainers: []string{"bes"}, DistPath: "dist/plugins/BesContainerPlugin.class", SourcePath: "runtimes/plugins/java_container/java/BesContainerPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-jetty", PluginID: PluginIDJavaContainer, Runtime: "java", JavaContainers: []string{"jetty"}, DistPath: "dist/plugins/JettyContainerPlugin.class", SourcePath: "runtimes/plugins/java_container/java/JettyContainerPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-jetty5", PluginID: PluginIDJavaContainer, Runtime: "java", JavaContainers: []string{"jetty5"}, DistPath: "dist/plugins/Jetty5ContainerPlugin.class", SourcePath: "runtimes/plugins/java_container/java/Jetty5ContainerPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-undertow", PluginID: PluginIDJavaContainer, Runtime: "java", JavaContainers: []string{"undertow"}, DistPath: "dist/plugins/UndertowContainerPlugin.class", SourcePath: "runtimes/plugins/java_container/java/UndertowContainerPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-weblogic", PluginID: PluginIDJavaContainer, Runtime: "java", JavaContainers: []string{"weblogic"}, DistPath: "dist/plugins/WebLogicContainerPlugin.class", SourcePath: "runtimes/plugins/java_container/java/WebLogicContainerPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-websphere", PluginID: PluginIDJavaContainer, Runtime: "java", JavaContainers: []string{"websphere"}, DistPath: "dist/plugins/WebSphereContainerPlugin.class", SourcePath: "runtimes/plugins/java_container/java/WebSphereContainerPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-resin", PluginID: PluginIDJavaContainer, Runtime: "java", JavaContainers: []string{"resin"}, DistPath: "dist/plugins/ResinContainerPlugin.class", SourcePath: "runtimes/plugins/java_container/java/ResinContainerPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-resin2", PluginID: PluginIDJavaContainer, Runtime: "java", JavaContainers: []string{"resin2"}, DistPath: "dist/plugins/Resin2ContainerPlugin.class", SourcePath: "runtimes/plugins/java_container/java/Resin2ContainerPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-apusic", PluginID: PluginIDJavaContainer, Runtime: "java", JavaContainers: []string{"apusic"}, DistPath: "dist/plugins/ApusicContainerPlugin.class", SourcePath: "runtimes/plugins/java_container/java/ApusicContainerPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-spring-mvc", PluginID: PluginIDJavaContainer, Runtime: "java", JavaContainers: []string{"spring_mvc"}, DistPath: "dist/plugins/SpringMvcContainerPlugin.class", SourcePath: "runtimes/plugins/java_container/java/SpringMvcContainerPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-spring-webflux", PluginID: PluginIDJavaContainer, Runtime: "java", JavaContainers: []string{"spring_webflux"}, DistPath: "dist/plugins/SpringWebFluxContainerPlugin.class", SourcePath: "runtimes/plugins/java_container/java/SpringWebFluxContainerPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-netty", PluginID: PluginIDJavaContainer, Runtime: "java", JavaContainers: []string{"netty"}, DistPath: "dist/plugins/NettyContainerPlugin.class", SourcePath: "runtimes/plugins/java_container/java/NettyContainerPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-agent", PluginID: PluginIDJavaContainer, Runtime: "java", JavaContainers: []string{"agent"}, DistPath: "dist/plugins/JavaAgentContainerPlugin.class", SourcePath: "runtimes/plugins/java_container/java/JavaAgentContainerPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-tomcat-ext", PluginID: PluginIDJavaContainer, Runtime: "java", JavaContainers: []string{"tomcat_ext"}, DistPath: "dist/plugins/TomcatExtContainerPlugin.class", SourcePath: "runtimes/plugins/java_container/java/TomcatExtContainerPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-jetty-ext", PluginID: PluginIDJavaContainer, Runtime: "java", JavaContainers: []string{"jetty_ext"}, DistPath: "dist/plugins/JettyExtContainerPlugin.class", SourcePath: "runtimes/plugins/java_container/java/JettyExtContainerPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-rpc", PluginID: PluginIDJavaContainer, Runtime: "java", JavaContainers: []string{"rpc"}, DistPath: "dist/plugins/JavaRpcContainerPlugin.class", SourcePath: "runtimes/plugins/java_container/java/JavaRpcContainerPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-scheduler", PluginID: PluginIDJavaContainer, Runtime: "java", JavaContainers: []string{"scheduler"}, DistPath: "dist/plugins/JavaSchedulerContainerPlugin.class", SourcePath: "runtimes/plugins/java_container/java/JavaSchedulerContainerPlugin.java", BytecodeMajor: 49},

	// ==================== dotnet.container (internal runtime inspection layers) ====================
	{VariantID: "net35-universal", PluginID: "dotnet.container.probe", Runtime: "dotnet", DistPath: "dist/plugins/DotNetContainerProbePlugin.dll", SourcePath: "runtimes/plugins/dotnet_container/dotnet/DotNetContainerProbePlugin.cs", Entry: "DotNetContainerProbePlugin", Baseline: true},
	{VariantID: "net8-universal", PluginID: "dotnet.container.probe", Runtime: "dotnet", MinMajor: 8, RequireCore: true, DistPath: "dist/plugins/DotNetContainerProbePlugin_net8.dll", SourcePath: "runtimes/plugins/dotnet_container/dotnet/DotNetContainerProbePlugin.cs", Entry: "DotNetContainerProbePlugin"},
	{VariantID: "net35-universal", PluginID: "dotnet.container.aspnet_framework", Runtime: "dotnet", DistPath: "dist/plugins/DotNetContainerAspNetFrameworkPlugin.dll", SourcePath: "runtimes/plugins/dotnet_container/dotnet/DotNetContainerAspNetFrameworkPlugin.cs", Entry: "DotNetContainerAspNetFrameworkPlugin", Baseline: true},
	{VariantID: "net8-universal", PluginID: "dotnet.container.aspnet_framework", Runtime: "dotnet", MinMajor: 8, RequireCore: true, DistPath: "dist/plugins/DotNetContainerAspNetFrameworkPlugin_net8.dll", SourcePath: "runtimes/plugins/dotnet_container/dotnet/DotNetContainerAspNetFrameworkPlugin.cs", Entry: "DotNetContainerAspNetFrameworkPlugin"},
	{VariantID: "net35-universal", PluginID: "dotnet.container.mvc", Runtime: "dotnet", DistPath: "dist/plugins/DotNetContainerMvcPlugin.dll", SourcePath: "runtimes/plugins/dotnet_container/dotnet/DotNetContainerMvcPlugin.cs", Entry: "DotNetContainerMvcPlugin", Baseline: true},
	{VariantID: "net8-universal", PluginID: "dotnet.container.mvc", Runtime: "dotnet", MinMajor: 8, RequireCore: true, DistPath: "dist/plugins/DotNetContainerMvcPlugin_net8.dll", SourcePath: "runtimes/plugins/dotnet_container/dotnet/DotNetContainerMvcPlugin.cs", Entry: "DotNetContainerMvcPlugin"},
	{VariantID: "net35-universal", PluginID: "dotnet.container.aspnet_core", Runtime: "dotnet", DistPath: "dist/plugins/DotNetContainerAspNetCorePlugin.dll", SourcePath: "runtimes/plugins/dotnet_container/dotnet/DotNetContainerAspNetCorePlugin.cs", Entry: "DotNetContainerAspNetCorePlugin", Baseline: true},
	{VariantID: "net8-universal", PluginID: "dotnet.container.aspnet_core", Runtime: "dotnet", MinMajor: 8, RequireCore: true, DistPath: "dist/plugins/DotNetContainerAspNetCorePlugin_net8.dll", SourcePath: "runtimes/plugins/dotnet_container/dotnet/DotNetContainerAspNetCorePlugin.cs", Entry: "DotNetContainerAspNetCorePlugin"},

	// ==================== dotnet.config_audit ====================
	{VariantID: "net35-universal", PluginID: PluginIDDotNetConfigAudit, Runtime: "dotnet", DistPath: "dist/plugins/DotNetConfigAuditPlugin.dll", SourcePath: "runtimes/plugins/dotnet_config_audit/dotnet/DotNetConfigAuditPlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-universal", PluginID: PluginIDDotNetConfigAudit, Runtime: "dotnet", MinMajor: 8, RequireCore: true, DistPath: "dist/plugins/DotNetConfigAuditPlugin_net8.dll", SourcePath: "runtimes/plugins/dotnet_config_audit/dotnet/DotNetConfigAuditPlugin.cs", Entry: "NoOnePlugin"},

	// ==================== dotnet.assembly ====================
	{VariantID: "net35-universal", PluginID: PluginIDDotNetAssembly, Runtime: "dotnet", DistPath: "dist/plugins/DotNetAssemblyPlugin.dll", SourcePath: "runtimes/plugins/dotnet_assembly/dotnet/DotNetAssemblyPlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-universal", PluginID: PluginIDDotNetAssembly, Runtime: "dotnet", MinMajor: 8, RequireCore: true, DistPath: "dist/plugins/DotNetAssemblyPlugin_net8.dll", SourcePath: "runtimes/plugins/dotnet_assembly/dotnet/DotNetAssemblyPlugin.cs", Entry: "NoOnePlugin"},

	// ==================== dotnet.snippet ====================
	{VariantID: "net35-universal", PluginID: PluginIDDotNetSnippet, Runtime: "dotnet", DistPath: "dist/plugins/DotNetSnippetPlugin.dll", SourcePath: "runtimes/plugins/dotnet_snippet/dotnet/DotNetSnippetPlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-universal", PluginID: PluginIDDotNetSnippet, Runtime: "dotnet", MinMajor: 8, RequireCore: true, DistPath: "dist/plugins/DotNetSnippetPlugin_net8.dll", SourcePath: "runtimes/plugins/dotnet_snippet/dotnet/DotNetSnippetPlugin.cs", Entry: "NoOnePlugin"},

	// ==================== dotnet.interop ====================
	{VariantID: "net35-universal", PluginID: PluginIDDotNetInterop, Runtime: "dotnet", DistPath: "dist/plugins/DotNetInteropPlugin.dll", SourcePath: "runtimes/plugins/dotnet_interop/dotnet/DotNetInteropPlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-universal", PluginID: PluginIDDotNetInterop, Runtime: "dotnet", MinMajor: 8, RequireCore: true, DistPath: "dist/plugins/DotNetInteropPlugin_net8.dll", SourcePath: "runtimes/plugins/dotnet_interop/dotnet/DotNetInteropPlugin.cs", Entry: "NoOnePlugin"},

	// ==================== dotnet.bundle ====================
	{VariantID: "net35-universal", PluginID: PluginIDDotNetBundle, Runtime: "dotnet", DistPath: "dist/plugins/DotNetBundlePlugin.dll", SourcePath: "runtimes/plugins/dotnet_bundle/dotnet/DotNetBundlePlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-universal", PluginID: PluginIDDotNetBundle, Runtime: "dotnet", MinMajor: 8, RequireCore: true, DistPath: "dist/plugins/DotNetBundlePlugin_net8.dll", SourcePath: "runtimes/plugins/dotnet_bundle/dotnet/DotNetBundlePlugin.cs", Entry: "NoOnePlugin"},

	// ==================== archive.pack ====================
	{VariantID: "java5-universal", PluginID: PluginIDArchivePack, Runtime: "java", DistPath: "dist/plugins/ArchivePackPlugin.class", SourcePath: "runtimes/plugins/archive_pack/java/ArchivePackPlugin.java", BytecodeMajor: 49, Baseline: true},
	{VariantID: "net35-universal", PluginID: PluginIDArchivePack, Runtime: "dotnet", DistPath: "dist/plugins/ArchivePackPlugin.dll", SourcePath: "runtimes/plugins/archive_pack/dotnet/ArchivePackPlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-universal", PluginID: PluginIDArchivePack, Runtime: "dotnet", MinMajor: 8, RequireCore: true, DistPath: "dist/plugins/ArchivePackPlugin_net8.dll", SourcePath: "runtimes/plugins/archive_pack/dotnet/ArchivePackPlugin.cs", Entry: "NoOnePlugin"},
	{VariantID: "php53-universal", PluginID: PluginIDArchivePack, Runtime: "php", DistPath: "dist/plugins/archive_pack.php", SourcePath: "runtimes/plugins/archive_pack/php/archive_pack.php", Baseline: true},
	{VariantID: "node16-universal", PluginID: PluginIDArchivePack, Runtime: "nodejs", DistPath: "dist/plugins/archive_pack.js", SourcePath: "runtimes/plugins/archive_pack/node/archive_pack.js", Baseline: true},

	// ==================== net.http_download ====================
	{VariantID: "java5-universal", PluginID: PluginIDHTTPDownload, Runtime: "java", DistPath: "dist/plugins/HttpDownloadPlugin.class", SourcePath: "runtimes/plugins/http_download/java/HttpDownloadPlugin.java", BytecodeMajor: 49, Baseline: true},
	{VariantID: "net35-universal", PluginID: PluginIDHTTPDownload, Runtime: "dotnet", DistPath: "dist/plugins/HttpDownloadPlugin.dll", SourcePath: "runtimes/plugins/http_download/dotnet/HttpDownloadPlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-universal", PluginID: PluginIDHTTPDownload, Runtime: "dotnet", MinMajor: 8, RequireCore: true, DistPath: "dist/plugins/HttpDownloadPlugin_net8.dll", SourcePath: "runtimes/plugins/http_download/dotnet/HttpDownloadPlugin.cs", Entry: "NoOnePlugin"},
	{VariantID: "php53-universal", PluginID: PluginIDHTTPDownload, Runtime: "php", DistPath: "dist/plugins/http_download.php", SourcePath: "runtimes/plugins/http_download/php/http_download.php", Baseline: true},
	{VariantID: "node16-universal", PluginID: PluginIDHTTPDownload, Runtime: "nodejs", DistPath: "dist/plugins/http_download.js", SourcePath: "runtimes/plugins/http_download/node/http_download.js", Baseline: true},

	// ==================== java.inspector (single-class Java 5 split layers) ====================
	{VariantID: "java5-universal", PluginID: PluginIDJavaInspector, Runtime: "java", DistPath: "dist/plugins/JavaInspectorProbePlugin.class", SourcePath: "runtimes/plugins/java_inspector/java/JavaInspectorProbePlugin.java", BytecodeMajor: 49, Baseline: true},
	{VariantID: "java5-threads", PluginID: PluginIDJavaInspector, Runtime: "java", DistPath: "dist/plugins/JavaInspectorThreadsPlugin.class", SourcePath: "runtimes/plugins/java_inspector/java/JavaInspectorThreadsPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-objects", PluginID: PluginIDJavaInspector, Runtime: "java", DistPath: "dist/plugins/JavaInspectorObjectsPlugin.class", SourcePath: "runtimes/plugins/java_inspector/java/JavaInspectorObjectsPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-classes", PluginID: PluginIDJavaInspector, Runtime: "java", DistPath: "dist/plugins/JavaInspectorClassesPlugin.class", SourcePath: "runtimes/plugins/java_inspector/java/JavaInspectorClassesPlugin.java", BytecodeMajor: 49},
	{VariantID: "java5-classloaders", PluginID: PluginIDJavaInspector, Runtime: "java", DistPath: "dist/plugins/JavaInspectorClassloadersPlugin.class", SourcePath: "runtimes/plugins/java_inspector/java/JavaInspectorClassloadersPlugin.java", BytecodeMajor: 49},

	// ==================== advanced target toolkit (Java) ====================
	{VariantID: "java5-universal", PluginID: PluginIDMemoryDump, Runtime: "java", DistPath: "dist/plugins/MemoryDumpPlugin.class", SourcePath: "runtimes/plugins/memory_dump/java/MemoryDumpPlugin.java", BytecodeMajor: 49, Baseline: true},
	{VariantID: "java5-universal", PluginID: PluginIDBytecodeLoader, Runtime: "java", DistPath: "dist/plugins/BytecodeLoaderPlugin.class", SourcePath: "runtimes/plugins/bytecode_loader/java/BytecodeLoaderPlugin.java", BytecodeMajor: 49, Baseline: true},
	{VariantID: "java5-universal", PluginID: PluginIDShiroKey, Runtime: "java", DistPath: "dist/plugins/ShiroKeyPlugin.class", SourcePath: "runtimes/plugins/shiro_key/java/ShiroKeyPlugin.java", BytecodeMajor: 49, Baseline: true},

	// ==================== desktop.screenshot ====================
	{VariantID: "java5-universal", PluginID: PluginIDDesktopScreenshot, Runtime: "java", DistPath: "dist/plugins/DesktopScreenshotPlugin.class", SourcePath: "runtimes/plugins/desktop_screenshot/java/DesktopScreenshotPlugin.java", BytecodeMajor: 49, Baseline: true},
	{VariantID: "net35-windows", PluginID: PluginIDDesktopScreenshot, Runtime: "dotnet", OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/DesktopScreenshotPlugin.dll", SourcePath: "runtimes/plugins/desktop_screenshot/dotnet/DesktopScreenshotPlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-windows", PluginID: PluginIDDesktopScreenshot, Runtime: "dotnet", MinMajor: 8, RequireCore: true, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/DesktopScreenshotPlugin_net8_win.dll", SourcePath: "runtimes/plugins/desktop_screenshot/dotnet/DesktopScreenshotPlugin.cs", Entry: "NoOnePlugin"},

	// ==================== db.manager ====================
	{VariantID: "java5-universal", PluginID: PluginIDDBManager, Runtime: "java", DistPath: "dist/plugins/DbManagerPlugin.class", SourcePath: "runtimes/plugins/db_manager/java/DbManagerPlugin.java", BytecodeMajor: 49, Baseline: true},
	{VariantID: "net35-universal", PluginID: PluginIDDBManager, Runtime: "dotnet", DistPath: "dist/plugins/DbManagerPlugin.dll", SourcePath: "runtimes/plugins/db_manager/dotnet/DbManagerPlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-universal", PluginID: PluginIDDBManager, Runtime: "dotnet", MinMajor: 8, RequireCore: true, DistPath: "dist/plugins/DbManagerPlugin_net8.dll", SourcePath: "runtimes/plugins/db_manager/dotnet/DbManagerPluginModern.cs", Entry: "NoOnePlugin"},
	{VariantID: "php53-universal", PluginID: PluginIDDBManager, Runtime: "php", DistPath: "dist/plugins/db_manager.php", SourcePath: "runtimes/plugins/db_manager/php/db_manager.php", Baseline: true},
	{VariantID: "node16-universal", PluginID: PluginIDDBManager, Runtime: "nodejs", DistPath: "dist/plugins/db_manager.js", SourcePath: "runtimes/plugins/db_manager/node/db_manager.js", Baseline: true},
	{VariantID: "asp-universal", PluginID: PluginIDDBManager, Runtime: "asp", DistPath: "dist/plugins/db_manager.asp.js", SourcePath: "runtimes/plugins/db_manager/asp/db_manager.asp.js", Baseline: true},

	// ==================== db.inspector ====================
	{VariantID: "java5-universal", PluginID: PluginIDDBInspector, Runtime: "java", DistPath: "dist/plugins/DbInspectorPlugin.class", SourcePath: "runtimes/plugins/db_inspector/java/DbInspectorPlugin.java", BytecodeMajor: 49, Baseline: true},
	{VariantID: "net35-universal", PluginID: PluginIDDBInspector, Runtime: "dotnet", DistPath: "dist/plugins/DbInspectorPlugin.dll", SourcePath: "runtimes/plugins/db_inspector/dotnet/DbInspectorPlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-universal", PluginID: PluginIDDBInspector, Runtime: "dotnet", MinMajor: 8, RequireCore: true, DistPath: "dist/plugins/DbInspectorPlugin_net8.dll", SourcePath: "runtimes/plugins/db_inspector/dotnet/DbInspectorPluginModern.cs", Entry: "NoOnePlugin"},
	{VariantID: "php53-universal", PluginID: PluginIDDBInspector, Runtime: "php", DistPath: "dist/plugins/db_inspector.php", SourcePath: "runtimes/plugins/db_inspector/php/db_inspector.php", Baseline: true},
	{VariantID: "node16-universal", PluginID: PluginIDDBInspector, Runtime: "nodejs", DistPath: "dist/plugins/db_inspector.js", SourcePath: "runtimes/plugins/db_inspector/node/db_inspector.js", Baseline: true},
	{VariantID: "asp-universal", PluginID: PluginIDDBInspector, Runtime: "asp", DistPath: "dist/plugins/db_inspector.asp.js", SourcePath: "runtimes/plugins/db_inspector/asp/db_inspector.asp.js", Baseline: true},
}

func AllPluginVariants() []PluginVariantSpec {
	out := make([]PluginVariantSpec, len(builtinPluginVariants))
	copy(out, builtinPluginVariants)
	return out
}

func ListPluginVariants(pluginID, runtime string) []PluginVariantSpec {
	rt := strings.ToLower(strings.TrimSpace(runtime))
	var out []PluginVariantSpec
	for _, spec := range builtinPluginVariants {
		if spec.PluginID == pluginID && (rt == "" || spec.Runtime == rt) {
			out = append(out, spec)
		}
	}
	return out
}

func NormalizeJavaContainerID(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	lower = strings.ReplaceAll(lower, "-", "_")
	switch lower {
	case "", "jvm", "servlet", "unknown", "standalone":
		return ""
	case "tomcat", "apache tomcat", "jboss", "geronimo":
		return "tomcat"
	case "glassfish", "eclipse glassfish", "payara":
		return "glassfish"
	case "inforsuite", "inforsuite as":
		return "inforsuite"
	case "tongweb":
		return "tongweb"
	case "bes", "bes appserver":
		return "bes"
	case "jetty", "eclipse jetty":
		return "jetty"
	case "jetty5":
		return "jetty5"
	case "undertow", "wildfly", "jboss eap":
		return "undertow"
	case "weblogic", "oracle weblogic", "oracle weblogic server":
		return "weblogic"
	case "websphere", "ibm websphere", "open liberty", "liberty":
		return "websphere"
	case "resin", "caucho resin":
		return "resin"
	case "resin2":
		return "resin2"
	case "apusic":
		return "apusic"
	case "spring_mvc", "spring mvc", "spring_webmvc", "spring webmvc":
		return "spring_mvc"
	case "spring_webflux", "spring webflux", "webflux", "spring_cloud_gateway", "spring cloud gateway":
		return "spring_webflux"
	case "netty", "reactor netty", "reactor_netty":
		return "netty"
	case "tomcat_ext":
		return "tomcat_ext"
	case "jetty_ext":
		return "jetty_ext"
	case "rpc", "dubbo", "apache dubbo", "grpc", "grpc_java", "triple":
		return "rpc"
	case "scheduler", "xxljob", "xxl_job", "quartz":
		return "scheduler"
	case "agent", "java_agent":
		return "agent"
	}
	switch {
	case strings.Contains(lower, "inforsuite"):
		return "inforsuite"
	case strings.Contains(lower, "glassfish") || strings.Contains(lower, "payara"):
		return "glassfish"
	case strings.Contains(lower, "tongweb"):
		return "tongweb"
	case strings.Contains(lower, "weblogic"):
		return "weblogic"
	case strings.Contains(lower, "websphere") || strings.Contains(lower, "liberty"):
		return "websphere"
	case strings.Contains(lower, "undertow") || strings.Contains(lower, "wildfly"):
		return "undertow"
	case strings.Contains(lower, "tomcat_ext"):
		return "tomcat_ext"
	case strings.Contains(lower, "tomcat"):
		return "tomcat"
	case strings.Contains(lower, "jetty_ext"):
		return "jetty_ext"
	case strings.Contains(lower, "jetty"):
		return "jetty"
	case strings.Contains(lower, "resin"):
		return "resin"
	case strings.Contains(lower, "apusic"):
		return "apusic"
	case strings.Contains(lower, "webflux") || strings.Contains(lower, "cloud_gateway"):
		return "spring_webflux"
	case strings.Contains(lower, "netty"):
		return "netty"
	case strings.Contains(lower, "xxl") || strings.Contains(lower, "quartz") || strings.Contains(lower, "scheduler"):
		return "scheduler"
	case strings.Contains(lower, "dubbo") || strings.Contains(lower, "grpc") || strings.Contains(lower, "triple"):
		return "rpc"
	default:
		return ""
	}
}

func ResolvePluginVariantByID(pluginID, runtime, variantID string) (ResolvedPluginArtifact, error) {
	rt := strings.ToLower(strings.TrimSpace(runtime))
	vid := strings.TrimSpace(variantID)
	for _, spec := range builtinPluginVariants {
		if spec.PluginID == pluginID && spec.Runtime == rt && spec.VariantID == vid {
			payload, err := readCached(spec.DistPath)
			if err != nil {
				return ResolvedPluginArtifact{}, fmt.Errorf("read embedded plugin artifact %s (%s): %w", spec.DistPath, spec.VariantID, err)
			}
			return ResolvedPluginArtifact{Spec: spec, Payload: payload}, nil
		}
	}
	return ResolvedPluginArtifact{}, fmt.Errorf("%w: runtime %s variant %s for plugin %s", ErrUnsupportedRuntime, runtime, variantID, pluginID)
}

func ResolveBaselinePluginArtifact(pluginID, runtime string) (ResolvedPluginArtifact, error) {
	rt := strings.ToLower(strings.TrimSpace(runtime))
	for _, spec := range builtinPluginVariants {
		if spec.PluginID == pluginID && spec.Runtime == rt && spec.Baseline {
			payload, err := readCached(spec.DistPath)
			if err != nil {
				return ResolvedPluginArtifact{}, fmt.Errorf("read embedded baseline plugin artifact %s (%s): %w", spec.DistPath, spec.VariantID, err)
			}
			return ResolvedPluginArtifact{Spec: spec, Payload: payload}, nil
		}
	}
	return ResolvedPluginArtifact{}, fmt.Errorf("%w: runtime %s for plugin %s", ErrUnsupportedRuntime, runtime, pluginID)
}

func ResolvePluginArtifact(pluginID string, target TargetProfile) (ResolvedPluginArtifact, error) {
	rt := strings.ToLower(strings.TrimSpace(target.Runtime))
	// diag.sys_info collects initial target telemetry before a verified snapshot exists and must always run the minimum-version universal baseline.
	// java.inspector uses its baseline probe artifact when resolved directly; individual layers are selected via ResolvePluginVariantByID.
	if pluginID == PluginIDDiagSysInfo || pluginID == PluginIDJavaInspector {
		return ResolveBaselinePluginArtifact(pluginID, rt)
	}
	var best *PluginVariantSpec
	bestScore := -1

	for i := range builtinPluginVariants {
		spec := &builtinPluginVariants[i]
		if spec.PluginID != pluginID || spec.Runtime != rt {
			continue
		}
		score, ok := matchVariantScore(*spec, target)
		if !ok {
			continue
		}
		if score > bestScore {
			best = spec
			bestScore = score
		}
	}
	if best == nil {
		return ResolvedPluginArtifact{}, fmt.Errorf("%w: runtime %s for plugin %s", ErrUnsupportedRuntime, target.Runtime, pluginID)
	}
	payload, err := readCached(best.DistPath)
	if err != nil {
		return ResolvedPluginArtifact{}, fmt.Errorf("read embedded plugin artifact %s (%s): %w", best.DistPath, best.VariantID, err)
	}
	return ResolvedPluginArtifact{Spec: *best, Payload: payload}, nil
}

func matchVariantScore(spec PluginVariantSpec, target TargetProfile) (int, bool) {
	if spec.RequireCore && !target.IsDotNetCore {
		return 0, false
	}
	if spec.MinMajor > 0 {
		if target.MajorVersion < spec.MinMajor {
			return 0, false
		}
		if target.MajorVersion == spec.MinMajor && target.MinorVersion < spec.MinMinor {
			return 0, false
		}
	}
	if len(spec.JavaContainers) > 0 {
		normContainer := NormalizeJavaContainerID(target.JavaContainer)
		if normContainer == "" || !slices.Contains(spec.JavaContainers, normContainer) {
			return 0, false
		}
	}
	osScore, osOK := matchOSScore(spec.OSFamilies, target.OSFamily)
	if !osOK {
		return 0, false
	}

	// Deterministic ranking:
	// 1. Container-specialized Java variants beat generic variants (+2,000,000).
	// 2. Specialized variants beat baseline universal variants (+1,000,000).
	// 3. Higher language target version wins (enables newer native APIs).
	// 4. Exact OS match (linux/windows/darwin = 2) beats family match (unix = 1) beats universal (0).
	score := 0
	if len(spec.JavaContainers) > 0 {
		score += 2_000_000
	}
	if !spec.Baseline {
		score += 1_000_000
	}
	if osScore > 0 {
		score += 500_000
	}
	score += spec.MinMajor*1_000 + spec.MinMinor*10
	if spec.RequireCore {
		score += 100
	}
	score += osScore
	return score, true
}

func matchOSScore(allowed []string, targetOS string) (int, bool) {
	if len(allowed) == 0 {
		return 0, true
	}
	if targetOS == "" {
		return 0, false
	}
	best := 0
	for _, fam := range allowed {
		switch {
		case fam == targetOS:
			if fam == OSUnix {
				best = max(best, 1)
			} else {
				best = max(best, 2)
			}
		case fam == OSUnix && (targetOS == OSLinux || targetOS == OSDarwin || targetOS == OSUnix):
			best = max(best, 1)
		}
	}
	if best == 0 {
		return 0, false
	}
	return best, true
}
