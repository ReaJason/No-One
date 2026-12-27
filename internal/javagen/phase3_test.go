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
		{"c2_dubbo_triple", "dubbo", "triple_service", 17},
		{"c2_grpc_interceptor", "grpc", "grpc_interceptor", 21},
		{"c2_grpc_service", "grpc", "grpc_service", 21},
		{"c2_scg_global_filter", "spring_cloud_gateway", "scg_global_filter", 25},
		{"c2_webflux_scg_compat", "spring_webflux", "scg_global_filter", 17},
		{"c2_xxljob_handler", "xxljob", "xxljob_job_handler", 17},
		{"c2_quartz_job", "quartz", "quartz_job", 17},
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
