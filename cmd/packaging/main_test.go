package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"

	"noone/internal/buildinfo"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "mygo.json")); err != nil {
		t.Fatalf("repository root not found at %s: %v", root, err)
	}
	return root
}

func inspectIcon(t *testing.T, data []byte) pngIcon {
	t.Helper()
	meta, err := inspectIconPNG(data)
	if err != nil {
		t.Fatalf("inspect icon: %v", err)
	}
	return meta
}

func utf16LE(value string) []byte {
	var out []byte
	for _, unit := range utf16.Encode([]rune(value)) {
		out = binary.LittleEndian.AppendUint16(out, unit)
	}
	return out
}

func TestConfigTokenExpansion(t *testing.T) {
	cfg := appConfig{
		Name:       "测试应用",
		Identifier: "io.example.desktop",
		Copyright:  "Copyright (c) 2026 Example",
		Publisher:  "Example",
		License:    "MIT",
		Windows:    windowsConfig{DisplayName: "Test App"},
	}
	got := cfg.expandTokens("@DISPLAY_NAME@|@NAME@|@VERSION@|@PUBLISHER@|@COPYRIGHT@|@LICENSE@|@EXE_NAME@|@IDENTIFIER@",
		"2026.12.0", "example.exe")
	want := "Test App|测试应用|2026.12.0|Example|Copyright (c) 2026 Example|MIT|example.exe|io.example.desktop"
	if got != want {
		t.Fatalf("expanded tokens = %q, want %q", got, want)
	}
}

func TestWindowsIconSetAndLinuxAssets(t *testing.T) {
	root := repoRoot(t)
	cfg, err := loadConfig(filepath.Join(root, "mygo.json"))
	if err != nil {
		t.Fatal(err)
	}
	iconsDir := filepath.Join(t.TempDir(), "icons")
	if err := writeWindowsIcons(cfg, iconsDir); err != nil {
		t.Fatal(err)
	}
	for _, size := range windowsIconSizes {
		data, err := os.ReadFile(filepath.Join(iconsDir, "icon-"+itoa(size)+".png"))
		if err != nil {
			t.Fatalf("read %dpx icon: %v", size, err)
		}
		decoded, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("decode %dpx icon: %v", size, err)
		}
		if decoded.Width != size || decoded.Height != size {
			t.Fatalf("icon %dpx rendered as %dx%d", size, decoded.Width, decoded.Height)
		}
	}

	linuxDir := t.TempDir()
	if err := writeLinuxAssets(cfg, "example-bin", linuxDir); err != nil {
		t.Fatal(err)
	}
	desktop, err := os.ReadFile(filepath.Join(linuxDir, "example-bin.desktop"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(desktop)
	for _, line := range []string{
		"[Desktop Entry]",
		"Type=Application",
		"Name=" + cfg.Name,
		"Comment=" + cfg.Linux.Comment,
		"Exec=example-bin",
		"Icon=example-bin",
		"Categories=" + strings.Join(cfg.Linux.Categories, ";") + ";",
		"Terminal=false",
		"StartupWMClass=example-bin",
	} {
		if !strings.Contains(text, line+"\n") {
			t.Errorf("desktop entry missing %q:\n%s", line, text)
		}
	}
	iconBytes, err := os.ReadFile(filepath.Join(linuxDir, "example-bin.png"))
	if err != nil {
		t.Fatal(err)
	}
	cfgImage, err := png.DecodeConfig(bytes.NewReader(iconBytes))
	if err != nil {
		t.Fatal(err)
	}
	if cfgImage.Width != linuxIconSize || cfgImage.Height != linuxIconSize {
		t.Fatalf("Linux icon rendered as %dx%d", cfgImage.Width, cfgImage.Height)
	}
	if err := writeLinuxAssets(cfg, "../escape", t.TempDir()); err == nil {
		t.Fatal("expected invalid Linux binary name to fail")
	}
}

func TestWindowsResourcesAndSyso(t *testing.T) {
	root := repoRoot(t)
	cfg, err := loadConfig(filepath.Join(root, "mygo.json"))
	if err != nil {
		t.Fatal(err)
	}
	iconsDir := filepath.Join(t.TempDir(), "icons")
	if err := writeWindowsIcons(cfg, iconsDir); err != nil {
		t.Fatal(err)
	}
	wr, err := loadWinres(filepath.Join(root, "packaging", "windows", "winres.json"))
	if err != nil {
		t.Fatal(err)
	}
	version := "2026.12.0"
	exeName := "example.exe"
	if got := parseVersion("2026.12.1+sha.1234"); got != ([4]uint16{2026, 12, 1, 0}) {
		t.Fatalf("parseVersion with build metadata = %v, want [2026 12 1 0]", got)
	}
	if got := parseVersion("v2026.12.2-rc.1"); got != ([4]uint16{2026, 12, 2, 0}) {
		t.Fatalf("parseVersion with v prefix and prerelease = %v, want [2026 12 2 0]", got)
	}
	table, err := buildWindowsResources(cfg, wr, iconsDir, version, exeName)
	if err != nil {
		t.Fatal(err)
	}
	if len(table[rtIcon].items) != len(windowsIconSizes) {
		t.Fatalf("RT_ICON has %d items, want %d", len(table[rtIcon].items), len(windowsIconSizes))
	}
	icons := map[uint16]pngIcon{}
	for id, data := range table[rtIcon].items {
		meta := inspectIcon(t, data)
		if meta.width > maxWindowsIconSize {
			t.Fatalf("icon id %d has size %d", id, meta.width)
		}
		icons[id] = meta
	}
	covered := map[int]bool{}
	for _, data := range table[rtGroupIcon].items {
		local, err := validateGroupIcon(data, icons)
		if err != nil {
			t.Fatalf("group icon: %v", err)
		}
		for size := range local {
			covered[size] = true
		}
	}
	for _, size := range requiredIconSizes {
		if !covered[size] {
			t.Fatalf("group icon missing required size %d", size)
		}
	}
	manifest := string(table[rtManifest].items[1])
	for _, want := range []string{
		cfg.Identifier,
		fourPartVersion(parseVersion(version)),
		"PerMonitorV2",
		"<longPathAware",
		"Microsoft.Windows.Common-Controls",
		"6595b64144ccf1df",
		`level="asInvoker"`,
	} {
		if !strings.Contains(manifest, want) {
			t.Errorf("manifest missing %q:\n%s", want, manifest)
		}
	}
	if err := validateManifestXML([]byte(manifest)); err != nil {
		t.Fatalf("manifest XML: %v", err)
	}
	versionInfo := table[rtVersion].items[1]
	if !bytes.Contains(versionInfo, []byte{0xbd, 0x04, 0xef, 0xfe}) {
		t.Fatal("version resource missing VS_VERSION_INFO signature")
	}
	for _, want := range []string{cfg.Publisher, cfg.Copyright, exeName, version, cfg.displayName()} {
		if !bytes.Contains(versionInfo, utf16LE(want)) {
			t.Errorf("version resource missing %q", want)
		}
	}
	syso, err := buildSyso(cfg, wr, iconsDir, "amd64", version, exeName)
	if err != nil {
		t.Fatal(err)
	}
	if len(syso) < 60 || binary.LittleEndian.Uint16(syso[0:]) != 0x8664 {
		t.Fatalf("syso COFF header is invalid")
	}
	if !bytes.HasPrefix(syso[20:], []byte(".rsrc")) {
		t.Fatalf("syso first section is not .rsrc")
	}
}

func TestVerifyPERejectsInvalidFiles(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string][]byte{
		"empty.bin":     nil,
		"not-pe.bin":    []byte("hello"),
		"truncated.exe": []byte("MZ"),
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := verifyPE(path); err == nil {
			t.Errorf("verifyPE(%s) succeeded on invalid input", name)
		}
	}
}

func TestRepoPackageVersionsFollowCalVer(t *testing.T) {
	root := repoRoot(t)
	files := []string{
		filepath.Join(root, "mygo.json"),
		filepath.Join(root, "frontend", "package.json"),
		filepath.Join(root, "tests", "e2e", "package.json"),
	}
	versions := make(map[string]string, len(files))
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		var doc struct {
			Version string `json:"version"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		if err := buildinfo.ValidateCalVerRelease(doc.Version); err != nil {
			t.Fatalf("%s has invalid CalVer version %q: %v", path, doc.Version, err)
		}
		versions[path] = doc.Version
	}
	expected := versions[files[0]]
	for _, path := range files[1:] {
		if versions[path] != expected {
			t.Fatalf("%s version = %q, want %q (matching mygo.json)", path, versions[path], expected)
		}
	}
}

func TestCalVerValidateParityWithPackagingShell(t *testing.T) {
	root := repoRoot(t)
	cases := []struct {
		version string
		valid   bool
	}{
		{"2026.12.0", true},
		{"2026.12.1", true},
		{"2027.1.0", true},
		{"2027.9.15", true},
		{"2026.12.0-alpha.1", true},
		{"2026.12.0-rc.10", true},
		{"2026.12.0+sha.4e5d14a", true},
		{"2026.12.0-rc.1+sha-4e5d14a", true},
		{"2099.12.65535", true},
		{"", false},
		{" 2026.12.0", false},
		{"dev", false},
		{"v2026.12.0", false},
		{"V2026.12.0", false},
		{"0.1.0", false},
		{"26.12.0", false},
		{"2025.12.0", false},
		{"10000.1.0", false},
		{"2026.0.0", false},
		{"2026.13.0", false},
		{"2027.01.0", false},
		{"2026.12.01", false},
		{"2026.12", false},
		{"2026.12.0.1", false},
		{"2026.12.65536", false},
		{"2026.12.99999999999999999999", false},
		{"2026.12.0-", false},
		{"2026.12.0+", false},
		{"2026.12.0-rc.01", false},
		{"2026.12.0-dirty", false},
		{"2026.12.0+DIRTY", false},
		{"2026.12.0-3-g0bcb2cc", false},
		{"2026.12.0+a+b", false},
	}

	bashPath, bashErr := exec.LookPath("bash")
	checkBash := runtime.GOOS != "windows" && bashErr == nil
	scriptPath := filepath.Join(root, "packaging", "scripts", "lib", "packaging.sh")

	for _, tc := range cases {
		var stdout, stderr bytes.Buffer
		goErr := runWithIO([]string{"calver-validate", tc.version}, strings.NewReader(""), &stdout, &stderr)
		if (goErr == nil) != tc.valid {
			t.Errorf("calver-validate(%q) err=%v, want valid=%v", tc.version, goErr, tc.valid)
		}
		if checkBash {
			cmd := exec.Command(bashPath, "-c", `source "$1" && validate_release_version "$2"`, "_", scriptPath, tc.version)
			out, shErr := cmd.CombinedOutput()
			if (shErr == nil) != tc.valid {
				t.Errorf("validate_release_version(%q) err=%v (out=%q), want valid=%v", tc.version, shErr, strings.TrimSpace(string(out)), tc.valid)
			}
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits [20]byte
	i := len(digits)
	for n > 0 {
		i--
		digits[i] = byte('0' + n%10)
		n /= 10
	}
	return string(digits[i:])
}
