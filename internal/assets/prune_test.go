package assets_test

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"noone/internal/assets"
)

func TestPruneMuxSource(t *testing.T) {
	source := "before\n@mux:begin\nstream\n@mux:end\nafter\n"
	got, err := assets.PruneMuxSource(source, true)
	if err != nil || got != "before\nafter\n" {
		t.Fatalf("PruneMuxSource = %q, %v", got, err)
	}
	got, err = assets.PruneMuxSource(source, false)
	if err != nil || got != source {
		t.Fatalf("PruneMuxSource resident = %q, %v", got, err)
	}
	if _, err := assets.PruneMuxSource("@mux:begin\n", true); !errors.Is(err, assets.ErrUnbalancedMuxMarkers) {
		t.Fatalf("unbalanced marker error = %v, want %v", err, assets.ErrUnbalancedMuxMarkers)
	}
}

func TestPruneMuxSourceCommentMarkers(t *testing.T) {
	phpSource := "<?php\n$before = 1;\n// @mux:begin\n$unused = function () {\n    return 1;\n};\n// @mux:end\n/* @mux:begin */\n$alsoUnused = 2;\n/* @mux:end */\n$after = 3;\n"
	pruned, err := assets.PruneMuxSource(phpSource, true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(pruned, "unused") || !strings.Contains(pruned, "$before = 1;\n$after = 3;\n") {
		t.Fatalf("comment-delimited PHP pruning = %q", pruned)
	}
	assertPHPSyntax(t, pruned)

	aspSource := "var before = 1;\n// @mux:begin\nvar unused = function () { return 1; };\n// @mux:end\n/* @mux:begin */\nvar alsoUnused = 2;\n/* @mux:end */\nvar after = 3;\n"
	pruned, err = assets.PruneMuxSource(aspSource, true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(pruned, "unused") || !strings.Contains(pruned, "var before = 1;\nvar after = 3;\n") {
		t.Fatalf("comment-delimited ASP pruning = %q", pruned)
	}
	assertJScriptSyntax(t, pruned)
}

func TestPruneMuxSourceRejectsCommentMarkerImbalance(t *testing.T) {
	for _, source := range []string{
		"// @mux:begin\ncode\n",
		"/* @mux:begin */\ncode\n",
		"code\n/* @mux:end */\n",
	} {
		if _, err := assets.PruneMuxSource(source, true); !errors.Is(err, assets.ErrUnbalancedMuxMarkers) {
			t.Fatalf("PruneMuxSource(%q) error = %v", source, err)
		}
	}
}

func assertPHPSyntax(t *testing.T, source string) {
	t.Helper()
	phpBin, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php not installed in test environment")
	}
	path := t.TempDir() + "/pruned.php"
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(phpBin, "-l", path)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("php -l: %v: %s", err, output)
	}
}

func assertJScriptSyntax(t *testing.T, source string) {
	t.Helper()
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed in test environment")
	}
	command := exec.Command(nodeBin, "--check")
	command.Stdin = strings.NewReader(source)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("node --check: %v: %s", err, output)
	}
}
