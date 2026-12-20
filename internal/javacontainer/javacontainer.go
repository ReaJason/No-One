package javacontainer

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
)

const (
	PluginID         = "java.container"
	PluginVer        = "1.0.0"
	DefaultTimeoutMS = 12000
)

type Error struct {
	Code    string `json:"error_code"`
	Message string `json:"error_message"`
}

func (e *Error) Error() string {
	if e.Message != "" {
		return e.Code + ": " + e.Message
	}
	return e.Code
}

type ContextInfo struct {
	Path        string `json:"path"`
	DocBase     string `json:"doc_base,omitempty"`
	State       string `json:"state,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
}

type ComponentEntry struct {
	ID             string            `json:"id"`
	Type           string            `json:"type"` // servlet | filter | listener | valve
	ContextPath    string            `json:"context_path"`
	Scope          string            `json:"scope"` // context | host | engine
	Name           string            `json:"name"`
	ClassName      string            `json:"class_name"`
	InstanceClass  string            `json:"instance_class,omitempty"`
	Order          int               `json:"order"`
	URLPatterns    []string          `json:"url_patterns,omitempty"`
	ServletNames   []string          `json:"servlet_names,omitempty"`
	Dispatchers    []string          `json:"dispatchers,omitempty"`
	Interfaces     []string          `json:"interfaces,omitempty"`
	InitParams     map[string]string `json:"init_params,omitempty"`
	LoadOnStartup  int               `json:"load_on_startup"`
	AsyncSupported bool              `json:"async_supported"`
	Declared       bool              `json:"declared"`
	IsBasic        bool              `json:"is_basic"`
	ListenerKind   string            `json:"listener_kind,omitempty"`
	ClassLoader    string            `json:"class_loader,omitempty"`
	CodeSource     string            `json:"code_source,omitempty"`
	ClassOnDisk    bool              `json:"class_on_disk"`
	ActiveEndpoint bool              `json:"active_endpoint,omitempty"`
	Suspicious     bool              `json:"suspicious"`
	AnomalyReasons []string          `json:"anomaly_reasons,omitempty"`
}

type Summary struct {
	ContextCount    int `json:"context_count"`
	TotalCount      int `json:"total_count"`
	ServletCount    int `json:"servlet_count"`
	FilterCount     int `json:"filter_count"`
	ListenerCount   int `json:"listener_count"`
	ValveCount      int `json:"valve_count"`
	SuspiciousCount int `json:"suspicious_count"`
}

type SnapshotResponse struct {
	ContainerType string           `json:"container_type"`
	ServerInfo    string           `json:"server_info"`
	DurationMS    int64            `json:"duration_ms"`
	Removed       bool             `json:"removed,omitempty"`
	Contexts      []ContextInfo    `json:"contexts"`
	Components    []ComponentEntry `json:"components"`
	Summary       Summary          `json:"summary"`
}

type InspectRequest struct {
	ContextPath string `json:"context_path,omitempty"`
}

type RemoveRequest struct {
	Type        string `json:"type"`
	ContextPath string `json:"context_path"`
	Scope       string `json:"scope,omitempty"`
	Name        string `json:"name,omitempty"`
	ClassName   string `json:"class_name,omitempty"`
	FilterCtx   string `json:"filter_context_path,omitempty"`
	Force       bool   `json:"force,omitempty"`
}

func ValidateRemoveRequest(req RemoveRequest) (RemoveRequest, error) {
	req.Type = strings.ToLower(strings.TrimSpace(req.Type))
	switch req.Type {
	case "servlet", "filter", "listener", "valve":
	default:
		return req, &Error{Code: "invalid_type", Message: fmt.Sprintf("unsupported component type %q (want servlet, filter, listener, or valve)", req.Type)}
	}
	req.ContextPath = normalizeContextPath(req.ContextPath)
	req.Scope = strings.ToLower(strings.TrimSpace(req.Scope))
	if req.Scope != "" && req.Scope != "context" && req.Scope != "host" && req.Scope != "engine" {
		return req, &Error{Code: "invalid_input", Message: fmt.Sprintf("unsupported scope %q (want context, host, or engine)", req.Scope)}
	}
	req.Name = strings.TrimSpace(req.Name)
	req.ClassName = strings.TrimSpace(req.ClassName)
	if req.Name == "" && req.ClassName == "" {
		return req, &Error{Code: "invalid_input", Message: "name or class_name is required"}
	}
	if (req.Type == "servlet" || req.Type == "filter") && req.Name == "" {
		return req, &Error{Code: "invalid_input", Message: fmt.Sprintf("%s name is required", req.Type)}
	}
	req.FilterCtx = strings.TrimSpace(req.FilterCtx)
	return req, nil
}

func normalizeContextPath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "/"
	}
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	for len(s) > 1 && strings.HasSuffix(s, "/") {
		s = strings.TrimSuffix(s, "/")
	}
	return s
}

type rawPayload struct {
	ContainerType string           `json:"container_type"`
	ServerInfo    string           `json:"server_info"`
	Contexts      []ContextInfo    `json:"contexts"`
	Components    []ComponentEntry `json:"components"`
}

func isStandardContainerClass(fqcn string) bool {
	return strings.HasPrefix(fqcn, "org.apache.catalina.") ||
		strings.HasPrefix(fqcn, "org.apache.coyote.") ||
		strings.HasPrefix(fqcn, "org.apache.jasper.") ||
		strings.HasPrefix(fqcn, "org.apache.tomcat.") ||
		strings.HasPrefix(fqcn, "org.eclipse.jetty.") ||
		strings.HasPrefix(fqcn, "io.undertow.") ||
		strings.HasPrefix(fqcn, "jakarta.servlet.") ||
		strings.HasPrefix(fqcn, "javax.servlet.")
}

func isAnomalousClassLoader(loader, codeSource string, classOnDisk bool) bool {
	lower := strings.ToLower(loader)
	for _, needle := range []string{
		"transletclassloader",
		"definingclassloader",
		"templatesimpl",
		"bcel",
		"methodutil",
		"scriptengine",
		"groovyclassloader",
		"dynamicclassloader",
		"noone",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	if !classOnDisk && codeSource == "" && lower != "" {
		return true
	}
	if strings.Contains(lower, "urlclassloader") && codeSource == "" {
		return true
	}
	return false
}

func hasWildcardPattern(patterns []string) bool {
	for _, p := range patterns {
		t := strings.TrimSpace(p)
		if t == "/*" || t == "/" || t == "*" {
			return true
		}
	}
	return false
}

func scopeSortRank(scope string) int {
	switch scope {
	case "engine":
		return 0
	case "host":
		return 1
	case "context":
		return 2
	default:
		return 3
	}
}

func typeSortRank(t string) int {
	switch t {
	case "valve":
		return 0
	case "filter":
		return 1
	case "listener":
		return 2
	case "servlet":
		return 3
	default:
		return 4
	}
}

func AnalyzeAndSummarize(raw *SnapshotResponse) *SnapshotResponse {
	if raw == nil {
		return &SnapshotResponse{Contexts: []ContextInfo{}, Components: []ComponentEntry{}}
	}
	if raw.Contexts == nil {
		raw.Contexts = []ContextInfo{}
	}
	if raw.Components == nil {
		raw.Components = []ComponentEntry{}
	}

	var sum Summary
	sum.ContextCount = len(raw.Contexts)

	for i := range raw.Components {
		c := &raw.Components[i]
		if c.URLPatterns == nil {
			c.URLPatterns = []string{}
		}
		if c.ServletNames == nil {
			c.ServletNames = []string{}
		}
		if c.Dispatchers == nil {
			c.Dispatchers = []string{}
		}
		if c.Interfaces == nil {
			c.Interfaces = []string{}
		}
		if c.InitParams == nil {
			c.InitParams = map[string]string{}
		}

		fqcn := c.InstanceClass
		if fqcn == "" {
			fqcn = c.ClassName
		}

		var reasons []string
		stdKnown := isStandardContainerClass(fqcn) && c.ClassOnDisk && c.CodeSource != ""
		if !stdKnown {
			if !c.ClassOnDisk {
				reasons = append(reasons, "no_class_on_disk")
			}
			// Only flag missing_code_source when the class was actually instantiated/loaded
			// (unloaded declarative servlet wrappers have empty class_loader too).
			if c.ClassLoader != "" && c.CodeSource == "" {
				reasons = append(reasons, "missing_code_source")
			}
			if isAnomalousClassLoader(c.ClassLoader, c.CodeSource, c.ClassOnDisk) {
				reasons = append(reasons, "anomalous_class_loader")
			}
			if c.Type == "listener" && !c.Declared {
				reasons = append(reasons, "undeclared_runtime_listener")
			}
			if c.Type == "filter" && !c.Declared {
				reasons = append(reasons, "undeclared_runtime_filter")
			}
			if len(reasons) > 0 && hasWildcardPattern(c.URLPatterns) {
				reasons = append(reasons, "wildcard_intercept")
			}
		}
		c.AnomalyReasons = reasons
		c.Suspicious = len(reasons) > 0

		sum.TotalCount++
		switch c.Type {
		case "servlet":
			sum.ServletCount++
		case "filter":
			sum.FilterCount++
		case "listener":
			sum.ListenerCount++
		case "valve":
			sum.ValveCount++
		}
		if c.Suspicious {
			sum.SuspiciousCount++
		}
	}

	sort.Slice(raw.Contexts, func(i, j int) bool {
		return raw.Contexts[i].Path < raw.Contexts[j].Path
	})
	sort.Slice(raw.Components, func(i, j int) bool {
		a, b := raw.Components[i], raw.Components[j]
		sa, sb := scopeSortRank(a.Scope), scopeSortRank(b.Scope)
		if sa != sb {
			return sa < sb
		}
		if a.ContextPath != b.ContextPath {
			return a.ContextPath < b.ContextPath
		}
		ra, rb := typeSortRank(a.Type), typeSortRank(b.Type)
		if ra != rb {
			return ra < rb
		}
		if a.Order != b.Order {
			return a.Order < b.Order
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.ClassName < b.ClassName
	})

	raw.Summary = sum
	return raw
}

func DecodeResponseData(data map[string]any, fallbackDurMS int64) (*SnapshotResponse, error) {
	if ntlv.ScalarString(data["ok"]) != "1" {
		code := strings.TrimSpace(ntlv.ScalarString(data["error_code"]))
		if code == "" {
			code = "container_error"
		}
		return nil, &Error{
			Code:    code,
			Message: strings.TrimSpace(ntlv.ScalarString(data["error_message"])),
		}
	}

	zFlag := strings.TrimSpace(ntlv.ScalarString(data["z"]))
	var rawBytes []byte
	switch x := data["d"].(type) {
	case []byte:
		rawBytes = x
	case string:
		rawBytes = []byte(x)
	default:
		return nil, &Error{Code: "decode_failed", Message: fmt.Sprintf("invalid payload field 'd' type %T", data["d"])}
	}

	switch zFlag {
	case "", "0":
	case "g":
		gr, err := gzip.NewReader(bytes.NewReader(rawBytes))
		if err != nil {
			return nil, &Error{Code: "decode_failed", Message: "invalid gzip stream: " + err.Error()}
		}
		unpacked, err := io.ReadAll(io.LimitReader(gr, 32*1024*1024))
		_ = gr.Close()
		if err != nil {
			return nil, &Error{Code: "decode_failed", Message: "gzip read failed: " + err.Error()}
		}
		rawBytes = unpacked
	default:
		return nil, &Error{Code: "decode_failed", Message: fmt.Sprintf("unsupported compression flag %q", zFlag)}
	}

	var parsed rawPayload
	if err := json.Unmarshal(rawBytes, &parsed); err != nil {
		return nil, &Error{Code: "decode_failed", Message: "invalid container JSON: " + err.Error()}
	}

	resp := &SnapshotResponse{
		ContainerType: parsed.ContainerType,
		ServerInfo:    parsed.ServerInfo,
		DurationMS:    fallbackDurMS,
		Removed:       ntlv.ScalarString(data["removed"]) == "1",
		Contexts:      parsed.Contexts,
		Components:    parsed.Components,
	}
	if resp.ContainerType == "" {
		resp.ContainerType = ntlv.ScalarString(data["ct"])
	}
	if resp.ServerInfo == "" {
		resp.ServerInfo = ntlv.ScalarString(data["si"])
	}
	return AnalyzeAndSummarize(resp), nil
}

type Client struct {
	pc      session.EndpointSession
	payload []byte
	sha256  []byte
	entry   string
}

func NewClient(pc session.EndpointSession, payload []byte, entry string) *Client {
	return &Client{
		pc:      pc,
		payload: payload,
		sha256:  session.ComputePluginSHA256(payload),
		entry:   entry,
	}
}

func (c *Client) Inspect(ctx context.Context, req InspectRequest) (*SnapshotResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	args := map[string]any{
		"a": "list",
	}
	if cp := strings.TrimSpace(req.ContextPath); cp != "" {
		args["c"] = cp
	}
	resp, err := c.pc.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID:  PluginID,
		PluginVer: PluginVer,
		Payload:   c.payload,
		SHA256:    c.sha256,
		Entry:     c.entry,
		Args:      args,
		TimeoutMS: DefaultTimeoutMS,
	})
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, &Error{Code: resp.ErrorCode, Message: resp.ErrorMessage}
	}
	return DecodeResponseData(resp.Data, resp.DurationMS)
}

func (c *Client) Remove(ctx context.Context, req RemoveRequest) (*SnapshotResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	norm, err := ValidateRemoveRequest(req)
	if err != nil {
		return nil, err
	}
	args := map[string]any{
		"a": "remove",
		"t": norm.Type,
		"c": norm.ContextPath,
	}
	if norm.Scope != "" {
		args["sc"] = norm.Scope
	}
	if norm.Name != "" {
		args["n"] = norm.Name
	}
	if norm.ClassName != "" {
		args["cls"] = norm.ClassName
	}
	if norm.FilterCtx != "" {
		args["fc"] = norm.FilterCtx
	}
	if norm.Force {
		args["force"] = "1"
	}
	resp, err := c.pc.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID:  PluginID,
		PluginVer: PluginVer,
		Payload:   c.payload,
		SHA256:    c.sha256,
		Entry:     c.entry,
		Args:      args,
		TimeoutMS: DefaultTimeoutMS,
	})
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, &Error{Code: resp.ErrorCode, Message: resp.ErrorMessage}
	}
	return DecodeResponseData(resp.Data, resp.DurationMS)
}
