package dotnetexec

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"testing"
)

func TestNormalizeParentSpec(t *testing.T) {
	spec, err := NormalizeParentSpec(nil, "", "", nil)
	if err != nil {
		t.Fatalf("default parent spec failed: %v", err)
	}
	if spec.Kind != ParentTargetDefault {
		t.Fatalf("kind = %q, want %q", spec.Kind, ParentTargetDefault)
	}

	bcl, err := NormalizeParentSpec(&ParentSpec{Kind: "bcl_only", BundleID: "ignored"}, "", "", nil)
	if err != nil || bcl.Kind != ParentBCLOnly || bcl.BundleID != "" {
		t.Fatalf("unexpected bcl_only result: %+v, err=%v", bcl, err)
	}

	bnd, err := NormalizeParentSpec(nil, "bundle", "b1,b2", []string{"b2", "b3"})
	if err != nil {
		t.Fatalf("bundle parent failed: %v", err)
	}
	if bnd.Kind != ParentBundle || bnd.BundleID != "b1" || len(bnd.BundleIDs) != 3 {
		t.Fatalf("unexpected bundle parent: %+v", bnd)
	}

	if _, err := NormalizeParentSpec(&ParentSpec{Kind: "bundle"}, "", "", nil); err == nil {
		t.Fatal("expected error for bundle parent without bundle_id")
	}
	if _, err := NormalizeParentSpec(&ParentSpec{Kind: "unknown"}, "", "", nil); err == nil {
		t.Fatal("expected error for unsupported parent kind")
	}
}

func TestDecodePayload(t *testing.T) {
	want := []byte("MZ\x90\x00hello-dotnet")
	gotB64, err := DecodePayload(base64.StdEncoding.EncodeToString(want), "", 1024)
	if err != nil || !bytes.Equal(gotB64, want) {
		t.Fatalf("b64 decode = %q, err=%v", gotB64, err)
	}
	gotHex, err := DecodePayload("", "0x"+hex.EncodeToString(want), 1024)
	if err != nil || !bytes.Equal(gotHex, want) {
		t.Fatalf("hex decode = %q, err=%v", gotHex, err)
	}
	if _, err := DecodePayload("QQ==", "41", 1024); err == nil {
		t.Fatal("expected error when both base64 and hex are provided")
	}
	if _, err := DecodePayload("", "", 1024); err == nil {
		t.Fatal("expected error for empty payload")
	}
	if _, err := DecodePayload(base64.StdEncoding.EncodeToString(want), "", 4); err == nil {
		t.Fatal("expected error for oversize payload")
	}
	if MaxBundleBytes != 16*1024*1024 {
		t.Fatalf("MaxBundleBytes = %d, want %d", MaxBundleBytes, 16*1024*1024)
	}
	tooBig := bytes.Repeat([]byte("B"), MaxBundleBytes+1)
	if _, err := DecodePayload(base64.StdEncoding.EncodeToString(tooBig), "", MaxBundleBytes); err == nil {
		t.Fatal("expected error for bundle payload > 16 MiB")
	}
}

func TestCheckAllowedRoots(t *testing.T) {
	if err := CheckAllowedRoots("/opt/app/lib.dll", []string{"/opt/app"}); err != nil {
		t.Fatalf("expected allowed path, got %v", err)
	}
	if err := CheckAllowedRoots("/etc/passwd", []string{"/opt/app"}); err == nil {
		t.Fatal("expected path_not_allowed error")
	} else if de, ok := errors.AsType[*Error](err); !ok || de.ErrorCode() != "path_not_allowed" {
		t.Fatalf("unexpected error type/code: %T %v", err, err)
	}
}

func TestInteropLibraryNeedsAllowedRootsAndSnippetTimeouts(t *testing.T) {
	for _, bare := range []string{"", "c", "libc", "kernel32", "msvcrt", "evil.dll", "EVIL.DLL", "libfoo.so", "libc.so.6", "LibFoo.DYLIB"} {
		if InteropLibraryNeedsAllowedRoots(bare) {
			t.Errorf("InteropLibraryNeedsAllowedRoots(%q) = true, want false", bare)
		}
	}
	for _, pathOrExt := range []string{
		"./evil.dll", `..\EVIL.DLL`, "sub/libfoo.so", "C:relative.dll",
		"/tmp/lib.so", `C:\Windows\foo`, "../lib",
	} {
		if !InteropLibraryNeedsAllowedRoots(pathOrExt) {
			t.Errorf("InteropLibraryNeedsAllowedRoots(%q) = false, want true", pathOrExt)
		}
	}

	if got := ClampSnippetCompileTimeoutMS(0); got != DefaultSnippetCompileTimeoutMS {
		t.Fatalf("ClampSnippetCompileTimeoutMS(0) = %d, want %d", got, DefaultSnippetCompileTimeoutMS)
	}
	if got := ClampSnippetCompileTimeoutMS(999999); got != MaxSnippetCompileTimeoutMS {
		t.Fatalf("ClampSnippetCompileTimeoutMS(max) = %d, want %d", got, MaxSnippetCompileTimeoutMS)
	}
	if got := ClampSnippetExecTimeoutMS(0); got != DefaultSnippetExecTimeoutMS {
		t.Fatalf("ClampSnippetExecTimeoutMS(0) = %d, want %d", got, DefaultSnippetExecTimeoutMS)
	}
	if got := ClampSnippetExecTimeoutMS(999999); got != MaxSnippetExecTimeoutMS {
		t.Fatalf("ClampSnippetExecTimeoutMS(max) = %d, want %d", got, MaxSnippetExecTimeoutMS)
	}
}

func TestSanitizeArtifactFilename(t *testing.T) {
	if got := SanitizeArtifactFilename("../evil/name\r\n"); got != "name.dll" {
		t.Fatalf("got %q, want name.dll", got)
	}
	if got := SanitizeArtifactFilename("snippet-1.dll"); got != "snippet-1.dll" {
		t.Fatalf("got %q, want snippet-1.dll", got)
	}
}
