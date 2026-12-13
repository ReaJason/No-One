package assets

import (
	"embed"
	"fmt"
	"sync"
)

//go:embed dist/* dist/plugins/*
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

// FsManagerPluginArtifact returns the raw fs.manager v1.0.0 plugin bytes and optional entry class.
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
