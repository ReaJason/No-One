package app

import (
	"strings"
	"testing"

	"noone/internal/assets"
)

func TestArchivePackArgSchemaHasTypedAndConditionalFields(t *testing.T) {
	schema := pluginArgsSchemaFor(assets.PluginIDArchivePack)
	if len(schema) == 0 {
		t.Fatal("archive.pack must expose an argument schema")
	}
	seenTypes := map[string]bool{}
	hasConditional := false
	for _, field := range schema {
		seenTypes[field.Type] = true
		if len(field.VisibleWhen) > 0 {
			hasConditional = true
		}
	}
	for _, want := range []string{PluginArgTypeString, PluginArgTypeTextarea, PluginArgTypeSelect, PluginArgTypeNumber, PluginArgTypeBoolean} {
		if !seenTypes[want] {
			t.Fatalf("archive.pack schema missing argument type %q", want)
		}
	}
	if !hasConditional {
		t.Fatal("archive.pack schema must include visible_when conditions")
	}
	if pluginArgsSchemaFor("custom.unknown") != nil {
		t.Fatal("unknown/custom plugin should have no built-in schema")
	}
}

func TestNormalizePluginArgsAppliesConditionsDefaultsAndTypedValidation(t *testing.T) {
	args, err := normalizePluginArgs(assets.PluginIDArchivePack, map[string]string{
		"action":       "compress",
		"paths":        "/tmp/a.txt\n/tmp/dir",
		"output":       "/tmp/a.zip",
		"level":        "8",
		"password":     "s3cret",
		"include_root": "true",
		"overwrite":    "false",
	})
	if err != nil {
		t.Fatalf("valid archive args rejected: %v", err)
	}
	if args["action"] != "compress" || args["level"] != "8" || args["include_root"] != "1" || args["overwrite"] != "0" {
		t.Fatalf("args were not canonicalized: %+v", args)
	}
	if args["max_files"] != "200000" || args["password"] != "s3cret" {
		t.Fatalf("schema defaults / password missing: %+v", args)
	}

	listArgs, err := normalizePluginArgs(assets.PluginIDArchivePack, map[string]string{
		"action":  "LIST",
		"archive": "/tmp/a.zip",
	})
	if err != nil {
		t.Fatalf("conditional list args rejected: %v", err)
	}
	if listArgs["action"] != "list" || listArgs["page"] != "1" || listArgs["page_size"] != "200" {
		t.Fatalf("list defaults missing: %+v", listArgs)
	}
	// paths is only required for compress and must not be required for list.
	if _, exists := listArgs["paths"]; exists {
		t.Fatalf("hidden field should not gain a value: %+v", listArgs)
	}
}

func TestNormalizePluginArgsRejectsInvalidTypedValues(t *testing.T) {
	cases := []struct {
		name string
		args map[string]string
		want string
	}{
		{"missing compress paths", map[string]string{"output": "/tmp/a.zip"}, `argument "paths" is required`},
		{"bad select", map[string]string{"action": "explode", "archive": "/tmp/a.zip"}, "must be one of"},
		{"non-number level", map[string]string{"paths": "/a", "output": "/a.zip", "level": "fast"}, "must be a number"},
		{"out of range level", map[string]string{"paths": "/a", "output": "/a.zip", "level": "10"}, "must be <= 9"},
		{"fraction integer", map[string]string{"paths": "/a", "output": "/a.zip", "level": "2.5"}, "must be an integer"},
		{"bad boolean", map[string]string{"paths": "/a", "output": "/a.zip", "include_root": "maybe"}, "must be a boolean"},
		{"missing archive for extract", map[string]string{"action": "extract", "output": "/tmp/out"}, `argument "archive" is required`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := normalizePluginArgs(assets.PluginIDArchivePack, tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("normalizePluginArgs error=%v, want substring %q", err, tc.want)
			}
		})
	}
	// Non-schema (custom) plugins stay string-typed and untouched.
	raw := map[string]string{"anything": "value"}
	got, err := normalizePluginArgs("custom.anything", raw)
	if err != nil || got["anything"] != "value" {
		t.Fatalf("custom plugin args should bypass typed validation: %+v err=%v", got, err)
	}
}
