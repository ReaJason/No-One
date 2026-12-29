package javacontainer

import (
	"slices"
	"testing"
)

func TestPhase3InternalPluginIDsAndVariantMappings(t *testing.T) {
	for _, id := range []string{
		InternalProbePluginID,
		InternalTomcatExtID,
		InternalJettyExtID,
		InternalSpringMVCID,
		InternalWebFluxID,
		InternalNettyID,
		InternalAgentID,
		InternalRpcID,
		InternalSchedulerID,
	} {
		if !slices.Contains(AllInternalPluginIDs, id) {
			t.Errorf("AllInternalPluginIDs missing %q", id)
		}
		if !IsInternalPluginID(id) {
			t.Errorf("IsInternalPluginID(%q) = false", id)
		}
	}

	cases := []struct {
		compType    string
		wantVariant string
		wantSlot    string
	}{
		{"upgrade", "java5-tomcat-ext", InternalTomcatExtID},
		{"handler", "java5-jetty-ext", InternalJettyExtID},
		{"scg_global_filter", "java5-spring-webflux", InternalWebFluxID},
		{"dubbo_filter", "java5-rpc", InternalRpcID},
		{"dubbo_exporter", "java5-rpc", InternalRpcID},
		{"dubbo_service", "java5-rpc", InternalRpcID},
		{"triple_service", "java5-rpc", InternalRpcID},
		{"grpc_interceptor", "java5-rpc", InternalRpcID},
		{"grpc_service", "java5-rpc", InternalRpcID},
		{"xxljob_job_handler", "java5-scheduler", InternalSchedulerID},
		{"quartz_job", "java5-scheduler", InternalSchedulerID},
		{"interceptor", "java5-spring-mvc", InternalSpringMVCID},
		{"netty_handler", "java5-netty", InternalNettyID},
		{"transformer", "java5-agent", InternalAgentID},
		{"servlet", "", PluginID},
	}
	for _, tc := range cases {
		v, s := OwningVariantForComponentType(tc.compType)
		if v != tc.wantVariant || s != tc.wantSlot {
			t.Errorf("OwningVariantForComponentType(%q) = (%q, %q), want (%q, %q)",
				tc.compType, v, s, tc.wantVariant, tc.wantSlot)
		}
		if _, err := ValidateRemoveRequest(RemoveRequest{
			Type:        tc.compType,
			ContextPath: "/",
			Name:        "TestComponent",
			ClassName:   "com.example.TestComponent",
		}); err != nil {
			t.Errorf("ValidateRemoveRequest(%q): %v", tc.compType, err)
		}
	}
}

func TestPhase3SummaryCountsAndMultiLayerMerge(t *testing.T) {
	tomcatExt := &SnapshotResponse{
		ContainerType: "tomcat",
		ServerInfo:    "Apache Tomcat/10.1.34",
		Contexts:      []ContextInfo{{Path: "/", State: "STARTED"}},
		Components: []ComponentEntry{
			{Type: "upgrade", ContextPath: "/", Scope: "connector", Name: "MemUpgrade", ClassName: "com.probe.MemUpgrade", ClassOnDisk: false},
			{Type: "websocket", ContextPath: "/", Scope: "context", Name: "/ws/cmd", ClassName: "com.probe.WsShell", ClassOnDisk: false, Declared: false},
		},
	}
	jettyExt := &SnapshotResponse{
		ContainerType: "jetty",
		Components: []ComponentEntry{
			{Type: "handler", ContextPath: "/", Scope: "engine", Name: "MemHandler", ClassName: "com.probe.MemHandler", ClassOnDisk: false, Declared: false},
		},
	}
	rpc := &SnapshotResponse{
		ContainerType: "rpc",
		Components: []ComponentEntry{
			{Type: "dubbo_filter", ContextPath: "/", Scope: "application", Name: "nooneFilter", ClassName: "com.probe.DubboShell", ClassOnDisk: false},
			{Type: "dubbo_exporter", ContextPath: "/", Scope: "application", Name: "nooneDubboExporter", ClassName: "com.probe.DubboExporterShell", ClassOnDisk: false},
			{Type: "dubbo_service", ContextPath: "/", Scope: "application", Name: "nooneDubboService", ClassName: "com.probe.DubboServiceShell", ClassOnDisk: false},
			{Type: "triple_service", ContextPath: "/", Scope: "application", Name: "triSvc", ClassName: "org.apache.dubbo.rpc.protocol.tri.StandardTriple", ClassOnDisk: true, CodeSource: "file:/dubbo.jar"},
			{Type: "grpc_interceptor", ContextPath: "/", Scope: "application", Name: "grpcIc", ClassName: "com.probe.GrpcShell", ClassOnDisk: false},
			{Type: "grpc_service", ContextPath: "/", Scope: "application", Name: "grpcSvc", ClassName: "io.grpc.health.HealthService", ClassOnDisk: true, CodeSource: "file:/grpc.jar"},
		},
	}
	scheduler := &SnapshotResponse{
		ContainerType: "scheduler",
		Components: []ComponentEntry{
			{Type: "xxljob_job_handler", ContextPath: "/", Scope: "application", Name: "cmdJob", ClassName: "com.probe.JobShell", ClassOnDisk: false},
			{Type: "quartz_job", ContextPath: "/", Scope: "application", Name: "cronJob", ClassName: "org.quartz.jobs.NoOpJob", ClassOnDisk: true, CodeSource: "file:/quartz.jar"},
		},
	}
	scg := &SnapshotResponse{
		ContainerType: "spring_webflux",
		Components: []ComponentEntry{
			{Type: "scg_global_filter", ContextPath: "/", Scope: "application", Name: "scgMem", ClassName: "com.probe.ScgShell", ClassOnDisk: false, Declared: false},
		},
	}

	merged := MergeSnapshots(tomcatExt, jettyExt, rpc, scheduler, scg)
	if merged.Summary.TotalCount != 12 ||
		merged.Summary.UpgradeCount != 1 ||
		merged.Summary.WebSocketCount != 1 ||
		merged.Summary.HandlerCount != 1 ||
		merged.Summary.DubboFilterCount != 1 ||
		merged.Summary.DubboExporterCount != 1 ||
		merged.Summary.DubboServiceCount != 1 ||
		merged.Summary.TripleServiceCount != 1 ||
		merged.Summary.GrpcInterceptorCount != 1 ||
		merged.Summary.GrpcServiceCount != 1 ||
		merged.Summary.XxlJobHandlerCount != 1 ||
		merged.Summary.QuartzJobCount != 1 ||
		merged.Summary.ScgGlobalFilterCount != 1 {
		t.Fatalf("unexpected phase3 summary: %+v", merged.Summary)
	}
	// Disk-backed standard triple_service, grpc_service, quartz_job must NOT be suspicious (3 clean, 9 suspicious)
	if merged.Summary.SuspiciousCount != 9 {
		t.Fatalf("suspicious_count = %d, want 9", merged.Summary.SuspiciousCount)
	}
}
