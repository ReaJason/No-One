package javaexec

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"reflect"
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
	if p, err := NormalizeParentSpec(&ParentSpec{Kind: " object "}); err != nil || p.Kind != "object" || !p.RequiresHost() {
		t.Fatalf("NormalizeParentSpec(object) = (%+v, %v)", p, err)
	}
	_, err = NormalizeParentSpec(&ParentSpec{Kind: "bogus"})
	if err == nil {
		t.Fatal("expected error for invalid parent kind")
	}
	if !strings.Contains(err.Error(), "object") {
		t.Fatalf("invalid parent kind error should list object: %v", err)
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

func TestParentSpecSchemaTagsAndClasspathLimit(t *testing.T) {
	if MaxSnippetClasspathJARs != 8 {
		t.Fatalf("MaxSnippetClasspathJARs = %d, want 8", MaxSnippetClasspathJARs)
	}
	typ := reflect.TypeFor[ParentSpec]()
	if typ.NumField() != 4 {
		t.Fatalf("ParentSpec field count = %d, want 4", typ.NumField())
	}
	for field := range typ.Fields() {
		if strings.TrimSpace(field.Tag.Get("json")) == "" {
			t.Errorf("ParentSpec.%s missing json tag", field.Name)
		}
		if strings.TrimSpace(field.Tag.Get("jsonschema")) == "" {
			t.Errorf("ParentSpec.%s missing jsonschema tag", field.Name)
		}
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
	if !strings.Contains(res.Source, "public static Object target = null;") ||
		!strings.Contains(res.Source, "public static String objectHandle = \"\";") ||
		!strings.Contains(res.Source, "public final java.io.PrintStream out = System.out;") ||
		!strings.Contains(res.Source, "public final java.io.PrintStream err = System.err;") ||
		!strings.Contains(res.Source, "public void println(Object v) { System.out.println(v); }") ||
		!strings.Contains(res.Source, "throw new RuntimeException(\"task.eval.wrap\", __t);") ||
		strings.Contains(res.Source, "ByteArrayOutputStream") ||
		strings.Contains(res.Source, "__noone") ||
		strings.Contains(res.Source, "noone.snippet.wrap") {
		t.Fatalf("unexpected generated body wrapper source:\n%s", res.Source)
	}
	srcLines := strings.Split(strings.TrimSuffix(res.Source, "\n"), "\n")
	if res.BodyStartLine < 1 || res.BodyStartLine+res.BodyLineCount-1 > len(srcLines) ||
		srcLines[res.BodyStartLine-1] != "String x = \"1\";" ||
		srcLines[res.BodyStartLine] != "return x;" {
		t.Fatalf("body line mapping mismatch: start=%d count=%d lines=%d", res.BodyStartLine, res.BodyLineCount, len(srcLines))
	}

	crRes, err := BuildBodySnippetSource(nil, "println(\"a\");\rprintln(\"b\");\r\nprintln(\"c\");")
	if err != nil {
		t.Fatalf("BuildBodySnippetSource(CR/CRLF): %v", err)
	}
	if crRes.BodyLineCount != 3 || strings.Contains(crRes.Source, "\r") {
		t.Fatalf("CR/CRLF normalization failed: BodyLineCount=%d hasCR=%v", crRes.BodyLineCount, strings.Contains(crRes.Source, "\r"))
	}

	relCases := map[int]int{
		0: 8, 49: 5, 50: 6, 51: 7, 52: 8, 54: 8, 55: 11, 61: 17, 65: 21, 68: 21, 69: 25, 70: 25,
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

func TestWrapSourceSmartModeDetectionAndImportHoisting(t *testing.T) {
	t.Run("auto_body_with_leading_imports_and_comments", func(t *testing.T) {
		code := `// leading comment
import java.util.Arrays;
/* interleaved comment */
import static java.util.Collections.singletonList;
import java.util.Map; // already in defaults, deduplicated

String x = Arrays.asList("a", "b").toString();
return x + ":" + singletonList("c").size();`
		res, err := WrapSource(WrapSourceInput{
			Mode:   "auto",
			Source: code,
		})
		if err != nil {
			t.Fatalf("WrapSource(auto body with imports): %v", err)
		}
		if res.Mode != "body" {
			t.Fatalf("resolved Mode = %q, want body", res.Mode)
		}
		if !strings.Contains(res.Source, "import java.util.Arrays;\n") ||
			!strings.Contains(res.Source, "import static java.util.Collections.singletonList;\n") {
			t.Fatalf("hoisted imports missing from wrapped source:\n%s", res.Source)
		}
		if strings.Count(res.Source, "import java.util.Map;\n") != 1 {
			t.Fatalf("default import java.util.Map duplicated:\n%s", res.Source)
		}
		evalIdx := strings.Index(res.Source, "private String __eval()")
		if evalIdx < 0 || strings.Contains(res.Source[evalIdx:], "import ") {
			t.Fatalf("import statement leaked inside __eval() method body:\n%s", res.Source)
		}
		// Line 1: // comment, 2: import Arrays, 3: /* comment */, 4: import static, 5: import Map
		// Remaining starts on line 6 (trailing comment "// already..." stays on line 5 before \n? No, line 5 has "// already..." after ';', so remaining starts on line 5).
		if res.BodyOriginalStart < 5 || res.BodyOriginalStart > 6 {
			t.Fatalf("unexpected BodyOriginalStart=%d (expected 5 or 6)", res.BodyOriginalStart)
		}
	})

	t.Run("auto_body_line_mapping_offset_exact", func(t *testing.T) {
		code := "import java.util.List;\nimport java.util.Arrays;\n\nString ok = \"fine\";\nint broken = \"oops\";\nreturn ok;"
		res, err := WrapSource(WrapSourceInput{
			Mode:   "",
			Source: code,
		})
		if err != nil {
			t.Fatalf("WrapSource: %v", err)
		}
		if res.Mode != "body" || res.BodyOriginalStart != 3 || res.BodyOriginalLineCount != 6 {
			t.Fatalf("unexpected line metadata: mode=%q origStart=%d origLines=%d", res.Mode, res.BodyOriginalStart, res.BodyOriginalLineCount)
		}
	})

	t.Run("auto_class_without_explicit_mode_or_package", func(t *testing.T) {
		code := `/* header */
import java.util.Map;

@SuppressWarnings("unchecked")
public final class SmartDemo {
    public String execute(Map<String, String> params) {
        return "ok";
    }
}`
		res, err := WrapSource(WrapSourceInput{
			Mode:   "",
			Source: code,
		})
		if err != nil {
			t.Fatalf("WrapSource(auto class): %v", err)
		}
		if res.Mode != "class" || res.ClassName != "SmartDemo" || res.SourceName != "SmartDemo.java" || res.PackageName != "" {
			t.Fatalf("unexpected auto class result: %+v", res)
		}
	})

	t.Run("auto_multi_class_with_package_prefers_public_top_level", func(t *testing.T) {
		code := `// package fake.pkg;
/* public class FakeComment {} */
package com.example.demo;

class PackageHelper {
    public static class NestedPublic {}
    static String val() { return "public class FakeString {}"; }
}

public class RealEntry {
    public String run() { return PackageHelper.val(); }
}`
		res, err := WrapSource(WrapSourceInput{
			Mode:   "auto",
			Source: code,
		})
		if err != nil {
			t.Fatalf("WrapSource(multi-class with package): %v", err)
		}
		if res.Mode != "class" || res.PackageName != "com.example.demo" || res.ClassName != "com.example.demo.RealEntry" || res.SourceName != "RealEntry.java" {
			t.Fatalf("unexpected multi-class result: %+v", res)
		}
	})

	t.Run("auto_package_private_and_modifiers_and_unicode", func(t *testing.T) {
		cases := []struct {
			name      string
			code      string
			wantClass string
			wantSrc   string
		}{
			{"package_private", "class FirstOnly { public String run() { return \"1\"; } }\nclass Second {}", "FirstOnly", "FirstOnly.java"},
			{"strictfp_class", "strictfp class StrictCalc { public String run() { return \"2\"; } }", "StrictCalc", "StrictCalc.java"},
			{"abstract_enum", "enum Color { RED }", "Color", "Color.java"},
			{"unicode_ident", "class 测试产物 { public String toString() { return \"ok\"; } }", "测试产物", "Snippet.java"},
		}
		for _, tc := range cases {
			res, err := WrapSource(WrapSourceInput{Mode: "auto", Source: tc.code})
			if err != nil {
				t.Fatalf("%s: WrapSource error: %v", tc.name, err)
			}
			if res.Mode != "class" || res.ClassName != tc.wantClass || res.SourceName != tc.wantSrc {
				t.Errorf("%s: got mode=%q class=%q src=%q, want class/%q/%q", tc.name, res.Mode, res.ClassName, res.SourceName, tc.wantClass, tc.wantSrc)
			}
		}
	})

	t.Run("explicit_body_and_class_compatibility_and_invalid_mode", func(t *testing.T) {
		bodyRes, err := WrapSource(WrapSourceInput{
			Mode:    "body",
			Imports: []string{"java.util.List"},
			Body:    "import java.util.UUID;\nreturn UUID.randomUUID().toString();",
		})
		if err != nil {
			t.Fatalf("WrapSource(explicit body): %v", err)
		}
		if bodyRes.Mode != "body" || !strings.Contains(bodyRes.Source, "import java.util.List;\n") || !strings.Contains(bodyRes.Source, "import java.util.UUID;\n") {
			t.Fatalf("explicit body failed to combine imports:\n%s", bodyRes.Source)
		}

		clsRes, err := WrapSource(WrapSourceInput{
			Mode:      "class",
			Source:    "package p; class A { public String run() { return \"x\"; } }",
			ClassName: "p.CustomName",
		})
		if err != nil {
			t.Fatalf("WrapSource(explicit class): %v", err)
		}
		if clsRes.Mode != "class" || clsRes.ClassName != "p.CustomName" || clsRes.SourceName != "CustomName.java" {
			t.Fatalf("unexpected explicit class result: %+v", clsRes)
		}

		if _, err := WrapSource(WrapSourceInput{Mode: "bogus", Source: "return \"x\";"}); err == nil {
			t.Fatal("expected error for unsupported mode")
		} else if code, ok := IsErrorCode(err); !ok || code != "invalid_input" {
			t.Fatalf("unsupported mode code = %q, want invalid_input", code)
		}
	})
}

func TestPackAndUnpackCompiledClasses(t *testing.T) {
	entries := []PackedClassEntry{
		{ClassName: "demo.Outer", Bytes: []byte{0xca, 0xfe, 0xba, 0xbe, 0x00, 0x00, 0x00, 0x34}},
		{ClassName: "demo.Outer$Inner", Bytes: []byte{0xca, 0xfe, 0xba, 0xbe, 0x00, 0x00, 0x00, 0x34, 0x01, 0x02}},
		{ClassName: "demo/Outer$1", Bytes: []byte{0xca, 0xfe, 0xba, 0xbe, 0x00, 0x00, 0x00, 0x34, 0x03}},
	}
	pack, err := PackCompiledClasses(entries)
	if err != nil {
		t.Fatalf("PackCompiledClasses: %v", err)
	}
	got, err := UnpackCompiledClasses(pack)
	if err != nil {
		t.Fatalf("UnpackCompiledClasses: %v", err)
	}
	if len(got) != len(entries) {
		t.Fatalf("unpacked count = %d, want %d", len(got), len(entries))
	}
	if got[0].ClassName != "demo.Outer" || !bytes.Equal(got[0].Bytes, entries[0].Bytes) {
		t.Fatalf("entry 0 mismatch: %+v", got[0])
	}
	if got[1].ClassName != "demo.Outer$Inner" || !bytes.Equal(got[1].Bytes, entries[1].Bytes) {
		t.Fatalf("entry 1 mismatch: %+v", got[1])
	}
	if got[2].ClassName != "demo.Outer$1" || !bytes.Equal(got[2].Bytes, entries[2].Bytes) {
		t.Fatalf("entry 2 slash normalization mismatch: %+v", got[2])
	}

	if _, err := UnpackCompiledClasses(pack[:3]); err == nil {
		t.Fatal("expected error for truncated header")
	}
	if _, err := UnpackCompiledClasses(pack[:len(pack)-2]); err == nil {
		t.Fatal("expected error for truncated payload")
	}
	if _, err := UnpackCompiledClasses(append(append([]byte(nil), pack...), 0x00)); err == nil {
		t.Fatal("expected error for trailing bytes")
	}
}

func TestRewriteSystemStreamsAndCaptureWrapping(t *testing.T) {
	t.Run("lexical_rewrite_skips_literals_comments_imports_and_members", func(t *testing.T) {
		src := `import static java.lang.System.out;
// System.out.println("line-comment");
/* System.err.println("block-comment"); */
String s = "System.out.println(\"in-string\")";
String tb = """
System.err.println("in-text-block")
""";
char c = 'S';
int x = foo.System.out + System.outOfRange;
System.out.println("real-out");
System.err.printf("real-err=%d\n", 1);
java.lang.System.out.print("fq-out");
new Exception().printStackTrace(System.err);
System
  .out.println("multiline");`

		got, changed := RewriteSystemStreams(src, "__capturedOut", "__capturedErr")
		if !changed {
			t.Fatal("expected RewriteSystemStreams to report changed=true")
		}
		if strings.Count(got, "\n") != strings.Count(src, "\n") {
			t.Fatalf("line count drifted: got %d newlines, want %d\n%s", strings.Count(got, "\n"), strings.Count(src, "\n"), got)
		}
		mustKeep := []string{
			`import static java.lang.System.out;`,
			`// System.out.println("line-comment");`,
			`/* System.err.println("block-comment"); */`,
			`"System.out.println(\"in-string\")"`,
			`System.err.println("in-text-block")`,
			`foo.System.out`,
			`System.outOfRange`,
		}
		for _, sub := range mustKeep {
			if !strings.Contains(got, sub) {
				t.Errorf("expected untouched fragment %q in:\n%s", sub, got)
			}
		}
		mustHave := []string{
			`__capturedOut.println("real-out");`,
			`__capturedErr.printf("real-err=%d\n", 1);`,
			`__capturedOut.print("fq-out");`,
			`new Exception().printStackTrace(__capturedErr);`,
			"__capturedOut\n.println(\"multiline\");",
		}
		for _, sub := range mustHave {
			if !strings.Contains(got, sub) {
				t.Errorf("expected rewritten fragment %q in:\n%s", sub, got)
			}
		}
	})

	t.Run("body_and_class_wrap_preserve_lines_without_source_rewriting", func(t *testing.T) {
		body := "System.out.println(\"a\");\nSystem.err.println(\"b\");\nprintln(\"c\");\nreturn \"ok\";"
		bodyRes, err := WrapSource(WrapSourceInput{
			Mode: "body",
			Body: body,
		})
		if err != nil {
			t.Fatalf("WrapSource(body): %v", err)
		}
		if bodyRes.BodyLineCount != 4 || bodyRes.BodyOriginalStart != 1 {
			t.Fatalf("unexpected body line metadata: %+v", bodyRes)
		}
		if !strings.Contains(bodyRes.Source, body) ||
			strings.Contains(bodyRes.Source, "__noone") ||
			strings.Contains(bodyRes.Source, "ByteArrayOutputStream") ||
			strings.Contains(bodyRes.Source, "System.setOut") ||
			strings.Contains(bodyRes.Source, "System.setErr") {
			t.Fatalf("unexpected body wrapper source:\n%s", bodyRes.Source)
		}

		classCode := `package capdemo;
import java.util.Map;

public class StreamClass {
    public String execute(Map<String, String> ctx) {
        System.out.println("cls-out");
        System.err.println("cls-err");
        return ctx.get("k");
    }
}`
		clsRes, err := WrapSource(WrapSourceInput{
			Mode:   "auto",
			Source: classCode,
		})
		if err != nil {
			t.Fatalf("WrapSource(class): %v", err)
		}
		if clsRes.Mode != "class" || clsRes.ClassName != "capdemo.StreamClass" {
			t.Fatalf("unexpected class metadata: %+v", clsRes)
		}
		if strings.Count(clsRes.Source, "\n") != strings.Count(classCode, "\n") {
			t.Fatalf("class mode line count shifted: got %d, want %d\n%s", strings.Count(clsRes.Source, "\n"), strings.Count(classCode, "\n"), clsRes.Source)
		}
		if clsRes.Source != classCode ||
			strings.Contains(clsRes.Source, "__noone") ||
			strings.Contains(clsRes.Source, "System.setOut") ||
			strings.Contains(clsRes.Source, "System.setErr") {
			t.Fatalf("class mode should preserve source unchanged:\n%s", clsRes.Source)
		}
	})
}
