package integration_test

import (
	"context"
	"strings"
	"testing"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	geronimoAppName        = "nooneapp"
	geronimoContextPath    = "/" + geronimoAppName
	geronimoDeployDir      = "/opt/geronimo/repository/noone/nooneapp/1.0/nooneapp-1.0.war"
	geronimoConcurrencyEnv = "NOONE_GERONIMO_MATRIX_CONCURRENCY"
	geronimoServerErrors   = "tail -n 60 /opt/geronimo/var/log/geronimo.log 2>/dev/null"
)

var geronimoTargets = []javaMatrixTarget{
	{version: "2.2.1-jetty7", image: "reajason/geronimo:2.2.1-jetty7", platform: "linux/amd64", container: "jetty", components: geronimoJettyComponents, targetJDK: 6, javaPrefix: "1.7.", classMajor: 51, servletAPI: "javax.servlet"},
	{version: "2.2.1-tomcat6", image: "reajason/geronimo:2.2.1-tomcat6", platform: "linux/amd64", container: "tomcat", components: geronimoTomcatComponents, targetJDK: 6, javaPrefix: "1.7.", classMajor: 51, servletAPI: "javax.servlet"},
}

var geronimoJettyComponents = []javaMatrixComponent{
	{name: "filter"},
	{name: "servlet", standalone: true},
}

var geronimoTomcatComponents = []javaMatrixComponent{
	{name: "filter"},
	{name: "valve"},
	{name: "servlet", standalone: true},
}

func geronimoApplicationFiles() []testcontainers.ContainerFile {
	webXML := `<?xml version="1.0" encoding="UTF-8"?>
<web-app xmlns="http://java.sun.com/xml/ns/javaee" version="2.5"></web-app>
`
	geronimoWebXML := `<?xml version="1.0" encoding="UTF-8"?>
<web-app xmlns="http://geronimo.apache.org/xml/ns/j2ee/web-2.0" xmlns:dep="http://geronimo.apache.org/xml/ns/deployment-1.2">
  <dep:environment>
    <dep:moduleId><dep:groupId>noone</dep:groupId><dep:artifactId>nooneapp</dep:artifactId><dep:version>1.0</dep:version><dep:type>war</dep:type></dep:moduleId>
  </dep:environment>
  <context-root>/nooneapp</context-root>
</web-app>
`
	entries := map[string]string{
		"WEB-INF/web.xml":          webXML,
		"WEB-INF/geronimo-web.xml": geronimoWebXML,
		javaMatrixBusinessName:     javaMatrixBusinessPage,
	}
	files := make([]testcontainers.ContainerFile, 0, len(entries))
	for name, content := range entries {
		files = append(files, testcontainers.ContainerFile{
			Reader:            strings.NewReader(content),
			ContainerFilePath: "/tmp/nooneapp/" + name,
			FileMode:          0o644,
		})
	}
	return files
}

func startGeronimoMatrixContainer(t *testing.T, ctx context.Context, target javaMatrixTarget) *javaMatrixContainer {
	t.Helper()
	ctr := startJavaMatrixContainer(t, ctx, target, javaMatrixContainerSpec{
		deployDir: geronimoDeployDir,
		logCmd:    geronimoServerErrors,
		files:     geronimoApplicationFiles(),
		extraOpts: []testcontainers.ContainerCustomizer{
			testcontainers.WithWaitStrategy(
				wait.ForLog("Geronimo Application Server started").
					WithPollInterval(javaMatrixPollInterval).
					WithStartupTimeout(javaMatrixStartWait),
			),
		},
	})
	if !ctr.waitLog(ctx, "Geronimo Application Server started", javaMatrixStartWait) {
		t.Fatalf("Geronimo did not start:\n%s", ctr.diagnostics())
	}
	output, err := ctr.execOutput(ctx, "/opt/geronimo/bin/deploy.sh", "--user", "system", "--password", "manager", "deploy", "/tmp/nooneapp")
	if err != nil || !strings.Contains(output, "Deployed noone/nooneapp/1.0/war @ /nooneapp") {
		t.Fatalf("deploy Geronimo application: %v\n%s\n%s", err, output, ctr.diagnostics())
	}
	if !javaMatrixWaitHTTP(ctx, ctr.baseURL+geronimoContextPath+"/"+javaMatrixBusinessName, javaMatrixJSPWait, javaMatrixIsOK) {
		t.Fatalf("deployed Geronimo business page unavailable:\n%s", ctr.diagnostics())
	}
	ctr.contextPath = geronimoContextPath
	return ctr
}

func TestGeronimoMatrixScriptToDiagnostics(t *testing.T) {
	runJavaContainerMatrix(t, javaMatrixSuiteConfig{
		sitePrefix:     "Geronimo",
		gateValue:      "geronimo-matrix-gate",
		concurrencyEnv: geronimoConcurrencyEnv,
		targets:        geronimoTargets,
		start:          startGeronimoMatrixContainer,
	})
}
