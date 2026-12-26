package javacontainer

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
)

const (
	PluginID              = "java.container"
	InternalProbePluginID = "java.container.probe"
	InternalTomcatExtID   = "java.container.tomcat_ext"
	InternalJettyExtID    = "java.container.jetty_ext"
	InternalSpringMVCID   = "java.container.spring_mvc"
	InternalWebFluxID     = "java.container.spring_webflux"
	InternalNettyID       = "java.container.netty"
	InternalAgentID       = "java.container.agent"
	InternalRpcID         = "java.container.rpc" //nolint:revive // preserve sibling container constant naming
	InternalSchedulerID   = "java.container.scheduler"
	PluginVer             = "1.1.0"
	DefaultTimeoutMS      = 12000
)

var AllInternalPluginIDs = []string{
	InternalProbePluginID,
	InternalTomcatExtID,
	InternalJettyExtID,
	InternalSpringMVCID,
	InternalWebFluxID,
	InternalNettyID,
	InternalAgentID,
	InternalRpcID,
	InternalSchedulerID,
}

var SupportedComponentTypes = []string{
	"servlet",
	"filter",
	"listener",
	"valve",
	"customizer",
	"websocket",
	"upgrade",
	"handler",
	"interceptor",
	"controller",
	"webflux_filter",
	"webflux_handler_method",
	"webflux_handler_function",
	"scg_global_filter",
	"netty_handler",
	"dubbo_filter",
	"triple_service",
	"grpc_interceptor",
	"grpc_service",
	"xxljob_job_handler",
	"quartz_job",
	"agent",
	"transformer",
}

func IsInternalPluginID(pluginID string) bool {
	trimmed := strings.TrimSpace(pluginID)
	return strings.HasPrefix(trimmed, PluginID+".")
}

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

func (e *Error) ErrorCode() string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(e.Code)
}

type ContextInfo struct {
	Path                  string            `json:"path"`
	DocBase               string            `json:"doc_base,omitempty"`
	State                 string            `json:"state,omitempty"`
	DisplayName           string            `json:"display_name,omitempty"`
	InitParams            map[string]string `json:"init_params,omitempty"`
	Attributes            map[string]string `json:"attributes,omitempty"`
	WelcomeFiles          []string          `json:"welcome_files,omitempty"`
	EffectiveMajorVersion int               `json:"effective_major_version,omitempty"`
	EffectiveMinorVersion int               `json:"effective_minor_version,omitempty"`
}

type ComponentEntry struct {
	ID                string            `json:"id"`
	Type              string            `json:"type"`
	ContextPath       string            `json:"context_path"`
	Scope             string            `json:"scope"`
	Name              string            `json:"name"`
	ClassName         string            `json:"class_name"`
	InstanceClass     string            `json:"instance_class,omitempty"`
	Order             int               `json:"order"`
	URLPatterns       []string          `json:"url_patterns,omitempty"`
	ServletNames      []string          `json:"servlet_names,omitempty"`
	Dispatchers       []string          `json:"dispatchers,omitempty"`
	Interfaces        []string          `json:"interfaces,omitempty"`
	InitParams        map[string]string `json:"init_params,omitempty"`
	LoadOnStartup     int               `json:"load_on_startup"`
	AsyncSupported    bool              `json:"async_supported"`
	Declared          bool              `json:"declared"`
	IsBasic           bool              `json:"is_basic"`
	ListenerKind      string            `json:"listener_kind,omitempty"`
	ClassLoader       string            `json:"class_loader,omitempty"`
	CodeSource        string            `json:"code_source,omitempty"`
	ClassOnDisk       bool              `json:"class_on_disk"`
	ActiveEndpoint    bool              `json:"active_endpoint,omitempty"`
	ClassSHA256       string            `json:"class_sha256,omitempty"`
	ClassSize         int               `json:"class_size,omitempty"`
	ClassMajorVersion int               `json:"class_major_version,omitempty"`
	Suspicious        bool              `json:"suspicious"`
	AnomalyReasons    []string          `json:"anomaly_reasons,omitempty"`
}

type Summary struct {
	ContextCount         int `json:"context_count"`
	TotalCount           int `json:"total_count"`
	ServletCount         int `json:"servlet_count"`
	FilterCount          int `json:"filter_count"`
	ListenerCount        int `json:"listener_count"`
	ValveCount           int `json:"valve_count"`
	CustomizerCount      int `json:"customizer_count,omitempty"`
	WebSocketCount       int `json:"websocket_count,omitempty"`
	UpgradeCount         int `json:"upgrade_count,omitempty"`
	HandlerCount         int `json:"handler_count,omitempty"`
	InterceptorCount     int `json:"interceptor_count,omitempty"`
	ControllerCount      int `json:"controller_count,omitempty"`
	WebFluxFilterCount   int `json:"webflux_filter_count,omitempty"`
	WebFluxHandlerCount  int `json:"webflux_handler_count,omitempty"`
	ScgGlobalFilterCount int `json:"scg_global_filter_count,omitempty"`
	NettyHandlerCount    int `json:"netty_handler_count,omitempty"`
	DubboFilterCount     int `json:"dubbo_filter_count,omitempty"`
	TripleServiceCount   int `json:"triple_service_count,omitempty"`
	GrpcInterceptorCount int `json:"grpc_interceptor_count,omitempty"`
	GrpcServiceCount     int `json:"grpc_service_count,omitempty"`
	XxlJobHandlerCount   int `json:"xxljob_job_handler_count,omitempty"`
	QuartzJobCount       int `json:"quartz_job_count,omitempty"`
	AgentCount           int `json:"agent_count,omitempty"`
	TransformerCount     int `json:"transformer_count,omitempty"`
	SuspiciousCount      int `json:"suspicious_count"`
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

type ProbeResult struct {
	ContainerType string   `json:"container_type"`
	Layers        []string `json:"layers,omitempty"`
}

type InspectRequest struct {
	ContextPath string `json:"context_path,omitempty"`
}

type RemoveRequest struct {
	Type               string   `json:"type"`
	ContextPath        string   `json:"context_path"`
	Scope              string   `json:"scope,omitempty"`
	Name               string   `json:"name,omitempty"`
	ClassName          string   `json:"class_name,omitempty"`
	FilterCtx          string   `json:"filter_context_path,omitempty"`
	RetransformClasses []string `json:"retransform_classes,omitempty"`
	Force              bool     `json:"force,omitempty"`
}

func ValidateRemoveRequest(req RemoveRequest) (RemoveRequest, error) {
	req.Type = strings.ToLower(strings.TrimSpace(req.Type))
	if !slices.Contains(SupportedComponentTypes, req.Type) {
		return req, &Error{
			Code:    "invalid_type",
			Message: fmt.Sprintf("unsupported component type %q (want one of %s)", req.Type, strings.Join(SupportedComponentTypes, ", ")),
		}
	}
	req.ContextPath = normalizeContextPath(req.ContextPath)
	req.Scope = strings.ToLower(strings.TrimSpace(req.Scope))
	switch req.Scope {
	case "", "context", "host", "engine", "connector", "pipeline", "application", "jvm":
	default:
		return req, &Error{
			Code:    "invalid_input",
			Message: fmt.Sprintf("unsupported scope %q (want context, host, engine, connector, pipeline, application, or jvm)", req.Scope),
		}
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
	if len(req.RetransformClasses) > 0 {
		cleaned := make([]string, 0, len(req.RetransformClasses))
		for _, item := range req.RetransformClasses {
			if s := strings.TrimSpace(item); s != "" {
				cleaned = append(cleaned, s)
			}
		}
		req.RetransformClasses = cleaned
	}
	return req, nil
}

func OwningVariantForComponentType(compType string) (variantID, internalPluginID string) {
	switch strings.ToLower(strings.TrimSpace(compType)) {
	case "upgrade":
		return "java5-tomcat-ext", InternalTomcatExtID
	case "handler":
		return "java5-jetty-ext", InternalJettyExtID
	case "interceptor", "controller":
		return "java5-spring-mvc", InternalSpringMVCID
	case "webflux_filter", "webflux_handler_method", "webflux_handler_function", "scg_global_filter":
		return "java5-spring-webflux", InternalWebFluxID
	case "netty_handler":
		return "java5-netty", InternalNettyID
	case "dubbo_filter", "triple_service", "grpc_interceptor", "grpc_service":
		return "java5-rpc", InternalRpcID
	case "xxljob_job_handler", "quartz_job":
		return "java5-scheduler", InternalSchedulerID
	case "agent", "transformer":
		return "java5-agent", InternalAgentID
	default:
		return "", PluginID
	}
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
	Removed       bool             `json:"removed,omitempty"`
	Probe         bool             `json:"probe,omitempty"`
	Layers        []string         `json:"layers,omitempty"`
	Contexts      []ContextInfo    `json:"contexts"`
	Components    []ComponentEntry `json:"components"`
}

func isStandardContainerClass(fqcn string) bool {
	for _, prefix := range []string{
		"org.apache.catalina.",
		"org.apache.coyote.",
		"org.apache.jasper.",
		"org.apache.tomcat.",
		"org.eclipse.jetty.",
		"org.mortbay.jetty.",
		"org.mortbay.http.",
		"io.undertow.",
		"org.wildfly.extension.undertow.",
		"org.jboss.as.web.",
		"org.glassfish.",
		"com.sun.enterprise.web.",
		"weblogic.servlet.",
		"weblogic.websocket.",
		"com.ibm.ws.webcontainer.",
		"com.ibm.wsspi.webcontainer.",
		"io.openliberty.",
		"com.caucho.server.",
		"com.caucho.jsp.",
		"com.tongweb.",
		"com.bes.enterprise.webtier.",
		"com.cvicse.inforsuite.",
		"com.apusic.web.",
		"org.springframework.web.",
		"org.springframework.boot.",
		"org.springframework.cloud.gateway.",
		"reactor.netty.",
		"io.netty.handler.",
		"io.netty.channel.",
		"io.netty.bootstrap.",
		"org.apache.dubbo.",
		"com.alibaba.dubbo.",
		"io.grpc.",
		"com.xxl.job.core.",
		"org.quartz.",
		"jakarta.servlet.",
		"javax.servlet.",
		"jakarta.websocket.",
		"javax.websocket.",
	} {
		if strings.HasPrefix(fqcn, prefix) {
			return true
		}
	}
	return false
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
		if t == "/*" || t == "/**" || t == "/" || t == "*" {
			return true
		}
	}
	return false
}

func scopeSortRank(scope string) int {
	switch scope {
	case "jvm":
		return 0
	case "engine":
		return 1
	case "connector":
		return 2
	case "host":
		return 3
	case "pipeline":
		return 4
	case "context":
		return 5
	case "application":
		return 6
	default:
		return 7
	}
}

func typeSortRank(t string) int {
	switch t {
	case "agent":
		return 0
	case "transformer":
		return 1
	case "customizer":
		return 2
	case "netty_handler":
		return 3
	case "valve":
		return 4
	case "handler":
		return 5
	case "upgrade":
		return 6
	case "filter":
		return 7
	case "webflux_filter":
		return 8
	case "scg_global_filter":
		return 9
	case "listener":
		return 10
	case "websocket":
		return 11
	case "interceptor":
		return 12
	case "servlet":
		return 13
	case "controller":
		return 14
	case "webflux_handler_method":
		return 15
	case "webflux_handler_function":
		return 16
	case "dubbo_filter":
		return 17
	case "triple_service":
		return 18
	case "grpc_interceptor":
		return 19
	case "grpc_service":
		return 20
	case "xxljob_job_handler":
		return 21
	case "quartz_job":
		return 22
	default:
		return 23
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
		if c.ContextPath == "" {
			c.ContextPath = "/"
		}
		if c.Scope == "" {
			c.Scope = "context"
		}
		if c.ID == "" {
			c.ID = fmt.Sprintf("%s:%s:%s:%s:%s:%d", c.Type, c.Scope, c.ContextPath, c.Name, c.ClassName, c.Order)
		}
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
			if c.ClassLoader != "" && c.CodeSource == "" {
				reasons = append(reasons, "missing_code_source")
			}
			if isAnomalousClassLoader(c.ClassLoader, c.CodeSource, c.ClassOnDisk) {
				reasons = append(reasons, "anomalous_class_loader")
			}
			if c.Type == "listener" && !c.Declared {
				reasons = append(reasons, "undeclared_runtime_listener")
			}
			if (c.Type == "filter" || c.Type == "websocket" || c.Type == "upgrade" || c.Type == "handler" || c.Type == "scg_global_filter") && !c.Declared {
				reasons = append(reasons, "undeclared_runtime_filter")
			}
			if c.Type == "agent" && c.InitParams["hook_target"] != "" {
				reasons = append(reasons, "bytecode_hook_agent")
			}
			if c.Type == "transformer" && c.InitParams["hook_target"] != "" {
				reasons = append(reasons, "bytecode_hook_transformer")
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
		case "customizer":
			sum.CustomizerCount++
		case "websocket":
			sum.WebSocketCount++
		case "upgrade":
			sum.UpgradeCount++
		case "handler":
			sum.HandlerCount++
		case "interceptor":
			sum.InterceptorCount++
		case "controller":
			sum.ControllerCount++
		case "webflux_filter":
			sum.WebFluxFilterCount++
		case "webflux_handler_method", "webflux_handler_function":
			sum.WebFluxHandlerCount++
		case "scg_global_filter":
			sum.ScgGlobalFilterCount++
		case "netty_handler":
			sum.NettyHandlerCount++
		case "dubbo_filter":
			sum.DubboFilterCount++
		case "triple_service":
			sum.TripleServiceCount++
		case "grpc_interceptor":
			sum.GrpcInterceptorCount++
		case "grpc_service":
			sum.GrpcServiceCount++
		case "xxljob_job_handler":
			sum.XxlJobHandlerCount++
		case "quartz_job":
			sum.QuartzJobCount++
		case "agent":
			sum.AgentCount++
		case "transformer":
			sum.TransformerCount++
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

	// Deduplicate any identical IDs after multi-layer sort.
	seenIDs := make(map[string]int, len(raw.Components))
	for i := range raw.Components {
		id := raw.Components[i].ID
		if n := seenIDs[id]; n > 0 {
			raw.Components[i].ID = fmt.Sprintf("%s#%d", id, n)
		}
		seenIDs[id]++
	}

	raw.Summary = sum
	return raw
}

func MergeSnapshots(primary *SnapshotResponse, extras ...*SnapshotResponse) *SnapshotResponse {
	out := &SnapshotResponse{
		Contexts:   []ContextInfo{},
		Components: []ComponentEntry{},
	}
	ctxIndex := make(map[string]int)
	compIndex := make(map[string]int)

	appendOne := func(snap *SnapshotResponse, isPrimary bool) {
		if snap == nil {
			return
		}
		if isPrimary || out.ContainerType == "" {
			if snap.ContainerType != "" {
				out.ContainerType = snap.ContainerType
			}
		}
		if isPrimary || out.ServerInfo == "" {
			if snap.ServerInfo != "" {
				out.ServerInfo = snap.ServerInfo
			}
		}
		out.DurationMS += snap.DurationMS
		if snap.Removed {
			out.Removed = true
		}
		for _, c := range snap.Contexts {
			path := normalizeContextPath(c.Path)
			c.Path = path
			if idx, exists := ctxIndex[path]; exists {
				cur := &out.Contexts[idx]
				if cur.DocBase == "" && c.DocBase != "" {
					cur.DocBase = c.DocBase
				}
				if cur.DisplayName == "" && c.DisplayName != "" {
					cur.DisplayName = c.DisplayName
				}
				if cur.State == "" && c.State != "" {
					cur.State = c.State
				}
				if len(cur.InitParams) == 0 && len(c.InitParams) > 0 {
					cur.InitParams = c.InitParams
				}
				if len(cur.Attributes) == 0 && len(c.Attributes) > 0 {
					cur.Attributes = c.Attributes
				}
				if len(cur.WelcomeFiles) == 0 && len(c.WelcomeFiles) > 0 {
					cur.WelcomeFiles = c.WelcomeFiles
				}
				if cur.EffectiveMajorVersion == 0 && c.EffectiveMajorVersion > 0 {
					cur.EffectiveMajorVersion = c.EffectiveMajorVersion
				}
				if cur.EffectiveMinorVersion == 0 && c.EffectiveMinorVersion > 0 {
					cur.EffectiveMinorVersion = c.EffectiveMinorVersion
				}
				continue
			}
			ctxIndex[path] = len(out.Contexts)
			out.Contexts = append(out.Contexts, c)
		}
		for _, comp := range snap.Components {
			key := fmt.Sprintf("%s|%s|%s|%s|%s|%d", comp.Type, comp.Scope, comp.ContextPath, comp.Name, comp.ClassName, comp.Order)
			if comp.Type == "transformer" {
				if hash := strings.TrimSpace(comp.InitParams["transformer_hash"]); hash != "" {
					key = fmt.Sprintf("%s|%s|%s|%s|%s", comp.Type, comp.Scope, comp.ContextPath, comp.ClassName, hash)
				} else {
					key = fmt.Sprintf("%s|%s|%s|%s|%s", comp.Type, comp.Scope, comp.ContextPath, comp.Name, comp.ClassName)
				}
			}
			if idx, exists := compIndex[key]; exists {
				cur := &out.Components[idx]
				if cur.ClassSHA256 == "" && comp.ClassSHA256 != "" {
					cur.ClassSHA256 = comp.ClassSHA256
				}
				if cur.ClassSize == 0 && comp.ClassSize > 0 {
					cur.ClassSize = comp.ClassSize
				}
				if cur.ClassMajorVersion == 0 && comp.ClassMajorVersion > 0 {
					cur.ClassMajorVersion = comp.ClassMajorVersion
				}
				if cur.ClassLoader == "" && comp.ClassLoader != "" {
					cur.ClassLoader = comp.ClassLoader
				}
				if cur.CodeSource == "" && comp.CodeSource != "" {
					cur.CodeSource = comp.CodeSource
				}
				if len(comp.InitParams) > 0 {
					if cur.InitParams == nil {
						cur.InitParams = make(map[string]string, len(comp.InitParams))
					}
					for k, v := range comp.InitParams {
						if _, ok := cur.InitParams[k]; !ok && v != "" {
							cur.InitParams[k] = v
						}
					}
				}
				continue
			}
			compIndex[key] = len(out.Components)
			out.Components = append(out.Components, comp)
		}
	}

	appendOne(primary, true)
	for _, extra := range extras {
		appendOne(extra, false)
	}
	return AnalyzeAndSummarize(out)
}

func decodeRawPayload(data map[string]any) (*rawPayload, error) {
	if ntlv.ScalarString(data["ok"]) != "1" {
		code := strings.TrimSpace(ntlv.ScalarString(data["error_code"]))
		if code == "" {
			code = "container_error"
		}
		msg := strings.TrimSpace(ntlv.ScalarString(data["error_message"]))
		if msg == "" {
			msg = strings.TrimSpace(ntlv.ScalarString(data["error"]))
		}
		return nil, &Error{
			Code:    code,
			Message: msg,
		}
	}

	zFlag := strings.TrimSpace(ntlv.ScalarString(data["z"]))
	rawField := data["d"]
	if rawField == nil {
		rawField = data["data"]
	}
	var rawBytes []byte
	switch x := rawField.(type) {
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
	return &parsed, nil
}

func DecodeResponseData(data map[string]any, fallbackDurMS int64) (*SnapshotResponse, error) {
	parsed, err := decodeRawPayload(data)
	if err != nil {
		return nil, err
	}
	resp := &SnapshotResponse{
		ContainerType: parsed.ContainerType,
		ServerInfo:    parsed.ServerInfo,
		DurationMS:    fallbackDurMS,
		Removed:       parsed.Removed || ntlv.ScalarString(data["removed"]) == "1",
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
	pc       session.EndpointSession
	pluginID string
	payload  []byte
	sha256   []byte
	entry    string
	isLayer  bool
}

func NewClient(pc session.EndpointSession, payload []byte, entry string) *Client {
	return NewLayerClient(pc, PluginID, payload, entry, false)
}

func NewLayerClient(pc session.EndpointSession, pluginID string, payload []byte, entry string, isLayer bool) *Client {
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		pid = PluginID
	}
	return &Client{
		pc:       pc,
		pluginID: pid,
		payload:  payload,
		sha256:   session.ComputePluginSHA256(payload),
		entry:    entry,
		isLayer:  isLayer,
	}
}

func (c *Client) Probe(ctx context.Context) (*ProbeResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	resp, err := c.pc.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID:  c.pluginID,
		PluginVer: PluginVer,
		Payload:   c.payload,
		SHA256:    c.sha256,
		Entry:     c.entry,
		Args: map[string]any{
			"a":          "probe",
			"probe_only": "1",
		},
		TimeoutMS: DefaultTimeoutMS,
	})
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, &Error{Code: resp.ErrorCode, Message: resp.ErrorMessage}
	}
	parsed, err := decodeRawPayload(resp.Data)
	if err != nil {
		return nil, err
	}
	return &ProbeResult{
		ContainerType: strings.TrimSpace(parsed.ContainerType),
		Layers:        parsed.Layers,
	}, nil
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
	if c.isLayer {
		args["layer"] = "1"
	}
	resp, err := c.pc.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID:  c.pluginID,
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
	if len(norm.RetransformClasses) > 0 {
		args["rc"] = strings.Join(norm.RetransformClasses, ",")
	}
	if norm.Force {
		args["force"] = "1"
	}
	if c.isLayer {
		args["layer"] = "1"
	}
	resp, err := c.pc.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID:  c.pluginID,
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
