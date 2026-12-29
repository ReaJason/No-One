package integration_test

import "testing"

var dubboExtendedMatrixTargets = []extendedMatrixTarget{
	{server: "dubbo", version: "2.5.10", jdk: 8, dependencyGroup: "com.alibaba", components: []string{"dubbo_filter", "dubbo_exporter", "dubbo_service"}},
	{server: "dubbo", version: "2.6.12", jdk: 8, dependencyGroup: "com.alibaba", components: []string{"dubbo_filter", "dubbo_exporter", "dubbo_service"}},
	{server: "dubbo", version: "2.7.23", jdk: 8, dependencyGroup: "org.apache.dubbo", components: []string{"dubbo_filter", "dubbo_exporter", "dubbo_service"}},
	{server: "dubbo", version: "2.7.23", jdk: 17, dependencyGroup: "org.apache.dubbo", components: []string{"dubbo_filter", "dubbo_exporter", "dubbo_service"}},
	{server: "dubbo", version: "3.0.15", jdk: 8, dependencyGroup: "org.apache.dubbo", components: []string{"dubbo_filter", "dubbo_exporter", "dubbo_service", "triple_service"}},
	{server: "dubbo", version: "3.1.11", jdk: 17, dependencyGroup: "org.apache.dubbo", components: []string{"dubbo_filter", "dubbo_exporter", "dubbo_service", "triple_service"}},
	{server: "dubbo", version: "3.2.20", jdk: 17, dependencyGroup: "org.apache.dubbo", components: []string{"dubbo_filter", "dubbo_exporter", "dubbo_service", "triple_service"}},
	{server: "dubbo", version: "3.3.8", jdk: 21, dependencyGroup: "org.apache.dubbo", components: []string{"dubbo_filter", "dubbo_exporter", "dubbo_service", "triple_service"}},
}

var grpcExtendedMatrixTargets = []extendedMatrixTarget{
	{server: "grpc", version: "1.16.1", jdk: 8, components: []string{"grpc_interceptor", "grpc_service"}},
	{server: "grpc", version: "1.21.0", jdk: 8, components: []string{"grpc_interceptor", "grpc_service"}},
	{server: "grpc", version: "1.30.2", jdk: 11, components: []string{"grpc_interceptor", "grpc_service"}},
	{server: "grpc", version: "1.39.0", jdk: 8, components: []string{"grpc_interceptor", "grpc_service"}},
	{server: "grpc", version: "1.45.3", jdk: 17, components: []string{"grpc_interceptor", "grpc_service"}},
	{server: "grpc", version: "1.50.3", jdk: 11, components: []string{"grpc_interceptor", "grpc_service"}},
	{server: "grpc", version: "1.60.2", jdk: 17, components: []string{"grpc_interceptor", "grpc_service"}},
	{server: "grpc", version: "1.68.1", jdk: 17, components: []string{"grpc_interceptor", "grpc_service"}},
	{server: "grpc", version: "1.76.3", jdk: 17, components: []string{"grpc_interceptor", "grpc_service"}},
	{server: "grpc", version: "1.86.0", jdk: 21, components: []string{"grpc_interceptor", "grpc_service"}},
}

var scgExtendedMatrixTargets = []extendedMatrixTarget{
	{server: "scg", version: "2.2.10.RELEASE", bootVersion: "2.3.12.RELEASE", jdk: 8, gatewayArtifact: "spring-cloud-gateway-server", components: []string{"scg_global_filter"}},
	{server: "scg", version: "3.0.8", bootVersion: "2.4.13", jdk: 11, gatewayArtifact: "spring-cloud-gateway-server", components: []string{"scg_global_filter"}},
	{server: "scg", version: "3.1.10", bootVersion: "2.6.15", jdk: 17, gatewayArtifact: "spring-cloud-gateway-server", components: []string{"scg_global_filter"}},
	{server: "scg", version: "4.0.9", bootVersion: "3.0.13", jdk: 17, gatewayArtifact: "spring-cloud-gateway-server", components: []string{"scg_global_filter"}},
	{server: "scg", version: "4.1.9", bootVersion: "3.3.13", jdk: 21, gatewayArtifact: "spring-cloud-gateway-server", components: []string{"scg_global_filter"}},
	{server: "scg", version: "4.2.7", bootVersion: "3.4.12", jdk: 21, gatewayArtifact: "spring-cloud-gateway-server", components: []string{"scg_global_filter"}},
	{server: "scg", version: "4.3.5", bootVersion: "3.5.15", jdk: 17, gatewayArtifact: "spring-cloud-gateway-server", components: []string{"scg_global_filter"}},
	{server: "scg", version: "5.0.6", bootVersion: "4.0.11", jdk: 21, gatewayArtifact: "spring-cloud-gateway-server-webflux", components: []string{"scg_global_filter"}},
	{server: "scg", version: "5.1.1", bootVersion: "4.2.1", jdk: 25, gatewayArtifact: "spring-cloud-gateway-server-webflux", components: []string{"scg_global_filter"}},
}

var xxlJobExtendedMatrixTargets = []extendedMatrixTarget{
	{server: "xxljob", version: "2.1.2", jdk: 8, components: []string{"xxljob_job_handler"}},
	{server: "xxljob", version: "2.2.0", jdk: 8, components: []string{"xxljob_job_handler", "xxljob_netty_handler"}},
	{server: "xxljob", version: "2.3.1", jdk: 8, components: []string{"xxljob_job_handler", "xxljob_netty_handler"}},
	{server: "xxljob", version: "2.4.2", jdk: 8, components: []string{"xxljob_job_handler", "xxljob_netty_handler"}},
	{server: "xxljob", version: "3.0.0", jdk: 17, components: []string{"xxljob_job_handler", "xxljob_netty_handler"}},
	{server: "xxljob", version: "3.1.1", jdk: 17, components: []string{"xxljob_job_handler", "xxljob_netty_handler"}},
	{server: "xxljob", version: "3.2.0", jdk: 17, components: []string{"xxljob_job_handler", "xxljob_netty_handler"}},
}

var quartzExtendedMatrixTargets = []extendedMatrixTarget{
	{server: "quartz", version: "2.0.2", jdk: 8, components: []string{"quartz_job"}},
	{server: "quartz", version: "2.1.7", jdk: 8, components: []string{"quartz_job"}},
	{server: "quartz", version: "2.2.3", jdk: 8, components: []string{"quartz_job"}},
	{server: "quartz", version: "2.3.2", jdk: 8, components: []string{"quartz_job"}},
	{server: "quartz", version: "2.3.2", jdk: 17, components: []string{"quartz_job"}},
	{server: "quartz", version: "2.4.1", jdk: 17, components: []string{"quartz_job"}},
	{server: "quartz", version: "2.5.2", jdk: 17, components: []string{"quartz_job"}},
	{server: "quartz", version: "2.5.2", jdk: 21, components: []string{"quartz_job"}},
}

func TestDubboMatrix(t *testing.T) {
	runExtendedMatrix(t, dubboExtendedMatrixTargets)
}

func TestGrpcMatrix(t *testing.T) {
	runExtendedMatrix(t, grpcExtendedMatrixTargets)
}

func TestSpringCloudGatewayMatrix(t *testing.T) {
	runExtendedMatrix(t, scgExtendedMatrixTargets)
}

func TestXXLJobMatrix(t *testing.T) {
	runExtendedMatrix(t, xxlJobExtendedMatrixTargets)
}

func TestQuartzMatrix(t *testing.T) {
	runExtendedMatrix(t, quartzExtendedMatrixTargets)
}
