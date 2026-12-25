package integration_test

import (
	"testing"

	"noone/internal/assets"
	"noone/internal/comm/handshake"
)

var (
	node16PluginVariants = map[string]string{
		assets.PluginIDDiagSysInfo:  "node16-universal",
		assets.PluginIDFsManager:    "node16-universal",
		assets.PluginIDCmdExec:      "node16-universal",
		assets.PluginIDPortScan:     "node16-universal",
		assets.PluginIDProcNet:      "node16-universal",
		assets.PluginIDHttpRepeater: "node16-universal",
		assets.PluginIDHTTPDownload: "node16-universal",
		assets.PluginIDDBManager:    "node16-universal",
		assets.PluginIDDBInspector:  "node16-universal",
		assets.PluginIDArchivePack:  "node16-universal",
		assets.PluginIDRecon:        "node16-universal",
	}
	node20LinuxPluginVariants = map[string]string{
		assets.PluginIDDiagSysInfo:  "node16-universal",
		assets.PluginIDFsManager:    "node20-unix",
		assets.PluginIDCmdExec:      "node20-unix",
		assets.PluginIDPortScan:     "node16-universal",
		assets.PluginIDProcNet:      "node20-linux",
		assets.PluginIDHttpRepeater: "node16-universal",
		assets.PluginIDHTTPDownload: "node16-universal",
		assets.PluginIDDBManager:    "node16-universal",
		assets.PluginIDDBInspector:  "node16-universal",
		assets.PluginIDArchivePack:  "node16-universal",
		assets.PluginIDRecon:        "node16-universal",
	}
)

// Official Docker Hub library/node images across supported Node.js major lines (16–24) and
// both Debian (glibc + bash) and Alpine (musl + ash) base distributions.
// Representative targets per plugin variant tier (16 -> node16-universal, 20 & 22-alpine -> node20-*)
// additionally execute the full 6-plugin action, stream transfer, and lifecycle suite.
var nodeTargets = []nodeMatrixTarget{
	{version: "16", image: "node:16-bullseye-slim", nodePrefix: "v16.", major: 16, hasBash: true, fullPlugins: true, expectedPluginVariants: node16PluginVariants},
	{version: "18", image: "node:18-bookworm-slim", nodePrefix: "v18.", major: 18, hasBash: true, expectedPluginVariants: node16PluginVariants},
	{version: "20", image: "node:20-bookworm-slim", nodePrefix: "v20.", major: 20, hasBash: true, fullPlugins: true, expectedPluginVariants: node20LinuxPluginVariants},
	{version: "22", image: "node:22-bookworm-slim", nodePrefix: "v22.", major: 22, hasBash: true, expectedPluginVariants: node20LinuxPluginVariants},
	{version: "22-alpine", image: "node:22-alpine", nodePrefix: "v22.", major: 22, hasBash: false, fullPlugins: true, expectedPluginVariants: node20LinuxPluginVariants},
	{version: "24", image: "node:24-bookworm-slim", nodePrefix: "v24.", major: 24, hasBash: true, expectedPluginVariants: node20LinuxPluginVariants},
}

var nodeMatrixComponents = []nodeMatrixComponent{
	{
		name:             "cjs_middleware",
		scriptProfile:    "cjs",
		mountMode:        "middleware",
		upgradeTransport: string(handshake.TransportWebSocket),
		checkPostReplay:  true,
	},
	{
		name:             "esm_middleware",
		scriptProfile:    "esm",
		mountMode:        "middleware",
		upgradeTransport: string(handshake.TransportHTTPDuplex),
		checkPostReplay:  true,
	},
	{
		name:             "cjs_install",
		scriptProfile:    "cjs",
		mountMode:        "install",
		upgradeTransport: string(handshake.TransportWebSocket),
		checkUpgradePass: true,
		checkPostReplay:  true,
	},
	{
		name:             "esm_install",
		scriptProfile:    "esm",
		mountMode:        "install",
		upgradeTransport: string(handshake.TransportWebSocket),
		checkUpgradePass: true,
	},
	{
		name:             "json_profile",
		scriptProfile:    "cjs",
		mountMode:        "install",
		trafficProfileID: "nnep-json-api-v1",
		upgradeTransport: string(handshake.TransportHTTPDuplex),
		checkPostReplay:  true,
	},
	{
		name:             "form_profile",
		scriptProfile:    "esm",
		mountMode:        "middleware",
		trafficProfileID: "nnep-form-submit-v1",
	},
	{
		name:             "header_profile",
		scriptProfile:    "esm",
		mountMode:        "middleware",
		trafficProfileID: "nnep-get-header-v1",
		nonBodyRequest:   true,
	},
	{
		name:             "http2_install",
		scriptProfile:    "cjs",
		mountMode:        "http2_install",
		upgradeTransport: string(handshake.TransportGRPC),
	},
}

func TestNodeMatrixScriptToDiagnostics(t *testing.T) {
	runNodeMatrix(t, nodeTargets, nodeMatrixComponents)
}
