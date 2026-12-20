package assets

import (
	"errors"
	"fmt"
	"strings"
)

var ErrUnsupportedRuntime = errors.New("unsupported runtime")

const (
	PluginIDDiagSysInfo   = "diag.sys_info"
	PluginIDFsManager     = "fs.manager"
	PluginIDCmdExec       = "cmd.exec"
	PluginIDPortScan      = "net.port_scan"
	PluginIDProcNet       = "sys.proc_net"
	PluginIDHttpRepeater  = "net.http_repeater"
	PluginIDJavaContainer = "java.container"
	PluginIDPrivCore      = "priv.core"
)

const (
	OSLinux   = "linux"
	OSWindows = "windows"
	OSDarwin  = "darwin"
	OSUnix    = "unix"
)

type TargetProfile struct {
	Runtime      string
	OSFamily     string
	LanguageVer  string
	MajorVersion int
	MinorVersion int
	IsDotNetCore bool
}

type PluginVariantSpec struct {
	VariantID     string
	PluginID      string
	Runtime       string
	MinMajor      int
	MinMinor      int
	RequireCore   bool
	OSFamilies    []string
	DistPath      string
	SourcePath    string
	Entry         string
	BytecodeMajor uint16
	Baseline      bool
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
	{VariantID: "net35-universal", PluginID: PluginIDPrivCore, Runtime: "dotnet", OSFamilies: []string{OSWindows}, DistPath: "dist/priv/PrivCorePlugin.dll", SourcePath: "plugins/priv_core/dotnet/PrivCorePlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-windows", PluginID: PluginIDPrivCore, Runtime: "dotnet", MinMajor: 8, RequireCore: true, OSFamilies: []string{OSWindows}, DistPath: "dist/priv/PrivCorePlugin_net8_win.dll", SourcePath: "plugins/priv_core/dotnet/PrivCorePlugin.cs", Entry: "NoOnePlugin"},

	// ==================== diag.sys_info (always minimum-version universal baseline) ====================
	{VariantID: "java5-universal", PluginID: PluginIDDiagSysInfo, Runtime: "java", DistPath: "dist/plugins/DiagSysInfoPlugin.class", SourcePath: "plugins/diag_sys_info/java/DiagSysInfoPlugin.java", BytecodeMajor: 49, Baseline: true},
	{VariantID: "net35-universal", PluginID: PluginIDDiagSysInfo, Runtime: "dotnet", DistPath: "dist/plugins/DiagSysInfoPlugin.dll", SourcePath: "plugins/diag_sys_info/dotnet/DiagSysInfoPlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "php53-universal", PluginID: PluginIDDiagSysInfo, Runtime: "php", DistPath: "dist/plugins/diag_sys_info.php", SourcePath: "plugins/diag_sys_info/php/diag_sys_info.php", Baseline: true},
	{VariantID: "node16-universal", PluginID: PluginIDDiagSysInfo, Runtime: "nodejs", DistPath: "dist/plugins/diag_sys_info.js", SourcePath: "plugins/diag_sys_info/node/diag_sys_info.js", Baseline: true},
	{VariantID: "asp-universal", PluginID: PluginIDDiagSysInfo, Runtime: "asp", DistPath: "dist/plugins/diag_sys_info.asp.js", SourcePath: "plugins/diag_sys_info/asp/diag_sys_info.asp.js", Baseline: true},

	// ==================== fs.manager ====================
	{VariantID: "java5-universal", PluginID: PluginIDFsManager, Runtime: "java", DistPath: "dist/plugins/FsManagerPlugin.class", SourcePath: "plugins/fs_manager/java/FsManagerPlugin.java", BytecodeMajor: 49, Baseline: true},
	{VariantID: "java8-unix", PluginID: PluginIDFsManager, Runtime: "java", MinMajor: 8, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/FsManagerPlugin_j8_unix.class", SourcePath: "plugins/fs_manager/java/FsManagerPlugin_j8_unix.java", BytecodeMajor: 52},
	{VariantID: "java8-windows", PluginID: PluginIDFsManager, Runtime: "java", MinMajor: 8, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/FsManagerPlugin_j8_win.class", SourcePath: "plugins/fs_manager/java/FsManagerPlugin_j8_win.java", BytecodeMajor: 52},

	{VariantID: "net35-universal", PluginID: PluginIDFsManager, Runtime: "dotnet", DistPath: "dist/plugins/FsManagerPlugin.dll", SourcePath: "plugins/fs_manager/dotnet/FsManagerPlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-unix", PluginID: PluginIDFsManager, Runtime: "dotnet", MinMajor: 8, RequireCore: true, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/FsManagerPlugin_net8_unix.dll", SourcePath: "plugins/fs_manager/dotnet/FsManagerPluginModern.cs", Entry: "NoOnePlugin"},
	{VariantID: "net8-windows", PluginID: PluginIDFsManager, Runtime: "dotnet", MinMajor: 8, RequireCore: true, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/FsManagerPlugin_net8_win.dll", SourcePath: "plugins/fs_manager/dotnet/FsManagerPluginModern.cs", Entry: "NoOnePlugin"},

	{VariantID: "php53-universal", PluginID: PluginIDFsManager, Runtime: "php", DistPath: "dist/plugins/fs_manager.php", SourcePath: "plugins/fs_manager/php/fs_manager.php", Baseline: true},
	{VariantID: "php80-unix", PluginID: PluginIDFsManager, Runtime: "php", MinMajor: 8, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/fs_manager_php8_unix.php", SourcePath: "plugins/fs_manager/php/fs_manager_php8_unix.php"},
	{VariantID: "php80-windows", PluginID: PluginIDFsManager, Runtime: "php", MinMajor: 8, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/fs_manager_php8_win.php", SourcePath: "plugins/fs_manager/php/fs_manager_php8_win.php"},

	{VariantID: "node16-universal", PluginID: PluginIDFsManager, Runtime: "nodejs", DistPath: "dist/plugins/fs_manager.js", SourcePath: "plugins/fs_manager/node/fs_manager.js", Baseline: true},
	{VariantID: "node20-unix", PluginID: PluginIDFsManager, Runtime: "nodejs", MinMajor: 20, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/fs_manager_node20_unix.js", SourcePath: "plugins/fs_manager/node/fs_manager_node20_unix.js"},
	{VariantID: "node20-windows", PluginID: PluginIDFsManager, Runtime: "nodejs", MinMajor: 20, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/fs_manager_node20_win.js", SourcePath: "plugins/fs_manager/node/fs_manager_node20_win.js"},

	// ==================== cmd.exec ====================
	{VariantID: "java5-universal", PluginID: PluginIDCmdExec, Runtime: "java", DistPath: "dist/plugins/CmdExecPlugin.class", SourcePath: "plugins/cmd_exec/java/CmdExecPlugin.java", BytecodeMajor: 49, Baseline: true},
	{VariantID: "java8-unix", PluginID: PluginIDCmdExec, Runtime: "java", MinMajor: 8, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/CmdExecPlugin_j8_unix.class", SourcePath: "plugins/cmd_exec/java/CmdExecPlugin_j8_unix.java", BytecodeMajor: 52},
	{VariantID: "java8-windows", PluginID: PluginIDCmdExec, Runtime: "java", MinMajor: 8, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/CmdExecPlugin_j8_win.class", SourcePath: "plugins/cmd_exec/java/CmdExecPlugin_j8_win.java", BytecodeMajor: 52},
	{VariantID: "java11-unix", PluginID: PluginIDCmdExec, Runtime: "java", MinMajor: 11, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/CmdExecPlugin_j11_unix.class", SourcePath: "plugins/cmd_exec/java/CmdExecPlugin_j11_unix.java", BytecodeMajor: 55},
	{VariantID: "java11-windows", PluginID: PluginIDCmdExec, Runtime: "java", MinMajor: 11, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/CmdExecPlugin_j11_win.class", SourcePath: "plugins/cmd_exec/java/CmdExecPlugin_j11_win.java", BytecodeMajor: 55},

	{VariantID: "net35-universal", PluginID: PluginIDCmdExec, Runtime: "dotnet", DistPath: "dist/plugins/CmdExecPlugin.dll", SourcePath: "plugins/cmd_exec/dotnet/CmdExecPlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-unix", PluginID: PluginIDCmdExec, Runtime: "dotnet", MinMajor: 8, RequireCore: true, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/CmdExecPlugin_net8_unix.dll", SourcePath: "plugins/cmd_exec/dotnet/CmdExecPluginModern.cs", Entry: "NoOnePlugin"},
	{VariantID: "net8-windows", PluginID: PluginIDCmdExec, Runtime: "dotnet", MinMajor: 8, RequireCore: true, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/CmdExecPlugin_net8_win.dll", SourcePath: "plugins/cmd_exec/dotnet/CmdExecPluginModern.cs", Entry: "NoOnePlugin"},

	{VariantID: "php53-universal", PluginID: PluginIDCmdExec, Runtime: "php", DistPath: "dist/plugins/cmd_exec.php", SourcePath: "plugins/cmd_exec/php/cmd_exec.php", Baseline: true},
	{VariantID: "php80-unix", PluginID: PluginIDCmdExec, Runtime: "php", MinMajor: 8, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/cmd_exec_php8_unix.php", SourcePath: "plugins/cmd_exec/php/cmd_exec_php8_unix.php"},
	{VariantID: "php80-windows", PluginID: PluginIDCmdExec, Runtime: "php", MinMajor: 8, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/cmd_exec_php8_win.php", SourcePath: "plugins/cmd_exec/php/cmd_exec_php8_win.php"},

	{VariantID: "node16-universal", PluginID: PluginIDCmdExec, Runtime: "nodejs", DistPath: "dist/plugins/cmd_exec.js", SourcePath: "plugins/cmd_exec/node/cmd_exec.js", Baseline: true},
	{VariantID: "node20-unix", PluginID: PluginIDCmdExec, Runtime: "nodejs", MinMajor: 20, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/cmd_exec_node20_unix.js", SourcePath: "plugins/cmd_exec/node/cmd_exec_node20_unix.js"},
	{VariantID: "node20-windows", PluginID: PluginIDCmdExec, Runtime: "nodejs", MinMajor: 20, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/cmd_exec_node20_win.js", SourcePath: "plugins/cmd_exec/node/cmd_exec_node20_win.js"},

	// ==================== net.port_scan ====================
	{VariantID: "java5-universal", PluginID: PluginIDPortScan, Runtime: "java", DistPath: "dist/plugins/PortScanPlugin.class", SourcePath: "plugins/port_scan/java/PortScanPlugin.java", BytecodeMajor: 49, Baseline: true},

	{VariantID: "net35-universal", PluginID: PluginIDPortScan, Runtime: "dotnet", DistPath: "dist/plugins/PortScanPlugin.dll", SourcePath: "plugins/port_scan/dotnet/PortScanPlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-universal", PluginID: PluginIDPortScan, Runtime: "dotnet", MinMajor: 8, RequireCore: true, DistPath: "dist/plugins/PortScanPlugin_net8.dll", SourcePath: "plugins/port_scan/dotnet/PortScanPluginModern.cs", Entry: "NoOnePlugin"},

	{VariantID: "php53-universal", PluginID: PluginIDPortScan, Runtime: "php", DistPath: "dist/plugins/port_scan.php", SourcePath: "plugins/port_scan/php/port_scan.php", Baseline: true},

	{VariantID: "node16-universal", PluginID: PluginIDPortScan, Runtime: "nodejs", DistPath: "dist/plugins/port_scan.js", SourcePath: "plugins/port_scan/node/port_scan.js", Baseline: true},

	{VariantID: "asp-universal", PluginID: PluginIDPortScan, Runtime: "asp", DistPath: "dist/plugins/port_scan.asp.js", SourcePath: "plugins/port_scan/asp/port_scan.asp.js", Baseline: true},
	{VariantID: "jscript58-windows", PluginID: PluginIDPortScan, Runtime: "asp", MinMajor: 5, MinMinor: 8, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/port_scan_js58_win.asp.js", SourcePath: "plugins/port_scan/asp/port_scan_js58_win.asp.js"},

	// ==================== sys.proc_net ====================
	{VariantID: "java5-universal", PluginID: PluginIDProcNet, Runtime: "java", DistPath: "dist/plugins/ProcNetPlugin.class", SourcePath: "plugins/proc_net/java/ProcNetPlugin.java", BytecodeMajor: 49, Baseline: true},
	{VariantID: "java8-linux", PluginID: PluginIDProcNet, Runtime: "java", MinMajor: 8, OSFamilies: []string{OSLinux}, DistPath: "dist/plugins/ProcNetPlugin_j8_linux.class", SourcePath: "plugins/proc_net/java/ProcNetPlugin_j8_linux.java", BytecodeMajor: 52},
	{VariantID: "java8-unix", PluginID: PluginIDProcNet, Runtime: "java", MinMajor: 8, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/ProcNetPlugin_j8_unix.class", SourcePath: "plugins/proc_net/java/ProcNetPlugin_j8_unix.java", BytecodeMajor: 52},
	{VariantID: "java8-windows", PluginID: PluginIDProcNet, Runtime: "java", MinMajor: 8, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/ProcNetPlugin_j8_win.class", SourcePath: "plugins/proc_net/java/ProcNetPlugin_j8_win.java", BytecodeMajor: 52},
	{VariantID: "java11-linux", PluginID: PluginIDProcNet, Runtime: "java", MinMajor: 11, OSFamilies: []string{OSLinux}, DistPath: "dist/plugins/ProcNetPlugin_j11_linux.class", SourcePath: "plugins/proc_net/java/ProcNetPlugin_j11_linux.java", BytecodeMajor: 55},
	{VariantID: "java11-unix", PluginID: PluginIDProcNet, Runtime: "java", MinMajor: 11, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/ProcNetPlugin_j11_unix.class", SourcePath: "plugins/proc_net/java/ProcNetPlugin_j11_unix.java", BytecodeMajor: 55},
	{VariantID: "java11-windows", PluginID: PluginIDProcNet, Runtime: "java", MinMajor: 11, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/ProcNetPlugin_j11_win.class", SourcePath: "plugins/proc_net/java/ProcNetPlugin_j11_win.java", BytecodeMajor: 55},

	{VariantID: "net35-universal", PluginID: PluginIDProcNet, Runtime: "dotnet", DistPath: "dist/plugins/ProcNetPlugin.dll", SourcePath: "plugins/proc_net/dotnet/ProcNetPlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-linux", PluginID: PluginIDProcNet, Runtime: "dotnet", MinMajor: 8, RequireCore: true, OSFamilies: []string{OSLinux}, DistPath: "dist/plugins/ProcNetPlugin_net8_linux.dll", SourcePath: "plugins/proc_net/dotnet/ProcNetPluginModern.cs", Entry: "NoOnePlugin"},
	{VariantID: "net8-unix", PluginID: PluginIDProcNet, Runtime: "dotnet", MinMajor: 8, RequireCore: true, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/ProcNetPlugin_net8_unix.dll", SourcePath: "plugins/proc_net/dotnet/ProcNetPluginModern.cs", Entry: "NoOnePlugin"},
	{VariantID: "net8-windows", PluginID: PluginIDProcNet, Runtime: "dotnet", MinMajor: 8, RequireCore: true, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/ProcNetPlugin_net8_win.dll", SourcePath: "plugins/proc_net/dotnet/ProcNetPluginModern.cs", Entry: "NoOnePlugin"},

	{VariantID: "php53-universal", PluginID: PluginIDProcNet, Runtime: "php", DistPath: "dist/plugins/proc_net.php", SourcePath: "plugins/proc_net/php/proc_net.php", Baseline: true},
	{VariantID: "php80-linux", PluginID: PluginIDProcNet, Runtime: "php", MinMajor: 8, OSFamilies: []string{OSLinux}, DistPath: "dist/plugins/proc_net_php8_linux.php", SourcePath: "plugins/proc_net/php/proc_net_php8_linux.php"},
	{VariantID: "php80-unix", PluginID: PluginIDProcNet, Runtime: "php", MinMajor: 8, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/proc_net_php8_unix.php", SourcePath: "plugins/proc_net/php/proc_net_php8_unix.php"},
	{VariantID: "php80-windows", PluginID: PluginIDProcNet, Runtime: "php", MinMajor: 8, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/proc_net_php8_win.php", SourcePath: "plugins/proc_net/php/proc_net_php8_win.php"},

	{VariantID: "node16-universal", PluginID: PluginIDProcNet, Runtime: "nodejs", DistPath: "dist/plugins/proc_net.js", SourcePath: "plugins/proc_net/node/proc_net.js", Baseline: true},
	{VariantID: "node20-linux", PluginID: PluginIDProcNet, Runtime: "nodejs", MinMajor: 20, OSFamilies: []string{OSLinux}, DistPath: "dist/plugins/proc_net_node20_linux.js", SourcePath: "plugins/proc_net/node/proc_net_node20_linux.js"},
	{VariantID: "node20-unix", PluginID: PluginIDProcNet, Runtime: "nodejs", MinMajor: 20, OSFamilies: []string{OSUnix}, DistPath: "dist/plugins/proc_net_node20_unix.js", SourcePath: "plugins/proc_net/node/proc_net_node20_unix.js"},
	{VariantID: "node20-windows", PluginID: PluginIDProcNet, Runtime: "nodejs", MinMajor: 20, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/proc_net_node20_win.js", SourcePath: "plugins/proc_net/node/proc_net_node20_win.js"},

	{VariantID: "asp-universal", PluginID: PluginIDProcNet, Runtime: "asp", DistPath: "dist/plugins/proc_net.asp.js", SourcePath: "plugins/proc_net/asp/proc_net.asp.js", Baseline: true},
	{VariantID: "jscript58-windows", PluginID: PluginIDProcNet, Runtime: "asp", MinMajor: 5, MinMinor: 8, OSFamilies: []string{OSWindows}, DistPath: "dist/plugins/proc_net_js58_win.asp.js", SourcePath: "plugins/proc_net/asp/proc_net_js58_win.asp.js"},

	// ==================== net.http_repeater ====================
	{VariantID: "java5-universal", PluginID: PluginIDHttpRepeater, Runtime: "java", DistPath: "dist/plugins/HttpRepeaterPlugin.class", SourcePath: "plugins/http_repeater/java/HttpRepeaterPlugin.java", BytecodeMajor: 49, Baseline: true},
	{VariantID: "java8-universal", PluginID: PluginIDHttpRepeater, Runtime: "java", MinMajor: 8, DistPath: "dist/plugins/HttpRepeaterPlugin_j8.class", SourcePath: "plugins/http_repeater/java/HttpRepeaterPlugin_j8.java", BytecodeMajor: 52},

	{VariantID: "net35-universal", PluginID: PluginIDHttpRepeater, Runtime: "dotnet", DistPath: "dist/plugins/HttpRepeaterPlugin.dll", SourcePath: "plugins/http_repeater/dotnet/HttpRepeaterPlugin.cs", Entry: "NoOnePlugin", Baseline: true},
	{VariantID: "net8-universal", PluginID: PluginIDHttpRepeater, Runtime: "dotnet", MinMajor: 8, RequireCore: true, DistPath: "dist/plugins/HttpRepeaterPlugin_net8.dll", SourcePath: "plugins/http_repeater/dotnet/HttpRepeaterPluginModern.cs", Entry: "NoOnePlugin"},

	{VariantID: "php53-universal", PluginID: PluginIDHttpRepeater, Runtime: "php", DistPath: "dist/plugins/http_repeater.php", SourcePath: "plugins/http_repeater/php/http_repeater.php", Baseline: true},

	{VariantID: "node16-universal", PluginID: PluginIDHttpRepeater, Runtime: "nodejs", DistPath: "dist/plugins/http_repeater.js", SourcePath: "plugins/http_repeater/node/http_repeater.js", Baseline: true},

	{VariantID: "asp-universal", PluginID: PluginIDHttpRepeater, Runtime: "asp", DistPath: "dist/plugins/http_repeater.asp.js", SourcePath: "plugins/http_repeater/asp/http_repeater.asp.js", Baseline: true},

	// ==================== java.container ====================
	{VariantID: "java5-universal", PluginID: PluginIDJavaContainer, Runtime: "java", DistPath: "dist/plugins/JavaContainerPlugin.class", SourcePath: "plugins/java_container/java/JavaContainerPlugin.java", BytecodeMajor: 49, Baseline: true},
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
	if pluginID == PluginIDDiagSysInfo {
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
	osScore, osOK := matchOSScore(spec.OSFamilies, target.OSFamily)
	if !osOK {
		return 0, false
	}

	// Deterministic ranking:
	// 1. Specialized variants beat baseline universal variants.
	// 2. Higher language target version wins (enables newer native APIs).
	// 3. Exact OS match (linux/windows/darwin = 2) beats family match (unix = 1) beats universal (0).
	score := 0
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
