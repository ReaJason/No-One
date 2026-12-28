package javacontainer

import (
	"bytes"
	"compress/gzip"
	"errors"
	"testing"

	"noone/internal/pluginclient"
)

func TestAnalyzeAndSummarizeDetectsAnomalies(t *testing.T) {
	raw := &SnapshotResponse{
		ContainerType: "tomcat",
		ServerInfo:    "Apache Tomcat/10.1.34",
		Contexts:      []ContextInfo{{Path: "/", State: "STARTED"}},
		Components: []ComponentEntry{
			{
				ID:          "filter:/:WsFilter",
				Type:        "filter",
				ContextPath: "/",
				Scope:       "context",
				Name:        "WsFilter",
				ClassName:   "org.apache.tomcat.websocket.server.WsFilter",
				Order:       0,
				URLPatterns: []string{"/*"},
				Declared:    true,
				ClassLoader: "java.net.URLClassLoader",
				CodeSource:  "file:/usr/local/tomcat/lib/tomcat-websocket.jar",
				ClassOnDisk: true,
			},
			{
				ID:            "filter:/:memFilter",
				Type:          "filter",
				ContextPath:   "/",
				Scope:         "context",
				Name:          "memFilter",
				ClassName:     "com.probe.MemFilter",
				InstanceClass: "com.probe.MemFilter",
				Order:         1,
				URLPatterns:   []string{"/*"},
				Declared:      false,
				ClassLoader:   "com.sun.org.apache.xalan.internal.xsltc.trax.TemplatesImpl$TransletClassLoader",
				CodeSource:    "",
				ClassOnDisk:   false,
			},
			{
				ID:          "listener:/:event:0:com.probe.DynListener",
				Type:        "listener",
				ContextPath: "/",
				Scope:       "context",
				Name:        "DynListener",
				ClassName:   "com.probe.DynListener",
				Order:       0,
				Declared:    false,
				ClassLoader: "org.apache.catalina.loader.ParallelWebappClassLoader",
				CodeSource:  "file:/app/WEB-INF/classes/",
				ClassOnDisk: true,
			},
			{
				ID:          "servlet:/:unloaded",
				Type:        "servlet",
				ContextPath: "/",
				Scope:       "context",
				Name:        "unloaded",
				ClassName:   "com.example.UnloadedServlet",
				Order:       0,
				Declared:    true,
				ClassLoader: "",
				CodeSource:  "",
				ClassOnDisk: true,
			},
		},
	}

	got := AnalyzeAndSummarize(raw)
	if got.Summary.TotalCount != 4 || got.Summary.FilterCount != 2 || got.Summary.ListenerCount != 1 || got.Summary.ServletCount != 1 {
		t.Fatalf("unexpected summary counts: %+v", got.Summary)
	}
	if got.Summary.SuspiciousCount != 2 {
		t.Fatalf("suspicious_count = %d, want 2", got.Summary.SuspiciousCount)
	}

	byID := map[string]ComponentEntry{}
	for _, c := range got.Components {
		byID[c.ID] = c
	}

	if byID["filter:/:WsFilter"].Suspicious {
		t.Errorf("standard WsFilter should not be flagged suspicious: %+v", byID["filter:/:WsFilter"].AnomalyReasons)
	}
	if byID["servlet:/:unloaded"].Suspicious {
		t.Errorf("unloaded declarative servlet should not be flagged suspicious: %+v", byID["servlet:/:unloaded"].AnomalyReasons)
	}
	memReasons := byID["filter:/:memFilter"].AnomalyReasons
	if len(memReasons) < 4 {
		t.Errorf("expected >=4 anomaly reasons on memFilter, got %v", memReasons)
	}
	dynReasons := byID["listener:/:event:0:com.probe.DynListener"].AnomalyReasons
	if len(dynReasons) != 1 || dynReasons[0] != "undeclared_runtime_listener" {
		t.Errorf("expected undeclared_runtime_listener on DynListener, got %v", dynReasons)
	}
}

func TestDecodeResponseDataGzipAndErrors(t *testing.T) {
	jsonBody := `{"container_type":"tomcat","server_info":"Apache Tomcat/10.1","contexts":[{"path":"/","init_params":{"debug":"0"},"attributes":{"app":"demo"},"welcome_files":["index.jsp"],"effective_major_version":4,"effective_minor_version":0}],"components":[{"id":"valve:context:/:0:StandardContextValve","type":"valve","context_path":"/","scope":"context","name":"StandardContextValve","class_name":"org.apache.catalina.core.StandardContextValve","is_basic":true,"class_on_disk":true,"code_source":"file:/catalina.jar","class_sha256":"abc123","class_size":2048,"class_major_version":52}]}`
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write([]byte(jsonBody)); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}

	resp, err := DecodeResponseData(map[string]any{
		"ok":      "1",
		"ct":      "tomcat",
		"si":      "Apache Tomcat/10.1",
		"z":       "g",
		"removed": "1",
		"d":       buf.Bytes(),
	}, 42)
	if err != nil {
		t.Fatalf("DecodeResponseData gzip: %v", err)
	}
	if !resp.Removed || resp.DurationMS != 42 || resp.Summary.ValveCount != 1 || !resp.Components[0].IsBasic {
		t.Fatalf("unexpected decoded response: %+v", resp)
	}
	if resp.Contexts[0].InitParams["debug"] != "0" || resp.Contexts[0].Attributes["app"] != "demo" ||
		len(resp.Contexts[0].WelcomeFiles) != 1 || resp.Contexts[0].EffectiveMajorVersion != 4 {
		t.Fatalf("enriched context fields were not decoded: %+v", resp.Contexts[0])
	}
	if resp.Components[0].ClassSHA256 != "abc123" || resp.Components[0].ClassSize != 2048 || resp.Components[0].ClassMajorVersion != 52 {
		t.Fatalf("enriched component class fields were not decoded: %+v", resp.Components[0])
	}

	_, err = DecodeResponseData(map[string]any{
		"ok":            "0",
		"error_code":    "cannot_remove_basic_valve",
		"error_message": "protected",
	}, 1)
	if jerr, ok := errors.AsType[*Error](err); !ok || jerr.Code != "cannot_remove_basic_valve" {
		t.Fatalf("expected cannot_remove_basic_valve, got %v", err)
	}
}

func TestValidateRemoveRequest(t *testing.T) {
	if _, err := ValidateRemoveRequest(RemoveRequest{Type: "bean", Name: "x"}); err == nil {
		t.Fatal("expected invalid_type error")
	}
	if _, err := ValidateRemoveRequest(RemoveRequest{Type: "filter", ContextPath: "/"}); err == nil {
		t.Fatal("expected invalid_input error for missing filter name")
	}
	norm, err := ValidateRemoveRequest(RemoveRequest{Type: "valve", ContextPath: "app/", Scope: "HOST", ClassName: "org.example.MyValve"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if norm.ContextPath != "/app" || norm.Scope != "host" {
		t.Fatalf("unexpected normalized request: %+v", norm)
	}
	for _, extType := range []string{
		"customizer", "websocket", "interceptor", "controller",
		"webflux_filter", "webflux_handler_method", "webflux_handler_function",
		"netty_handler", "agent",
	} {
		if _, err := ValidateRemoveRequest(RemoveRequest{Type: extType, ContextPath: "/", ClassName: "com.probe.TestShell"}); err != nil {
			t.Fatalf("ValidateRemoveRequest(%s): %v", extType, err)
		}
	}
}

func TestMergeSnapshotsMultiLayerComposition(t *testing.T) {
	primary := &SnapshotResponse{
		ContainerType: "tomcat",
		ServerInfo:    "Apache Tomcat/10.1.34",
		DurationMS:    12,
		Contexts:      []ContextInfo{{Path: "/", DocBase: "/app", State: "STARTED", DisplayName: "root"}},
		Components: []ComponentEntry{
			{
				Type:        "servlet",
				ContextPath: "/",
				Scope:       "context",
				Name:        "spring",
				ClassName:   "org.springframework.web.servlet.DispatcherServlet",
				ClassOnDisk: true,
				CodeSource:  "file:/lib/spring-webmvc.jar",
			},
		},
	}
	springLayer := &SnapshotResponse{
		ContainerType: "spring_mvc",
		ServerInfo:    "Spring WebMVC/6.1.14",
		DurationMS:    5,
		Contexts:      []ContextInfo{{Path: "/", State: "ACTIVE"}},
		Components: []ComponentEntry{
			{
				Type:           "interceptor",
				ContextPath:    "/",
				Scope:          "application",
				Name:           "requestMappingHandlerMapping#0",
				ClassName:      "com.probe.MemInterceptor",
				InstanceClass:  "com.probe.MemInterceptor",
				URLPatterns:    []string{"/**"},
				ClassLoader:    "com.noone.AdapterLoader",
				ClassOnDisk:    false,
				ActiveEndpoint: true,
			},
			{
				Type:        "controller",
				ContextPath: "/",
				Scope:       "application",
				Name:        "BusinessController#noone",
				ClassName:   "SpringMvcFixture$BusinessController",
				URLPatterns: []string{"/noone"},
				ClassLoader: "jdk.internal.loader.ClassLoaders$AppClassLoader",
				CodeSource:  "file:/app/",
				ClassOnDisk: true,
			},
		},
	}
	agentLayer := &SnapshotResponse{
		ContainerType: "agent",
		ServerInfo:    "JVM 17",
		DurationMS:    3,
		Components: []ComponentEntry{
			{
				Type:        "agent",
				ContextPath: "/",
				Scope:       "jvm",
				Name:        "HookShell",
				ClassName:   "com.probe.HookShell",
				InitParams:  map[string]string{"hook_target": "org.apache.catalina.core.ApplicationFilterChain#doFilter"},
				ClassOnDisk: false,
			},
		},
	}

	merged := MergeSnapshots(primary, springLayer, agentLayer)
	if merged.ContainerType != "tomcat" || merged.ServerInfo != "Apache Tomcat/10.1.34" {
		t.Fatalf("merged header = (%q, %q), want tomcat", merged.ContainerType, merged.ServerInfo)
	}
	if merged.Summary.ContextCount != 1 || merged.Contexts[0].DocBase != "/app" {
		t.Fatalf("merged contexts = %+v", merged.Contexts)
	}
	if merged.Summary.TotalCount != 4 ||
		merged.Summary.ServletCount != 1 ||
		merged.Summary.InterceptorCount != 1 ||
		merged.Summary.ControllerCount != 1 ||
		merged.Summary.AgentCount != 1 ||
		merged.Summary.SuspiciousCount != 2 {
		t.Fatalf("unexpected merged summary: %+v", merged.Summary)
	}
}

func TestMergeSnapshotsPreservesEnrichedContextAndClassMetadata(t *testing.T) {
	primary := &SnapshotResponse{
		ContainerType: "tomcat",
		ServerInfo:    "Apache Tomcat/10.1.34",
		Contexts:      []ContextInfo{{Path: "/", State: "STARTED"}},
		Components: []ComponentEntry{
			{
				Type:        "filter",
				ContextPath: "/",
				Scope:       "context",
				Name:        "authFilter",
				ClassName:   "com.example.AuthFilter",
				Order:       0,
				ClassOnDisk: true,
				CodeSource:  "file:/app.war",
			},
		},
	}
	extra := &SnapshotResponse{
		ContainerType: "spring_mvc",
		Contexts: []ContextInfo{{
			Path:                  "/",
			InitParams:            map[string]string{"env": "lab"},
			Attributes:            map[string]string{"app": "demo"},
			WelcomeFiles:          []string{"index.jsp"},
			EffectiveMajorVersion: 6,
			EffectiveMinorVersion: 0,
		}},
		Components: []ComponentEntry{
			{
				Type:              "filter",
				ContextPath:       "/",
				Scope:             "context",
				Name:              "authFilter",
				ClassName:         "com.example.AuthFilter",
				Order:             0,
				ClassSHA256:       "deadbeef",
				ClassSize:         1024,
				ClassMajorVersion: 55,
			},
		},
	}
	merged := MergeSnapshots(primary, extra)
	ctxInfo := merged.Contexts[0]
	if ctxInfo.InitParams["env"] != "lab" || ctxInfo.Attributes["app"] != "demo" ||
		len(ctxInfo.WelcomeFiles) != 1 || ctxInfo.WelcomeFiles[0] != "index.jsp" ||
		ctxInfo.EffectiveMajorVersion != 6 {
		t.Fatalf("enriched context metadata not preserved during merge: %+v", ctxInfo)
	}
	comp := merged.Components[0]
	if comp.ClassSHA256 != "deadbeef" || comp.ClassSize != 1024 || comp.ClassMajorVersion != 55 {
		t.Fatalf("enriched component class fingerprint not preserved during merge: %+v", comp)
	}
}

func TestDecodeResponseDataOversizedGzipReturnsPayloadTooLarge(t *testing.T) {
	var buf bytes.Buffer
	gw, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		t.Fatalf("gzip.NewWriterLevel: %v", err)
	}
	chunk := bytes.Repeat([]byte{'a'}, 64*1024)
	remaining := pluginclient.DefaultMaxDecompressedBytes + 1
	for remaining > 0 {
		n := min(remaining, len(chunk))
		if _, err := gw.Write(chunk[:n]); err != nil {
			t.Fatalf("gzip write: %v", err)
		}
		remaining -= n
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}

	_, err = DecodeResponseData(map[string]any{
		"ok": "1",
		"z":  "g",
		"d":  buf.Bytes(),
	}, 10)
	if err == nil {
		t.Fatal("expected payload_too_large error for >32 MiB gzip payload")
	}
	ce, ok := errors.AsType[*Error](err)
	if !ok || ce.Code != "payload_too_large" {
		t.Fatalf("got error %v, want *Error with Code=payload_too_large", err)
	}
}
