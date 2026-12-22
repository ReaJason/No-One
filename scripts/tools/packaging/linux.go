package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

func writeLinuxAssets(cfg appConfig, binName, outDir string) error {
	if err := validateLinuxBinName(binName); err != nil {
		return err
	}
	desktop, err := renderLinuxDesktop(cfg, binName)
	if err != nil {
		return err
	}
	src, err := readMasterIcon(cfg)
	if err != nil {
		return err
	}
	icon, err := encodePNG(resizeNRGBA(src, linuxIconSize))
	if err != nil {
		return fmt.Errorf("encode Linux icon: %w", err)
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	desktopPath := filepath.Join(outDir, binName+".desktop")
	iconPath := filepath.Join(outDir, binName+".png")
	if err := os.WriteFile(desktopPath, []byte(desktop), 0o644); err != nil {
		return fmt.Errorf("write desktop entry: %w", err)
	}
	if err := os.WriteFile(iconPath, icon, 0o644); err != nil {
		return fmt.Errorf("write Linux icon: %w", err)
	}
	return nil
}

func validateLinuxBinName(binName string) error {
	if binName == "" || binName == "." || binName == ".." || filepath.Base(binName) != binName || strings.ContainsAny(binName, `/\`) {
		return fmt.Errorf("invalid Linux binary name %q", binName)
	}
	for _, r := range binName {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return fmt.Errorf("Linux binary name %q contains whitespace or control characters", binName)
		}
	}
	return nil
}

func renderLinuxDesktop(cfg appConfig, binName string) (string, error) {
	if strings.ContainsAny(cfg.Name, "\r\n") || hasControl(cfg.Name) {
		return "", fmt.Errorf("desktop Name contains control characters")
	}
	comment := cfg.Linux.Comment
	if strings.ContainsAny(comment, "\r\n") || hasControl(comment) {
		return "", fmt.Errorf("desktop Comment contains control characters")
	}
	var categories []string
	for _, category := range cfg.Linux.Categories {
		trimmed := strings.TrimSpace(category)
		if trimmed == "" || strings.ContainsAny(trimmed, ";\r\n") || hasControl(trimmed) {
			return "", fmt.Errorf("invalid desktop category %q", category)
		}
		categories = append(categories, trimmed)
	}
	if len(categories) == 0 {
		return "", fmt.Errorf("desktop Categories cannot be empty")
	}
	var b strings.Builder
	b.WriteString("[Desktop Entry]\n")
	b.WriteString("Type=Application\n")
	fmt.Fprintf(&b, "Name=%s\n", cfg.Name)
	fmt.Fprintf(&b, "Comment=%s\n", comment)
	fmt.Fprintf(&b, "Exec=%s\n", binName)
	fmt.Fprintf(&b, "Icon=%s\n", binName)
	fmt.Fprintf(&b, "Categories=%s;\n", strings.Join(categories, ";"))
	b.WriteString("Terminal=false\n")
	fmt.Fprintf(&b, "StartupWMClass=%s\n", binName)
	return b.String(), nil
}

func hasControl(value string) bool {
	for _, r := range value {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}
