package assets

import (
	"embed"
	"fmt"
	"sync"

	"noone/internal/javaclass"
)

//go:embed dist/* dist/plugins/* dist/mux/*
var distFS embed.FS

type cachedFile struct {
	once sync.Once
	data []byte
	err  error
}

var (
	cacheMu   sync.RWMutex
	fileCache = make(map[string]*cachedFile)
)

func readCached(path string) ([]byte, error) {
	cacheMu.RLock()
	entry := fileCache[path]
	cacheMu.RUnlock()
	if entry == nil {
		cacheMu.Lock()
		entry = fileCache[path]
		if entry == nil {
			entry = &cachedFile{}
			fileCache[path] = entry
		}
		cacheMu.Unlock()
	}
	entry.once.Do(func() {
		entry.data, entry.err = distFS.ReadFile(path)
	})
	return entry.data, entry.err
}

// ConnectorArtifact returns the raw built NoOneConnector bytes for a runtime.
// Callers must treat the returned slice as read-only.
func ConnectorArtifact(runtime string) ([]byte, error) {
	switch runtime {
	case "java":
		return readCached("dist/NoOneConnector.class")
	case "php":
		return readCached("dist/NoOneConnector.php")
	case "dotnet":
		return readCached("dist/NoOneConnector.dll")
	case "nodejs":
		return readCached("dist/NoOneConnector.js")
	case "asp":
		return readCached("dist/NoOneConnector.asp")
	default:
		return nil, fmt.Errorf("unsupported runtime: %s", runtime)
	}
}

// DiagPluginArtifact returns the raw diag.sys_info v1.0.0 plugin bytes and optional entry class.
// Callers must treat the returned slice as read-only.
func DiagPluginArtifact(runtime string) (payload []byte, entry string, err error) {
	switch runtime {
	case "java":
		b, err := readCached("dist/plugins/DiagSysInfoPlugin.class")
		return b, "", err
	case "php":
		b, err := readCached("dist/plugins/diag_sys_info.php")
		return b, "", err
	case "dotnet":
		b, err := readCached("dist/plugins/DiagSysInfoPlugin.dll")
		return b, "NoOnePlugin", err
	case "nodejs":
		b, err := readCached("dist/plugins/diag_sys_info.js")
		return b, "", err
	case "asp":
		b, err := readCached("dist/plugins/diag_sys_info.asp.js")
		return b, "", err
	default:
		return nil, "", fmt.Errorf("unsupported runtime: %s", runtime)
	}
}

// FsManagerPluginArtifact returns the raw fs.manager v1.1.0 plugin bytes and optional entry class.
// Callers must treat the returned slice as read-only.
func FsManagerPluginArtifact(runtime string) (payload []byte, entry string, err error) {
	switch runtime {
	case "java":
		b, err := readCached("dist/plugins/FsManagerPlugin.class")
		return b, "", err
	case "php":
		b, err := readCached("dist/plugins/fs_manager.php")
		return b, "", err
	case "dotnet":
		b, err := readCached("dist/plugins/FsManagerPlugin.dll")
		return b, "NoOnePlugin", err
	case "nodejs":
		b, err := readCached("dist/plugins/fs_manager.js")
		return b, "", err
	default:
		return nil, "", fmt.Errorf("unsupported runtime: %s", runtime)
	}
}

// CmdExecPluginArtifact returns the raw cmd.exec v1.0.0 plugin bytes and optional entry class.
// Callers must treat the returned slice as read-only.
func CmdExecPluginArtifact(runtime string) (payload []byte, entry string, err error) {
	switch runtime {
	case "java":
		b, err := readCached("dist/plugins/CmdExecPlugin.class")
		return b, "", err
	case "php":
		b, err := readCached("dist/plugins/cmd_exec.php")
		return b, "", err
	case "dotnet":
		b, err := readCached("dist/plugins/CmdExecPlugin.dll")
		return b, "NoOnePlugin", err
	case "nodejs":
		b, err := readCached("dist/plugins/cmd_exec.js")
		return b, "", err
	default:
		return nil, "", fmt.Errorf("unsupported runtime: %s", runtime)
	}
}

type StreamExtensionBundle struct {
	MuxPayload    []byte
	MuxClass      string
	BridgePayload []byte
	BridgeClass   string
}

func StreamExtensionForTrack(hostTrack string) (*StreamExtensionBundle, error) {
	muxPath := ""
	bridgePath := ""
	switch hostTrack {
	case "java_servlet", "java_jsp":
		muxPath, bridgePath = "dist/mux/NoOneMuxEngine.class", "dist/mux/ServletStreamBridge.class"
	case "java_jakarta_servlet", "java_jakarta_jsp":
		muxPath, bridgePath = "dist/mux/NoOneMuxEngine.class", "dist/mux/JakartaServletStreamBridge.class"
	case "java_webflux":
		muxPath, bridgePath = "dist/mux/NoOneMuxEngine.class", "dist/mux/WebFluxStreamBridge.class"
	case "java_netty":
		muxPath, bridgePath = "dist/mux/NoOneMuxEngine.class", "dist/mux/NettyStreamBridge.class"
	case "java_raw_ws":
		muxPath = "dist/mux/NoOneMuxEngine.class"
	case "dotnet_aspnetcore":
		muxPath, bridgePath = "dist/mux/NoOneMuxEngine.dll", "dist/mux/DotNetCoreStreamBridge.dll"
	case "dotnet_ashx":
		muxPath = "dist/mux/NoOneMuxEngine.dll"
	case "nodejs_http":
		muxPath = "dist/mux/node_mux_ext.js"
	default:
		return nil, fmt.Errorf("stream extension unavailable for host track %q", hostTrack)
	}
	muxPayload, err := readCached(muxPath)
	if err != nil {
		return nil, fmt.Errorf("read stream mux extension: %w", err)
	}
	bundle := &StreamExtensionBundle{MuxPayload: append([]byte(nil), muxPayload...)}
	if bridgePath != "" {
		bridgePayload, err := readCached(bridgePath)
		if err != nil {
			return nil, fmt.Errorf("read host stream bridge: %w", err)
		}
		bundle.BridgePayload = append([]byte(nil), bridgePayload...)
	}
	if len(hostTrack) >= 5 && hostTrack[:5] == "java_" {
		bundle.MuxPayload, bundle.MuxClass, err = javaclass.RandomizeClassName(bundle.MuxPayload, "Engine")
		if err != nil {
			return nil, fmt.Errorf("randomize stream mux class: %w", err)
		}
		if len(bundle.BridgePayload) > 0 {
			bundle.BridgePayload, bundle.BridgeClass, err = javaclass.RandomizeClassName(bundle.BridgePayload, "Bridge")
			if err != nil {
				return nil, fmt.Errorf("randomize stream bridge class: %w", err)
			}
		}
	} else if hostTrack == "dotnet_aspnetcore" || hostTrack == "dotnet_ashx" {
		bundle.MuxClass = "NoOneMuxEngine"
		if len(bundle.BridgePayload) > 0 {
			bundle.BridgeClass = "NoOneDotNetCoreStreamBridge"
		}
	}
	return bundle, nil
}
