package integration_test

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	webSphereAppName        = "nooneapp"
	webSphereContextPath    = "/" + webSphereAppName
	webSphereProfileRoot    = "/opt/IBM/WebSphere/AppServer/profiles/AppSrv01"
	webSphereDeployDir      = webSphereProfileRoot + "/monitoredDeployableApps/servers/server1"
	webSphereConcurrencyEnv = "NOONE_WEBSPHERE_MATRIX_CONCURRENCY"
	webSphereServerErrors   = "tail -n 60 " + webSphereProfileRoot + "/logs/server1/SystemOut.log 2>/dev/null"
)

var webSphereTargets = []javaMatrixTarget{
	{version: "7.0.0.21", image: "reajason/websphere:7.0.0.21", platform: "linux/amd64", targetJDK: 6, javaPrefix: "1.6.", classMajor: 50, servletAPI: "javax.servlet"},
	{version: "7.0.0.41", image: "reajason/websphere:7.0.0.41", platform: "linux/amd64", targetJDK: 6, javaPrefix: "1.6.", classMajor: 50, servletAPI: "javax.servlet"},
	{version: "8.5.5.0", image: "reajason/websphere:8.5.5.0", platform: "linux/amd64", targetJDK: 6, javaPrefix: "1.6.", classMajor: 50, servletAPI: "javax.servlet"},
	{version: "8.5.5.9", image: "reajason/websphere:8.5.5.9", platform: "linux/amd64", targetJDK: 6, javaPrefix: "1.8.", classMajor: 52, servletAPI: "javax.servlet"},
	{version: "8.5.5.24", image: "reajason/websphere:8.5.5.24", platform: "linux/amd64", targetJDK: 8, javaPrefix: "1.8.", classMajor: 52, servletAPI: "javax.servlet"},
	{version: "9.0.0.8", image: "reajason/websphere:9.0.0.8", platform: "linux/amd64", targetJDK: 8, javaPrefix: "1.8.", classMajor: 52, servletAPI: "javax.servlet"},
	{version: "9.0.5.1", image: "reajason/websphere:9.0.5.1", platform: "linux/amd64", targetJDK: 8, javaPrefix: "1.8.", classMajor: 52, servletAPI: "javax.servlet"},
	{version: "9.0.5.17", image: "reajason/websphere:9.0.5.17", platform: "linux/amd64", port: "9080/tcp", targetJDK: 8, javaPrefix: "1.8.", classMajor: 52, servletAPI: "javax.servlet", fullPlugins: true, expectedPluginVariants: withJavaContainerVariant(java8LinuxPluginVariants, "java5-websphere")},
}

var webSphereComponents = []javaMatrixComponent{
	{name: "filter"},
	{name: "servlet", standalone: true},
}

var webSphereWebSocketComponents = []javaMatrixComponent{
	{name: "filter"},
	{name: "servlet", standalone: true},
	{name: "raw_websocket", rawWS: true},
}

func buildWebSphereBusinessWAR(t *testing.T) []byte {
	t.Helper()
	webXML := `<?xml version="1.0" encoding="UTF-8"?>
<web-app xmlns="http://java.sun.com/xml/ns/javaee" version="2.5"></web-app>
`
	ibmWebXML := `<?xml version="1.0" encoding="UTF-8"?>
<web-ext xmlns="http://websphere.ibm.com/xml/ns/javaee" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:schemaLocation="http://websphere.ibm.com/xml/ns/javaee http://websphere.ibm.com/xml/ns/javaee/ibm-web-ext_1_0.xsd" version="1.0">
	<context-root uri="/nooneapp"/>
</web-ext>
`
	return buildJavaMatrixWAR(t, map[string]string{
		"WEB-INF/web.xml":         webXML,
		"WEB-INF/ibm-web-ext.xml": ibmWebXML,
		javaMatrixBusinessName:    javaMatrixBusinessPage,
		"ws":                      "",
	})
}

func waitWebSphereDeployMonitor(t *testing.T, ctx context.Context, ctr *javaMatrixContainer) bool {
	t.Helper()
	waitCtx, cancel := context.WithTimeout(ctx, javaMatrixStartWait)
	defer cancel()
	logMarker := webSphereProfileRoot + "/logs/server1/SystemOut.log"
	pidMarker := webSphereProfileRoot + "/logs/server1/server1.pid"
	sliceCmd := fmt.Sprintf(
		"pid=$(cat %s 2>/dev/null) && test -n \"$pid\" && kill -0 \"$pid\" 2>/dev/null && ! ps -ef 2>/dev/null | grep -v grep | grep -E -q '/work/configure\\.sh|find /work/config' && awk \"/running with process name .* and process id $pid([^0-9]|$)/{flag=1} flag\" %s 2>/dev/null",
		pidMarker, logMarker,
	)
	command := sliceCmd + " | grep -q \"Server server1 open for e-business\""
	for {
		output, err := ctr.execOutput(waitCtx, "sh", "-c", command)
		if err == nil {
			_, monitorErr := ctr.execOutput(waitCtx, "sh", "-c", sliceCmd+" | grep -q CWLDD0002I")
			return monitorErr == nil
		}
		select {
		case <-waitCtx.Done():
			t.Fatalf("current WebSphere server did not become ready\nlast probe: %s\n%v\n%s", output, err, ctr.diagnostics())
		case <-time.After(javaMatrixPollInterval):
		}
	}
}

func startWebSphereMatrixContainer(t *testing.T, ctx context.Context, target javaMatrixTarget) *javaMatrixContainer {
	t.Helper()
	target.port = "9080/tcp"
	warBytes := buildWebSphereBusinessWAR(t)
	files := []testcontainers.ContainerFile{
		{
			Reader:            bytes.NewReader(warBytes),
			ContainerFilePath: "/work/" + webSphereAppName + ".war",
			FileMode:          0o644,
		},
		{
			Reader:            strings.NewReader("AdminApp.install('/work/nooneapp.war', ['-appname', 'nooneapp', '-contextroot', '/nooneapp', '-MapWebModToVH', [['nooneapp.war', 'nooneapp.war,WEB-INF/web.xml', 'default_host']]])\nAdminConfig.save()\nprint AdminApp.isAppReady('nooneapp')\nappManager = AdminControl.queryNames('type=ApplicationManager,process=server1,*')\nprint AdminControl.invoke(appManager, 'startApplication', 'nooneapp')\n"),
			ContainerFilePath: "/work/noone-install.py",
			FileMode:          0o644,
		},
	}
	ctr := startJavaMatrixContainer(t, ctx, target, javaMatrixContainerSpec{
		contextPath: webSphereContextPath,
		logCmd:      webSphereServerErrors,
		files:       files,
		extraOpts: []testcontainers.ContainerCustomizer{
			testcontainers.WithEnv(map[string]string{"JAVA_OPTS": "-Xshareclasses:none"}),
			testcontainers.WithEntrypoint("/work/start_server_with_deploy_monitor"),
			testcontainers.WithCmd(),
			testcontainers.WithWaitStrategy(wait.ForLog("server process id is|Starting server").AsRegexp().WithPollInterval(javaMatrixPollInterval).WithStartupTimeout(javaMatrixStartWait)),
		},
	})
	monitored := waitWebSphereDeployMonitor(t, ctx, ctr)
	if monitored {
		if err := ctr.ctr.CopyToContainer(ctx, warBytes, webSphereDeployDir+"/"+webSphereAppName+".war", 0o644); err != nil {
			t.Fatalf("copy WebSphere application into deployment monitor: %v\n%s", err, ctr.diagnostics())
		}
	} else {
		install, err := ctr.execOutput(ctx, "/opt/IBM/WebSphere/AppServer/bin/wsadmin.sh", "-lang", "jython", "-f", "/work/noone-install.py")
		if err != nil {
			t.Fatalf("install WebSphere application: %v\n%s\n%s", install, ctr.diagnostics(), err)
		}
		if !javaMatrixWaitHTTP(ctx, ctr.baseURL+webSphereContextPath+"/"+javaMatrixBusinessName, javaMatrixStartWait, javaMatrixIsOK) {
			t.Fatalf("WebSphere application installation did not become ready\ninstall output:\n%s\n%s", install, ctr.diagnostics())
		}
	}
	if !javaMatrixWaitHTTP(ctx, ctr.baseURL+webSphereContextPath+"/"+javaMatrixBusinessName, javaMatrixStartWait, javaMatrixIsOK) {
		t.Fatalf("WebSphere application deployment did not become ready\n%s", ctr.diagnostics())
	}
	output, err := ctr.execOutput(ctx, "sh", "-c", "find "+webSphereProfileRoot+"/installedApps -type d -name '"+webSphereAppName+".war' -print")
	if err != nil {
		t.Fatalf("locate installed WebSphere application: %v\n%s", err, ctr.diagnostics())
	}
	paths := strings.Fields(output)
	if len(paths) != 1 {
		t.Fatalf("expected one installed WebSphere application, got %q\n%s", output, ctr.diagnostics())
	}
	ctr.deployDir = paths[0]
	return ctr
}

func TestWebSphereMatrixScriptToDiagnostics(t *testing.T) {
	targets := append([]javaMatrixTarget(nil), webSphereTargets...)
	for i := range targets {
		targets[i].components = webSphereWebSocketComponents
	}
	runJavaContainerMatrix(t, javaMatrixSuiteConfig{
		sitePrefix:        "WebSphere",
		container:         "websphere",
		gateValue:         "websphere-matrix-gate",
		concurrencyEnv:    webSphereConcurrencyEnv,
		expectedContainer: "WebSphere",
		targets:           targets,
		components:        webSphereComponents,
		start:             startWebSphereMatrixContainer,
	})
}
