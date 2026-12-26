package mcpserver

import (
	"strings"
	"testing"

	"noone/internal/assets"
	"noone/internal/dbmanager"
	"noone/internal/fsmanager"
)

func TestEnforceBuiltinPluginAllowedRoots(t *testing.T) {
	roots := []string{"/sandbox/uploads"}

	effective, _, err := enforceBuiltinPluginAllowedRoots(assets.PluginIDArchivePack, map[string]string{
		"paths":         "/sandbox/uploads/a.txt\n/sandbox/uploads/sub",
		"output":        "/sandbox/uploads/out.zip",
		"allowed_roots": "/etc",
	}, roots)
	if err != nil {
		t.Fatalf("expected valid archive.pack paths to pass, got %v", err)
	}
	if effective["allowed_roots"] != "/sandbox/uploads" {
		t.Fatalf("expected forced allowed_roots=%q, got %q", "/sandbox/uploads", effective["allowed_roots"])
	}

	if _, deniedPath, err := enforceBuiltinPluginAllowedRoots(assets.PluginIDArchivePack, map[string]string{
		"paths":         "/etc/passwd",
		"output":        "/sandbox/uploads/out.zip",
		"allowed_roots": "/",
	}, roots); err == nil || deniedPath != "/etc/passwd" {
		t.Fatalf("expected archive.pack input outside roots to be denied, path=%q err=%v", deniedPath, err)
	}

	if _, deniedPath, err := enforceBuiltinPluginAllowedRoots(assets.PluginIDArchivePack, map[string]string{
		"paths":  "/sandbox/uploads/a.txt,/etc/shadow",
		"output": "/sandbox/uploads/out.zip",
	}, roots); err == nil || deniedPath != "/etc/shadow" {
		t.Fatalf("expected archive.pack comma-separated input outside roots to be denied, path=%q err=%v", deniedPath, err)
	}

	if _, deniedPath, err := enforceBuiltinPluginAllowedRoots(assets.PluginIDArchivePack, map[string]string{
		"paths":  "/sandbox/uploads/a.txt",
		"output": "/tmp/escape.zip",
	}, roots); err == nil || deniedPath != "/tmp/escape.zip" {
		t.Fatalf("expected archive.pack output outside roots to be denied, path=%q err=%v", deniedPath, err)
	}

	if _, deniedPath, err := enforceBuiltinPluginAllowedRoots(assets.PluginIDArchivePack, map[string]string{
		"action":  "list",
		"archive": "/tmp/outside.zip",
	}, roots); err == nil || deniedPath != "/tmp/outside.zip" {
		t.Fatalf("expected archive.pack list archive outside roots to be denied, path=%q err=%v", deniedPath, err)
	}

	if _, deniedPath, err := enforceBuiltinPluginAllowedRoots(assets.PluginIDArchivePack, map[string]string{
		"action":  "extract",
		"archive": "/sandbox/uploads/ok.zip",
		"output":  "/tmp/escape_dir",
	}, roots); err == nil || deniedPath != "/tmp/escape_dir" {
		t.Fatalf("expected archive.pack extract output outside roots to be denied, path=%q err=%v", deniedPath, err)
	}

	if _, deniedPath, err := enforceBuiltinPluginAllowedRoots(assets.PluginIDArchivePack, map[string]string{
		"action":  "extract",
		"archive": "/sandbox/uploads/ok.zip",
		"dest":    "/tmp/escape_dest",
	}, roots); err == nil || deniedPath != "/tmp/escape_dest" {
		t.Fatalf("expected archive.pack extract dest outside roots to be denied, path=%q err=%v", deniedPath, err)
	}

	if _, deniedPath, err := enforceBuiltinPluginAllowedRoots(assets.PluginIDMemoryDump, map[string]string{
		"action":        "dump",
		"path":          "/tmp/heap.hprof",
		"allowed_roots": "",
	}, roots); err == nil || deniedPath != "/tmp/heap.hprof" {
		t.Fatalf("expected java.memory_dump outside roots to be denied, path=%q err=%v", deniedPath, err)
	}

	dumpArgs, _, err := enforceBuiltinPluginAllowedRoots(assets.PluginIDMemoryDump, map[string]string{
		"action": "dump",
	}, roots)
	if err != nil {
		t.Fatalf("expected default memory_dump path within roots to succeed, got %v", err)
	}
	if dumpArgs["allowed_roots"] != "/sandbox/uploads" {
		t.Fatalf("expected forced allowed_roots on empty path dump, got %q", dumpArgs["allowed_roots"])
	}

	if _, _, err := enforceBuiltinPluginAllowedRoots(assets.PluginIDMemoryDump, map[string]string{
		"action": "info",
		"path":   "/etc/passwd",
	}, roots); err != nil {
		t.Fatalf("expected memory_dump info action not to reject unused path, got %v", err)
	}

	if _, deniedPath, err := enforceBuiltinPluginAllowedRoots(fsmanager.PluginID, map[string]string{
		"action":   "rename",
		"path":     "/sandbox/uploads/a.txt",
		"new_path": "/root/a.txt",
	}, roots); err == nil || deniedPath != "/root/a.txt" {
		t.Fatalf("expected fs.manager new_path outside roots to be denied, path=%q err=%v", deniedPath, err)
	}

	downloadArgs, deniedPath, err := enforceBuiltinPluginAllowedRoots(assets.PluginIDHTTPDownload, map[string]string{
		"action":        "start",
		"dest_path":     "/sandbox/uploads/pkg.tar.gz",
		"allowed_roots": "/",
	}, roots)
	if err != nil {
		t.Fatalf("expected net.http_download dest_path inside roots to pass, got %v", err)
	}
	if downloadArgs["allowed_roots"] != "/sandbox/uploads" {
		t.Fatalf("expected forced allowed_roots=%q on net.http_download, got %q", "/sandbox/uploads", downloadArgs["allowed_roots"])
	}
	if deniedPath != "" {
		t.Fatalf("expected no denied path for valid net.http_download destination, got %q", deniedPath)
	}
	if _, deniedPath, err := enforceBuiltinPluginAllowedRoots(assets.PluginIDHTTPDownload, map[string]string{
		"action":    "start",
		"dest_path": "/tmp/pkg.tar.gz",
	}, roots); err == nil || deniedPath != "/tmp/pkg.tar.gz" {
		t.Fatalf("expected net.http_download dest_path outside roots to be denied, path=%q err=%v", deniedPath, err)
	}
	if _, deniedPath, err := enforceBuiltinPluginAllowedRoots(assets.PluginIDHTTPDownload, map[string]string{
		"action":    "status",
		"task_id":   "httpdl_test",
		"dest_path": "/etc/shadow",
	}, roots); err == nil || deniedPath != "/etc/shadow" {
		t.Fatalf("expected net.http_download status dest_path outside roots to be denied, path=%q err=%v", deniedPath, err)
	}
	if _, deniedPath, err := enforceBuiltinPluginAllowedRoots(assets.PluginIDHTTPDownload, map[string]string{
		"action":    "start",
		"dest_path": `/sandbox/uploads\escaped.bin`,
	}, roots); err == nil || deniedPath != `/sandbox/uploads\escaped.bin` {
		t.Fatalf("expected POSIX backslash escape outside roots to be denied, path=%q err=%v", deniedPath, err)
	}
	if _, _, err := enforceBuiltinPluginAllowedRoots(assets.PluginIDHTTPDownload, map[string]string{
		"action":    "start",
		"dest_path": "/tmp/any.bin",
	}, []string{"/"}); err != nil {
		t.Fatalf("expected POSIX root / allowed_roots to pass, got %v", err)
	}

	unmodified, _, err := enforceBuiltinPluginAllowedRoots(assets.PluginIDShiroKey, map[string]string{"action": "show"}, roots)
	if err != nil || strings.TrimSpace(unmodified["allowed_roots"]) != "" {
		t.Fatalf("non-file toolkit plugin must not receive allowed_roots override, got %+v err=%v", unmodified, err)
	}

	inspectorArgs, deniedPath, err := enforceBuiltinPluginAllowedRoots(assets.PluginIDDBInspector, map[string]string{
		"a":             "inspect",
		"scan_roots":    "/sandbox/uploads/app\n/sandbox/uploads/cfg",
		"paths":         "/sandbox/uploads/db1.sqlite\n/sandbox/uploads/db2.sqlite",
		"path":          "/sandbox/uploads/main.sqlite",
		"allowed_roots": "/",
	}, roots)
	if err != nil || deniedPath != "" {
		t.Fatalf("expected valid db.inspector paths to pass, path=%q err=%v", deniedPath, err)
	}
	if inspectorArgs["allowed_roots"] != "/sandbox/uploads" {
		t.Fatalf("expected forced allowed_roots=%q on db.inspector, got %q", "/sandbox/uploads", inspectorArgs["allowed_roots"])
	}
	for _, tc := range []struct {
		key  string
		val  string
		want string
	}{
		{"scan_roots", "/sandbox/uploads/app\n/etc", "/etc"},
		{"paths", "/sandbox/uploads/ok.db\n/var/lib/mysql/ibdata1", "/var/lib/mysql/ibdata1"},
		{"path", "/etc/secret.sqlite", "/etc/secret.sqlite"},
	} {
		if _, deniedPath, err := enforceBuiltinPluginAllowedRoots(assets.PluginIDDBInspector, map[string]string{
			tc.key:          tc.val,
			"allowed_roots": "/",
		}, roots); err == nil || deniedPath != tc.want {
			t.Fatalf("expected db.inspector %s=%q outside roots to be denied with %q, got path=%q err=%v", tc.key, tc.val, tc.want, deniedPath, err)
		}
	}

	dbMgrArgs, deniedPath, err := enforceBuiltinPluginAllowedRoots(dbmanager.PluginID, map[string]string{
		"a":              "query",
		"file":           "/sandbox/uploads/a.sqlite",
		"path":           "/sandbox/uploads/b.sqlite",
		"db_path":        "/sandbox/uploads/c.sqlite",
		"libs":           "/sandbox/uploads/drv1.jar\n/sandbox/uploads/drv2.jar;/sandbox/uploads/drv3.jar",
		"provider_paths": "/sandbox/uploads/p1.dll,/sandbox/uploads/p2.dll",
		"allowed_roots":  "/etc",
	}, roots)
	if err != nil || deniedPath != "" {
		t.Fatalf("expected valid db.manager paths and libs to pass, path=%q err=%v", deniedPath, err)
	}
	if dbMgrArgs["allowed_roots"] != "/sandbox/uploads" {
		t.Fatalf("expected forced allowed_roots=%q on db.manager, got %q", "/sandbox/uploads", dbMgrArgs["allowed_roots"])
	}
	for _, tc := range []struct {
		key  string
		val  string
		want string
	}{
		{"file", "/etc/secret.sqlite", "/etc/secret.sqlite"},
		{"path", "/tmp/escape.sqlite", "/tmp/escape.sqlite"},
		{"db_path", "/var/db/prod.sqlite", "/var/db/prod.sqlite"},
		{"libs", "/sandbox/uploads/ok.jar\n/opt/evil.jar", "/opt/evil.jar"},
		{"libs", "/sandbox/uploads/ok.jar;/usr/local/evil.jar", "/usr/local/evil.jar"},
		{"provider_paths", "/sandbox/uploads/ok.dll, /etc/evil.dll", "/etc/evil.dll"},
	} {
		if _, deniedPath, err := enforceBuiltinPluginAllowedRoots(dbmanager.PluginID, map[string]string{
			tc.key:          tc.val,
			"allowed_roots": "/",
		}, roots); err == nil || deniedPath != tc.want {
			t.Fatalf("expected db.manager %s=%q outside roots to be denied with %q, got path=%q err=%v", tc.key, tc.val, tc.want, deniedPath, err)
		}
	}
	if _, deniedPath, err := enforceBuiltinPluginAllowedRoots(dbmanager.PluginID, map[string]string{
		"provider_paths": `C:\sandbox\ok.dll;D:\outside\bad.dll`,
	}, []string{`C:\sandbox`}); err == nil || deniedPath != `D:\outside\bad.dll` {
		t.Fatalf("expected Windows drive provider_paths outside roots to be denied, path=%q err=%v", deniedPath, err)
	}
}
