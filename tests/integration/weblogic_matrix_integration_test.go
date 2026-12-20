package integration_test

import (
	"context"
	"strings"
	"testing"

	"github.com/testcontainers/testcontainers-go"
)

const (
	weblogicAppName        = "nooneapp"
	weblogicContextPath    = "/" + weblogicAppName
	weblogicConcurrencyEnv = "NOONE_WEBLOGIC_MATRIX_CONCURRENCY"
)

type weblogicLayout struct {
	domainDir       string
	webAppVersion   string
	webAppNamespace string
}

var weblogicLayouts = map[string]weblogicLayout{
	"10.3.6":   {domainDir: "/opt/oracle/wls1036/user_projects/domains/base_domain"},
	"12.2.1.4": {domainDir: "/u01/oracle/user_projects/domains/domain1"},
	"14.1.1.0": {domainDir: "/u01/oracle/user_projects/domains/domain1"},
	"14.1.2.0": {domainDir: "/u01/oracle/user_projects/domains/domain1", webAppVersion: "4.0", webAppNamespace: "http://xmlns.jcp.org/xml/ns/javaee"},
	"15.1.1.0": {domainDir: "/u01/oracle/user_projects/domains/domain1", webAppVersion: "5.0"},
}

var weblogicComponents = []javaMatrixComponent{
	{name: "filter"},
	{name: "servlet", standalone: true},
	{name: "raw_websocket", rawWS: true},
}

var weblogicTargets = []javaMatrixTarget{
	{version: "10.3.6", image: "reajason/weblogic:10.3.6", platform: "linux/amd64", targetJDK: 6, javaPrefix: "1.8.", classMajor: 52, servletAPI: "javax.servlet"},
	{version: "12.2.1.4", image: "reajason/weblogic:12.2.1.4", platform: "linux/amd64", port: "7001/tcp", targetJDK: 8, javaPrefix: "1.8.", classMajor: 52, servletAPI: "javax.servlet", fullPlugins: true, expectedPluginVariants: withJavaContainerVariant(java8LinuxPluginVariants, "java5-weblogic")},
	{version: "14.1.1.0", image: "reajason/weblogic:14.1.1.0", platform: "linux/amd64", targetJDK: 8, javaPrefix: "1.8.", classMajor: 52, servletAPI: "javax.servlet"},
	{version: "14.1.2.0", image: "reajason/weblogic:14.1.2.0-jdk17", platform: "linux/amd64", targetJDK: 17, javaPrefix: "17.", classMajor: 61, servletAPI: "javax.servlet"},
	{version: "15.1.1.0", image: "reajason/weblogic:15.1.1.0-jdk21", platform: "linux/amd64", targetJDK: 21, jakarta: true, javaPrefix: "21.", classMajor: 65, servletAPI: "jakarta.servlet"},
}

func webLogicApplicationFiles(layout weblogicLayout, jakarta bool, deployDir string) []testcontainers.ContainerFile {
	webXML := `<?xml version="1.0" encoding="UTF-8"?>
<web-app xmlns="http://java.sun.com/xml/ns/javaee" version="2.5"></web-app>
`
	if layout.domainDir == "/opt/oracle/wls1036/user_projects/domains/base_domain" {
		webXML = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE web-app PUBLIC "-//Sun Microsystems, Inc.//DTD Web Application 2.3//EN" "http://java.sun.com/dtd/web-app_2_3.dtd">
<web-app></web-app>
`
	}
	weblogicXML := `<?xml version="1.0" encoding="UTF-8"?>
<weblogic-web-app xmlns="http://www.bea.com/ns/weblogic/90"><context-root>/nooneapp</context-root></weblogic-web-app>
`
	if jakarta {
		webAppVersion := layout.webAppVersion
		if webAppVersion == "" {
			webAppVersion = "4.0"
		}
		webAppNamespace := layout.webAppNamespace
		if webAppNamespace == "" {
			webAppNamespace = "https://jakarta.ee/xml/ns/jakartaee"
		}
		webXML = `<?xml version="1.0" encoding="UTF-8"?>
<web-app xmlns="` + webAppNamespace + `" version="` + webAppVersion + `"></web-app>
`
		weblogicXML = `<?xml version="1.0" encoding="UTF-8"?>
<weblogic-web-app xmlns="http://xmlns.oracle.com/weblogic/weblogic-web-app"><context-root>/nooneapp</context-root></weblogic-web-app>
`
	}
	entries := map[string]string{
		"WEB-INF/web.xml":      webXML,
		"WEB-INF/weblogic.xml": weblogicXML,
		javaMatrixBusinessName: javaMatrixBusinessPage,
	}
	files := make([]testcontainers.ContainerFile, 0, len(entries))
	for name, content := range entries {
		files = append(files, testcontainers.ContainerFile{
			Reader:            strings.NewReader(content),
			ContainerFilePath: deployDir + "/" + name,
			FileMode:          0o644,
		})
	}
	return files
}

func startWebLogicMatrixContainer(t *testing.T, ctx context.Context, target javaMatrixTarget) *javaMatrixContainer {
	t.Helper()
	layout, ok := weblogicLayouts[target.version]
	if !ok {
		t.Fatalf("missing WebLogic layout for %s", target.version)
	}
	target.port = "7001/tcp"
	deployDir := layout.domainDir + "/autodeploy/" + weblogicAppName + ".war"
	return startJavaMatrixContainer(t, ctx, target, javaMatrixContainerSpec{
		contextPath: weblogicContextPath,
		deployDir:   deployDir,
		logCmd:      "find " + layout.domainDir + "/servers -name '*.log' -type f -exec tail -n 20 {} \\; 2>/dev/null",
		files:       webLogicApplicationFiles(layout, target.jakarta, deployDir),
	})
}

func TestWebLogicMatrixScriptToDiagnostics(t *testing.T) {
	runJavaContainerMatrix(t, javaMatrixSuiteConfig{
		sitePrefix:        "WebLogic",
		container:         "weblogic",
		gateValue:         "weblogic-matrix-gate",
		concurrencyEnv:    weblogicConcurrencyEnv,
		expectedContainer: "WebLogic",
		targets:           weblogicTargets,
		components:        weblogicComponents,
		start:             startWebLogicMatrixContainer,
	})
}
