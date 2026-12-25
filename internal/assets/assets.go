package assets

import (
	"embed"
	"fmt"
	"sync"

	"noone/internal/javaclass"
)

//go:embed dist/* dist/plugins/* dist/priv/* dist/mux/* dist/codeexec/*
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

// ConnectorArtifactForRuntimeFlags returns the raw built NoOneConnector bytes
// selected for a runtime and bootstrap RuntimeFlags bitmask.
// Callers must treat the returned slice as read-only.
func ConnectorArtifactForRuntimeFlags(runtime string, runtimeFlags uint32) ([]byte, error) {
	switch runtime {
	case "java":
		if (runtimeFlags & 0x0100) != 0 {
			if data, err := readCached("dist/NoOneConnector_j8.class"); err == nil {
				return data, nil
			}
		}
		return readCached("dist/NoOneConnector.class")
	case "dotnet":
		if (runtimeFlags & 0x0200) != 0 {
			if data, err := readCached("dist/NoOneConnector_net8.dll"); err == nil {
				return data, nil
			}
		}
		return readCached("dist/NoOneConnector.dll")
	default:
		return ConnectorArtifact(runtime)
	}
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

// DiagPluginArtifact returns the baseline universal diag.sys_info v1.0.0 plugin bytes and optional entry class.
// Callers with target OS/version context should use ResolvePluginArtifact instead.
func DiagPluginArtifact(runtime string) (payload []byte, entry string, err error) {
	res, err := ResolveBaselinePluginArtifact(PluginIDDiagSysInfo, runtime)
	if err != nil {
		return nil, "", fmt.Errorf("unsupported runtime: %s", runtime)
	}
	return res.Payload, res.Spec.Entry, nil
}

// FsManagerPluginArtifact returns the baseline universal fs.manager v1.2.0 plugin bytes and optional entry class.
// Callers with target OS/version context should use ResolvePluginArtifact instead.
func FsManagerPluginArtifact(runtime string) (payload []byte, entry string, err error) {
	res, err := ResolveBaselinePluginArtifact(PluginIDFsManager, runtime)
	if err != nil {
		return nil, "", fmt.Errorf("unsupported runtime: %s", runtime)
	}
	return res.Payload, res.Spec.Entry, nil
}

// CmdExecPluginArtifact returns the baseline universal cmd.exec v1.0.0 plugin bytes and optional entry class.
// Callers with target OS/version context should use ResolvePluginArtifact instead.
func CmdExecPluginArtifact(runtime string) (payload []byte, entry string, err error) {
	res, err := ResolveBaselinePluginArtifact(PluginIDCmdExec, runtime)
	if err != nil {
		return nil, "", fmt.Errorf("unsupported runtime: %s", runtime)
	}
	return res.Payload, res.Spec.Entry, nil
}

// PortScanPluginArtifact returns the baseline universal net.port_scan v1.0.0 plugin bytes and optional entry class.
// Callers with target OS/version context should use ResolvePluginArtifact instead.
func PortScanPluginArtifact(runtime string) (payload []byte, entry string, err error) {
	res, err := ResolveBaselinePluginArtifact(PluginIDPortScan, runtime)
	if err != nil {
		return nil, "", fmt.Errorf("unsupported runtime: %s", runtime)
	}
	return res.Payload, res.Spec.Entry, nil
}

// ReconPluginArtifact returns the baseline universal net.recon v1.0.0 plugin bytes and optional entry class.
// Callers with target OS/version context should use ResolvePluginArtifact instead.
func ReconPluginArtifact(runtime string) (payload []byte, entry string, err error) {
	res, err := ResolveBaselinePluginArtifact(PluginIDRecon, runtime)
	if err != nil {
		return nil, "", fmt.Errorf("unsupported runtime: %s", runtime)
	}
	return res.Payload, res.Spec.Entry, nil
}

// ProcNetPluginArtifact returns the baseline universal sys.proc_net v1.0.0 plugin bytes and optional entry class.
// Callers with target OS/version context should use ResolvePluginArtifact instead.
func ProcNetPluginArtifact(runtime string) (payload []byte, entry string, err error) {
	res, err := ResolveBaselinePluginArtifact(PluginIDProcNet, runtime)
	if err != nil {
		return nil, "", fmt.Errorf("unsupported runtime: %s", runtime)
	}
	return res.Payload, res.Spec.Entry, nil
}

// HTTPRepeaterPluginArtifact returns the baseline universal net.http_repeater v1.0.0 plugin bytes and optional entry class.
// Callers with target OS/version context should use ResolvePluginArtifact instead.
func HTTPRepeaterPluginArtifact(runtime string) (payload []byte, entry string, err error) {
	res, err := ResolveBaselinePluginArtifact(PluginIDHttpRepeater, runtime)
	if err != nil {
		return nil, "", fmt.Errorf("unsupported runtime: %s", runtime)
	}
	return res.Payload, res.Spec.Entry, nil
}

// JavaContainerPluginArtifact returns the baseline universal java.container v1.0.0 plugin bytes and optional entry class.
func JavaContainerPluginArtifact(runtime string) (payload []byte, entry string, err error) {
	res, err := ResolveBaselinePluginArtifact(PluginIDJavaContainer, runtime)
	if err != nil {
		return nil, "", fmt.Errorf("unsupported runtime: %s", runtime)
	}
	return res.Payload, res.Spec.Entry, nil
}

type StreamExtensionBundle struct {
	MuxPayload    []byte
	MuxClass      string
	BridgePayload []byte
	BridgeClass   string
}

func StreamExtensionForTrack(hostTrack string) (*StreamExtensionBundle, error) {
	return StreamExtensionForEndpoint(hostTrack, 0)
}

func StreamExtensionForEndpoint(hostTrack string, runtimeTier uint8) (*StreamExtensionBundle, error) {
	var muxPath, bridgePath string
	javaModern := runtimeTier >= 2 && runtimeTier <= 3
	dotnetNet8 := runtimeTier == 6
	switch hostTrack {
	case "java_servlet", "java_jsp":
		if javaModern {
			muxPath, bridgePath = "dist/mux/NoOneMuxEngine_j8.class", "dist/mux/ServletStreamBridge_j8.class"
		} else {
			muxPath, bridgePath = "dist/mux/NoOneMuxEngine.class", "dist/mux/ServletStreamBridge.class"
		}
	case "java_jakarta_servlet", "java_jakarta_jsp":
		if javaModern {
			muxPath = "dist/mux/NoOneMuxEngine_j8.class"
		} else {
			muxPath = "dist/mux/NoOneMuxEngine.class"
		}
		bridgePath = "dist/mux/JakartaServletStreamBridge.class"
	case "java_webflux":
		if javaModern {
			muxPath = "dist/mux/NoOneMuxEngine_j8.class"
		} else {
			muxPath = "dist/mux/NoOneMuxEngine.class"
		}
		bridgePath = "dist/mux/WebFluxStreamBridge.class"
	case "java_netty":
		if javaModern {
			muxPath = "dist/mux/NoOneMuxEngine_j8.class"
		} else {
			muxPath = "dist/mux/NoOneMuxEngine.class"
		}
		bridgePath = "dist/mux/NettyStreamBridge.class"
	case "java_raw_ws":
		if javaModern {
			muxPath = "dist/mux/NoOneMuxEngine_j8.class"
		} else {
			muxPath = "dist/mux/NoOneMuxEngine.class"
		}
	case "dotnet_aspnetcore":
		if dotnetNet8 {
			muxPath = "dist/mux/NoOneMuxEngine_net8.dll"
		} else {
			muxPath = "dist/mux/NoOneMuxEngine.dll"
		}
		bridgePath = "dist/mux/DotNetCoreStreamBridge.dll"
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
