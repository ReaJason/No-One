//go:build windows

package desktopscreenshot

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type windowsPluginProbeReport struct {
	SystemDPI         int               `json:"system_dpi"`
	SystemDPISource   string            `json:"system_dpi_source"`
	SyntheticPNGPath  string            `json:"synthetic_png_path"`
	Probe             map[string]string `json:"probe"`
	Capture           map[string]string `json:"capture"`
	JunctionParent    map[string]string `json:"junction_parent"`
	JunctionRoot      map[string]string `json:"junction_root"`
	AdsPath           map[string]string `json:"ads_path"`
	DevicePath        map[string]string `json:"device_path"`
	ReservedName      map[string]string `json:"reserved_name"`
	SuperscriptDevice map[string]string `json:"superscript_device"`
}

func repoRootFromPkg(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	return abs
}

func createNTFSJunction(t *testing.T, linkPath, targetDir string) {
	t.Helper()
	cmd := exec.Command("cmd.exe", "/c", "mklink", "/J", linkPath, targetDir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("mklink /J %s -> %s failed: %v\n%s", linkPath, targetDir, err, string(out))
	}
	t.Cleanup(func() {
		_ = exec.Command("cmd.exe", "/c", "rmdir", linkPath).Run()
	})
}

func verifySyntheticPNG(t *testing.T, pngPath string) {
	t.Helper()
	raw, err := os.ReadFile(pngPath)
	if err != nil {
		t.Fatalf("read synthetic PNG %s: %v", pngPath, err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("png.Decode(%s): %v", pngPath, err)
	}
	bounds := img.Bounds()
	if bounds.Dx() != 4 || bounds.Dy() != 3 {
		t.Fatalf("synthetic PNG dimensions = %dx%d, want 4x3", bounds.Dx(), bounds.Dy())
	}
	for y := 0; y < 3; y++ {
		for x := 0; x < 4; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			wantR := uint8(0x10 + x*0x20)
			wantG := uint8(0x20 + y*0x30)
			wantB := uint8(0x90 - x*0x10)
			if uint8(r>>8) != wantR || uint8(g>>8) != wantG || uint8(b>>8) != wantB {
				t.Fatalf("pixel(%d,%d) = (%02x,%02x,%02x), want (%02x,%02x,%02x)",
					x, y, uint8(r>>8), uint8(g>>8), uint8(b>>8), wantR, wantG, wantB)
			}
		}
	}
}

func assertWindowsPluginReport(t *testing.T, report windowsPluginProbeReport) {
	t.Helper()
	if report.SystemDPI <= 0 || report.SystemDPISource != "system" {
		t.Fatalf("GetSystemDpi = dpi:%d source:%q, want dpi>0 source=system", report.SystemDPI, report.SystemDPISource)
	}
	verifySyntheticPNG(t, report.SyntheticPNGPath)

	if report.Probe["ok"] != "1" || report.Probe["action"] != "probe" || report.Probe["runtime"] != "dotnet" || report.Probe["desktop_module_present"] != "1" {
		t.Fatalf("unexpected probe result: %+v", report.Probe)
	}
	if report.JunctionParent["ok"] != "0" || report.JunctionParent["error_code"] != CodePermissionDenied {
		t.Fatalf("junction parent result = %+v, want permission_denied", report.JunctionParent)
	}
	if report.JunctionRoot["ok"] != "0" || report.JunctionRoot["error_code"] != CodePermissionDenied {
		t.Fatalf("junction root result = %+v, want permission_denied", report.JunctionRoot)
	}
	for name, res := range map[string]map[string]string{
		"ads":         report.AdsPath,
		"device":      report.DevicePath,
		"reserved":    report.ReservedName,
		"superscript": report.SuperscriptDevice,
	} {
		if res["ok"] != "0" || res["error_code"] != "invalid_input" {
			t.Fatalf("%s validation result = %+v, want invalid_input", name, res)
		}
	}

	if report.Probe["available"] == "1" {
		if report.Capture["ok"] != "1" || report.Capture["mime_type"] != "image/png" {
			t.Fatalf("interactive capture failed: %+v", report.Capture)
		}
		raw, err := os.ReadFile(report.Capture["path"])
		if err != nil {
			t.Fatalf("read captured PNG %s: %v", report.Capture["path"], err)
		}
		if _, err := png.Decode(bytes.NewReader(raw)); err != nil {
			t.Fatalf("decode captured PNG: %v", err)
		}
		sum := sha256.Sum256(raw)
		if report.Capture["sha256"] != hex.EncodeToString(sum[:]) {
			t.Fatalf("capture sha256 = %q, want %s", report.Capture["sha256"], hex.EncodeToString(sum[:]))
		}
		if report.Capture["inline_included"] == "1" {
			decoded, err := base64.StdEncoding.DecodeString(report.Capture["image_base64"])
			if err != nil || !bytes.Equal(decoded, raw) {
				t.Fatalf("inline image_base64 mismatch: err=%v", err)
			}
		}
	} else {
		if report.Capture["ok"] != "0" || report.Capture["error_code"] != "unsupported_session" ||
			report.Capture["reason_code"] != report.Probe["reason_code"] {
			t.Fatalf("non-interactive capture = %+v, want unsupported_session/%s", report.Capture, report.Probe["reason_code"])
		}
	}
}

func TestWindowsDotNetFrameworkDesktopScreenshotArtifact(t *testing.T) {
	psPath, err := exec.LookPath("powershell.exe")
	if err != nil {
		t.Skip("powershell.exe is not available")
	}
	dllPath := filepath.Join(repoRootFromPkg(t), "internal", "assets", "dist", "plugins", "DesktopScreenshotPlugin.dll")
	workDir := t.TempDir()
	realDir := filepath.Join(workDir, "real")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatalf("mkdir real: %v", err)
	}
	junctionDir := filepath.Join(workDir, "junction-dir")
	rootJunction := filepath.Join(workDir, "junction-root")
	createNTFSJunction(t, junctionDir, realDir)
	createNTFSJunction(t, rootJunction, workDir)

	synthPath := filepath.Join(workDir, "synth-net35.png")
	capturePath := filepath.Join(workDir, "capture-net35.png")
	reportPath := filepath.Join(workDir, "report.json")
	scriptPath := filepath.Join(workDir, "verify.ps1")

	script := `param(
  [string]$DllPath,
  [string]$WorkDir,
  [string]$JunctionDir,
  [string]$RootJunction,
  [string]$SynthPath,
  [string]$CapturePath,
  [string]$ReportPath
)
$ErrorActionPreference = 'Stop'
Add-Type -TypeDefinition @'
using System;
using System.Collections.Generic;
public static class NoOneNet35Invoker {
  public static bool Exec(object plugin, Dictionary<string, object> args, Dictionary<string, object> output) {
    return plugin.Equals(new object[] { "exec", args, output });
  }
}
'@
$asm = [System.Reflection.Assembly]::Load([System.IO.File]::ReadAllBytes($DllPath))
$type = $asm.GetType('NoOnePlugin', $true)
$plugin = [System.Activator]::CreateInstance($type)
$flags = [System.Reflection.BindingFlags]'NonPublic,Static'

function Invoke-Plugin([hashtable]$ArgsTable) {
  $argsDict = New-Object 'System.Collections.Generic.Dictionary[string,object]'
  foreach ($k in $ArgsTable.Keys) { $argsDict[$k] = $ArgsTable[$k] }
  $outDict = New-Object 'System.Collections.Generic.Dictionary[string,object]'
  $ok = [NoOneNet35Invoker]::Exec($plugin, $argsDict, $outDict)
  if (-not $ok) { throw "NoOnePlugin.Equals returned false" }
  $res = @{}
  foreach ($kv in $outDict.GetEnumerator()) {
    if ($kv.Value -is [byte[]]) {
      $res[$kv.Key] = [System.Text.Encoding]::UTF8.GetString($kv.Value)
    } else {
      $res[$kv.Key] = [string]$kv.Value
    }
  }
  return $res
}

$dpiMethod = $type.GetMethod('GetSystemDpi', $flags)
$dpiArgs = [object[]]@([string]'')
$sysDpi = [int]$dpiMethod.Invoke($null, $dpiArgs)
$sysDpiSource = [string]$dpiArgs[0]

$setDpiMethod = $type.GetMethod('SetPerMonitorDpiAwareness', $flags)
$restoreDpiMethod = $type.GetMethod('RestoreDpiAwareness', $flags)
$prevDpi = $setDpiMethod.Invoke($null, $null)
$restoreDpiMethod.Invoke($null, [object[]]@($prevDpi)) | Out-Null

$imgType = $type.GetNestedType('CapturedImage', [System.Reflection.BindingFlags]'NonPublic')
$img = [System.Activator]::CreateInstance($imgType)
$imgType.GetField('Width').SetValue($img, 4)
$imgType.GetField('Height').SetValue($img, 3)
$imgType.GetField('Stride').SetValue($img, 16)
$buf = New-Object byte[] (4 * 3 * 4)
for ($y = 0; $y -lt 3; $y++) {
  for ($x = 0; $x -lt 4; $x++) {
    $off = ($y * 4 + $x) * 4
    $buf[$off]     = [byte](0x90 - $x * 0x10)
    $buf[$off + 1] = [byte](0x20 + $y * 0x30)
    $buf[$off + 2] = [byte](0x10 + $x * 0x20)
    $buf[$off + 3] = [byte]0xFF
  }
}
$ptr = [System.Runtime.InteropServices.Marshal]::AllocHGlobal($buf.Length)
[System.Runtime.InteropServices.Marshal]::Copy($buf, 0, $ptr, $buf.Length)
$imgType.GetField('Pixels').SetValue($img, $ptr)
$writePngMethod = $type.GetMethod('WritePng', $flags)
$fs = [System.IO.File]::Create($SynthPath)
try {
  $writePngMethod.Invoke($null, [object[]]@($fs, $img)) | Out-Null
} finally {
  $fs.Close()
}

$report = @{
  system_dpi = $sysDpi
  system_dpi_source = $sysDpiSource
  synthetic_png_path = $SynthPath
  probe = Invoke-Plugin @{ action = 'probe' }
  capture = Invoke-Plugin @{ action = 'capture'; target = 'primary'; output_path = $CapturePath; overwrite = '1'; inline = '1'; max_inline_bytes = '524288'; allowed_roots = $WorkDir }
  junction_parent = Invoke-Plugin @{ action = 'capture'; output_path = (Join-Path $JunctionDir 'shot.png'); allowed_roots = $WorkDir }
  junction_root = Invoke-Plugin @{ action = 'capture'; output_path = (Join-Path $WorkDir 'root-junc.png'); allowed_roots = $RootJunction }
  ads_path = Invoke-Plugin @{ action = 'capture'; output_path = (Join-Path $WorkDir 'shot.png:ads'); allowed_roots = $WorkDir }
  device_path = Invoke-Plugin @{ action = 'capture'; output_path = '\\.\NUL' }
  reserved_name = Invoke-Plugin @{ action = 'capture'; output_path = (Join-Path $WorkDir 'CON .png'); allowed_roots = $WorkDir }
  superscript_device = Invoke-Plugin @{ action = 'capture'; output_path = (Join-Path $WorkDir ("COM" + [char]0x00B9 + ".png")); allowed_roots = $WorkDir }
}
$json = $report | ConvertTo-Json -Depth 6
[System.IO.File]::WriteAllText($ReportPath, $json, [System.Text.Encoding]::UTF8)
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatalf("write verify.ps1: %v", err)
	}
	cmd := exec.Command(psPath, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", scriptPath,
		"-DllPath", dllPath,
		"-WorkDir", workDir,
		"-JunctionDir", junctionDir,
		"-RootJunction", rootJunction,
		"-SynthPath", synthPath,
		"-CapturePath", capturePath,
		"-ReportPath", reportPath,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("powershell net35 verification failed: %v\n%s", err, string(out))
	}
	rawReport, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatalf("read report.json: %v", err)
	}
	rawReport = bytes.TrimPrefix(rawReport, []byte{0xEF, 0xBB, 0xBF})
	var report windowsPluginProbeReport
	if err := json.Unmarshal(rawReport, &report); err != nil {
		t.Fatalf("unmarshal report.json: %v\n%s", err, string(rawReport))
	}
	assertWindowsPluginReport(t, report)
}

func TestWindowsJavaDesktopScreenshotJunctionAndValidation(t *testing.T) {
	javaBin, err := exec.LookPath("java")
	if err != nil {
		t.Skip("java is not available")
	}
	javacBin, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("javac is not available")
	}
	pluginDir := filepath.Join(repoRootFromPkg(t), "internal", "assets", "dist", "plugins")
	workDir := t.TempDir()
	realDir := filepath.Join(workDir, "real")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatalf("mkdir real: %v", err)
	}
	junctionDir := filepath.Join(workDir, "junction-dir")
	rootJunction := filepath.Join(workDir, "junction-root")
	createNTFSJunction(t, junctionDir, realDir)
	createNTFSJunction(t, rootJunction, workDir)

	runnerSrc := `import java.util.*;
public final class Runner {
  public static void main(String[] args) throws Exception {
    String workDir = args[0];
    String junctionDir = args[1];
    String rootJunction = args[2];
    Object plugin = Class.forName("DesktopScreenshotPlugin").getDeclaredConstructor().newInstance();
    expect(plugin, map("action", "capture", "output_path", junctionDir + "\\shot.png", "allowed_roots", workDir), "permission_denied");
    expect(plugin, map("action", "capture", "output_path", workDir + "\\root-junc.png", "allowed_roots", rootJunction), "permission_denied");
    expect(plugin, map("action", "capture", "output_path", workDir + "\\shot.png:ads", "allowed_roots", workDir), "invalid_input");
    expect(plugin, map("action", "capture", "output_path", "\\\\.\\NUL"), "invalid_input");
    expect(plugin, map("action", "capture", "output_path", workDir + "\\CON .png", "allowed_roots", workDir), "invalid_input");
    expect(plugin, map("action", "capture", "output_path", workDir + "\\LPT\u00b2.png", "allowed_roots", workDir), "invalid_input");
    System.out.println("JAVA_WINDOWS_OK");
  }
  private static Map<String, Object> map(String... kv) {
    Map<String, Object> m = new HashMap<String, Object>();
    for (int i = 0; i < kv.length; i += 2) m.put(kv[i], kv[i + 1]);
    return m;
  }
  private static void expect(Object plugin, Map<String, Object> args, String wantCode) {
    Map<String, Object> out = new HashMap<String, Object>();
    if (!plugin.equals(new Object[]{"exec", args, out})) {
      throw new AssertionError("plugin.equals returned false for " + args);
    }
    if (!"0".equals(String.valueOf(out.get("ok"))) || !wantCode.equals(String.valueOf(out.get("error_code")))) {
      throw new AssertionError("got " + out + ", want error_code=" + wantCode + " for " + args);
    }
  }
}
`
	runnerFile := filepath.Join(workDir, "Runner.java")
	if err := os.WriteFile(runnerFile, []byte(runnerSrc), 0o600); err != nil {
		t.Fatalf("write Runner.java: %v", err)
	}
	if out, err := exec.Command(javacBin, "-d", workDir, runnerFile).CombinedOutput(); err != nil {
		t.Fatalf("javac Runner.java: %v\n%s", err, string(out))
	}
	cp := workDir + string(os.PathListSeparator) + pluginDir
	out, err := exec.Command(javaBin, "-Djava.awt.headless=true", "-cp", cp, "Runner", workDir, junctionDir, rootJunction).CombinedOutput()
	if err != nil {
		t.Fatalf("java Runner failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "JAVA_WINDOWS_OK") {
		t.Fatalf("unexpected java Runner output: %s", string(out))
	}
}

func detectDotNetTargetFramework(dotnetBin string) string {
	out, err := exec.Command(dotnetBin, "--list-sdks").Output()
	if err != nil {
		return ""
	}
	var fallback string
	for line := range strings.SplitSeq(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		parts := strings.Split(fields[0], ".")
		if len(parts) < 2 {
			continue
		}
		if parts[0] == "8" {
			return "net8.0"
		}
		if fallback == "" && (parts[0] == "9" || parts[0] == "10") {
			fallback = "net" + parts[0] + ".0"
		}
	}
	return fallback
}

func TestWindowsDotNet8DesktopScreenshotArtifact(t *testing.T) {
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet SDK is not available")
	}
	tfm := detectDotNetTargetFramework(dotnetBin)
	if tfm == "" {
		t.Skip("no .NET 8+ SDK available for modern Windows plugin verification")
	}

	dllPath := filepath.Join(repoRootFromPkg(t), "internal", "assets", "dist", "plugins", "DesktopScreenshotPlugin_net8_win.dll")
	workDir := t.TempDir()
	realDir := filepath.Join(workDir, "real")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatalf("mkdir real: %v", err)
	}
	junctionDir := filepath.Join(workDir, "junction-dir")
	rootJunction := filepath.Join(workDir, "junction-root")
	createNTFSJunction(t, junctionDir, realDir)
	createNTFSJunction(t, rootJunction, workDir)

	synthPath := filepath.Join(workDir, "synth-net8.png")
	capturePath := filepath.Join(workDir, "capture-net8.png")
	reportPath := filepath.Join(workDir, "report-net8.json")
	runnerDir := filepath.Join(workDir, "runner")
	if err := os.MkdirAll(runnerDir, 0o755); err != nil {
		t.Fatalf("mkdir runner: %v", err)
	}

	csproj := `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <OutputType>Exe</OutputType>
    <TargetFramework>` + tfm + `</TargetFramework>
    <Nullable>disable</Nullable>
    <ImplicitUsings>disable</ImplicitUsings>
  </PropertyGroup>
</Project>
`
	programCS := `using System;
using System.Collections.Generic;
using System.IO;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Text;
using System.Text.Json;

public static class Program
{
    public static int Main(string[] args)
    {
        string dllPath = args[0];
        string workDir = args[1];
        string junctionDir = args[2];
        string rootJunction = args[3];
        string synthPath = args[4];
        string capturePath = args[5];
        string reportPath = args[6];

        Assembly asm = Assembly.Load(File.ReadAllBytes(dllPath));
        Type type = asm.GetType("NoOnePlugin", true);
        object plugin = Activator.CreateInstance(type);
        BindingFlags flags = BindingFlags.NonPublic | BindingFlags.Static;

        object[] dpiArgs = new object[] { "" };
        int sysDpi = (int)type.GetMethod("GetSystemDpi", flags).Invoke(null, dpiArgs);
        string sysDpiSource = (string)dpiArgs[0];

        object prevDpi = type.GetMethod("SetPerMonitorDpiAwareness", flags).Invoke(null, null);
        type.GetMethod("RestoreDpiAwareness", flags).Invoke(null, new object[] { prevDpi });

        Type imgType = type.GetNestedType("CapturedImage", BindingFlags.NonPublic);
        object img = Activator.CreateInstance(imgType);
        imgType.GetField("Width").SetValue(img, 4);
        imgType.GetField("Height").SetValue(img, 3);
        imgType.GetField("Stride").SetValue(img, 16);
        byte[] buf = new byte[4 * 3 * 4];
        for (int y = 0; y < 3; y++)
        {
            for (int x = 0; x < 4; x++)
            {
                int off = (y * 4 + x) * 4;
                buf[off] = (byte)(0x90 - x * 0x10);
                buf[off + 1] = (byte)(0x20 + y * 0x30);
                buf[off + 2] = (byte)(0x10 + x * 0x20);
                buf[off + 3] = 0xFF;
            }
        }
        IntPtr ptr = Marshal.AllocHGlobal(buf.Length);
        Marshal.Copy(buf, 0, ptr, buf.Length);
        imgType.GetField("Pixels").SetValue(img, ptr);
        using (FileStream fs = File.Create(synthPath))
        {
            type.GetMethod("WritePng", flags).Invoke(null, new object[] { fs, img });
        }

        Dictionary<string, object> report = new Dictionary<string, object>
        {
            { "system_dpi", sysDpi },
            { "system_dpi_source", sysDpiSource },
            { "synthetic_png_path", synthPath },
            { "probe", Exec(plugin, new Dictionary<string, object> { { "action", "probe" } }) },
            { "capture", Exec(plugin, new Dictionary<string, object> { { "action", "capture" }, { "target", "primary" }, { "output_path", capturePath }, { "overwrite", "1" }, { "inline", "1" }, { "max_inline_bytes", "524288" }, { "allowed_roots", workDir } }) },
            { "junction_parent", Exec(plugin, new Dictionary<string, object> { { "action", "capture" }, { "output_path", Path.Combine(junctionDir, "shot.png") }, { "allowed_roots", workDir } }) },
            { "junction_root", Exec(plugin, new Dictionary<string, object> { { "action", "capture" }, { "output_path", Path.Combine(workDir, "root-junc.png") }, { "allowed_roots", rootJunction } }) },
            { "ads_path", Exec(plugin, new Dictionary<string, object> { { "action", "capture" }, { "output_path", Path.Combine(workDir, "shot.png:ads") }, { "allowed_roots", workDir } }) },
            { "device_path", Exec(plugin, new Dictionary<string, object> { { "action", "capture" }, { "output_path", "\\\\.\\NUL" } }) },
            { "reserved_name", Exec(plugin, new Dictionary<string, object> { { "action", "capture" }, { "output_path", Path.Combine(workDir, "CON .png") }, { "allowed_roots", workDir } }) },
            { "superscript_device", Exec(plugin, new Dictionary<string, object> { { "action", "capture" }, { "output_path", Path.Combine(workDir, "COM\u00B9.png") }, { "allowed_roots", workDir } }) },
        };
        File.WriteAllText(reportPath, JsonSerializer.Serialize(report), Encoding.UTF8);
        return 0;
    }

    private static Dictionary<string, string> Exec(object plugin, Dictionary<string, object> args)
    {
        Dictionary<string, object> output = new Dictionary<string, object>();
        if (!plugin.Equals(new object[] { "exec", args, output }))
        {
            throw new InvalidOperationException("NoOnePlugin.Equals returned false");
        }
        Dictionary<string, string> res = new Dictionary<string, string>();
        foreach (KeyValuePair<string, object> kv in output)
        {
            byte[] raw = kv.Value as byte[];
            res[kv.Key] = raw != null ? Encoding.UTF8.GetString(raw) : Convert.ToString(kv.Value);
        }
        return res;
    }
}
`
	if err := os.WriteFile(filepath.Join(runnerDir, "Runner.csproj"), []byte(csproj), 0o600); err != nil {
		t.Fatalf("write Runner.csproj: %v", err)
	}
	if err := os.WriteFile(filepath.Join(runnerDir, "Program.cs"), []byte(programCS), 0o600); err != nil {
		t.Fatalf("write Program.cs: %v", err)
	}
	cmd := exec.Command(dotnetBin, "run", "--project", runnerDir, "--",
		dllPath, workDir, junctionDir, rootJunction, synthPath, capturePath, reportPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("dotnet net8 verification failed: %v\n%s", err, string(out))
	}
	rawReport, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatalf("read report-net8.json: %v", err)
	}
	rawReport = bytes.TrimPrefix(rawReport, []byte{0xEF, 0xBB, 0xBF})
	var report windowsPluginProbeReport
	if err := json.Unmarshal(rawReport, &report); err != nil {
		t.Fatalf("unmarshal report-net8.json: %v\n%s", err, string(rawReport))
	}
	assertWindowsPluginReport(t, report)
}
