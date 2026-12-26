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
		"action":        "LIST",
		"archive":       "/tmp/a.zip",
		"level":         "9",
		"overwrite":     "1",
		"password":      "stale-secret",
		"allowed_roots": "/tmp",
		"format":        "zip",
	})
	if err != nil {
		t.Fatalf("conditional list args rejected: %v", err)
	}
	if listArgs["action"] != "list" || listArgs["page"] != "1" || listArgs["page_size"] != "200" {
		t.Fatalf("list defaults missing: %+v", listArgs)
	}
	for _, hidden := range []string{"paths", "output", "level", "password", "include_root", "overwrite", "max_files", "max_total_bytes"} {
		if _, exists := listArgs[hidden]; exists {
			t.Fatalf("hidden field %q should be omitted for list: %+v", hidden, listArgs)
		}
	}
	if listArgs["allowed_roots"] != "/tmp" || listArgs["format"] != "zip" {
		t.Fatalf("non-schema extension keys must be preserved: %+v", listArgs)
	}

	extractArgs, err := normalizePluginArgs(assets.PluginIDArchivePack, map[string]string{
		"action":   "extract",
		"archive":  "/tmp/a.zip",
		"output":   "/tmp/out",
		"password": "s3cret-密码",
		"level":    "9",
	})
	if err != nil {
		t.Fatalf("extract args with password rejected: %v", err)
	}
	if extractArgs["password"] != "s3cret-密码" || extractArgs["overwrite"] != "0" || extractArgs["max_total_bytes"] != "536870912" {
		t.Fatalf("extract args missing password or defaults: %+v", extractArgs)
	}
	for _, hidden := range []string{"paths", "level", "include_root", "page", "page_size"} {
		if _, exists := extractArgs[hidden]; exists {
			t.Fatalf("hidden field %q should be omitted for extract: %+v", hidden, extractArgs)
		}
	}

	emptyLevelArgs, err := normalizePluginArgs(assets.PluginIDArchivePack, map[string]string{
		"paths":  "/tmp/a.txt",
		"output": "/tmp/a.zip",
		"level":  "  ",
	})
	if err != nil {
		t.Fatalf("empty level should fall back to default: %v", err)
	}
	if emptyLevelArgs["level"] != "6" || emptyLevelArgs["action"] != "compress" {
		t.Fatalf("empty level did not apply schema default: %+v", emptyLevelArgs)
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
		{"password exceeds 1024 utf8 bytes", map[string]string{"paths": "/a", "output": "/a.zip", "password": strings.Repeat("密", 342)}, "1024 UTF-8 bytes"},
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

func TestMemoryDumpArgSchemaAndNormalization(t *testing.T) {
	schema := pluginArgsSchemaFor(assets.PluginIDMemoryDump)
	if len(schema) == 0 {
		t.Fatal("java.memory_dump must expose an argument schema")
	}
	var actionField *PluginArgDefinition
	for i := range schema {
		if schema[i].Key == "action" {
			actionField = &schema[i]
			break
		}
	}
	if actionField == nil || actionField.Default != "info" || len(actionField.Options) != 3 {
		t.Fatalf("unexpected memory_dump action field: %+v", actionField)
	}

	infoArgs, err := normalizePluginArgs(assets.PluginIDMemoryDump, map[string]string{
		"path":        "/tmp/ignored.hprof",
		"top":         "50",
		"all_objects": "0",
	})
	if err != nil {
		t.Fatalf("default info args rejected: %v", err)
	}
	if infoArgs["action"] != "info" {
		t.Fatalf("expected default action=info, got %+v", infoArgs)
	}
	for _, hidden := range []string{"path", "top", "all_objects", "class_filter", "live", "overwrite", "timeout_ms"} {
		if _, ok := infoArgs[hidden]; ok {
			t.Fatalf("hidden field %q should be stripped for action=info: %+v", hidden, infoArgs)
		}
	}

	histArgs, err := normalizePluginArgs(assets.PluginIDMemoryDump, map[string]string{
		"action":       "histogram",
		"class_filter": "java.lang.",
	})
	if err != nil {
		t.Fatalf("histogram args rejected: %v", err)
	}
	if histArgs["top"] != "100" || histArgs["all_objects"] != "1" || histArgs["class_filter"] != "java.lang." {
		t.Fatalf("unexpected histogram defaults: %+v", histArgs)
	}
	if _, err := normalizePluginArgs(assets.PluginIDMemoryDump, map[string]string{
		"action": "histogram",
		"top":    "2000",
	}); err == nil || !strings.Contains(err.Error(), "1000") {
		t.Fatalf("expected top > 1000 rejection, got %v", err)
	}

	dumpArgs, err := normalizePluginArgs(assets.PluginIDMemoryDump, map[string]string{
		"action": "dump",
		"path":   "/tmp/out.hprof",
	})
	if err != nil {
		t.Fatalf("dump args rejected: %v", err)
	}
	if dumpArgs["live"] != "1" || dumpArgs["overwrite"] != "1" || dumpArgs["path"] != "/tmp/out.hprof" || dumpArgs["timeout_ms"] != "180000" {
		t.Fatalf("unexpected dump defaults: %+v", dumpArgs)
	}
	if _, err := normalizePluginArgs(assets.PluginIDMemoryDump, map[string]string{
		"action":     "dump",
		"timeout_ms": "9999",
	}); err == nil || !strings.Contains(err.Error(), "10000") {
		t.Fatalf("expected timeout_ms < 10000 rejection, got %v", err)
	}
}

func TestShiroKeyArgSchemaAndNormalization(t *testing.T) {
	schema := pluginArgsSchemaFor(assets.PluginIDShiroKey)
	if len(schema) != 2 {
		t.Fatalf("java.shiro_key schema len = %d, want 2: %+v", len(schema), schema)
	}
	actionField := schema[0]
	if actionField.Key != "action" || actionField.Type != PluginArgTypeSelect || !actionField.Required || actionField.Default != "show" || len(actionField.Options) != 2 {
		t.Fatalf("unexpected shiro action field: %+v", actionField)
	}
	if actionField.Options[0].Value != "show" || actionField.Options[0].Label != "plugins.schema.shiro_action_show" ||
		actionField.Options[1].Value != "set" || actionField.Options[1].Label != "plugins.schema.shiro_action_set" {
		t.Fatalf("unexpected shiro action options: %+v", actionField.Options)
	}
	keyField := schema[1]
	if keyField.Key != "key" || keyField.Type != PluginArgTypeString || !keyField.Required ||
		keyField.Placeholder != "kPH+bIxk5D2deZiIxcaaaA==" ||
		len(keyField.VisibleWhen) != 1 || keyField.VisibleWhen[0].Key != "action" ||
		len(keyField.VisibleWhen[0].Equals) != 1 || keyField.VisibleWhen[0].Equals[0] != "set" {
		t.Fatalf("unexpected shiro key field: %+v", keyField)
	}

	showArgs, err := normalizePluginArgs(assets.PluginIDShiroKey, map[string]string{
		"key": "stale-key-should-be-omitted",
	})
	if err != nil {
		t.Fatalf("default show args rejected: %v", err)
	}
	if showArgs["action"] != "show" {
		t.Fatalf("expected default action=show, got %+v", showArgs)
	}
	if _, exists := showArgs["key"]; exists {
		t.Fatalf("hidden key must be stripped when action=show: %+v", showArgs)
	}

	setArgs, err := normalizePluginArgs(assets.PluginIDShiroKey, map[string]string{
		"action": "SET",
		"key":    "kPH+bIxk5D2deZiIxcaaaA==",
	})
	if err != nil {
		t.Fatalf("valid set args rejected: %v", err)
	}
	if setArgs["action"] != "set" || setArgs["key"] != "kPH+bIxk5D2deZiIxcaaaA==" {
		t.Fatalf("unexpected normalized set args: %+v", setArgs)
	}

	if _, err := normalizePluginArgs(assets.PluginIDShiroKey, map[string]string{
		"action": "set",
	}); err == nil || !strings.Contains(err.Error(), `argument "key" is required`) {
		t.Fatalf("expected missing key error for action=set, got %v", err)
	}

	if _, err := normalizePluginArgs(assets.PluginIDShiroKey, map[string]string{
		"action": "bogus",
	}); err == nil || !strings.Contains(err.Error(), "must be one of") {
		t.Fatalf("expected invalid action error, got %v", err)
	}
}

func TestDotNetConfigAuditArgSchemaAndNormalization(t *testing.T) {
	schema := pluginArgsSchemaFor(assets.PluginIDDotNetConfigAudit)
	if len(schema) != 5 {
		t.Fatalf("dotnet.config_audit schema len = %d, want 5: %+v", len(schema), schema)
	}
	if schema[0].Key != "action" || schema[0].Default != "audit" || len(schema[0].Options) != 7 {
		t.Fatalf("unexpected dotnet.config_audit action field: %+v", schema[0])
	}

	defaults, err := normalizePluginArgs(assets.PluginIDDotNetConfigAudit, map[string]string{})
	if err != nil {
		t.Fatalf("default dotnet.config_audit args rejected: %v", err)
	}
	if defaults["action"] != "audit" || defaults["include_cloud"] != "1" || defaults["timeout_ms"] != "10000" {
		t.Fatalf("unexpected defaults: %+v", defaults)
	}

	focused, err := normalizePluginArgs(assets.PluginIDDotNetConfigAudit, map[string]string{
		"action":        "ASPNETCORE_CONFIG",
		"app_path":      "/app",
		"config_path":   `C:\inetpub\wwwroot\web.config`,
		"include_cloud": "false",
		"timeout_ms":    "15000",
		"allowed_roots": `C:\inetpub\wwwroot`,
	})
	if err != nil {
		t.Fatalf("focused dotnet.config_audit args rejected: %v", err)
	}
	if focused["action"] != "aspnetcore_config" || focused["app_path"] != "/app" ||
		focused["config_path"] != `C:\inetpub\wwwroot\web.config` || focused["timeout_ms"] != "15000" ||
		focused["allowed_roots"] != `C:\inetpub\wwwroot` {
		t.Fatalf("unexpected focused normalized args: %+v", focused)
	}
	if _, exists := focused["include_cloud"]; exists {
		t.Fatalf("hidden include_cloud must be stripped when action != audit: %+v", focused)
	}

	auditFalse, err := normalizePluginArgs(assets.PluginIDDotNetConfigAudit, map[string]string{
		"action":        "audit",
		"include_cloud": "false",
	})
	if err != nil || auditFalse["include_cloud"] != "0" {
		t.Fatalf("include_cloud=false not canonicalized: %+v err=%v", auditFalse, err)
	}

	cases := []struct {
		name string
		args map[string]string
		want string
	}{
		{"invalid action", map[string]string{"action": "bogus"}, "must be one of"},
		{"invalid timeout below min", map[string]string{"timeout_ms": "500"}, "must be >= 1000"},
		{"invalid timeout above max", map[string]string{"timeout_ms": "31000"}, "must be <= 30000"},
		{"non-integer timeout", map[string]string{"timeout_ms": "1500.5"}, "must be an integer"},
		{"invalid boolean", map[string]string{"action": "audit", "include_cloud": "maybe"}, "must be a boolean"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := normalizePluginArgs(assets.PluginIDDotNetConfigAudit, tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("normalizePluginArgs error=%v, want substring %q", err, tc.want)
			}
		})
	}
}
