package app

import (
	"fmt"
	"maps"
	"math"
	"strconv"
	"strings"

	"noone/internal/assets"
)

const (
	PluginArgTypeString   = "string"
	PluginArgTypeTextarea = "textarea"
	PluginArgTypeSelect   = "select"
	PluginArgTypeNumber   = "number"
	PluginArgTypeBoolean  = "boolean"
)

// PluginArgOption is one selectable value in a plugin argument schema.
type PluginArgOption struct {
	Value string `json:"value"`
	// Label is an i18n key in the default UI. Clients may fall back to Value.
	Label string `json:"label,omitempty"`
}

// PluginArgVisibility makes a field conditional on another field's current value.
// All conditions must match. Equals and NotEquals are OR-ed within a condition.
type PluginArgVisibility struct {
	Key       string   `json:"key"`
	Equals    []string `json:"equals,omitempty"`
	NotEquals []string `json:"not_equals,omitempty"`
}

// PluginArgDefinition describes one typed plugin argument for schema-driven forms
// and control-plane validation. String arguments remain the wire format for plugin_exec;
// the schema supplies rendering, defaults, validation, and conditional display.
type PluginArgDefinition struct {
	Key         string                `json:"key"`
	Type        string                `json:"type"`
	Label       string                `json:"label"`
	Description string                `json:"description,omitempty"`
	Placeholder string                `json:"placeholder,omitempty"`
	Required    bool                  `json:"required,omitempty"`
	Default     string                `json:"default,omitempty"`
	Options     []PluginArgOption     `json:"options,omitempty"`
	Minimum     *float64              `json:"minimum,omitempty"`
	Maximum     *float64              `json:"maximum,omitempty"`
	Step        *float64              `json:"step,omitempty"`
	Integer     bool                  `json:"integer,omitempty"`
	VisibleWhen []PluginArgVisibility `json:"visible_when,omitempty"`
}

func pluginArgNumber(v float64) *float64 { return new(v) }

func archivePackArgsSchema() []PluginArgDefinition {
	return []PluginArgDefinition{
		{
			Key:         "action",
			Type:        PluginArgTypeSelect,
			Label:       "plugins.schema.archive_action",
			Description: "plugins.schema.archive_action_desc",
			Required:    true,
			Default:     "compress",
			Options: []PluginArgOption{
				{Value: "compress", Label: "plugins.schema.archive_action_compress"},
				{Value: "list", Label: "plugins.schema.archive_action_list"},
				{Value: "extract", Label: "plugins.schema.archive_action_extract"},
			},
		},
		{
			Key:         "paths",
			Type:        PluginArgTypeTextarea,
			Label:       "plugins.schema.archive_paths",
			Description: "plugins.schema.archive_paths_desc",
			Placeholder: "/tmp/a.txt\n/tmp/directory",
			Required:    true,
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"compress"}}},
		},
		{
			Key:         "output",
			Type:        PluginArgTypeString,
			Label:       "plugins.schema.archive_output",
			Description: "plugins.schema.archive_output_desc",
			Placeholder: "/tmp/archive.zip",
			Required:    true,
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"compress", "extract"}}},
		},
		{
			Key:         "level",
			Type:        PluginArgTypeNumber,
			Label:       "plugins.schema.archive_level",
			Description: "plugins.schema.archive_level_desc",
			Default:     "6",
			Minimum:     pluginArgNumber(0),
			Maximum:     pluginArgNumber(9),
			Step:        pluginArgNumber(1),
			Integer:     true,
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"compress"}}},
		},
		{
			Key:         "password",
			Type:        PluginArgTypeString,
			Label:       "plugins.schema.archive_password",
			Description: "plugins.schema.archive_password_desc",
			Placeholder: "plugins.schema.archive_password_placeholder",
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"compress", "extract"}}},
		},
		{
			Key:         "include_root",
			Type:        PluginArgTypeBoolean,
			Label:       "plugins.schema.archive_include_root",
			Default:     "1",
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"compress"}}},
		},
		{
			Key:         "overwrite",
			Type:        PluginArgTypeBoolean,
			Label:       "plugins.schema.archive_overwrite",
			Default:     "0",
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"compress", "extract"}}},
		},
		{
			Key:         "max_files",
			Type:        PluginArgTypeNumber,
			Label:       "plugins.schema.archive_max_files",
			Description: "plugins.schema.archive_max_files_desc",
			Default:     "200000",
			Minimum:     pluginArgNumber(1),
			Step:        pluginArgNumber(1),
			Integer:     true,
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"compress", "extract"}}},
		},
		{
			Key:         "archive",
			Type:        PluginArgTypeString,
			Label:       "plugins.schema.archive_archive",
			Description: "plugins.schema.archive_archive_desc",
			Placeholder: "/tmp/archive.zip",
			Required:    true,
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"list", "extract"}}},
		},
		{
			Key:         "filter",
			Type:        PluginArgTypeString,
			Label:       "plugins.schema.archive_filter",
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"list"}}},
		},
		{
			Key:         "page",
			Type:        PluginArgTypeNumber,
			Label:       "plugins.schema.archive_page",
			Default:     "1",
			Minimum:     pluginArgNumber(1),
			Step:        pluginArgNumber(1),
			Integer:     true,
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"list"}}},
		},
		{
			Key:         "page_size",
			Type:        PluginArgTypeNumber,
			Label:       "plugins.schema.archive_page_size",
			Default:     "200",
			Minimum:     pluginArgNumber(1),
			Maximum:     pluginArgNumber(1000),
			Step:        pluginArgNumber(1),
			Integer:     true,
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"list"}}},
		},
		{
			Key:         "max_total_bytes",
			Type:        PluginArgTypeNumber,
			Label:       "plugins.schema.archive_max_total_bytes",
			Default:     "536870912",
			Minimum:     pluginArgNumber(1),
			Step:        pluginArgNumber(1),
			Integer:     true,
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"extract"}}},
		},
	}
}

func httpDownloadArgsSchema() []PluginArgDefinition {
	return []PluginArgDefinition{
		{
			Key: "action", Type: PluginArgTypeSelect, Label: "plugins.schema.http_download_action",
			Description: "plugins.schema.http_download_action_desc", Required: true, Default: "start",
			Options: []PluginArgOption{
				{Value: "start", Label: "plugins.schema.http_download_action_start"},
				{Value: "probe", Label: "plugins.schema.http_download_action_probe"},
				{Value: "status", Label: "plugins.schema.http_download_action_status"},
				{Value: "cancel", Label: "plugins.schema.http_download_action_cancel"},
				{Value: "list", Label: "plugins.schema.http_download_action_list"},
			},
		},
		{
			Key: "task_id", Type: PluginArgTypeString, Label: "plugins.schema.http_download_task_id",
			Description: "plugins.schema.http_download_task_id_desc", Placeholder: "httpdl_...",
			Required:    false,
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"start", "status", "cancel"}}},
		},
		{
			Key: "url", Type: PluginArgTypeString, Label: "plugins.schema.http_download_url",
			Description: "plugins.schema.http_download_url_desc", Placeholder: "https://example.com/package.tar.gz",
			Required:    true,
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"start", "probe"}}},
		},
		{
			Key: "dest_path", Type: PluginArgTypeString, Label: "plugins.schema.http_download_dest_path",
			Description: "plugins.schema.http_download_dest_path_desc", Placeholder: "/tmp/package.tar.gz",
			Required:    true,
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"start", "status", "cancel"}}},
		},
		{
			Key: "overwrite", Type: PluginArgTypeBoolean, Label: "plugins.schema.http_download_overwrite",
			Description: "plugins.schema.http_download_overwrite_desc", Default: "0",
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"start"}}},
		},
		{
			Key: "create_parents", Type: PluginArgTypeBoolean, Label: "plugins.schema.http_download_create_parents",
			Description: "plugins.schema.http_download_create_parents_desc", Default: "0",
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"start"}}},
		},
		{
			Key: "headers", Type: PluginArgTypeTextarea, Label: "plugins.schema.http_download_headers",
			Description: "plugins.schema.http_download_headers_desc", Placeholder: "Authorization: Bearer token\nX-Custom: value",
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"start", "probe"}}},
		},
		{
			Key: "follow_redirects", Type: PluginArgTypeBoolean, Label: "plugins.schema.http_download_follow_redirects",
			Description: "plugins.schema.http_download_follow_redirects_desc", Default: "1",
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"start", "probe"}}},
		},
		{
			Key: "max_redirects", Type: PluginArgTypeNumber, Label: "plugins.schema.http_download_max_redirects",
			Description: "plugins.schema.http_download_max_redirects_desc", Default: "5",
			Minimum: pluginArgNumber(0), Maximum: pluginArgNumber(10), Step: pluginArgNumber(1), Integer: true,
			VisibleWhen: []PluginArgVisibility{
				{Key: "action", Equals: []string{"start", "probe"}},
				{Key: "follow_redirects", Equals: []string{"1", "true"}},
			},
		},
		{
			Key: "connect_timeout_ms", Type: PluginArgTypeNumber, Label: "plugins.schema.http_download_connect_timeout_ms",
			Description: "plugins.schema.http_download_connect_timeout_ms_desc", Default: "10000",
			Minimum: pluginArgNumber(500), Maximum: pluginArgNumber(30000), Step: pluginArgNumber(100), Integer: true,
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"start", "probe"}}},
		},
		{
			Key: "read_timeout_ms", Type: PluginArgTypeNumber, Label: "plugins.schema.http_download_read_timeout_ms",
			Description: "plugins.schema.http_download_read_timeout_ms_desc", Default: "30000",
			Minimum: pluginArgNumber(500), Maximum: pluginArgNumber(30000), Step: pluginArgNumber(100), Integer: true,
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"start", "probe"}}},
		},
		{
			Key: "verify_tls", Type: PluginArgTypeBoolean, Label: "plugins.schema.http_download_verify_tls",
			Description: "plugins.schema.http_download_verify_tls_desc", Default: "1",
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"start", "probe"}}},
		},
		{
			Key: "proxy_url", Type: PluginArgTypeString, Label: "plugins.schema.http_download_proxy_url",
			Description: "plugins.schema.http_download_proxy_url_desc", Placeholder: "http://10.0.0.2:8080",
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"start", "probe"}}},
		},
		{
			Key: "proxy_username", Type: PluginArgTypeString, Label: "plugins.schema.http_download_proxy_username",
			Description: "plugins.schema.http_download_proxy_username_desc",
			VisibleWhen: []PluginArgVisibility{
				{Key: "action", Equals: []string{"start", "probe"}},
				{Key: "proxy_url", NotEquals: []string{""}},
			},
		},
		{
			Key: "proxy_password", Type: PluginArgTypeString, Label: "plugins.schema.http_download_proxy_password",
			Description: "plugins.schema.http_download_proxy_password_desc",
			VisibleWhen: []PluginArgVisibility{
				{Key: "action", Equals: []string{"start", "probe"}},
				{Key: "proxy_url", NotEquals: []string{""}},
			},
		},
		{
			Key: "max_bytes", Type: PluginArgTypeNumber, Label: "plugins.schema.http_download_max_bytes",
			Description: "plugins.schema.http_download_max_bytes_desc", Default: "0",
			Minimum: pluginArgNumber(0), Maximum: pluginArgNumber(9007199254740991), Step: pluginArgNumber(1), Integer: true,
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"start"}}},
		},
		{
			Key: "expected_sha256", Type: PluginArgTypeString, Label: "plugins.schema.http_download_expected_sha256",
			Description: "plugins.schema.http_download_expected_sha256_desc", Placeholder: "64 hexadecimal characters",
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"start"}}},
		},
	}
}

func desktopScreenshotArgsSchema() []PluginArgDefinition {
	return []PluginArgDefinition{
		{
			Key:         "action",
			Type:        PluginArgTypeSelect,
			Label:       "plugins.schema.desktop_action",
			Description: "plugins.schema.desktop_action_desc",
			Required:    true,
			Default:     "probe",
			Options: []PluginArgOption{
				{Value: "probe", Label: "plugins.schema.desktop_action_probe"},
				{Value: "capture", Label: "plugins.schema.desktop_action_capture"},
			},
		},
		{
			Key:         "target",
			Type:        PluginArgTypeSelect,
			Label:       "plugins.schema.desktop_target",
			Description: "plugins.schema.desktop_target_desc",
			Default:     "primary",
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"capture"}}},
			Options: []PluginArgOption{
				{Value: "primary", Label: "plugins.schema.desktop_target_primary"},
				{Value: "all", Label: "plugins.schema.desktop_target_all"},
				{Value: "display", Label: "plugins.schema.desktop_target_display"},
			},
		},
		{
			Key:         "display_index",
			Type:        PluginArgTypeNumber,
			Label:       "plugins.schema.desktop_display_index",
			Description: "plugins.schema.desktop_display_index_desc",
			Default:     "0",
			Required:    true,
			Minimum:     pluginArgNumber(0),
			Maximum:     pluginArgNumber(32),
			Step:        pluginArgNumber(1),
			Integer:     true,
			VisibleWhen: []PluginArgVisibility{
				{Key: "action", Equals: []string{"capture"}},
				{Key: "target", Equals: []string{"display"}},
			},
		},
		{
			Key:         "output_path",
			Type:        PluginArgTypeString,
			Label:       "plugins.schema.desktop_output_path",
			Description: "plugins.schema.desktop_output_path_desc",
			Placeholder: "/tmp/desktop.png",
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"capture"}}},
		},
		{
			Key:         "overwrite",
			Type:        PluginArgTypeBoolean,
			Label:       "plugins.schema.desktop_overwrite",
			Default:     "0",
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"capture"}}},
		},
		{
			Key:         "inline",
			Type:        PluginArgTypeBoolean,
			Label:       "plugins.schema.desktop_inline",
			Description: "plugins.schema.desktop_inline_desc",
			Default:     "1",
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"capture"}}},
		},
		{
			Key:         "max_inline_bytes",
			Type:        PluginArgTypeNumber,
			Label:       "plugins.schema.desktop_max_inline_bytes",
			Description: "plugins.schema.desktop_max_inline_bytes_desc",
			Default:     "262144",
			Minimum:     pluginArgNumber(1024),
			Maximum:     pluginArgNumber(524288),
			Step:        pluginArgNumber(1),
			Integer:     true,
			VisibleWhen: []PluginArgVisibility{
				{Key: "action", Equals: []string{"capture"}},
				{Key: "inline", Equals: []string{"1"}},
			},
		},
	}
}

func memoryDumpArgsSchema() []PluginArgDefinition {
	return []PluginArgDefinition{
		{
			Key:         "action",
			Type:        PluginArgTypeSelect,
			Label:       "plugins.schema.memdump_action",
			Description: "plugins.schema.memdump_action_desc",
			Required:    true,
			Default:     "info",
			Options: []PluginArgOption{
				{Value: "info", Label: "plugins.schema.memdump_action_info"},
				{Value: "histogram", Label: "plugins.schema.memdump_action_histogram"},
				{Value: "dump", Label: "plugins.schema.memdump_action_dump"},
			},
		},
		{
			Key:         "top",
			Type:        PluginArgTypeNumber,
			Label:       "plugins.schema.memdump_top",
			Description: "plugins.schema.memdump_top_desc",
			Default:     "100",
			Minimum:     pluginArgNumber(1),
			Maximum:     pluginArgNumber(1000),
			Step:        pluginArgNumber(1),
			Integer:     true,
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"histogram"}}},
		},
		{
			Key:         "all_objects",
			Type:        PluginArgTypeBoolean,
			Label:       "plugins.schema.memdump_all_objects",
			Description: "plugins.schema.memdump_all_objects_desc",
			Default:     "1",
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"histogram"}}},
		},
		{
			Key:         "class_filter",
			Type:        PluginArgTypeString,
			Label:       "plugins.schema.memdump_class_filter",
			Description: "plugins.schema.memdump_class_filter_desc",
			Placeholder: "com.example.",
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"histogram"}}},
		},
		{
			Key:         "path",
			Type:        PluginArgTypeString,
			Label:       "plugins.schema.memdump_path",
			Description: "plugins.schema.memdump_path_desc",
			Placeholder: "/tmp/heap.hprof",
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"dump"}}},
		},
		{
			Key:         "live",
			Type:        PluginArgTypeBoolean,
			Label:       "plugins.schema.memdump_live",
			Description: "plugins.schema.memdump_live_desc",
			Default:     "1",
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"dump"}}},
		},
		{
			Key:         "overwrite",
			Type:        PluginArgTypeBoolean,
			Label:       "plugins.schema.memdump_overwrite",
			Description: "plugins.schema.memdump_overwrite_desc",
			Default:     "1",
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"dump"}}},
		},
		{
			Key:         "timeout_ms",
			Type:        PluginArgTypeNumber,
			Label:       "plugins.schema.memdump_timeout_ms",
			Description: "plugins.schema.memdump_timeout_ms_desc",
			Default:     "180000",
			Minimum:     pluginArgNumber(10000),
			Maximum:     pluginArgNumber(600000),
			Step:        pluginArgNumber(1000),
			Integer:     true,
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"dump"}}},
		},
	}
}

func shiroKeyArgsSchema() []PluginArgDefinition {
	return []PluginArgDefinition{
		{
			Key:         "action",
			Type:        PluginArgTypeSelect,
			Label:       "plugins.schema.shiro_action",
			Description: "plugins.schema.shiro_action_desc",
			Required:    true,
			Default:     "show",
			Options: []PluginArgOption{
				{Value: "show", Label: "plugins.schema.shiro_action_show"},
				{Value: "set", Label: "plugins.schema.shiro_action_set"},
			},
		},
		{
			Key:         "key",
			Type:        PluginArgTypeString,
			Label:       "plugins.schema.shiro_key",
			Description: "plugins.schema.shiro_key_desc",
			Placeholder: "kPH+bIxk5D2deZiIxcaaaA==",
			Required:    true,
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"set"}}},
		},
	}
}

func dotNetConfigAuditArgsSchema() []PluginArgDefinition {
	return []PluginArgDefinition{
		{
			Key:         "action",
			Type:        PluginArgTypeSelect,
			Label:       "plugins.schema.dotnet_config_action",
			Description: "plugins.schema.dotnet_config_action_desc",
			Required:    true,
			Default:     "audit",
			Options: []PluginArgOption{
				{Value: "audit", Label: "plugins.schema.dotnet_config_action_audit"},
				{Value: "aspnetcore_config", Label: "plugins.schema.dotnet_config_action_aspnetcore_config"},
				{Value: "protected_config", Label: "plugins.schema.dotnet_config_action_protected_config"},
				{Value: "machine_key", Label: "plugins.schema.dotnet_config_action_machine_key"},
				{Value: "data_protection", Label: "plugins.schema.dotnet_config_action_data_protection"},
				{Value: "iis_config", Label: "plugins.schema.dotnet_config_action_iis_config"},
				{Value: "cloud_k8s", Label: "plugins.schema.dotnet_config_action_cloud_k8s"},
			},
		},
		{
			Key:         "app_path",
			Type:        PluginArgTypeString,
			Label:       "plugins.schema.dotnet_config_app_path",
			Description: "plugins.schema.dotnet_config_app_path_desc",
			Placeholder: "/",
		},
		{
			Key:         "config_path",
			Type:        PluginArgTypeString,
			Label:       "plugins.schema.dotnet_config_path",
			Description: "plugins.schema.dotnet_config_path_desc",
			Placeholder: `C:\inetpub\wwwroot\web.config`,
		},
		{
			Key:         "include_cloud",
			Type:        PluginArgTypeBoolean,
			Label:       "plugins.schema.dotnet_config_include_cloud",
			Description: "plugins.schema.dotnet_config_include_cloud_desc",
			Default:     "1",
			VisibleWhen: []PluginArgVisibility{{Key: "action", Equals: []string{"audit"}}},
		},
		{
			Key:         "timeout_ms",
			Type:        PluginArgTypeNumber,
			Label:       "plugins.schema.dotnet_config_timeout_ms",
			Description: "plugins.schema.dotnet_config_timeout_ms_desc",
			Default:     "10000",
			Minimum:     pluginArgNumber(1000),
			Maximum:     pluginArgNumber(30000),
			Step:        pluginArgNumber(1000),
			Integer:     true,
		},
	}
}

// pluginArgsSchemaFor returns the declarative argument schema for built-in plugins
// that support schema-driven rendering. Plugins without an entry retain their
// bespoke form or the generic key/value custom-argument fallback.
func pluginArgsSchemaFor(pluginID string) []PluginArgDefinition {
	switch pluginID {
	case assets.PluginIDArchivePack:
		return archivePackArgsSchema()
	case assets.PluginIDHTTPDownload:
		return httpDownloadArgsSchema()
	case assets.PluginIDDesktopScreenshot:
		return desktopScreenshotArgsSchema()
	case assets.PluginIDMemoryDump:
		return memoryDumpArgsSchema()
	case assets.PluginIDShiroKey:
		return shiroKeyArgsSchema()
	case assets.PluginIDDotNetConfigAudit:
		return dotNetConfigAuditArgsSchema()
	default:
		return nil
	}
}

func pluginArgConditionMatches(values map[string]string, cond PluginArgVisibility) bool {
	actual := strings.TrimSpace(values[cond.Key])
	if len(cond.Equals) > 0 {
		matched := false
		for _, expected := range cond.Equals {
			if strings.EqualFold(actual, expected) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if len(cond.NotEquals) > 0 {
		for _, expected := range cond.NotEquals {
			if strings.EqualFold(actual, expected) {
				return false
			}
		}
	}
	return true
}

func pluginArgFieldVisible(field PluginArgDefinition, values map[string]string) bool {
	for _, cond := range field.VisibleWhen {
		if !pluginArgConditionMatches(values, cond) {
			return false
		}
	}
	return true
}

func pluginArgOptions(field PluginArgDefinition) map[string]string {
	out := make(map[string]string, len(field.Options))
	for _, opt := range field.Options {
		out[strings.ToLower(opt.Value)] = opt.Value
	}
	return out
}

// normalizePluginArgs applies schema defaults and validates field types,
// required fields, ranges, and select options before any target RPC is made.
// A plugin without a schema is left untouched for backwards compatibility.
func normalizePluginArgs(pluginID string, args map[string]string) (map[string]string, error) {
	schema := pluginArgsSchemaFor(pluginID)
	if len(schema) == 0 {
		return args, nil
	}
	normalized := make(map[string]string, len(args)+len(schema))
	maps.Copy(normalized, args)
	for _, field := range schema {
		if len(field.VisibleWhen) > 0 {
			continue
		}
		if strings.TrimSpace(normalized[field.Key]) == "" && field.Default != "" {
			normalized[field.Key] = field.Default
		}
	}
	for _, field := range schema {
		if !pluginArgFieldVisible(field, normalized) {
			delete(normalized, field.Key)
			continue
		}
		value := strings.TrimSpace(normalized[field.Key])
		if value == "" && field.Default != "" {
			value = field.Default
			normalized[field.Key] = value
		}
		if value == "" {
			if field.Required {
				return nil, fmt.Errorf("%w: plugin argument %q is required", ErrInvalidInput, field.Key)
			}
			delete(normalized, field.Key)
			continue
		}
		switch field.Type {
		case PluginArgTypeSelect:
			options := pluginArgOptions(field)
			canonical, ok := options[strings.ToLower(value)]
			if !ok {
				return nil, fmt.Errorf("%w: plugin argument %q must be one of %s", ErrInvalidInput, field.Key, strings.Join(optionValues(field), ", "))
			}
			normalized[field.Key] = canonical
		case PluginArgTypeBoolean:
			switch strings.ToLower(value) {
			case "1", "true":
				normalized[field.Key] = "1"
			case "0", "false":
				normalized[field.Key] = "0"
			default:
				return nil, fmt.Errorf("%w: plugin argument %q must be a boolean (1/0 or true/false)", ErrInvalidInput, field.Key)
			}
		case PluginArgTypeNumber:
			number, err := strconv.ParseFloat(value, 64)
			if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
				return nil, fmt.Errorf("%w: plugin argument %q must be a number", ErrInvalidInput, field.Key)
			}
			if field.Integer && math.Trunc(number) != number {
				return nil, fmt.Errorf("%w: plugin argument %q must be an integer", ErrInvalidInput, field.Key)
			}
			if field.Minimum != nil && number < *field.Minimum {
				return nil, fmt.Errorf("%w: plugin argument %q must be >= %v", ErrInvalidInput, field.Key, *field.Minimum)
			}
			if field.Maximum != nil && number > *field.Maximum {
				return nil, fmt.Errorf("%w: plugin argument %q must be <= %v", ErrInvalidInput, field.Key, *field.Maximum)
			}
			normalized[field.Key] = value
		case PluginArgTypeString, PluginArgTypeTextarea:
			if pluginID == assets.PluginIDArchivePack && field.Key == "password" && len(value) > 1024 {
				return nil, fmt.Errorf("%w: password must not exceed 1024 UTF-8 bytes", ErrInvalidInput)
			}
			normalized[field.Key] = value
		}
	}
	return normalized, nil
}

func optionValues(field PluginArgDefinition) []string {
	out := make([]string, 0, len(field.Options))
	for _, opt := range field.Options {
		out = append(out, opt.Value)
	}
	return out
}
