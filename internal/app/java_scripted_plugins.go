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
	Plugins   []JavaScriptedPluginInput `json:"plugins"`
	Overwrite bool                      `json:"overwrite,omitempty"`
}

type JavaScriptedPluginImportResult struct {
	Imported int                  `json:"imported"`
	Updated  int                  `json:"updated"`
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
	return s.ImportJavaScriptedPluginsWithOptions(ctx, actor, JavaScriptedPluginImportInput{
		Plugins: plugins,
	})
}

func (s *Service) ImportJavaScriptedPluginsWithOptions(ctx context.Context, actor Actor, in JavaScriptedPluginImportInput) (*JavaScriptedPluginImportResult, error) {
	records := make([]store.JavaScriptedPluginRecord, 0, len(in.Plugins))
	skipped := 0
	for _, raw := range in.Plugins {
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
	imported, updated, existing, err := s.store.ImportJavaScriptedPluginsOpt(ctx, records, in.Overwrite)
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
		Summary: fmt.Sprintf("Imported %d, updated %d Java scripted plugin(s)", imported, updated),
		Params: map[string]any{
			"overwrite": in.Overwrite,
		},
		Result: map[string]any{
			"imported": imported,
			"updated":  updated,
			"existing": existing,
			"skipped":  skipped,
		},
	})
	return &JavaScriptedPluginImportResult{
		Imported: imported,
		Updated:  updated,
		Existing: existing,
		Skipped:  skipped,
		Plugins:  list,
	}, nil
}

const (
	builtinJavaScriptedPluginsSeedKeyV1 = "java_scripted_plugins.builtins_v1"
	builtinJavaScriptedPluginsSeedKey   = "java_scripted_plugins.builtins_v2"
	builtinJavaScriptedPluginStamp      = "2026-01-01T00:00:00Z"
)

func builtinJavaScriptedPlugins() []JavaScriptedPluginInput {
	tccl := &javaexec.ParentSpec{Kind: "tccl"}
	return []JavaScriptedPluginInput{
		{
			ID:          "recipe_code_source_locator",
			Name:        "CodeSource Locator",
			Description: "Locate class CodeSource, resource URL, and ClassLoader chain.",
			ParentSpec:  tccl,
			ArgsSchema: []JavaScriptedPluginArg{
				{
					Key:     "class_name",
					Label:   "Class Name",
					Type:    "string",
					Default: "javax.servlet.http.HttpServlet",
				},
			},
			CreatedAt: builtinJavaScriptedPluginStamp,
			Source: `import java.net.URL;
import java.security.CodeSource;
import java.security.ProtectionDomain;

String target = params.get("class_name");
if (target == null || target.trim().length() == 0) {
    target = "javax.servlet.http.HttpServlet";
}
target = target.trim();
ClassLoader tccl = Thread.currentThread().getContextClassLoader();
Class<?> cls = null;
String resolvedBy = "TCCL";
try {
    cls = Class.forName(target, false, tccl);
} catch (Throwable t1) {
    try {
        cls = Class.forName(target, false, ClassLoader.getSystemClassLoader());
        resolvedBy = "SystemClassLoader";
    } catch (Throwable t2) {
        return "Class not found: " + target + " (" + t1.getClass().getName() + ": " + t1.getMessage() + ")";
    }
}

StringBuilder sb = new StringBuilder();
sb.append("Class: ").append(cls.getName()).append("\n");
sb.append("ResolvedVia: ").append(resolvedBy).append("\n");
ClassLoader cl = cls.getClassLoader();
sb.append("ClassLoader: ").append(cl == null ? "<Bootstrap>" : cl.getClass().getName() + "@" + Integer.toHexString(System.identityHashCode(cl))).append("\n");
ProtectionDomain pd = cls.getProtectionDomain();
CodeSource cs = pd != null ? pd.getCodeSource() : null;
sb.append("CodeSource: ").append(cs != null && cs.getLocation() != null ? cs.getLocation().toString() : "<none>").append("\n");
String resPath = target.replace('.', '/') + ".class";
URL resUrl = (cl != null ? cl : ClassLoader.getSystemClassLoader()).getResource(resPath);
sb.append("ResourceURL: ").append(resUrl != null ? resUrl.toString() : "<unavailable>").append("\n");
sb.append("LoaderChain:\n");
ClassLoader cur = cl;
int depth = 0;
while (cur != null && depth < 16) {
    sb.append("  [").append(depth++).append("] ").append(cur.getClass().getName())
      .append("@").append(Integer.toHexString(System.identityHashCode(cur))).append("\n");
    cur = cur.getParent();
}
sb.append("  [").append(depth).append("] <Bootstrap>\n");
System.out.print(sb.toString());
return sb.toString();`,
		},
		{
			ID:          "recipe_agent_detector",
			Name:        "Agent & Instrumentation Detector",
			Description: "Detect JVM -javaagent flags, RASP/APM markers, and security properties.",
			ParentSpec:  tccl,
			ArgsSchema:  []JavaScriptedPluginArg{},
			CreatedAt:   builtinJavaScriptedPluginStamp,
			Source: `import java.lang.management.ManagementFactory;
import java.util.List;
import java.util.Map;
import java.util.Properties;

StringBuilder sb = new StringBuilder();
List<String> inputArgs = ManagementFactory.getRuntimeMXBean().getInputArguments();
sb.append("=== JVM Agent & Instrumentation Flags ===\n");
int agentFlagCount = 0;
for (int i = 0; i < inputArgs.size(); i++) {
    String arg = inputArgs.get(i);
    String lower = arg.toLowerCase();
    if (lower.startsWith("-javaagent:") || lower.startsWith("-agentlib:")
            || lower.startsWith("-agentpath:") || lower.startsWith("-xbootclasspath")
            || lower.contains("rasp") || lower.contains("iast") || lower.contains("arthas")) {
        sb.append("  ").append(arg).append("\n");
        agentFlagCount++;
    }
}
if (agentFlagCount == 0) {
    sb.append("  (none detected in RuntimeMXBean inputArguments)\n");
}

String[] markers = new String[] {
    "com/baidu/openrasp/Agent.class",
    "com/jrasp/agent/Agent.class",
    "io/dongtai/iast/agent/Agent.class",
    "com/taobao/arthas/core/Arthas.class",
    "org/apache/skywalking/apm/agent/SkyWalkingAgent.class",
    "com/navercorp/pinpoint/bootstrap/PinpointBootStrap.class",
    "datadog/trace/bootstrap/Agent.class",
    "com/newrelic/bootstrap/BootstrapAgent.class",
    "net/bytebuddy/agent/ByteBuddyAgent.class",
    "com/contrastsecurity/agent/ContrastAgent.class"
};
sb.append("\n=== Known RASP / APM / Agent Resource Probes ===\n");
ClassLoader cl = Thread.currentThread().getContextClassLoader();
if (cl == null) cl = ClassLoader.getSystemClassLoader();
int hits = 0;
for (int i = 0; i < markers.length; i++) {
    java.net.URL u = cl.getResource(markers[i]);
    if (u == null) {
        u = ClassLoader.getSystemResource(markers[i]);
    }
    if (u != null) {
        sb.append("  [FOUND] ").append(markers[i]).append(" -> ").append(u.toString()).append("\n");
        hits++;
    }
}
if (hits == 0) {
    sb.append("  (no known agent marker resources matched on classpath)\n");
}

sb.append("\n=== Security / Agent System Properties ===\n");
Properties props = System.getProperties();
for (Map.Entry<Object, Object> entry : props.entrySet()) {
    String k = String.valueOf(entry.getKey());
    String kl = k.toLowerCase();
    if (kl.contains("agent") || kl.contains("rasp") || kl.contains("iast")
            || kl.contains("security.manager") || kl.contains("attach")) {
        sb.append("  ").append(k).append(" = ").append(String.valueOf(entry.getValue())).append("\n");
    }
}
System.out.print(sb.toString());
return sb.toString();`,
		},
		{
			ID:          "recipe_jdbc_datasource_enum",
			Name:        "Live JDBC DataSource Enumerator",
			Description: "Enumerate registered JDBC drivers, JNDI DataSources, and datasource properties.",
			ParentSpec:  tccl,
			ArgsSchema:  []JavaScriptedPluginArg{},
			CreatedAt:   builtinJavaScriptedPluginStamp,
			Source: `import java.sql.Driver;
import java.sql.DriverManager;
import java.util.Enumeration;
import java.util.Map;
import java.util.Properties;

StringBuilder sb = new StringBuilder();
sb.append("=== Registered JDBC Drivers ===\n");
Enumeration<Driver> drivers = DriverManager.getDrivers();
int drvCount = 0;
while (drivers.hasMoreElements()) {
    Driver d = drivers.nextElement();
    drvCount++;
    sb.append("  [").append(drvCount).append("] ").append(d.getClass().getName())
      .append(" v").append(d.getMajorVersion()).append(".").append(d.getMinorVersion())
      .append(" (loader=").append(d.getClass().getClassLoader()).append(")\n");
}
if (drvCount == 0) {
    sb.append("  (no DriverManager drivers registered)\n");
}

sb.append("\n=== JNDI java:comp/env/jdbc Bindings ===\n");
try {
    Class<?> icCls = Class.forName("javax.naming.InitialContext");
    Object ic = icCls.getDeclaredConstructor().newInstance();
    Object ne = icCls.getMethod("listBindings", String.class).invoke(ic, "java:comp/env/jdbc");
    java.lang.reflect.Method hasMore = ne.getClass().getMethod("hasMore");
    java.lang.reflect.Method next = ne.getClass().getMethod("next");
    int jndiCount = 0;
    while (Boolean.TRUE.equals(hasMore.invoke(ne))) {
        Object binding = next.invoke(ne);
        Object bName = binding.getClass().getMethod("getName").invoke(binding);
        Object bObj = binding.getClass().getMethod("getObject").invoke(binding);
        sb.append("  jdbc/").append(bName).append(" -> ").append(bObj == null ? "null" : bObj.getClass().getName()).append("\n");
        if (bObj != null) {
            String[] getters = new String[] { "getJdbcUrl", "getUrl", "getURL", "getUsername", "getUser", "getPassword", "getDriverClassName" };
            for (int g = 0; g < getters.length; g++) {
                try {
                    Object val = bObj.getClass().getMethod(getters[g]).invoke(bObj);
                    if (val != null) {
                        sb.append("    ").append(getters[g]).append(": ").append(val).append("\n");
                    }
                } catch (Throwable ignored) {}
            }
        }
        jndiCount++;
    }
    if (jndiCount == 0) {
        sb.append("  (no JNDI jdbc bindings)\n");
    }
} catch (Throwable t) {
    sb.append("  (JNDI unavailable: ").append(t.getClass().getSimpleName()).append(")\n");
}

sb.append("\n=== Datasource System Properties & Env ===\n");
Properties props = System.getProperties();
for (Map.Entry<Object, Object> e : props.entrySet()) {
    String k = String.valueOf(e.getKey());
    String kl = k.toLowerCase();
    if (kl.contains("jdbc") || kl.contains("datasource") || kl.contains("druid") || kl.contains("hikari") || kl.contains("database")) {
        sb.append("  [prop] ").append(k).append(" = ").append(e.getValue()).append("\n");
    }
}
for (Map.Entry<String, String> e : System.getenv().entrySet()) {
    String kl = e.getKey().toLowerCase();
    if (kl.contains("jdbc") || kl.contains("db_") || kl.contains("datasource") || kl.contains("mysql") || kl.contains("postgres") || kl.contains("oracle") || kl.contains("redis")) {
        sb.append("  [env] ").append(e.getKey()).append(" = ").append(e.getValue()).append("\n");
    }
}
System.out.print(sb.toString());
return sb.toString();`,
		},
		{
			ID:          "recipe_spring_env_reader",
			Name:        "Spring Properties Reader",
			Description: "Read plaintext Spring Environment PropertySources (including embedded SpringApplicationShutdownHook contexts) with optional keyword filter.",
			ParentSpec:  tccl,
			ArgsSchema: []JavaScriptedPluginArg{
				{
					Key:     "filter",
					Label:   "Filter",
					Type:    "string",
					Default: "",
				},
			},
			CreatedAt: builtinJavaScriptedPluginStamp,
			Source: `import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.util.Collection;
import java.util.Iterator;
import java.util.LinkedHashSet;
import java.util.Map;
import java.util.Set;

String filter = params.get("filter");
String needle = filter != null ? filter.trim().toLowerCase() : "";
StringBuilder sb = new StringBuilder();
Set<Object> envs = new LinkedHashSet<Object>();

// 1. Embedded Spring Boot via ApplicationShutdownHooks (SpringApplicationShutdownHook)
try {
    Class<?> ashCls = Class.forName("java.lang.ApplicationShutdownHooks", false, null);
    Field hooksField = ashCls.getDeclaredField("hooks");
    Object hooksObj = null;
    try {
        hooksField.setAccessible(true);
        hooksObj = hooksField.get(null);
    } catch (Throwable denied) {
        Class<?> uc = Class.forName("sun.misc.Unsafe", false, null);
        Field uf = uc.getDeclaredField("theUnsafe");
        uf.setAccessible(true);
        Object u = uf.get(null);
        Object base = uc.getMethod("staticFieldBase", Field.class).invoke(u, hooksField);
        Object off = uc.getMethod("staticFieldOffset", Field.class).invoke(u, hooksField);
        hooksObj = uc.getMethod("getObject", Object.class, long.class).invoke(u, base, off);
    }
    if (hooksObj instanceof Map) {
        for (Object hook : ((Map<?, ?>) hooksObj).keySet()) {
            if (hook == null || !hook.getClass().getName().contains("SpringApplicationShutdownHook")) continue;
            for (String fieldName : new String[]{"contexts", "closedContexts"}) {
                try {
                    Field cf = hook.getClass().getDeclaredField(fieldName);
                    cf.setAccessible(true);
                    Object col = cf.get(hook);
                    if (col instanceof Collection) {
                        for (Object ac : (Collection<?>) col) {
                            if (ac == null) continue;
                            try {
                                Object env = ac.getClass().getMethod("getEnvironment").invoke(ac);
                                if (env != null) envs.add(env);
                            } catch (Throwable ignored) {}
                        }
                    }
                } catch (Throwable ignored) {}
            }
        }
    }
} catch (Throwable ignored) {}

// 2. RequestContextHolder ServletContext ApplicationContext
try {
    Class<?> holderCls = Class.forName("org.springframework.web.context.request.RequestContextHolder");
    Object attrs = holderCls.getMethod("getRequestAttributes").invoke(null);
    if (attrs != null) {
        Object req = attrs.getClass().getMethod("getRequest").invoke(attrs);
        Object sctx = req.getClass().getMethod("getServletContext").invoke(req);
        java.util.Enumeration<?> names = (java.util.Enumeration<?>) sctx.getClass().getMethod("getAttributeNames").invoke(sctx);
        while (names != null && names.hasMoreElements()) {
            String n = String.valueOf(names.nextElement());
            Object v = sctx.getClass().getMethod("getAttribute", String.class).invoke(sctx, n);
            if (v != null && v.getClass().getName().contains("ApplicationContext")) {
                try {
                    Object env = v.getClass().getMethod("getEnvironment").invoke(v);
                    if (env != null) envs.add(env);
                } catch (Throwable ignored) {}
            }
        }
    }
} catch (Throwable ignored) {}

// 3. ContextLoader.currentContext across Thread ClassLoaders
try {
    for (Thread th : Thread.getAllStackTraces().keySet()) {
        ClassLoader cl = th.getContextClassLoader();
        if (cl == null) continue;
        try {
            Class<?> clCls = Class.forName("org.springframework.web.context.ContextLoader", false, cl);
            Field f = clCls.getDeclaredField("currentContext");
            f.setAccessible(true);
            Object ac = f.get(null);
            if (ac != null) {
                Object env = ac.getClass().getMethod("getEnvironment").invoke(ac);
                if (env != null) envs.add(env);
            }
        } catch (Throwable ignored) {}
    }
} catch (Throwable ignored) {}

try {
    Class<?> liveCls = Class.forName("org.springframework.boot.admin.SpringApplicationAdminMXBeanRegistrar");
    if (liveCls != null) {
        sb.append("[Spring Boot detected]\n");
    }
} catch (Throwable ignored) {}

if (envs.isEmpty()) {
    sb.append("=== Spring Environment not bound to current request or shutdown hook; dumping matching JVM properties & env ===\n");
    for (Map.Entry<Object, Object> e : System.getProperties().entrySet()) {
        String k = String.valueOf(e.getKey());
        String v = String.valueOf(e.getValue());
        if (needle.length() == 0 || k.toLowerCase().contains(needle) || v.toLowerCase().contains(needle)) {
            sb.append("  [sys] ").append(k).append(" = ").append(v).append("\n");
        }
    }
    for (Map.Entry<String, String> e : System.getenv().entrySet()) {
        if (needle.length() == 0 || e.getKey().toLowerCase().contains(needle) || e.getValue().toLowerCase().contains(needle)) {
            sb.append("  [env] ").append(e.getKey()).append(" = ").append(e.getValue()).append("\n");
        }
    }
} else {
    for (Object env : envs) {
        sb.append("=== Spring Environment: ").append(env.getClass().getName()).append(" ===\n");
        try {
            Object sources = env.getClass().getMethod("getPropertySources").invoke(env);
            Iterator<?> it = ((Iterable<?>) sources).iterator();
            while (it.hasNext()) {
                Object ps = it.next();
                String psName = String.valueOf(ps.getClass().getMethod("getName").invoke(ps));
                try {
                    Method getNames = ps.getClass().getMethod("getPropertyNames");
                    String[] propNames = (String[]) getNames.invoke(ps);
                    int matched = 0;
                    StringBuilder psBuf = new StringBuilder();
                    for (int i = 0; i < propNames.length; i++) {
                        String key = propNames[i];
                        Object val = ps.getClass().getMethod("getProperty", String.class).invoke(ps, key);
                        if (val != null && val.getClass().getName().contains("OriginTrackedValue")) {
                            try { val = val.getClass().getMethod("getValue").invoke(val); } catch (Throwable ignored) {}
                        }
                        String valStr = String.valueOf(val);
                        if (needle.length() == 0 || key.toLowerCase().contains(needle) || valStr.toLowerCase().contains(needle)) {
                            psBuf.append("  ").append(key).append(" = ").append(valStr).append("\n");
                            matched++;
                        }
                    }
                    if (matched > 0) {
                        sb.append("-- PropertySource: ").append(psName).append(" (").append(matched).append(") --\n");
                        sb.append(psBuf);
                    }
                } catch (Throwable ignored) {}
            }
        } catch (Throwable t) {
            sb.append("  error reading PropertySources: ").append(t).append("\n");
        }
    }
}
System.out.print(sb.toString());
return sb.toString();`,
		},
		{
			ID:          "recipe_classloader_webcontext_enum",
			Name:        "Full ClassLoader & WebContext Enum",
			Description: "Enumerate all live ClassLoaders, URLs, and attached WebContexts across threads.",
			ParentSpec:  tccl,
			ArgsSchema:  []JavaScriptedPluginArg{},
			CreatedAt:   builtinJavaScriptedPluginStamp,
			Source: `import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.net.URL;
import java.net.URLClassLoader;
import java.util.IdentityHashMap;
import java.util.Map;

Map<ClassLoader, String> loaders = new IdentityHashMap<ClassLoader, String>();
for (Thread th : Thread.getAllStackTraces().keySet()) {
    ClassLoader cl = th.getContextClassLoader();
    while (cl != null) {
        if (!loaders.containsKey(cl)) {
            loaders.put(cl, th.getName());
        }
        cl = cl.getParent();
    }
}

StringBuilder sb = new StringBuilder();
sb.append("=== Discovered ClassLoaders (").append(loaders.size()).append(") ===\n");
int idx = 0;
for (Map.Entry<ClassLoader, String> entry : loaders.entrySet()) {
    ClassLoader cl = entry.getKey();
    idx++;
    String id = cl.getClass().getName() + "@" + Integer.toHexString(System.identityHashCode(cl));
    sb.append("[").append(idx).append("] ").append(id).append(" (seen on thread: ").append(entry.getValue()).append(")\n");
    if (cl.getParent() != null) {
        sb.append("    parent: ").append(cl.getParent().getClass().getName())
          .append("@").append(Integer.toHexString(System.identityHashCode(cl.getParent()))).append("\n");
    }
    if (cl instanceof URLClassLoader) {
        URL[] urls = ((URLClassLoader) cl).getURLs();
        sb.append("    urls: ").append(urls.length);
        int limit = Math.min(urls.length, 5);
        for (int i = 0; i < limit; i++) {
            sb.append("\n      - ").append(urls[i]);
        }
        if (urls.length > limit) {
            sb.append("\n      ... (+").append(urls.length - limit).append(" more)");
        }
        sb.append("\n");
    }
    try {
        Method getResources = cl.getClass().getMethod("getResources");
        Object resources = getResources.invoke(cl);
        if (resources != null) {
            Method getContext = resources.getClass().getMethod("getContext");
            Object ctx = getContext.invoke(resources);
            if (ctx != null) {
                Object path = ctx.getClass().getMethod("getPath").invoke(ctx);
                Object docBase = ctx.getClass().getMethod("getDocBase").invoke(ctx);
                sb.append("    [WebContext] path=").append(path).append(" docBase=").append(docBase).append("\n");
            }
        }
    } catch (Throwable ignored) {}
    try {
        Field ctxField = cl.getClass().getDeclaredField("_context");
        ctxField.setAccessible(true);
        Object ctx = ctxField.get(cl);
        if (ctx != null) {
            sb.append("    [JettyContext] ").append(ctx.getClass().getName()).append("\n");
        }
    } catch (Throwable ignored) {}
}
System.out.print(sb.toString());
return sb.toString();`,
		},
		{
			ID:          "recipe_top_cpu_blocked_threads",
			Name:        "Top CPU / Blocked Threads Snapshot",
			Description: "Snapshot blocked, deadlocked, and top CPU threads with stack frames.",
			ParentSpec:  tccl,
			ArgsSchema: []JavaScriptedPluginArg{
				{
					Key:     "top",
					Label:   "Top",
					Type:    "number",
					Default: "10",
				},
			},
			CreatedAt: builtinJavaScriptedPluginStamp,
			Source: `import java.lang.management.ManagementFactory;
import java.lang.management.ThreadInfo;
import java.lang.management.ThreadMXBean;
import java.util.ArrayList;
import java.util.Collections;
import java.util.Comparator;
import java.util.List;

int topN = 10;
try {
    String topRaw = params.get("top");
    if (topRaw != null && topRaw.trim().length() > 0) {
        topN = Math.max(1, Math.min(50, Integer.parseInt(topRaw.trim())));
    }
} catch (Throwable ignored) {}

ThreadMXBean bean = ManagementFactory.getThreadMXBean();
boolean cpuSupported = bean.isThreadCpuTimeSupported() && bean.isThreadCpuTimeEnabled();
long[] deadlocked = bean.findDeadlockedThreads();
ThreadInfo[] infos = bean.dumpAllThreads(true, true);

List<long[]> ranked = new ArrayList<long[]>();
for (int i = 0; i < infos.length; i++) {
    ThreadInfo ti = infos[i];
    if (ti == null) continue;
    long cpuNs = cpuSupported ? Math.max(0L, bean.getThreadCpuTime(ti.getThreadId())) : 0L;
    long blockedFlag = (ti.getThreadState() == Thread.State.BLOCKED) ? 1L : 0L;
    ranked.add(new long[] { i, blockedFlag, cpuNs });
}

Collections.sort(ranked, new Comparator<long[]>() {
    public int compare(long[] a, long[] b) {
        if (a[1] != b[1]) return a[1] > b[1] ? -1 : 1;
        if (a[2] != b[2]) return a[2] > b[2] ? -1 : 1;
        return 0;
    }
});

StringBuilder sb = new StringBuilder();
sb.append("Total Threads: ").append(infos.length);
sb.append(" | Deadlocked: ").append(deadlocked == null ? 0 : deadlocked.length);
sb.append(" | CPU Time Supported: ").append(cpuSupported).append("\n\n");

int show = Math.min(topN, ranked.size());
for (int k = 0; k < show; k++) {
    long[] entry = ranked.get(k);
    ThreadInfo ti = infos[(int) entry[0]];
    long cpuMs = entry[2] / 1000000L;
    sb.append("#").append(ti.getThreadId()).append(" \"").append(ti.getThreadName()).append("\" ")
      .append(ti.getThreadState()).append(" cpu=").append(cpuMs).append("ms");
    if (ti.getLockName() != null) {
        sb.append(" lock=").append(ti.getLockName());
        if (ti.getLockOwnerName() != null) {
            sb.append(" owner=#").append(ti.getLockOwnerId()).append(" ").append(ti.getLockOwnerName());
        }
    }
    sb.append("\n");
    StackTraceElement[] frames = ti.getStackTrace();
    int maxFrames = Math.min(frames.length, 6);
    for (int f = 0; f < maxFrames; f++) {
        sb.append("    at ").append(frames[f].toString()).append("\n");
    }
}
System.out.print(sb.toString());
return sb.toString();`,
		},
		{
			ID:          "recipe_memory_secrets_quick",
			Name:        "In-Memory Secrets Quick Scan",
			Description: "Quickly dump plaintext Spring Env, Cloud AK/SK, JWT/Sa-Token/OAuth2, Redis, and active sessions.",
			ParentSpec:  tccl,
			ArgsSchema: []JavaScriptedPluginArg{
				{
					Key:     "filter",
					Label:   "Filter",
					Type:    "string",
					Default: "",
				},
			},
			CreatedAt: builtinJavaScriptedPluginStamp,
			Source: `import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.util.Collection;
import java.util.LinkedHashSet;
import java.util.Map;
import java.util.Set;

String filter = params.get("filter");
String needle = filter != null ? filter.trim().toLowerCase() : "";
StringBuilder sb = new StringBuilder();
Set<Object> contexts = new LinkedHashSet<Object>();

try {
    Class<?> ashCls = Class.forName("java.lang.ApplicationShutdownHooks", false, null);
    Field hf = ashCls.getDeclaredField("hooks");
    Object hooksObj = null;
    try {
        hf.setAccessible(true);
        hooksObj = hf.get(null);
    } catch (Throwable denied) {
        Class<?> uc = Class.forName("sun.misc.Unsafe", false, null);
        Field uf = uc.getDeclaredField("theUnsafe");
        uf.setAccessible(true);
        Object u = uf.get(null);
        Object base = uc.getMethod("staticFieldBase", Field.class).invoke(u, hf);
        Object off = uc.getMethod("staticFieldOffset", Field.class).invoke(u, hf);
        hooksObj = uc.getMethod("getObject", Object.class, long.class).invoke(u, base, off);
    }
    if (hooksObj instanceof Map) {
        for (Object hook : ((Map<?, ?>) hooksObj).keySet()) {
            if (hook == null || !hook.getClass().getName().contains("SpringApplicationShutdownHook")) continue;
            for (String fn : new String[]{"contexts", "closedContexts"}) {
                try {
                    Field cf = hook.getClass().getDeclaredField(fn);
                    cf.setAccessible(true);
                    Object col = cf.get(hook);
                    if (col instanceof Collection) contexts.addAll((Collection<?>) col);
                } catch (Throwable ignored) {}
            }
        }
    }
} catch (Throwable ignored) {}

sb.append("=== Embedded Spring Contexts: ").append(contexts.size()).append(" ===\n");
for (Object ac : contexts) {
    try {
        Object env = ac.getClass().getMethod("getEnvironment").invoke(ac);
        Object sources = env.getClass().getMethod("getPropertySources").invoke(env);
        for (Object ps : (Iterable<?>) sources) {
            String psName = String.valueOf(ps.getClass().getMethod("getName").invoke(ps));
            try {
                String[] propNames = (String[]) ps.getClass().getMethod("getPropertyNames").invoke(ps);
                for (String key : propNames) {
                    String kl = key.toLowerCase();
                    if (kl.contains("password") || kl.contains("secret") || kl.contains("token")
                            || kl.contains("access") || kl.contains("redis") || kl.contains("jwt")
                            || kl.contains("nacos") || kl.contains("apollo") || kl.contains("consul")
                            || (needle.length() > 0 && kl.contains(needle))) {
                        Object val = ps.getClass().getMethod("getProperty", String.class).invoke(ps, key);
                        if (val != null && val.getClass().getName().contains("OriginTrackedValue")) {
                            try { val = val.getClass().getMethod("getValue").invoke(val); } catch (Throwable ignored) {}
                        }
                        sb.append("  [").append(psName).append("] ").append(key).append(" = ").append(val).append("\n");
                    }
                }
            } catch (Throwable ignored) {}
        }
    } catch (Throwable ignored) {}
}

sb.append("\n=== Cloud & Credential Environment Variables ===\n");
for (Map.Entry<String, String> e : System.getenv().entrySet()) {
    String kl = e.getKey().toLowerCase();
    if (kl.contains("aws_") || kl.contains("alibaba") || kl.contains("aliyun")
            || kl.contains("tencent") || kl.contains("huawei") || kl.contains("minio")
            || kl.contains("redis") || kl.contains("secret") || kl.contains("token")
            || kl.contains("password") || (needle.length() > 0 && kl.contains(needle))) {
        sb.append("  [env] ").append(e.getKey()).append(" = ").append(e.getValue()).append("\n");
    }
}

sb.append("\n=== Sa-Token Static Config ===\n");
for (Thread th : Thread.getAllStackTraces().keySet()) {
    ClassLoader cl = th.getContextClassLoader();
    if (cl == null) continue;
    try {
        Class<?> sm = Class.forName("cn.dev33.satoken.SaManager", false, cl);
        Object cfg = sm.getMethod("getConfig").invoke(null);
        if (cfg != null) {
            Method getJwt = cfg.getClass().getMethod("getJwtSecretKey");
            Method getTok = cfg.getClass().getMethod("getTokenName");
            sb.append("  tokenName=").append(getTok.invoke(cfg)).append(" jwtSecretKey=").append(getJwt.invoke(cfg)).append("\n");
            break;
        }
    } catch (Throwable ignored) {}
}

System.out.print(sb.toString());
return sb.toString();`,
		},
		{
			ID:          "recipe_redis_probe",
			Name:        "Redis Client & RESP2 Probe",
			Description: "Inspect in-memory Redis clients/configs and execute an optional PING/INFO/DBSIZE/GET probe.",
			ParentSpec:  tccl,
			ArgsSchema: []JavaScriptedPluginArg{
				{
					Key:     "host",
					Label:   "Host",
					Type:    "string",
					Default: "",
				},
				{
					Key:     "port",
					Label:   "Port",
					Type:    "number",
					Default: "6379",
				},
				{
					Key:     "password",
					Label:   "Password",
					Type:    "string",
					Default: "",
				},
				{
					Key:     "command",
					Label:   "Command",
					Type:    "string",
					Default: "PING",
				},
			},
			CreatedAt: builtinJavaScriptedPluginStamp,
			Source: `import java.io.BufferedInputStream;
import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.lang.reflect.Field;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.util.Collection;
import java.util.LinkedHashSet;
import java.util.Map;
import java.util.Set;

String host = params.get("host");
String portStr = params.get("port");
String password = params.get("password");
String cmd = params.get("command");
if (cmd == null || cmd.trim().length() == 0) cmd = "PING";
cmd = cmd.trim();
int port = 6379;
try {
    if (portStr != null && portStr.trim().length() > 0) port = Integer.parseInt(portStr.trim());
} catch (Throwable ignored) {}

StringBuilder sb = new StringBuilder();
Set<Object> contexts = new LinkedHashSet<Object>();
try {
    Class<?> ashCls = Class.forName("java.lang.ApplicationShutdownHooks", false, null);
    Field hf = ashCls.getDeclaredField("hooks");
    Object hooksObj = null;
    try {
        hf.setAccessible(true);
        hooksObj = hf.get(null);
    } catch (Throwable denied) {
        Class<?> uc = Class.forName("sun.misc.Unsafe", false, null);
        Field uf = uc.getDeclaredField("theUnsafe");
        uf.setAccessible(true);
        Object u = uf.get(null);
        Object base = uc.getMethod("staticFieldBase", Field.class).invoke(u, hf);
        Object off = uc.getMethod("staticFieldOffset", Field.class).invoke(u, hf);
        hooksObj = uc.getMethod("getObject", Object.class, long.class).invoke(u, base, off);
    }
    if (hooksObj instanceof Map) {
        for (Object hook : ((Map<?, ?>) hooksObj).keySet()) {
            if (hook == null || !hook.getClass().getName().contains("SpringApplicationShutdownHook")) continue;
            Field cf = hook.getClass().getDeclaredField("contexts");
            cf.setAccessible(true);
            Object col = cf.get(hook);
            if (col instanceof Collection) contexts.addAll((Collection<?>) col);
        }
    }
} catch (Throwable ignored) {}

sb.append("=== Discovered Redis Beans & Config ===\n");
for (Object ac : contexts) {
    try {
        Object env = ac.getClass().getMethod("getEnvironment").invoke(ac);
        if ((host == null || host.trim().length() == 0)) {
            Object h = env.getClass().getMethod("getProperty", String.class).invoke(env, "spring.data.redis.host");
            if (h == null) h = env.getClass().getMethod("getProperty", String.class).invoke(env, "spring.redis.host");
            if (h != null) host = String.valueOf(h);
        }
        if (password == null || password.length() == 0) {
            Object p = env.getClass().getMethod("getProperty", String.class).invoke(env, "spring.data.redis.password");
            if (p == null) p = env.getClass().getMethod("getProperty", String.class).invoke(env, "spring.redis.password");
            if (p != null) password = String.valueOf(p);
        }
        Object bf = ac.getClass().getMethod("getBeanFactory").invoke(ac);
        Field sf = bf.getClass().getDeclaredField("singletonObjects");
        sf.setAccessible(true);
        Map<?, ?> singletons = (Map<?, ?>) sf.get(bf);
        for (Map.Entry<?, ?> be : singletons.entrySet()) {
            Object bv = be.getValue();
            if (bv == null) continue;
            String cn = bv.getClass().getName();
            if (cn.contains("Redis") || cn.contains("Jedis") || cn.contains("Redisson")) {
                sb.append("  [bean] ").append(be.getKey()).append(" -> ").append(cn).append("\n");
            }
        }
    } catch (Throwable ignored) {}
}

if (host != null && host.trim().length() > 0) {
    sb.append("\n=== RESP2 Probe: ").append(host.trim()).append(":").append(port).append(" ===\n");
    Socket sock = new Socket();
    try {
        sock.connect(new InetSocketAddress(host.trim(), port), 4000);
        sock.setSoTimeout(4000);
        OutputStream os = sock.getOutputStream();
        BufferedInputStream bis = new BufferedInputStream(sock.getInputStream());
        if (password != null && password.length() > 0) {
            byte[] pb = password.getBytes("UTF-8");
            String auth = "*2\r\n$4\r\nAUTH\r\n$" + pb.length + "\r\n";
            os.write(auth.getBytes("UTF-8"));
            os.write(pb);
            os.write("\r\n".getBytes("UTF-8"));
            os.flush();
            ByteArrayOutputStream lb = new ByteArrayOutputStream();
            int b;
            while ((b = bis.read()) != -1 && b != '\n') lb.write(b);
            sb.append("  AUTH: ").append(lb.toString("UTF-8").trim()).append("\n");
        }
        String[] parts = cmd.split("\\s+");
        ByteArrayOutputStream req = new ByteArrayOutputStream();
        req.write(("*" + parts.length + "\r\n").getBytes("UTF-8"));
        for (String p : parts) {
            byte[] pb = p.getBytes("UTF-8");
            req.write(("$" + pb.length + "\r\n").getBytes("UTF-8"));
            req.write(pb);
            req.write("\r\n".getBytes("UTF-8"));
        }
        os.write(req.toByteArray());
        os.flush();
        byte[] buf = new byte[4096];
        int n = bis.read(buf);
        if (n > 0) {
            sb.append("  REPLY: ").append(new String(buf, 0, n, "UTF-8").trim()).append("\n");
        }
    } finally {
        sock.close();
    }
}
System.out.print(sb.toString());
return sb.toString();`,
		},
	}
}

func (s *Service) ensureBuiltinJavaScriptedPlugins(ctx context.Context) error {
	seededV2, err := s.store.GetAppSetting(ctx, builtinJavaScriptedPluginsSeedKey)
	if err != nil {
		return err
	}
	if strings.TrimSpace(seededV2) == "1" {
		return nil
	}
	seededV1, err := s.store.GetAppSetting(ctx, builtinJavaScriptedPluginsSeedKeyV1)
	if err != nil {
		return err
	}
	builtins := builtinJavaScriptedPlugins()
	records := make([]store.JavaScriptedPluginRecord, 0, len(builtins))
	var springEnvRec *store.JavaScriptedPluginRecord
	for _, item := range builtins {
		rec, _, nerr := normalizeJavaScriptedPluginInput(item, item.ID)
		if nerr != nil {
			return nerr
		}
		rec.CreatedAt = builtinJavaScriptedPluginStamp
		rec.UpdatedAt = builtinJavaScriptedPluginStamp
		if rec.ID == "recipe_spring_env_reader" {
			copied := rec
			springEnvRec = &copied
		}
		if strings.TrimSpace(seededV1) == "1" {
			if rec.ID != "recipe_memory_secrets_quick" && rec.ID != "recipe_redis_probe" {
				continue
			}
		}
		records = append(records, rec)
	}
	if len(records) > 0 {
		if _, _, err := s.store.ImportJavaScriptedPlugins(ctx, records); err != nil {
			return err
		}
	}
	if strings.TrimSpace(seededV1) == "1" && springEnvRec != nil {
		existing, gerr := s.store.GetJavaScriptedPlugin(ctx, springEnvRec.ID)
		if gerr == nil && existing != nil && existing.UpdatedAt == builtinJavaScriptedPluginStamp {
			_ = s.store.UpdateJavaScriptedPlugin(ctx, *springEnvRec)
		}
	}
	if err := s.store.SetAppSetting(ctx, builtinJavaScriptedPluginsSeedKeyV1, "1"); err != nil {
		return err
	}
	return s.store.SetAppSetting(ctx, builtinJavaScriptedPluginsSeedKey, "1")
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
	historySource := "script_plugin"
	if actor.Type == "mcp" {
		historySource = "run_java_script_plugin"
	}
	started := time.Now()
	env, err := s.RunJavaSnippet(ctx, actor, siteID, JavaSnippetRunInput{
		Template:          "auto",
		Source:            plugin.Source,
		Method:            method,
		Args:              in.Args,
		Params:            params,
		Parent:            parent,
		TargetRelease:     targetRelease,
		ObjectHandle:      strings.TrimSpace(in.ObjectHandle),
		TimeoutMS:         in.TimeoutMS,
		skipActivityAudit: true,
		historySource:     historySource,
		scriptPluginID:    plugin.ID,
		scriptPluginName:  plugin.Name,
	})
	durationMS := time.Since(started).Milliseconds()
	if env != nil && env.DurationMS > 0 {
		durationMS = env.DurationMS
	}
	histErr := err
	if histErr == nil && env != nil && env.Status == "error" {
		histErr = &javaexec.Error{
			Code:    firstNonEmpty(env.ErrorCode, "execution_failed"),
			Message: firstNonEmpty(env.ErrorMessage, env.ErrorCode, "scripted plugin execution failed"),
		}
	}
	s.recordPluginActionHistory(siteID, "exec", "script:"+plugin.ID, "1.0.0", durationMS, map[string]any{
		"plugin_id":   plugin.ID,
		"plugin_name": plugin.Name,
		"params":      params,
	}, env, histErr)
	if err != nil {
		errCode := errorCodeOf(err)
		s.logActivityWithDetails(ctx, actor, actName, siteID, plugin.ID, decisionForJavaExecCode(errCode), errCode, &store.ActivityDetails{
			Summary:   "Java scripted plugin execution failed: " + plugin.Name,
			Params:    map[string]any{"plugin_id": plugin.ID, "params": params, "parent": parent},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, actName, siteID, plugin.ID, decisionForJavaExecCode(env.ErrorCode), firstNonEmpty(env.ErrorCode, "ok"), &store.ActivityDetails{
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
