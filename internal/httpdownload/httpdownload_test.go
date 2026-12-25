package httpdownload

import (
	"strings"
	"testing"
)

func TestParseArgsDefaultsAndNormalization(t *testing.T) {
	params, err := ParseArgs(map[string]string{
		"action":             "start",
		"url":                "https://example.com/pkg/app.tar.gz",
		"dest_path":          "/tmp/app.tar.gz",
		"headers":            "X-Token: one\nAuthorization: Bearer two\n",
		"expected_sha256":    strings.Repeat("A", 64),
		"allowed_roots":      "/tmp\n/var/tmp\n",
		"connect_timeout_ms": "5000",
	}, "linux")
	if err != nil {
		t.Fatalf("ParseArgs: %v", err)
	}
	if params.Action != ActionStart || params.TaskID != "" {
		t.Fatalf("unexpected action/task: %+v", params)
	}
	if !params.FollowRedirects || !params.VerifyTLS || params.MaxRedirects != 5 {
		t.Fatalf("unexpected defaults: %+v", params)
	}
	if params.ConnectTimeoutMS != 5000 || params.ReadTimeoutMS != 30000 {
		t.Fatalf("unexpected timeouts: %d/%d", params.ConnectTimeoutMS, params.ReadTimeoutMS)
	}
	if len(params.HeaderEntries) != 2 || params.HeaderEntries[1].Name != "Authorization" {
		t.Fatalf("headers not normalized: %+v", params.HeaderEntries)
	}
	if params.ExpectedSHA256 != strings.ToLower(strings.Repeat("A", 64)) {
		t.Fatalf("sha256 not normalized: %q", params.ExpectedSHA256)
	}
	if len(params.AllowedRoots) != 2 || params.AllowedRoots[1] != "/var/tmp" {
		t.Fatalf("roots not parsed: %+v", params.AllowedRoots)
	}
}

func TestParseArgsRejectsInvalidInputs(t *testing.T) {
	cases := []struct {
		name string
		args map[string]string
		os   string
		code string
	}{
		{name: "missing url", args: map[string]string{"dest_path": "/tmp/a"}, os: "linux", code: CodeInvalidArgument},
		{name: "unsupported scheme", args: map[string]string{"url": "ftp://example.com/a", "dest_path": "/tmp/a"}, os: "linux", code: CodeInvalidArgument},
		{name: "url userinfo", args: map[string]string{"url": "http://user:pass@example.com/a", "dest_path": "/tmp/a"}, os: "linux", code: CodeInvalidArgument},
		{name: "relative dest", args: map[string]string{"url": "http://example.com/a", "dest_path": "a"}, os: "linux", code: CodeInvalidPath},
		{name: "dot traversal", args: map[string]string{"url": "http://example.com/a", "dest_path": "/tmp/../a"}, os: "linux", code: CodeInvalidPath},
		{name: "reserved header", args: map[string]string{"url": "http://example.com/a", "dest_path": "/tmp/a", "headers": "Host: evil"}, os: "linux", code: CodeInvalidArgument},
		{name: "header injection", args: map[string]string{"url": "http://example.com/a", "dest_path": "/tmp/a", "headers": "X-A: ok\rX-B: no"}, os: "linux", code: CodeInvalidArgument},
		{name: "outside roots", args: map[string]string{"url": "http://example.com/a", "dest_path": "/opt/a", "allowed_roots": "/tmp"}, os: "linux", code: CodePathOutsideRoots},
		{name: "windows reserved", args: map[string]string{"url": "http://example.com/a", "dest_path": `C:\tmp\CON.txt`}, os: "windows", code: CodeInvalidPath},
		{name: "proxy missing port", args: map[string]string{"url": "http://example.com/a", "dest_path": "/tmp/a", "proxy_url": "http://127.0.0.1"}, os: "linux", code: CodeInvalidArgument},
		{name: "proxy userinfo", args: map[string]string{"url": "http://example.com/a", "dest_path": "/tmp/a", "proxy_url": "http://u:p@127.0.0.1:8080"}, os: "linux", code: CodeInvalidArgument},
		{name: "bad checksum", args: map[string]string{"url": "http://example.com/a", "dest_path": "/tmp/a", "expected_sha256": "xyz"}, os: "linux", code: CodeInvalidArgument},
		{name: "resume and restart", args: map[string]string{"url": "http://example.com/a", "dest_path": "/tmp/a", "resume": "1", "restart": "1"}, os: "linux", code: CodeInvalidArgument},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseArgs(tc.args, tc.os)
			if !IsCode(err, tc.code) {
				t.Fatalf("error = %v, want code %s", err, tc.code)
			}
		})
	}
}

func TestValidateStatusRequiresTaskAndAbsolutePath(t *testing.T) {
	if _, err := ParseArgs(map[string]string{"action": "status", "dest_path": "/tmp/a"}, "linux"); !IsCode(err, CodeInvalidArgument) {
		t.Fatalf("missing task id error = %v", err)
	}
	if _, err := ParseArgs(map[string]string{"action": "status", "task_id": "task_1", "dest_path": "a"}, "linux"); !IsCode(err, CodeInvalidPath) {
		t.Fatalf("relative path error = %v", err)
	}
}

func TestPathSelectionFollowsTargetOS(t *testing.T) {
	for _, tc := range []struct {
		dest string
		os   string
		want string
	}{
		{dest: `/tmp/a/b.tar`, os: "linux", want: `/tmp/a/.httpdl-task1.part`},
		{dest: `C:\Downloads\b.tar`, os: "windows", want: `C:\Downloads\.httpdl-task1.part`},
		{dest: `C:/Downloads/b.tar`, os: "windows", want: `C:/Downloads/.httpdl-task1.part`},
	} {
		if got := PartPath(tc.dest, "task1"); got != tc.want {
			t.Fatalf("PartPath(%q, %s) = %q, want %q", tc.dest, tc.os, got, tc.want)
		}
	}
	if !PathWithinAnyRoot(`C:\Data\file.bin`, []string{`c:/data`}, true) {
		t.Fatal("expected case-insensitive Windows root match")
	}
	if PathWithinAnyRoot(`C:\Data\file.bin`, []string{`C:\Data2`}, true) {
		t.Fatal("unexpected prefix match across directory boundary")
	}
	if !PathWithinAnyRoot(`\\SERVER\Share\Dir\file.bin`, []string{`\\server\share`}, true) {
		t.Fatal("expected case-insensitive Windows UNC root match")
	}
	if PathWithinAnyRoot(`/tmp/safe\escaped.bin`, []string{`/tmp/safe`}, false) {
		t.Fatal("POSIX backslash must not be treated as a path separator")
	}
	if !PathWithinAnyRoot(`/tmp/any/file.bin`, []string{`/`}, false) {
		t.Fatal("POSIX root / must allow absolute POSIX paths")
	}
}

func TestValidateWindowsPathsAndAllowedRoots(t *testing.T) {
	for _, valid := range []struct {
		dest string
		root string
	}{
		{dest: `C:\Users\admin\Downloads\pkg.zip`, root: `C:\Users\admin`},
		{dest: `C:/Temp/pkg.zip`, root: `c:\temp`},
		{dest: `\\fileserver\drop\sub\pkg.zip`, root: `\\FILESERVER\drop`},
	} {
		params, err := ParseArgs(map[string]string{
			"url":           "https://example.com/pkg.zip",
			"dest_path":     valid.dest,
			"allowed_roots": valid.root,
		}, "windows")
		if err != nil {
			t.Fatalf("ParseArgs(%q, root=%q) failed: %v", valid.dest, valid.root, err)
		}
		if params.DestPath != valid.dest {
			t.Fatalf("DestPath = %q, want %q", params.DestPath, valid.dest)
		}
	}
	for _, invalid := range []string{
		`C:\`,
		`\\fileserver\drop`,
		`\\fileserver\drop\`,
		`C:\tmp\CON.txt`,
		`C:\tmp\com1.tar.gz`,
		`C:\tmp\bad:name.bin`,
		`C:\tmp\trailing. `,
	} {
		if err := ValidateDestPathForOS(invalid, true); !IsCode(err, CodeInvalidPath) {
			t.Fatalf("ValidateDestPathForOS(%q, true) = %v, want invalid_path", invalid, err)
		}
	}
	if _, err := ParseAllowedRootsForOS("/tmp/../etc", false); !IsCode(err, CodeInvalidArgument) {
		t.Fatalf("ParseAllowedRootsForOS dot traversal = %v, want invalid_argument", err)
	}
}

func TestParamsRoundTripArgs(t *testing.T) {
	params, err := ParseArgs(map[string]string{
		"action":               "start",
		"task_id":              "task_abc",
		"url":                  "http://127.0.0.1:8080/data.bin?x=1",
		"dest_path":            "/tmp/data.bin",
		"overwrite":            "1",
		"headers":              "X-A: 1\nX-B: 2",
		"proxy_url":            "http://127.0.0.1:8888",
		"proxy_username":       "user",
		"proxy_password":       "pass",
		"max_bytes":            "1024",
		"expected_sha256":      strings.Repeat("b", 64),
		"allowed_roots":        "/tmp",
		"resume":               "1",
		"resume_etag":          `"etag"`,
		"resume_last_modified": "Mon, 01 Jan 2024 00:00:00 GMT",
		"expected_total_bytes": "2048",
	}, "linux")
	if err != nil {
		t.Fatalf("ParseArgs: %v", err)
	}
	roundTrip, err := ParseArgs(params.ToArgs(), "linux")
	if err != nil {
		t.Fatalf("ParseArgs round trip: %v", err)
	}
	if roundTrip.TaskID != params.TaskID || roundTrip.URL != params.URL || roundTrip.ProxyPassword != params.ProxyPassword {
		t.Fatalf("round trip mismatch: %+v vs %+v", roundTrip, params)
	}
	if len(roundTrip.HeaderEntries) != 2 || roundTrip.HeaderEntries[1].Value != "2" {
		t.Fatalf("header round trip mismatch: %+v", roundTrip.HeaderEntries)
	}
}
