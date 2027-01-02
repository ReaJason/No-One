package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type appConfig struct {
	Name       string        `json:"name"`
	Identifier string        `json:"identifier"`
	Version    string        `json:"version"`
	Copyright  string        `json:"copyright"`
	Publisher  string        `json:"publisher"`
	License    string        `json:"license"`
	Icon       string        `json:"icon"`
	Windows    windowsConfig `json:"windows"`
	Linux      linuxConfig   `json:"linux"`

	root string
}

type windowsConfig struct {
	DisplayName    string `json:"displayName"`
	InstallDirName string `json:"installDirName"`
}

type linuxConfig struct {
	Comment    string   `json:"comment"`
	Categories []string `json:"categories"`
}

func loadConfig(path string) (appConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return appConfig{}, fmt.Errorf("read config: %w", err)
	}
	var cfg appConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return appConfig{}, fmt.Errorf("parse config: %w", err)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return appConfig{}, err
	}
	cfg.root = filepath.Dir(abs)
	if cfg.Name == "" {
		cfg.Name = filepath.Base(cfg.root)
	}
	if cfg.Identifier == "" {
		cfg.Identifier = "app"
	}
	if cfg.Version == "" {
		cfg.Version = "2026.12.0"
	}
	if cfg.Publisher == "" {
		cfg.Publisher = cfg.Name
	}
	if cfg.Linux.Comment == "" {
		cfg.Linux.Comment = cfg.Name
	}
	if len(cfg.Linux.Categories) == 0 {
		cfg.Linux.Categories = []string{"Utility"}
	}
	return cfg, nil
}

func (c appConfig) displayName() string {
	if strings.TrimSpace(c.Windows.DisplayName) != "" {
		return c.Windows.DisplayName
	}
	return c.Name
}

func (c appConfig) iconPath() string {
	icon := c.Icon
	if icon == "" {
		icon = filepath.Join("resources", "icon.png")
	}
	if filepath.IsAbs(icon) {
		return icon
	}
	return filepath.Join(c.root, icon)
}

func (c appConfig) expandTokens(value, version, exeName string) string {
	return strings.NewReplacer(
		"@NAME@", c.Name,
		"@DISPLAY_NAME@", c.displayName(),
		"@IDENTIFIER@", c.Identifier,
		"@VERSION@", version,
		"@PUBLISHER@", c.Publisher,
		"@COPYRIGHT@", c.Copyright,
		"@LICENSE@", c.License,
		"@EXE_NAME@", exeName,
	).Replace(value)
}
