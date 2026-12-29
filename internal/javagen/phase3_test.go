package javagen

import (
	"errors"
	"slices"
	"testing"
)

func TestPhase3C1C2C3CatalogAndValidation(t *testing.T) {
	if !slices.Equal(SupportedCompilerReleases(), []int{5, 6, 7, 8, 11, 17, 21, 25}) {
		t.Fatalf("SupportedCompilerReleases = %v", SupportedCompilerReleases())
	}
	if !slices.Equal(SupportedTargetJDKs(), []int{6, 8, 11, 17, 21, 25}) {
		t.Fatalf("SupportedTargetJDKs = %v", SupportedTargetJDKs())
	}

	validCases := []struct {
		name      string
		container string
		component string
		jdk       int
	}{
		{"c1_tomcat_websocket", "tomcat", "websocket", 17},
		{"c1_tomcat_jakarta_websocket", "tomcat", "jakarta_websocket", 25},
		{"c1_tomcat_upgrade", "tomcat", "upgrade", 17},
		{"c1_tomcat_proxy_valve", "tomcat", "proxy_valve", 8},
		{"c1_tomcat_jakarta_proxy_valve", "tomcat", "jakarta_proxy_valve", 21},
		{"c1_jetty_handler", "jetty", "handler", 11},
		{"c1_jetty_jakarta_handler", "jetty", "jakarta_handler", 25},
		{"c1_weblogic_agent", "weblogic", "weblogic_agent_servlet_context", 8},
		{"c1_weblogic_alias", "weblogic", "AgentServletContext", 8},
		{"c1_websphere_agent", "websphere", "was_agent_filter_manager", 8},
		{"c1_websphere_alias", "websphere", "AgentFilterManager", 8},
		{"c2_dubbo_filter", "dubbo", "dubbo_filter", 17},
		{"c2_dubbo_exporter", "dubbo", "dubbo_exporter", 17},
		{"c2_dubbo_exporter_alias", "dubbo", "DubboExporter", 17},
		{"c2_dubbo_service", "dubbo", "dubbo_service", 17},
		{"c2_dubbo_service_alias", "dubbo", "DubboService", 17},
		{"c2_dubbo_triple", "dubbo", "triple_service", 17},
		{"c2_grpc_interceptor", "grpc", "grpc_interceptor", 21},
		{"c2_grpc_service", "grpc", "grpc_service", 21},
		{"c2_scg_global_filter", "spring_cloud_gateway", "scg_global_filter", 25},
		{"c2_webflux_scg_compat", "spring_webflux", "scg_global_filter", 17},
		{"c2_xxljob_handler", "xxljob", "xxljob_job_handler", 17},
		{"c2_quartz_job", "quartz", "quartz_job", 17},
		{"c2_dubbo_filter_default_jdk", "dubbo", "dubbo_filter", 0},
		{"c2_dubbo_exporter_default_jdk", "dubbo", "dubbo_exporter", 0},
		{"c2_dubbo_service_default_jdk", "dubbo", "dubbo_service", 0},
		{"c2_dubbo_triple_default_jdk", "dubbo", "triple_service", 0},
		{"c2_grpc_interceptor_default_jdk", "grpc", "grpc_interceptor", 0},
		{"c2_grpc_service_default_jdk", "grpc", "grpc_service", 0},
		{"c2_scg_global_filter_default_jdk", "spring_cloud_gateway", "scg_global_filter", 0},
		{"c2_webflux_scg_default_jdk", "spring_webflux", "scg_global_filter", 0},
		{"c2_xxljob_handler_default_jdk", "xxljob", "xxljob_job_handler", 0},
		{"c2_quartz_job_default_jdk", "quartz", "quartz_job", 0},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateOptions(JavaOptions{
				Container:    tc.container,
				Component:    tc.component,
				TargetJDK:    tc.jdk,
				Packer:       "class",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "secret"},
			})
			if err != nil {
				t.Fatalf("ValidateOptions(%s/%s/jdk%d) failed: %v", tc.container, tc.component, tc.jdk, err)
			}
		})
	}

	invalidCases := []struct {
		name      string
		container string
		component string
		jdk       int
	}{
		{"upgrade_on_jetty_invalid", "jetty", "upgrade", 17},
		{"handler_on_tomcat_invalid", "tomcat", "handler", 17},
		{"dubbo_filter_on_grpc_invalid", "grpc", "dubbo_filter", 17},
		{"quartz_job_on_xxljob_invalid", "xxljob", "quartz_job", 17},
		{"unsupported_jdk_24", "tomcat", "filter", 24},
		{"dubbo_filter_jdk6_invalid", "dubbo", "dubbo_filter", 6},
		{"dubbo_exporter_jdk6_invalid", "dubbo", "dubbo_exporter", 6},
		{"dubbo_service_jdk6_invalid", "dubbo", "dubbo_service", 6},
		{"dubbo_triple_jdk6_invalid", "dubbo", "triple_service", 6},
		{"grpc_interceptor_jdk6_invalid", "grpc", "grpc_interceptor", 6},
		{"grpc_service_jdk6_invalid", "grpc", "grpc_service", 6},
		{"scg_global_filter_jdk6_invalid", "spring_cloud_gateway", "scg_global_filter", 6},
		{"webflux_scg_global_filter_jdk6_invalid", "spring_webflux", "scg_global_filter", 6},
		{"xxljob_handler_jdk6_invalid", "xxljob", "xxljob_job_handler", 6},
		{"xxljob_netty_handler_jdk6_invalid", "xxljob", "xxljob_netty_handler", 6},
		{"quartz_job_jdk6_invalid", "quartz", "quartz_job", 6},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateOptions(JavaOptions{
				Container:    tc.container,
				Component:    tc.component,
				TargetJDK:    tc.jdk,
				Packer:       "class",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "secret"},
			})
			if !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("expected ErrInvalidInput for %s/%s/jdk%d, got %v", tc.container, tc.component, tc.jdk, err)
			}
		})
	}

	// Probe is not supported on non-servlet C2 containers
	for _, cont := range []string{"dubbo", "grpc", "quartz", "spring_cloud_gateway"} {
		comp := map[string]string{
			"dubbo":                "dubbo_filter",
			"grpc":                 "grpc_interceptor",
			"quartz":               "quartz_job",
			"spring_cloud_gateway": "scg_global_filter",
		}[cont]
		err := ValidateOptions(JavaOptions{
			Container:    cont,
			Component:    comp,
			TargetJDK:    17,
			Packer:       "class",
			TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "secret"},
			Probe:        &ProbeOptions{Enabled: true, Method: "ResponseBody"},
		})
		if !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("expected probe rejection on %s/%s, got %v", cont, comp, err)
		}
	}
}
