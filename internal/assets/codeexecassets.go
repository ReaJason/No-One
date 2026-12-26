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
	PluginIDJavaCodeExecFfmAdapter    = "java.code_exec.ffm.adapter"
	PluginIDJavaCodeExecInstrument    = "java.code_exec.instrument"
	PluginIDJavaCodeExecSecrets       = "java.code_exec.secrets"
	PluginIDNativeLoaderHelper        = "native.loader.helper"
	PluginIDJavaSnippet               = "java.snippet"
	PluginIDJavaJAR                   = "java.jar"
	PluginIDJavaJNA                   = "java.jna"
	PluginIDJavaInstrument            = "java.instrument"
	PluginIDJavaSecrets               = "java.secrets"
	PluginIDNativeLoader              = "native.loader"

	JavaCodeExecHostDistPath         = "dist/codeexec/JavaCodeExecHostPlugin.class"
	JavaCodeExecRunnerDistPath       = "dist/codeexec/JavaCodeExecRunnerPlugin.class"
	JavaCodeExecJarHostDistPath      = "dist/codeexec/JavaCodeExecJarHostPlugin.class"
	JavaCodeExecJnaAdapterDistPath   = "dist/codeexec/JavaCodeExecJnaAdapterPlugin.class"
	JavaCodeExecFfmAdapterDistPath   = "dist/codeexec/JavaCodeExecFfmAdapterPlugin.class"
	JavaCodeExecInstrumentDistPath   = "dist/codeexec/JavaCodeExecInstrumentPlugin.class"
	JavaCodeExecSecretsDistPath      = "dist/codeexec/JavaCodeExecSecretsPlugin.class"
	JavaCodeExecNativeHelperDistPath = "dist/codeexec/JavaCodeExecNativeHelperPlugin.class"
	JavaCodeExecMaxClassBytes        = 262144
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

func ResolveJavaCodeExecFfmAdapter() ([]byte, error) {
	return resolveCodeExecClass(JavaCodeExecFfmAdapterDistPath)
}

func ResolveJavaCodeExecNativeHelperPlugin() ([]byte, error) {
	return resolveCodeExecClass(JavaCodeExecNativeHelperDistPath)
}

func ResolveJavaCodeExecInstrument() ([]byte, error) {
	return resolveCodeExecClass(JavaCodeExecInstrumentDistPath)
}

func ResolveJavaCodeExecSecrets() ([]byte, error) {
	return resolveCodeExecClass(JavaCodeExecSecretsDistPath)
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
	case PluginIDJavaCodeExecFfmAdapter:
		return ResolveJavaCodeExecFfmAdapter()
	case PluginIDJavaCodeExecInstrument:
		return ResolveJavaCodeExecInstrument()
	case PluginIDJavaCodeExecSecrets:
		return ResolveJavaCodeExecSecrets()
	case PluginIDNativeLoaderHelper:
		return ResolveJavaCodeExecNativeHelperPlugin()
	default:
		return nil, fmt.Errorf("unknown java code exec layer %q", layerID)
	}
}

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
