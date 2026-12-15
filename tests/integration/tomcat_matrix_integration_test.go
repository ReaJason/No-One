package integration_test

import (
	"context"
	"strings"
	"testing"

	"github.com/testcontainers/testcontainers-go"
)

const (
	tomcatGateValue      = "tomcat-matrix-gate"
	tomcatWebappsRoot    = "/usr/local/tomcat/webapps/ROOT"
	tomcatConcurrencyEnv = "NOONE_TOMCAT_MATRIX_CONCURRENCY"
	tomcatCatalinaErrors = "for f in /usr/local/tomcat/logs/localhost*.log; do [ -f \"$f\" ] || continue; grep -h -v '^[[:space:]]*at ' \"$f\" | tail -n 20; done"
)

// reajason/tomcat:5-jdk6 and reajason/tomcat:6-jdk6 are linux/amd64-only images.
var tomcatTargets = []javaMatrixTarget{
	{version: "5.5", image: "reajason/tomcat:5-jdk6", platform: "linux/amd64", targetJDK: 6, javaPrefix: "1.6.", classMajor: 50, servletAPI: "javax.servlet"},
	{version: "6", image: "reajason/tomcat:6-jdk6", platform: "linux/amd64", targetJDK: 6, javaPrefix: "1.6.", classMajor: 50, servletAPI: "javax.servlet"},
	{version: "7", image: "tomcat:7.0.85-jre7", targetJDK: 6, javaPrefix: "1.7.", classMajor: 51, servletAPI: "javax.servlet"},
	{version: "8", image: "tomcat:8.0.53-jre8", targetJDK: 8, javaPrefix: "1.8.", classMajor: 52, servletAPI: "javax.servlet"},
	{version: "9", image: "tomcat:9-jre9", targetJDK: 8, javaPrefix: "9.", classMajor: 53, servletAPI: "javax.servlet"},
	{version: "10.1", image: "tomcat:10.1-jre11", targetJDK: 11, jakarta: true, javaPrefix: "11.", classMajor: 55, servletAPI: "jakarta.servlet"},
	{version: "11.0", image: "tomcat:11.0-jre21", targetJDK: 21, jakarta: true, javaPrefix: "21.", classMajor: 65, servletAPI: "jakarta.servlet"},
}

var tomcatComponents = []javaMatrixComponent{
	{name: "filter"},
	{name: "valve"},
	{name: "servlet", standalone: true},
	{name: "raw_websocket", rawWS: true},
}

func startTomcatMatrixContainer(t *testing.T, ctx context.Context, target javaMatrixTarget) *javaMatrixContainer {
	t.Helper()
	files := []testcontainers.ContainerFile{
		{
			Reader:            strings.NewReader(javaMatrixBusinessPage),
			ContainerFilePath: tomcatWebappsRoot + "/" + javaMatrixBusinessName,
			FileMode:          0o644,
		},
	}
	return startJavaMatrixContainer(t, ctx, target, javaMatrixContainerSpec{
		deployDir: tomcatWebappsRoot,
		logCmd:    tomcatCatalinaErrors,
		files:     files,
	})
}

func TestTomcatMatrixScriptToDiagnostics(t *testing.T) {
	runJavaContainerMatrix(t, javaMatrixSuiteConfig{
		sitePrefix:        "Tomcat",
		container:         "tomcat",
		gateValue:         tomcatGateValue,
		concurrencyEnv:    tomcatConcurrencyEnv,
		expectedContainer: "Apache Tomcat",
		targets:           tomcatTargets,
		components:        tomcatComponents,
		start:             startTomcatMatrixContainer,
	})
}
