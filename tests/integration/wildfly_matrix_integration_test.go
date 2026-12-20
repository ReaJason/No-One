package integration_test

import (
	"context"
	"strings"
	"testing"

	"github.com/testcontainers/testcontainers-go"
)

const (
	wildflyGateValue      = "wildfly-matrix-gate"
	wildflyDeploymentsDir = "/opt/jboss/wildfly/standalone/deployments"
	wildflyWebappsRoot    = wildflyDeploymentsDir + "/ROOT.war"
	wildflyRootMarker     = wildflyDeploymentsDir + "/ROOT.war.dodeploy"
	wildflyConcurrencyEnv = "NOONE_WILDFLY_MATRIX_CONCURRENCY"
	wildflyServerErrors   = "grep -h -v '^[[:space:]]*at ' /opt/jboss/wildfly/standalone/log/server.log 2>/dev/null | tail -n 30"
	wildflyJBossWebXML    = "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<jboss-web><context-root>/</context-root></jboss-web>\n"
)

// jboss/wildfly:9.0.1.Final, 18.0.1.Final, and 23.0.2.Final are linux/amd64-only images.
var wildflyTargets = []javaMatrixTarget{
	{version: "9.0.1", image: "jboss/wildfly:9.0.1.Final", platform: "linux/amd64", targetJDK: 8, javaPrefix: "1.8.", classMajor: 52, servletAPI: "javax.servlet"},
	{version: "18.0.1", image: "jboss/wildfly:18.0.1.Final", platform: "linux/amd64", targetJDK: 11, javaPrefix: "11.", classMajor: 55, servletAPI: "javax.servlet"},
	{version: "23.0.2", image: "jboss/wildfly:23.0.2.Final", platform: "linux/amd64", targetJDK: 11, javaPrefix: "11.", classMajor: 55, servletAPI: "javax.servlet"},
	{version: "26.1.3", image: "quay.io/wildfly/wildfly:26.1.3.Final-jdk11", targetJDK: 11, javaPrefix: "11.", classMajor: 55, servletAPI: "javax.servlet"},
	{version: "27.0.1", image: "quay.io/wildfly/wildfly:27.0.1.Final-jdk11", targetJDK: 11, jakarta: true, javaPrefix: "11.", classMajor: 55, servletAPI: "jakarta.servlet"},
	{version: "30.0.1", image: "quay.io/wildfly/wildfly:30.0.1.Final-jdk17", targetJDK: 17, jakarta: true, javaPrefix: "17.", classMajor: 61, servletAPI: "jakarta.servlet", fullPlugins: true, expectedPluginVariants: withJavaContainerVariant(java11LinuxPluginVariants, "java5-undertow")},
	{version: "36.0.0", image: "quay.io/wildfly/wildfly:36.0.0.Final-jdk21", targetJDK: 21, jakarta: true, javaPrefix: "21.", classMajor: 65, servletAPI: "jakarta.servlet"},
	{version: "38.0.1", image: "quay.io/wildfly/wildfly:38.0.1.Final-jdk21", targetJDK: 21, jakarta: true, javaPrefix: "21.", classMajor: 65, servletAPI: "jakarta.servlet"},
	{version: "41.0.0", image: "quay.io/wildfly/wildfly:41.0.0.Final-jdk21", targetJDK: 21, jakarta: true, javaPrefix: "21.", classMajor: 65, servletAPI: "jakarta.servlet"},
}

// NoOneListenerAdapter registers its filter during contextInitialized (covered by NoOneListenerAdapterTest),
// so runtime JSP deployment tests the request-boundary HTTP components filter and servlet.
var wildflyComponents = []javaMatrixComponent{
	{name: "filter"},
	{name: "servlet", standalone: true},
	{name: "raw_websocket", rawWS: true},
}

func startWildFlyMatrixContainer(t *testing.T, ctx context.Context, target javaMatrixTarget) *javaMatrixContainer {
	t.Helper()
	files := []testcontainers.ContainerFile{
		{
			Reader:            strings.NewReader(wildflyJBossWebXML),
			ContainerFilePath: wildflyWebappsRoot + "/WEB-INF/jboss-web.xml",
			FileMode:          0o644,
		},
		{
			Reader:            strings.NewReader(javaMatrixBusinessPage),
			ContainerFilePath: wildflyWebappsRoot + "/" + javaMatrixBusinessName,
			FileMode:          0o644,
		},
		{
			Reader:            strings.NewReader(""),
			ContainerFilePath: wildflyRootMarker,
			FileMode:          0o644,
		},
	}
	// WildFly containers run as non-root user jboss while copied files are owned by root.
	return startJavaMatrixContainer(t, ctx, target, javaMatrixContainerSpec{
		deployDir:  wildflyWebappsRoot,
		removeUser: "root",
		logCmd:     wildflyServerErrors,
		files:      files,
	})
}

func TestWildFlyMatrixScriptToDiagnostics(t *testing.T) {
	runJavaContainerMatrix(t, javaMatrixSuiteConfig{
		sitePrefix:        "WildFly",
		container:         "undertow",
		gateValue:         wildflyGateValue,
		concurrencyEnv:    wildflyConcurrencyEnv,
		expectedContainer: "Undertow",
		targets:           wildflyTargets,
		components:        wildflyComponents,
		start:             startWildFlyMatrixContainer,
	})
}
