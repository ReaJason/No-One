package main

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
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
		"1.2.3", "example.exe")
	want := "Test App|测试应用|1.2.3|Example|Copyright (c) 2026 Example|MIT|example.exe|io.example.desktop"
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
	version := "1.2.3"
	exeName := "example.exe"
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
