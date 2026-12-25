package javaexec

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"strings"
	"testing"
)

func TestNormalizePlatformTriple(t *testing.T) {
	cases := []struct {
		osName, archName, bits     string
		wantOS, wantArch, wantBits string
	}{
		{"Darwin", "aarch64", "64", "darwin", "aarch64", "64"},
		{"Darwin", "x86_64", "", "darwin", "x86_64", "64"},
		{"Mac OS X", "arm64", "", "darwin", "aarch64", "64"},
		{"Windows 11", "amd64", "", "windows", "x86_64", "64"},
		{"Windows 10", "i686", "", "windows", "x86", "32"},
		{"Linux", "x86_64", "64", "linux", "x86_64", "64"},
		{"Linux", "aarch64", "", "linux", "aarch64", "64"},
		{"Linux", "i386", "", "linux", "x86", "32"},
		{"FreeBSD", "x64", "", "freebsd", "x86_64", "64"},
	}
	for _, tc := range cases {
		gotOS, gotArch, gotBits := NormalizePlatformTriple(tc.osName, tc.archName, tc.bits)
		if gotOS != tc.wantOS || gotArch != tc.wantArch || gotBits != tc.wantBits {
			t.Errorf("NormalizePlatformTriple(%q, %q, %q) = (%q, %q, %q), want (%q, %q, %q)",
				tc.osName, tc.archName, tc.bits, gotOS, gotArch, gotBits, tc.wantOS, tc.wantArch, tc.wantBits)
		}
	}
}

func TestDetectPEMachine(t *testing.T) {
	buildPE := func(peOff uint32, machine uint16) []byte {
		buf := make([]byte, max(64, int(peOff)+6))
		buf[0], buf[1] = 'M', 'Z'
		binary.LittleEndian.PutUint32(buf[60:64], peOff)
		copy(buf[peOff:peOff+4], []byte{'P', 'E', 0, 0})
		binary.LittleEndian.PutUint16(buf[peOff+4:peOff+6], machine)
		return buf
	}

	if got, err := DetectPEMachine(buildPE(0x40, 0x8664)); err != nil || got != "x86_64" {
		t.Fatalf("PE32+ got (%q, %v), want (x86_64, nil)", got, err)
	}
	if got, err := DetectPEMachine(buildPE(0x40, 0x014c)); err != nil || got != "x86" {
		t.Fatalf("PE32 got (%q, %v), want (x86, nil)", got, err)
	}
	if _, err := DetectPEMachine([]byte("not-a-pe")); err == nil {
		t.Fatal("expected error for missing MZ header")
	} else if code, ok := IsErrorCode(err); !ok || code != "invalid_payload" {
		t.Fatalf("missing MZ code = %q, want invalid_payload", code)
	}
	badOff := make([]byte, 64)
	badOff[0], badOff[1] = 'M', 'Z'
	binary.LittleEndian.PutUint32(badOff[60:64], 0x200)
	if _, err := DetectPEMachine(badOff); err == nil {
		t.Fatal("expected error for out-of-bounds e_lfanew")
	}
	badSig := buildPE(0x40, 0x8664)
	badSig[0x40] = 'X'
	if _, err := DetectPEMachine(badSig); err == nil {
		t.Fatal("expected error for missing PE signature")
	}
	if _, err := DetectPEMachine(buildPE(0x40, 0xaa64)); err == nil {
		t.Fatal("expected error for unsupported ARM64 PE machine")
	} else if code, ok := IsErrorCode(err); !ok || code != "unsupported_platform" {
		t.Fatalf("ARM64 PE code = %q, want unsupported_platform", code)
	}
}

func TestNormalizeParentSpecs(t *testing.T) {
	p, err := NormalizeParentSpec(nil)
	if err != nil || p.Kind != "tccl" {
		t.Fatalf("NormalizeParentSpec(nil) = (%+v, %v), want tccl", p, err)
	}
	if _, err := NormalizeParentSpec(&ParentSpec{Kind: "jar"}); err == nil {
		t.Fatal("expected error for jar parent without jar_id")
	}
	if p, err := NormalizeParentSpec(&ParentSpec{Kind: "jar", JarID: " jar_1 "}); err != nil || p.JarID != "jar_1" || !p.RequiresHost() {
		t.Fatalf("NormalizeParentSpec(jar) = (%+v, %v)", p, err)
	}
	if p, err := NormalizeParentSpec(&ParentSpec{Kind: "jar", JarID: "jar_a, jar_b\njar_a"}); err != nil || p.Kind != "jar" || p.WireJarRef() != "jar_a,jar_b" || len(p.JarIDs) != 2 {
		t.Fatalf("NormalizeParentSpec(jar csv) = (%+v, %v)", p, err)
	}
	if p, err := NormalizeParentSpec(&ParentSpec{Kind: "jars", JarIDs: []string{"jar_1", "jar_2", "jar_1"}}); err != nil || p.Kind != "jars" || p.WireJarRef() != "jar_1,jar_2" || len(p.EffectiveJarIDs()) != 2 || !p.RequiresHost() {
		t.Fatalf("NormalizeParentSpec(jars) = (%+v, %v)", p, err)
	}
	if _, err := NormalizeParentSpec(&ParentSpec{Kind: "jars"}); err == nil {
		t.Fatal("expected error for jars parent without jar_ids")
	}
	if p, err := NormalizeParentSpec(&ParentSpec{Kind: "loader", LoaderID: " bootstrap@0:0 "}); err != nil || p.Kind != "loader" || p.LoaderID != "bootstrap@0:0" || !p.RequiresHost() {
		t.Fatalf("NormalizeParentSpec(loader) = (%+v, %v)", p, err)
	}
	if _, err := NormalizeParentSpec(&ParentSpec{Kind: "loader"}); err == nil {
		t.Fatal("expected error for loader parent without loader_id")
	}
	for _, k := range []string{"tccl", "target_tccl", "system", "target_system", "jdk_only"} {
		if p, err := NormalizeParentSpec(&ParentSpec{Kind: k}); err != nil || p.Kind != k || p.RequiresHost() {
			t.Fatalf("NormalizeParentSpec(%s) = (%+v, %v)", k, p, err)
		}
	}
	if _, err := NormalizeParentSpec(&ParentSpec{Kind: "bogus"}); err == nil {
		t.Fatal("expected error for invalid parent kind")
	}

	jp, err := NormalizeJARParentSpec(nil)
	if err != nil || jp.Kind != "jdk_only" {
		t.Fatalf("NormalizeJARParentSpec(nil) = (%+v, %v), want jdk_only", jp, err)
	}
	if jp, err := NormalizeJARParentSpec(&ParentSpec{Kind: "tccl"}); err != nil || jp.Kind != "target_tccl" {
		t.Fatalf("NormalizeJARParentSpec(tccl) = (%+v, %v), want target_tccl", jp, err)
	}
	if jp, err := NormalizeJARParentSpec(&ParentSpec{Kind: "system"}); err != nil || jp.Kind != "target_system" {
		t.Fatalf("NormalizeJARParentSpec(system) = (%+v, %v), want target_system", jp, err)
	}
	if jp, err := NormalizeJARParentSpec(&ParentSpec{Kind: "jars", JarIDs: []string{"jar_x", "jar_y"}}); err != nil || jp.Kind != "jars" || jp.WireJarRef() != "jar_x,jar_y" {
		t.Fatalf("NormalizeJARParentSpec(jars) = (%+v, %v)", jp, err)
	}
	if jp, err := NormalizeJARParentSpec(&ParentSpec{Kind: "loader", LoaderID: "app@1a:2b"}); err != nil || jp.Kind != "loader" || jp.LoaderID != "app@1a:2b" {
		t.Fatalf("NormalizeJARParentSpec(loader) = (%+v, %v)", jp, err)
	}
	if _, err := NormalizeJARParentSpec(&ParentSpec{Kind: "jar"}); err == nil {
		t.Fatal("expected error for JAR parent without jar_id")
	}
	if _, err := NormalizeJARParentSpec(&ParentSpec{Kind: "jars"}); err == nil {
		t.Fatal("expected error for JAR jars parent without jar_ids")
	}
	if _, err := NormalizeJARParentSpec(&ParentSpec{Kind: "loader"}); err == nil {
		t.Fatal("expected error for JAR loader parent without loader_id")
	}
	if _, err := NormalizeJARParentSpec(&ParentSpec{Kind: "invalid"}); err == nil {
		t.Fatal("expected error for invalid JAR parent kind")
	}
}

func TestDecodeClassBytes(t *testing.T) {
	want := []byte{0xca, 0xfe, 0xba, 0xbe}
	b64 := base64.StdEncoding.EncodeToString(want)
	got, fmtName, err := DecodeClassBytes("  "+b64[:4]+"\n"+b64[4:]+"  ", "", 16)
	if err != nil || fmtName != "base64" || !bytes.Equal(got, want) {
		t.Fatalf("DecodeClassBytes(b64) = (%x, %q, %v)", got, fmtName, err)
	}
	gotHex, fmtHex, err := DecodeClassBytes("", "0xCA FE\nba be", 16)
	if err != nil || fmtHex != "hex" || !bytes.Equal(gotHex, want) {
		t.Fatalf("DecodeClassBytes(hex) = (%x, %q, %v)", gotHex, fmtHex, err)
	}
	if _, _, err := DecodeClassBytes("", "", 16); err == nil {
		t.Fatal("expected error when both inputs empty")
	}
	if _, _, err := DecodeClassBytes(b64, "", 2); err == nil {
		t.Fatal("expected payload_too_large error")
	} else if code, ok := IsErrorCode(err); !ok || code != "payload_too_large" {
		t.Fatalf("oversized code = %q, want payload_too_large", code)
	}
}

func TestBuildBodySnippetSourceAndRecommendedRelease(t *testing.T) {
	res, err := BuildBodySnippetSource([]string{"import java.util.List;", "java.io.*"}, "String x = \"1\";\nreturn x;")
	if err != nil {
		t.Fatalf("BuildBodySnippetSource: %v", err)
	}
	if res.BodyLineCount != 2 || res.BodyStartLine < 10 {
		t.Fatalf("unexpected line metadata: %+v", res)
	}
	if !strings.Contains(res.Source, "import java.util.List;\n") || !strings.Contains(res.Source, "import java.io.*;\n") {
		t.Fatalf("imports not normalized in source:\n%s", res.Source)
	}
	if _, err := BuildBodySnippetSource([]string{"java.util.List; System.exit(0)"}, "return \"x\";"); err == nil {
		t.Fatal("expected malicious import rejection")
	}
	if !strings.Contains(res.Source, "private boolean __usedSwFallback;") ||
		!strings.Contains(res.Source, "return __usedSwFallback ? \"\" : __sw.toString();") {
		t.Fatalf("expected __usedSwFallback deduplication guard in generated source:\n%s", res.Source)
	}

	crRes, err := BuildBodySnippetSource(nil, "println(\"a\");\rprintln(\"b\");\r\nprintln(\"c\");")
	if err != nil {
		t.Fatalf("BuildBodySnippetSource(CR/CRLF): %v", err)
	}
	if crRes.BodyLineCount != 3 || strings.Contains(crRes.Source, "\r") {
		t.Fatalf("CR/CRLF normalization failed: BodyLineCount=%d hasCR=%v", crRes.BodyLineCount, strings.Contains(crRes.Source, "\r"))
	}

	relCases := map[int]int{
		0: 8, 49: 5, 50: 6, 51: 7, 52: 8, 54: 8, 55: 11, 61: 17, 65: 21,
	}
	for major, want := range relCases {
		if got := RecommendedTargetRelease(major); got != want {
			t.Errorf("RecommendedTargetRelease(%d) = %d, want %d", major, got, want)
		}
	}
}

func TestCheckAllowedRootsCrossPlatformAndSharedLibDetection(t *testing.T) {
	if err := CheckAllowedRoots("relative/path", nil); err != nil {
		t.Fatalf("empty allowedRoots should allow any path, got %v", err)
	}

	// POSIX case-sensitive containment
	posixRoots := []string{"/srv/sandbox"}
	for _, okPath := range []string{"/srv/sandbox", "/srv/sandbox/", "/srv/sandbox/sub/app.jar"} {
		if err := CheckAllowedRoots(okPath, posixRoots); err != nil {
			t.Errorf("POSIX expected allow for %q: %v", okPath, err)
		}
	}
	for _, badPath := range []string{
		"", "   ", "evil.jar", "sub/evil.jar",
		"/srv/sandbox2/app.jar", "/SRV/SANDBOX/app.jar",
		"/srv/sandbox/../outside/app.jar", `/srv/sandbox\..\outside/app.jar`,
		"/srv/sandbox/bad\x00.jar",
	} {
		err := CheckAllowedRoots(badPath, posixRoots)
		if code, ok := IsErrorCode(err); !ok || code != "path_not_allowed" {
			t.Errorf("POSIX expected path_not_allowed for %q, got %v", badPath, err)
		}
	}
	if err := CheckAllowedRoots("/var/tmp/stage", []string{"/"}); err != nil {
		t.Errorf("POSIX root / should allow /var/tmp/stage: %v", err)
	}

	// Windows drive case-insensitive containment
	winDriveRoots := []string{`C:\Lab\Allowed`}
	for _, okPath := range []string{
		`C:\Lab\Allowed`, `c:\lab\allowed\sub\tool.dll`, `C:/LAB/ALLOWED/sub`, `\\?\C:\lab\allowed\x.jar`,
	} {
		if err := CheckAllowedRoots(okPath, winDriveRoots); err != nil {
			t.Errorf("WinDrive expected allow for %q: %v", okPath, err)
		}
	}
	for _, badPath := range []string{
		`C:\Lab\Allowed2\tool.dll`, `D:\Lab\Allowed\tool.dll`,
		`C:tool.dll`, `tool.dll`, `C:\Lab\Allowed\..\..\Windows\System32\kernel32.dll`,
	} {
		err := CheckAllowedRoots(badPath, winDriveRoots)
		if code, ok := IsErrorCode(err); !ok || code != "path_not_allowed" {
			t.Errorf("WinDrive expected path_not_allowed for %q, got %v", badPath, err)
		}
	}

	// Windows UNC case-insensitive containment
	uncRoots := []string{`\\FileSrv\BlueTeam\Allowed`}
	for _, okPath := range []string{
		`\\filesrv\blueteam\allowed`,
		`\\FILESRV\BLUETEAM\Allowed\staging\jna.dll`,
		`//filesrv/blueteam/allowed/sub/a.jar`,
		`\\?\UNC\filesrv\blueteam\allowed\sub`,
	} {
		if err := CheckAllowedRoots(okPath, uncRoots); err != nil {
			t.Errorf("UNC expected allow for %q: %v", okPath, err)
		}
	}
	for _, badPath := range []string{
		`\\filesrv\blueteam\allowed2\a.jar`,
		`\\filesrv\blueteam\outside\a.jar`,
		`\\filesrv\blueteam\allowed\..\..\extra_share\a.jar`,
		`\\extrasrv\blueteam\allowed\a.jar`,
		`/filesrv/blueteam/allowed/a.jar`,
	} {
		err := CheckAllowedRoots(badPath, uncRoots)
		if code, ok := IsErrorCode(err); !ok || code != "path_not_allowed" {
			t.Errorf("UNC expected path_not_allowed for %q, got %v", badPath, err)
		}
	}

	for _, bare := range []string{"", "c", "msvcrt", "kernel32", "process"} {
		if IsSharedLibraryOrPathLike(bare) {
			t.Errorf("IsSharedLibraryOrPathLike(%q) = true, want false", bare)
		}
	}
	for _, pathOrExt := range []string{"evil.dll", "EVIL.DLL", "libfoo.so", "LibFoo.DYLIB", "/tmp/lib", `C:\lib`, "../lib"} {
		if !IsSharedLibraryOrPathLike(pathOrExt) {
			t.Errorf("IsSharedLibraryOrPathLike(%q) = false, want true", pathOrExt)
		}
	}
}
