package integration_test

import (
	"context"
	"strings"
	"testing"

	"github.com/testcontainers/testcontainers-go"
)

const (
	libertyServerRoot     = "/opt/ol/wlp/usr/servers/defaultServer"
	libertyWebappsRoot    = libertyServerRoot + "/apps/ROOT.war"
	libertyConcurrencyEnv = "NOONE_LIBERTY_MATRIX_CONCURRENCY"
	libertyServerErrors   = "tail -n 120 /opt/ol/wlp/output/defaultServer/logs/messages.log /opt/ol/wlp/output/defaultServer/logs/console.log /opt/ol/wlp/output/defaultServer/logs/native_stdout.log /opt/ol/wlp/output/defaultServer/logs/native_stderr.log 2>/dev/null"
)

var libertyTargets = []javaMatrixTarget{
	{version: "18.0.0.4", image: "open-liberty:18.0.0.4-webProfile8", platform: "linux/amd64", port: "9080/tcp", container: "websphere", serverVersion: "Open Liberty", targetJDK: 8, javaPrefix: "1.8.", classMajor: 52, servletAPI: "javax.servlet"},
	{version: "20.0.0.12", image: "open-liberty:20.0.0.12-full-java8-openj9", platform: "linux/amd64", port: "9080/tcp", container: "websphere", serverVersion: "Open Liberty", targetJDK: 8, javaPrefix: "1.8.", classMajor: 52, servletAPI: "javax.servlet", fullPlugins: true, expectedPluginVariants: withJavaContainerVariant(java8LinuxPluginVariants, "java5-websphere")},
	{version: "22.0.0.12", image: "open-liberty:22.0.0.12-full-java11-openj9", platform: "linux/amd64", port: "9080/tcp", container: "websphere", serverVersion: "Open Liberty", targetJDK: 11, javaPrefix: "11.", classMajor: 55, servletAPI: "javax.servlet"},
	{version: "25.0.0.12", image: "open-liberty:25.0.0.12-full-java17-openj9", platform: "linux/amd64", port: "9080/tcp", container: "websphere", serverVersion: "Open Liberty", targetJDK: 17, javaPrefix: "17.", classMajor: 61, servletAPI: "javax.servlet"},
}

var libertyComponents = []javaMatrixComponent{
	{name: "filter"},
	{name: "servlet", standalone: true},
	{name: "raw_websocket", rawWS: true},
}

func startLibertyMatrixContainer(t *testing.T, ctx context.Context, target javaMatrixTarget) *javaMatrixContainer {
	t.Helper()
	webXML := `<?xml version="1.0" encoding="UTF-8"?>
<web-app xmlns="http://java.sun.com/xml/ns/javaee" version="2.5"></web-app>
`
	if target.jakarta {
		webXML = `<?xml version="1.0" encoding="UTF-8"?>
<web-app xmlns="https://jakarta.ee/xml/ns/jakartaee" version="6.0"></web-app>
`
	}
	files := []testcontainers.ContainerFile{
		{
			Reader:            strings.NewReader(`<server><webApplication id="nooneapp" location="ROOT.war" contextRoot="/nooneapp"/></server>`),
			ContainerFilePath: libertyServerRoot + "/configDropins/overrides/noone.xml",
			FileMode:          0o644,
		},
		{
			Reader:            strings.NewReader(webXML),
			ContainerFilePath: libertyWebappsRoot + "/WEB-INF/web.xml",
			FileMode:          0o644,
		},
		{
			Reader:            strings.NewReader(""),
			ContainerFilePath: libertyWebappsRoot + javaMatrixRawWSPath,
			FileMode:          0o644,
		},
		{
			Reader:            strings.NewReader(javaMatrixBusinessPage),
			ContainerFilePath: libertyWebappsRoot + "/" + javaMatrixBusinessName,
			FileMode:          0o644,
		},
	}
	return startJavaMatrixContainer(t, ctx, target, javaMatrixContainerSpec{
		contextPath: "/nooneapp",
		deployDir:   libertyWebappsRoot,
		logCmd:      libertyServerErrors,
		files:       files,
	})
}

func TestLibertyMatrixScriptToDiagnostics(t *testing.T) {
	runJavaContainerMatrix(t, javaMatrixSuiteConfig{
		expectedContainer: "Open Liberty",
		container:         "websphere",
		sitePrefix:        "Open Liberty",
		gateValue:         "liberty-matrix-gate",
		concurrencyEnv:    libertyConcurrencyEnv,
		targets:           libertyTargets,
		components:        libertyComponents,
		start:             startLibertyMatrixContainer,
	})
}
