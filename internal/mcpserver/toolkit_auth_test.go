package mcpserver

import (
	"strings"
	"testing"

	"noone/internal/assets"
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
}
