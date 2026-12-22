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

// pluginArgsSchemaFor returns the declarative argument schema for built-in plugins
// that support schema-driven rendering. Plugins without an entry retain their
// bespoke form or the generic key/value custom-argument fallback.
func pluginArgsSchemaFor(pluginID string) []PluginArgDefinition {
	switch pluginID {
	case assets.PluginIDArchivePack:
		return archivePackArgsSchema()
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
