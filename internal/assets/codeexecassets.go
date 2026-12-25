package assets

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
)

const (
	PluginIDJavaCodeExecHost          = "java.code_exec.host"
	PluginIDJavaCodeExecSnippetRunner = "java.code_exec.snippet.runner"
	PluginIDJavaCodeExecJarHost       = "java.code_exec.jar.host"
	PluginIDJavaCodeExecJnaAdapter    = "java.code_exec.jna.adapter"
	PluginIDNativeLoaderHelper        = "native.loader.helper"
	PluginIDJavaSnippet               = "java.snippet"
	PluginIDJavaJAR                   = "java.jar"
	PluginIDJavaJNA                   = "java.jna"
	PluginIDNativeLoader              = "native.loader"

	JavaCodeExecHostDistPath         = "dist/codeexec/JavaCodeExecHostPlugin.class"
	JavaCodeExecRunnerDistPath       = "dist/codeexec/JavaCodeExecRunnerPlugin.class"
	JavaCodeExecJarHostDistPath      = "dist/codeexec/JavaCodeExecJarHostPlugin.class"
	JavaCodeExecJnaAdapterDistPath   = "dist/codeexec/JavaCodeExecJnaAdapterPlugin.class"
	JavaCodeExecNativeHelperDistPath = "dist/codeexec/JavaCodeExecNativeHelperPlugin.class"
	JavaCodeExecMaxClassBytes        = 262144
	NativeHelperSumsDistPath         = "dist/native_helper/SHA256SUMS"
)

func resolveCodeExecClass(distPath string) ([]byte, error) {
	payload, err := readCached(distPath)
	if err != nil {
		return nil, fmt.Errorf("read embedded java code exec plugin %s: %w", distPath, err)
	}
	if len(payload) < 8 || binary.BigEndian.Uint32(payload[0:4]) != 0xCAFEBABE {
		return nil, fmt.Errorf("embedded java code exec plugin %s is not a valid JVM classfile", distPath)
	}
	if major := binary.BigEndian.Uint16(payload[6:8]); major != 49 {
		return nil, fmt.Errorf("embedded java code exec plugin %s bytecode major = %d, want 49", distPath, major)
	}
	if len(payload) > JavaCodeExecMaxClassBytes {
		return nil, fmt.Errorf("embedded java code exec plugin %s is %d bytes, exceeds %d bytes", distPath, len(payload), JavaCodeExecMaxClassBytes)
	}
	return append([]byte(nil), payload...), nil
}

func ResolveJavaCodeExecHost() ([]byte, error) {
	return resolveCodeExecClass(JavaCodeExecHostDistPath)
}

func ResolveJavaCodeExecRunner() ([]byte, error) {
	return resolveCodeExecClass(JavaCodeExecRunnerDistPath)
}

func ResolveJavaCodeExecJarHost() ([]byte, error) {
	return resolveCodeExecClass(JavaCodeExecJarHostDistPath)
}

func ResolveJavaCodeExecJnaAdapter() ([]byte, error) {
	return resolveCodeExecClass(JavaCodeExecJnaAdapterDistPath)
}

func ResolveJavaCodeExecNativeHelperPlugin() ([]byte, error) {
	return resolveCodeExecClass(JavaCodeExecNativeHelperDistPath)
}

func ResolveCodeExecLayer(layerID string) ([]byte, error) {
	switch strings.TrimSpace(layerID) {
	case PluginIDJavaCodeExecHost:
		return ResolveJavaCodeExecHost()
	case PluginIDJavaCodeExecSnippetRunner:
		return ResolveJavaCodeExecRunner()
	case PluginIDJavaCodeExecJarHost:
		return ResolveJavaCodeExecJarHost()
	case PluginIDJavaCodeExecJnaAdapter:
		return ResolveJavaCodeExecJnaAdapter()
	case PluginIDNativeLoaderHelper:
		return ResolveJavaCodeExecNativeHelperPlugin()
	default:
		return nil, fmt.Errorf("unknown java code exec layer %q", layerID)
	}
}

func normalizeTargetOSArch(osName, osArch string) (normOS, normArch string) {
	osLower := strings.ToLower(strings.TrimSpace(osName))
	switch {
	case strings.Contains(osLower, "mac"), strings.Contains(osLower, "darwin"), strings.Contains(osLower, "os x"):
		normOS = "darwin"
	case strings.Contains(osLower, "win"):
		normOS = "windows"
	case strings.Contains(osLower, "linux"):
		normOS = "linux"
	default:
		normOS = osLower
	}
	archLower := strings.ToLower(strings.TrimSpace(osArch))
	switch archLower {
	case "amd64", "x86_64", "x64":
		normArch = "x86_64"
	case "aarch64", "arm64":
		normArch = "aarch64"
	case "x86", "i386", "i486", "i586", "i686":
		normArch = "x86"
	default:
		normArch = archLower
	}
	return normOS, normArch
}

// ResolveSlimJNAJar returns the deterministic single-platform slimmed JNA 5.13.0 JAR
// matching the target JVM's os.name and os.arch.
func ResolveSlimJNAJar(osName, osArch string) (jarBytes []byte, platformID, sha256Hex string, err error) {
	normOS, normArch := normalizeTargetOSArch(osName, osArch)
	switch normOS + "/" + normArch {
	case "linux/x86_64":
		platformID = "linux-x86-64"
	case "linux/aarch64":
		platformID = "linux-aarch64"
	case "linux/x86":
		platformID = "linux-x86"
	case "darwin/aarch64":
		platformID = "darwin-aarch64"
	case "darwin/x86_64":
		platformID = "darwin-x86-64"
	case "windows/x86_64":
		platformID = "win32-x86-64"
	case "windows/x86":
		platformID = "win32-x86"
	case "windows/aarch64":
		platformID = "win32-aarch64"
	default:
		return nil, "", "", fmt.Errorf("unsupported JNA target platform %s/%s", osName, osArch)
	}
	distPath := "dist/codeexec/jna/jna-" + platformID + ".jar"
	raw, err := readCached(distPath)
	if err != nil {
		return nil, "", "", fmt.Errorf("read embedded slim JNA JAR %s: %w", distPath, err)
	}
	sum := sha256.Sum256(raw)
	return append([]byte(nil), raw...), platformID, hex.EncodeToString(sum[:]), nil
}

// ResolveNativeHelperBinary returns the verified isolated native helper binary for the
// target JVM platform (or Windows x86/x64 PE target arch when peArch is specified).
func ResolveNativeHelperBinary(osName, osArch, peArch string) (binBytes []byte, platformID, sha256Hex string, err error) {
	normOS, normArch := normalizeTargetOSArch(osName, osArch)
	if normOS == "windows" && strings.TrimSpace(peArch) != "" {
		_, peNorm := normalizeTargetOSArch(osName, peArch)
		if peNorm == "x86" || peNorm == "x86_64" {
			normArch = peNorm
		}
	}
	var filename string
	switch normOS + "/" + normArch {
	case "linux/x86_64":
		platformID = "linux-x86_64"
		filename = "noone-native-helper-linux-x86_64"
	case "linux/aarch64":
		platformID = "linux-aarch64"
		filename = "noone-native-helper-linux-aarch64"
	case "darwin/aarch64":
		platformID = "darwin-arm64"
		filename = "noone-native-helper-darwin-arm64"
	case "darwin/x86_64":
		platformID = "darwin-x86_64"
		filename = "noone-native-helper-darwin-x86_64"
	case "windows/x86_64":
		platformID = "windows-x86_64"
		filename = "noone-native-helper-windows-x86_64.exe"
	case "windows/x86":
		platformID = "windows-x86"
		filename = "noone-native-helper-windows-x86.exe"
	default:
		return nil, "", "", fmt.Errorf("no isolated native helper available for %s/%s", osName, osArch)
	}

	sumsRaw, err := readCached(NativeHelperSumsDistPath)
	if err != nil {
		return nil, "", "", fmt.Errorf("read native helper checksum manifest %s: %w", NativeHelperSumsDistPath, err)
	}
	expected := ""
	for line := range strings.SplitSeq(string(sumsRaw), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[1] == filename {
			expected = strings.ToLower(fields[0])
			break
		}
	}
	if len(expected) != 64 {
		return nil, "", "", fmt.Errorf("native helper %s missing from %s", filename, NativeHelperSumsDistPath)
	}
	distPath := "dist/native_helper/" + filename
	raw, err := readCached(distPath)
	if err != nil {
		return nil, "", "", fmt.Errorf("read embedded native helper %s: %w", distPath, err)
	}
	sum := sha256.Sum256(raw)
	actual := hex.EncodeToString(sum[:])
	if actual != expected {
		return nil, "", "", fmt.Errorf("native helper %s sha256 mismatch: got %s want %s", filename, actual, expected)
	}
	return append([]byte(nil), raw...), platformID, actual, nil
}
