package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"noone/internal/javaexec"
	"noone/internal/store"
)

type JavaScriptedPluginArg struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Type        string   `json:"type"`
	Required    bool     `json:"required,omitempty"`
	Default     string   `json:"default,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
	Description string   `json:"description,omitempty"`
	Options     []string `json:"options,omitempty"`
}

func (a *JavaScriptedPluginArg) UnmarshalJSON(data []byte) error {
	var raw struct {
		Key         string          `json:"key"`
		Name        string          `json:"name"`
		Label       string          `json:"label"`
		Type        string          `json:"type"`
		Required    bool            `json:"required,omitempty"`
		Default     json.RawMessage `json:"default,omitempty"`
		Placeholder string          `json:"placeholder,omitempty"`
		Description string          `json:"description,omitempty"`
		Options     json.RawMessage `json:"options,omitempty"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	a.Key = strings.TrimSpace(raw.Key)
	if a.Key == "" {
		a.Key = strings.TrimSpace(raw.Name)
	}
	a.Label = strings.TrimSpace(raw.Label)
	a.Type = strings.ToLower(strings.TrimSpace(raw.Type))
	a.Required = raw.Required
	a.Placeholder = strings.TrimSpace(raw.Placeholder)
	a.Description = strings.TrimSpace(raw.Description)
	if len(raw.Default) > 0 && string(raw.Default) != "null" {
		var s string
		if err := json.Unmarshal(raw.Default, &s); err == nil {
			a.Default = s
		} else {
			a.Default = strings.TrimSpace(string(raw.Default))
		}
	}
	a.Options = nil
	if len(raw.Options) > 0 && string(raw.Options) != "null" {
		var strOpts []string
		if err := json.Unmarshal(raw.Options, &strOpts); err == nil {
			for _, opt := range strOpts {
				trimmed := strings.TrimSpace(opt)
				if trimmed != "" {
					a.Options = append(a.Options, trimmed)
				}
			}
		} else {
			var objOpts []struct {
				Value string `json:"value"`
				Label string `json:"label"`
			}
			if err := json.Unmarshal(raw.Options, &objOpts); err != nil {
				return fmt.Errorf("invalid options for argument %q: %w", a.Key, err)
			}
			for _, opt := range objOpts {
				val := strings.TrimSpace(opt.Value)
				if val == "" {
					val = strings.TrimSpace(opt.Label)
				}
				if val != "" {
					a.Options = append(a.Options, val)
				}
			}
		}
	}
	return nil
}

type JavaScriptedPlugin struct {
	ID            string                  `json:"id"`
	Name          string                  `json:"name"`
	Description   string                  `json:"description"`
	Source        string                  `json:"source"`
	Method        string                  `json:"method,omitempty"`
	ParentSpec    javaexec.ParentSpec     `json:"parent_spec"`
	TargetRelease int                     `json:"target_release,omitempty"`
	ArgsSchema    []JavaScriptedPluginArg `json:"args_schema"`
	CreatedAt     string                  `json:"created_at"`
	UpdatedAt     string                  `json:"updated_at"`
}

type JavaScriptedPluginInput struct {
	ID            string                  `json:"id,omitempty"`
	Name          string                  `json:"name"`
	Description   string                  `json:"description,omitempty"`
	Source        string                  `json:"source"`
	Method        string                  `json:"method,omitempty"`
	ParentSpec    *javaexec.ParentSpec    `json:"parent_spec,omitempty"`
	TargetRelease int                     `json:"target_release,omitempty"`
	ArgsSchema    []JavaScriptedPluginArg `json:"args_schema,omitempty"`
	CreatedAt     string                  `json:"created_at,omitempty"`
}

type JavaScriptedPluginImportInput struct {
	Plugins []JavaScriptedPluginInput `json:"plugins"`
}

type JavaScriptedPluginImportResult struct {
	Imported int                  `json:"imported"`
	Existing int                  `json:"existing"`
	Skipped  int                  `json:"skipped"`
	Plugins  []JavaScriptedPlugin `json:"plugins"`
}

type JavaScriptedPluginRunInput struct {
	Params        map[string]string    `json:"params,omitempty"`
	Args          []string             `json:"args,omitempty"`
	Method        string               `json:"method,omitempty"`
	Parent        *javaexec.ParentSpec `json:"parent,omitempty"`
	TargetRelease int                  `json:"target_release,omitempty"`
	ObjectHandle  string               `json:"object_handle,omitempty"`
	TimeoutMS     uint32               `json:"timeout_ms,omitempty"`
}

func normalizeJavaScriptedPluginInput(in JavaScriptedPluginInput, existingID string) (store.JavaScriptedPluginRecord, JavaScriptedPlugin, error) {
	id := strings.TrimSpace(existingID)
	if id == "" {
		id = strings.TrimSpace(in.ID)
	}
	if id == "" {
		id = "sp_" + randomHex(6)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return store.JavaScriptedPluginRecord{}, JavaScriptedPlugin{}, &javaexec.Error{Code: "invalid_input", Message: "name is required"}
	}
	if len(name) > 120 {
		return store.JavaScriptedPluginRecord{}, JavaScriptedPlugin{}, &javaexec.Error{Code: "invalid_input", Message: "name exceeds 120 characters"}
	}
	source := strings.TrimSpace(in.Source)
	if source == "" {
		return store.JavaScriptedPluginRecord{}, JavaScriptedPlugin{}, &javaexec.Error{Code: "invalid_input", Message: "source is required"}
	}
	parentSpec, err := javaexec.NormalizeParentSpec(in.ParentSpec)
	if err != nil {
		return store.JavaScriptedPluginRecord{}, JavaScriptedPlugin{}, err
	}
	if in.TargetRelease != 0 {
		switch in.TargetRelease {
		case 5, 6, 7, 8, 11, 17, 21:
		default:
			return store.JavaScriptedPluginRecord{}, JavaScriptedPlugin{}, &javaexec.Error{
				Code:    "invalid_input",
				Message: fmt.Sprintf("unsupported target_release %d (expected 0, 5, 6, 7, 8, 11, 17, or 21)", in.TargetRelease),
			}
		}
	}
	argsSchema := make([]JavaScriptedPluginArg, 0, len(in.ArgsSchema))
	seenArg := make(map[string]bool, len(in.ArgsSchema))
	for _, rawArg := range in.ArgsSchema {
		argKey := strings.TrimSpace(rawArg.Key)
		if argKey == "" {
			continue
		}
		if seenArg[argKey] {
			return store.JavaScriptedPluginRecord{}, JavaScriptedPlugin{}, &javaexec.Error{
				Code:    "invalid_input",
				Message: fmt.Sprintf("duplicate argument name %q in args_schema", argKey),
			}
		}
		seenArg[argKey] = true
		argType := strings.ToLower(strings.TrimSpace(rawArg.Type))
		if argType == "" {
			argType = "string"
		}
		switch argType {
		case "string", "textarea", "number", "boolean", "select":
		default:
			return store.JavaScriptedPluginRecord{}, JavaScriptedPlugin{}, &javaexec.Error{
				Code:    "invalid_input",
				Message: fmt.Sprintf("unsupported argument type %q for %q", argType, argKey),
			}
		}
		label := strings.TrimSpace(rawArg.Label)
		if label == "" {
			label = argKey
		}
		opts := make([]string, 0, len(rawArg.Options))
		for _, opt := range rawArg.Options {
			trimmed := strings.TrimSpace(opt)
			if trimmed != "" {
				opts = append(opts, trimmed)
			}
		}
		argsSchema = append(argsSchema, JavaScriptedPluginArg{
			Key:         argKey,
			Label:       label,
			Type:        argType,
			Required:    rawArg.Required,
			Default:     rawArg.Default,
			Placeholder: strings.TrimSpace(rawArg.Placeholder),
			Description: strings.TrimSpace(rawArg.Description),
			Options:     opts,
		})
	}

	parentJSON, err := json.Marshal(parentSpec)
	if err != nil {
		return store.JavaScriptedPluginRecord{}, JavaScriptedPlugin{}, err
	}
	schemaJSON, err := json.Marshal(argsSchema)
	if err != nil {
		return store.JavaScriptedPluginRecord{}, JavaScriptedPlugin{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	createdAt := strings.TrimSpace(in.CreatedAt)
	if createdAt == "" {
		createdAt = now
	}
	rec := store.JavaScriptedPluginRecord{
		ID:             id,
		Name:           name,
		Description:    strings.TrimSpace(in.Description),
		Source:         in.Source,
		Method:         strings.TrimSpace(in.Method),
		ParentSpecJSON: string(parentJSON),
		TargetRelease:  in.TargetRelease,
		ArgsSchemaJSON: string(schemaJSON),
		CreatedAt:      createdAt,
		UpdatedAt:      now,
	}
	item := JavaScriptedPlugin{
		ID:            rec.ID,
		Name:          rec.Name,
		Description:   rec.Description,
		Source:        rec.Source,
		Method:        rec.Method,
		ParentSpec:    parentSpec,
		TargetRelease: rec.TargetRelease,
		ArgsSchema:    argsSchema,
		CreatedAt:     rec.CreatedAt,
		UpdatedAt:     rec.UpdatedAt,
	}
	return rec, item, nil
}

func decodeJavaScriptedPluginRecord(rec store.JavaScriptedPluginRecord) JavaScriptedPlugin {
	var parentSpec javaexec.ParentSpec
	if err := json.Unmarshal([]byte(rec.ParentSpecJSON), &parentSpec); err != nil || strings.TrimSpace(parentSpec.Kind) == "" {
		parentSpec = javaexec.ParentSpec{Kind: "tccl"}
	}
	var schema []JavaScriptedPluginArg
	if err := json.Unmarshal([]byte(rec.ArgsSchemaJSON), &schema); err != nil || schema == nil {
		schema = []JavaScriptedPluginArg{}
	}
	return JavaScriptedPlugin{
		ID:            rec.ID,
		Name:          rec.Name,
		Description:   rec.Description,
		Source:        rec.Source,
		Method:        rec.Method,
		ParentSpec:    parentSpec,
		TargetRelease: rec.TargetRelease,
		ArgsSchema:    schema,
		CreatedAt:     rec.CreatedAt,
		UpdatedAt:     rec.UpdatedAt,
	}
}

func validateJavaScriptedPluginParams(schema []JavaScriptedPluginArg, raw map[string]string) (map[string]string, error) {
	resolved := make(map[string]string, len(raw)+len(schema))
	for k, v := range raw {
		if strings.TrimSpace(k) != "" {
			resolved[k] = v
		}
	}
	for _, arg := range schema {
		val, ok := resolved[arg.Key]
		if (!ok || strings.TrimSpace(val) == "") && arg.Default != "" {
			val = arg.Default
			ok = true
			resolved[arg.Key] = val
		}
		if !ok || strings.TrimSpace(val) == "" {
			if arg.Required {
				return nil, &javaexec.Error{
					Code:    "invalid_input",
					Message: fmt.Sprintf("required parameter %q is missing", arg.Key),
				}
			}
			continue
		}
		switch arg.Type {
		case "number":
			if _, err := strconv.ParseFloat(strings.TrimSpace(val), 64); err != nil {
				return nil, &javaexec.Error{
					Code:    "invalid_input",
					Message: fmt.Sprintf("parameter %q must be a valid number", arg.Key),
				}
			}
		case "boolean":
			lower := strings.ToLower(strings.TrimSpace(val))
			if lower != "true" && lower != "false" && lower != "1" && lower != "0" {
				return nil, &javaexec.Error{
					Code:    "invalid_input",
					Message: fmt.Sprintf("parameter %q must be true or false", arg.Key),
				}
			}
			if lower == "1" {
				resolved[arg.Key] = "true"
			} else if lower == "0" {
				resolved[arg.Key] = "false"
			} else {
				resolved[arg.Key] = lower
			}
		case "select":
			if len(arg.Options) > 0 {
				matched := false
				for _, opt := range arg.Options {
					if opt == val {
						matched = true
						break
					}
				}
				if !matched {
					return nil, &javaexec.Error{
						Code:    "invalid_input",
						Message: fmt.Sprintf("parameter %q value %q is not in allowed options", arg.Key, val),
					}
				}
			}
		}
	}
	return resolved, nil
}

func (s *Service) ListJavaScriptedPlugins(ctx context.Context, query string) ([]JavaScriptedPlugin, error) {
	records, err := s.store.ListJavaScriptedPlugins(ctx)
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]JavaScriptedPlugin, 0, len(records))
	for _, rec := range records {
		item := decodeJavaScriptedPluginRecord(rec)
		if q != "" {
			if !strings.Contains(strings.ToLower(item.ID), q) &&
				!strings.Contains(strings.ToLower(item.Name), q) &&
				!strings.Contains(strings.ToLower(item.Description), q) {
				continue
			}
		}
		out = append(out, item)
	}
	return out, nil
}

func (s *Service) GetJavaScriptedPlugin(ctx context.Context, id string) (*JavaScriptedPlugin, error) {
	rec, err := s.store.GetJavaScriptedPlugin(ctx, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	item := decodeJavaScriptedPluginRecord(*rec)
	return &item, nil
}

func (s *Service) CreateJavaScriptedPlugin(ctx context.Context, actor Actor, in JavaScriptedPluginInput) (*JavaScriptedPlugin, error) {
	rec, item, err := normalizeJavaScriptedPluginInput(in, "")
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "java.script_plugin.create", "", in.Name, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Create Java scripted plugin rejected",
			Params:  map[string]any{"name": in.Name},
			Result:  errorResultDetails(err),
		})
		return nil, err
	}
	if err := s.store.CreateJavaScriptedPlugin(ctx, rec); err != nil {
		s.logActivityWithDetails(ctx, actor, "java.script_plugin.create", "", rec.ID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Create Java scripted plugin failed",
			Params:  map[string]any{"id": rec.ID, "name": rec.Name},
			Result:  errorResultDetails(err),
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "java.script_plugin.create", "", rec.ID, "allow", "ok", &store.ActivityDetails{
		Summary: "Created Java scripted plugin " + rec.Name,
		Params:  map[string]any{"id": rec.ID, "name": rec.Name, "target_release": rec.TargetRelease},
	})
	return &item, nil
}

func (s *Service) UpdateJavaScriptedPlugin(ctx context.Context, actor Actor, id string, in JavaScriptedPluginInput) (*JavaScriptedPlugin, error) {
	pluginID := strings.TrimSpace(id)
	if pluginID == "" {
		return nil, &javaexec.Error{Code: "invalid_input", Message: "plugin id is required"}
	}
	existing, err := s.store.GetJavaScriptedPlugin(ctx, pluginID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "java.script_plugin.update", "", pluginID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Update Java scripted plugin failed",
			Params:  map[string]any{"id": pluginID},
			Result:  errorResultDetails(err),
		})
		return nil, err
	}
	in.CreatedAt = existing.CreatedAt
	rec, item, err := normalizeJavaScriptedPluginInput(in, pluginID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "java.script_plugin.update", "", pluginID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Update Java scripted plugin rejected",
			Params:  map[string]any{"id": pluginID, "name": in.Name},
			Result:  errorResultDetails(err),
		})
		return nil, err
	}
	if err := s.store.UpdateJavaScriptedPlugin(ctx, rec); err != nil {
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "java.script_plugin.update", "", pluginID, "allow", "ok", &store.ActivityDetails{
		Summary: "Updated Java scripted plugin " + rec.Name,
		Params:  map[string]any{"id": pluginID, "name": rec.Name, "target_release": rec.TargetRelease},
	})
	return &item, nil
}

func (s *Service) ImportJavaScriptedPlugins(ctx context.Context, actor Actor, plugins []JavaScriptedPluginInput) (*JavaScriptedPluginImportResult, error) {
	records := make([]store.JavaScriptedPluginRecord, 0, len(plugins))
	skipped := 0
	for _, raw := range plugins {
		if strings.TrimSpace(raw.Source) == "" {
			skipped++
			continue
		}
		if strings.TrimSpace(raw.Name) == "" {
			raw.Name = firstNonEmpty(strings.TrimSpace(raw.ID), "Imported Script Plugin")
		}
		rec, _, err := normalizeJavaScriptedPluginInput(raw, raw.ID)
		if err != nil {
			skipped++
			continue
		}
		records = append(records, rec)
	}
	imported, existing, err := s.store.ImportJavaScriptedPlugins(ctx, records)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "java.script_plugin.import", "", "", "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Import Java scripted plugins failed",
			Result:  errorResultDetails(err),
		})
		return nil, err
	}
	list, err := s.ListJavaScriptedPlugins(ctx, "")
	if err != nil {
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "java.script_plugin.import", "", "", "allow", "ok", &store.ActivityDetails{
		Summary: fmt.Sprintf("Imported %d Java scripted plugin(s)", imported),
		Result: map[string]any{
			"imported": imported,
			"existing": existing,
			"skipped":  skipped,
		},
	})
	return &JavaScriptedPluginImportResult{
		Imported: imported,
		Existing: existing,
		Skipped:  skipped,
		Plugins:  list,
	}, nil
}

func (s *Service) DeleteJavaScriptedPlugin(ctx context.Context, actor Actor, id string) error {
	pluginID := strings.TrimSpace(id)
	if pluginID == "" {
		return &javaexec.Error{Code: "invalid_input", Message: "plugin id is required"}
	}
	err := s.store.DeleteJavaScriptedPlugin(ctx, pluginID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "java.script_plugin.delete", "", pluginID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Delete Java scripted plugin failed",
			Params:  map[string]any{"id": pluginID},
			Result:  errorResultDetails(err),
		})
		return err
	}
	s.logActivityWithDetails(ctx, actor, "java.script_plugin.delete", "", pluginID, "allow", "ok", &store.ActivityDetails{
		Summary: "Deleted Java scripted plugin " + pluginID,
		Params:  map[string]any{"id": pluginID},
	})
	return nil
}

func (s *Service) RunJavaScriptedPlugin(ctx context.Context, actor Actor, siteID, pluginID string, in JavaScriptedPluginRunInput) (*JavaExecEnvelope, error) {
	actName := "java.code_exec.script_plugin.run"
	if actor.Type == "mcp" {
		actName = "mcp.run_java_script_plugin"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecManage, nil)
	cleanID := strings.TrimSpace(pluginID)
	if _, err := s.requireJavaSite(ctx, siteID); err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, cleanID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java scripted plugin execution rejected",
			Params:    map[string]any{"plugin_id": cleanID},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	plugin, err := s.GetJavaScriptedPlugin(ctx, cleanID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			err = &javaexec.Error{Code: "not_found", Message: "scripted plugin not found: " + cleanID}
		}
		s.logActivityWithDetails(ctx, actor, actName, siteID, cleanID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java scripted plugin lookup failed",
			Params:    map[string]any{"plugin_id": cleanID},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	params, err := validateJavaScriptedPluginParams(plugin.ArgsSchema, in.Params)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, plugin.ID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java scripted plugin parameter validation failed",
			Params:    map[string]any{"plugin_id": plugin.ID, "params": in.Params},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	parent := in.Parent
	if parent == nil {
		savedParent := plugin.ParentSpec
		parent = &savedParent
	}
	targetRelease := in.TargetRelease
	if targetRelease <= 0 {
		targetRelease = plugin.TargetRelease
	}
	method := strings.TrimSpace(in.Method)
	if method == "" {
		method = plugin.Method
	}
	env, err := s.RunJavaSnippet(ctx, actor, siteID, JavaSnippetRunInput{
		Template:      "auto",
		Source:        plugin.Source,
		Method:        method,
		Args:          in.Args,
		Params:        params,
		Parent:        parent,
		TargetRelease: targetRelease,
		ObjectHandle:  strings.TrimSpace(in.ObjectHandle),
		TimeoutMS:     in.TimeoutMS,
	})
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, plugin.ID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java scripted plugin execution failed: " + plugin.Name,
			Params:    map[string]any{"plugin_id": plugin.ID, "params": params, "parent": parent},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, actName, siteID, plugin.ID, "allow", firstNonEmpty(env.ErrorCode, "ok"), &store.ActivityDetails{
		Summary:   "Ran Java scripted plugin " + plugin.Name,
		Params:    map[string]any{"plugin_id": plugin.ID, "params": params, "parent": parent, "target_release": targetRelease},
		AuthScope: authScope,
		Result: map[string]any{
			"status":      env.Status,
			"error_code":  env.ErrorCode,
			"duration_ms": env.DurationMS,
		},
		HighRisk: true,
	})
	return env, nil
}
