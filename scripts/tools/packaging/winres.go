package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

type winresFile struct {
	GroupIcon map[string]map[string][]string       `json:"RT_GROUP_ICON"`
	Manifest  map[string]map[string]manifestSpec   `json:"RT_MANIFEST"`
	Version   map[string]map[string]versionResSpec `json:"RT_VERSION"`
}

type manifestSpec struct {
	Identity struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"identity"`
	Description         string `json:"description"`
	MinimumOS           string `json:"minimum-os"`
	ExecutionLevel      string `json:"execution-level"`
	UIAccess            bool   `json:"ui-access"`
	DPIAwareness        string `json:"dpi-awareness"`
	LongPathAware       bool   `json:"long-path-aware"`
	UseCommonControlsV6 bool   `json:"use-common-controls-v6"`
}

type versionResSpec struct {
	Fixed struct {
		FileVersion    string `json:"file_version"`
		ProductVersion string `json:"product_version"`
	} `json:"fixed"`
	Info map[string]map[string]string `json:"info"`
}

func loadWinres(path string) (winresFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return winresFile{}, fmt.Errorf("read winres config: %w", err)
	}
	var wr winresFile
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wr); err != nil {
		return winresFile{}, fmt.Errorf("parse winres config: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return winresFile{}, fmt.Errorf("parse winres config: trailing JSON content")
		}
		return winresFile{}, fmt.Errorf("parse winres config: %w", err)
	}
	return wr, nil
}

func singleEntry[K comparable, V any](m map[K]V, what string) (K, V, error) {
	if len(m) != 1 {
		var zeroK K
		var zeroV V
		return zeroK, zeroV, fmt.Errorf("%s must contain exactly one entry, got %d", what, len(m))
	}
	for k, v := range m {
		return k, v, nil
	}
	var zeroK K
	var zeroV V
	return zeroK, zeroV, fmt.Errorf("%s must contain exactly one entry", what)
}

func parseResourceID(key, what string) (uint16, error) {
	if !strings.HasPrefix(key, "#") {
		return 0, fmt.Errorf("%s: resource id %q must use #<number> syntax", what, key)
	}
	value, err := strconv.ParseUint(strings.TrimPrefix(key, "#"), 10, 16)
	if err != nil || value == 0 {
		return 0, fmt.Errorf("%s: invalid resource id %q", what, key)
	}
	return uint16(value), nil
}

func parseLanguageID(key, what string) (uint16, error) {
	if len(key) != 4 {
		return 0, fmt.Errorf("%s: language %q must be four hexadecimal digits", what, key)
	}
	value, err := strconv.ParseUint(key, 16, 16)
	if err != nil {
		return 0, fmt.Errorf("%s: invalid language %q", what, key)
	}
	return uint16(value), nil
}
