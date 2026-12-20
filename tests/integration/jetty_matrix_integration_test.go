package integration_test

import (
	"context"
	"strings"
	"testing"

	"github.com/testcontainers/testcontainers-go"
)

const (
	jettyGateValue      = "jetty-matrix-gate"
	jettyAppName        = "nooneapp"
	jettyContextPath    = "/" + jettyAppName
	jettyConcurrencyEnv = "NOONE_JETTY_MATRIX_CONCURRENCY"
	jettyJavaxWebXML    = `<?xml version="1.0" encoding="UTF-8"?>
<web-app xmlns="http://java.sun.com/xml/ns/j2ee"
         xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"
         xsi:schemaLocation="http://java.sun.com/xml/ns/j2ee http://java.sun.com/xml/ns/j2ee/web-app_2_4.xsd"
         version="2.4">
</web-app>
`
	jettyJakartaWebXML = `<?xml version="1.0" encoding="UTF-8"?>
<web-app xmlns="https://jakarta.ee/xml/ns/jakartaee"
         xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"
         xsi:schemaLocation="https://jakarta.ee/xml/ns/jakartaee https://jakarta.ee/xml/ns/jakartaee/web-app_5_0.xsd"
         version="5.0">
</web-app>
`
)

type jettyLayout struct {
	webappsDir string
	removeUser string
}

var jettyLayouts = map[string]jettyLayout{
	"5.1.10":    {webappsDir: "/usr/local/jetty/webapps"},
	"6.1":       {webappsDir: "/usr/local/jetty/webapps"},
	"7.1.6":     {webappsDir: "/usr/local/jetty/webapps"},
	"7.5.4":     {webappsDir: "/usr/local/jetty/webapps"},
	"7.6":       {webappsDir: "/usr/local/jetty/webapps"},
	"8.1":       {webappsDir: "/usr/local/jetty/webapps"},
	"9.2":       {webappsDir: "/var/lib/jetty/webapps", removeUser: "root"},
	"9.3":       {webappsDir: "/var/lib/jetty/webapps"},
	"9.4.57":    {webappsDir: "/var/lib/jetty/webapps", removeUser: "root"},
	"10.0.25":   {webappsDir: "/var/lib/jetty/webapps", removeUser: "root"},
	"11.0.25":   {webappsDir: "/var/lib/jetty/webapps", removeUser: "root"},
	"12.0-ee8":  {webappsDir: "/var/lib/jetty/webapps", removeUser: "root"},
	"12.0-ee9":  {webappsDir: "/var/lib/jetty/webapps", removeUser: "root"},
	"12.0-ee10": {webappsDir: "/var/lib/jetty/webapps", removeUser: "root"},
	"12.1-ee11": {webappsDir: "/var/lib/jetty/webapps", removeUser: "root"},
}

var jetty5Components = []javaMatrixComponent{
	{name: "filter"},
	{name: "servlet", standalone: true},
}

var jettyDefaultComponents = []javaMatrixComponent{
	{name: "filter"},
	{name: "servlet", standalone: true},
	{name: "raw_websocket", rawWS: true},
}

// HttpConfiguration.Customizer via HttpConnection thread-local lookup applies to Jetty 9.3, 9.4, and 10.
var jettyCustomizerComponents = []javaMatrixComponent{
	{name: "filter"},
	{name: "servlet", standalone: true},
	{name: "customizer"},
	{name: "raw_websocket", rawWS: true},
}

var jettyTargets = []javaMatrixTarget{
	{version: "5.1.10", image: "reajason/jetty:5.1.10-jdk6", platform: "linux/amd64", container: "jetty5", components: jetty5Components, targetJDK: 6, javaPrefix: "1.6.", classMajor: 50, servletAPI: "javax.servlet", fullPlugins: true, expectedPluginVariants: withJavaContainerVariant(java5PluginVariants, "java5-jetty5")},
	{version: "6.1", image: "reajason/jetty:6.1-jdk6", platform: "linux/amd64", targetJDK: 6, javaPrefix: "1.6.", classMajor: 50, servletAPI: "javax.servlet"},
	{version: "7.1.6", image: "reajason/jetty:7.1.6-jdk6", platform: "linux/amd64", targetJDK: 6, javaPrefix: "1.6.", classMajor: 50, servletAPI: "javax.servlet"},
	{version: "7.5.4", image: "reajason/jetty:7.5.4-jdk6", platform: "linux/amd64", targetJDK: 6, javaPrefix: "1.6.", classMajor: 50, servletAPI: "javax.servlet"},
	{version: "7.6", image: "reajason/jetty:7.6-jdk6", platform: "linux/amd64", targetJDK: 6, javaPrefix: "1.6.", classMajor: 50, servletAPI: "javax.servlet"},
	{version: "8.1", image: "reajason/jetty:8.1-jdk7", platform: "linux/amd64", targetJDK: 6, javaPrefix: "1.7.", classMajor: 51, servletAPI: "javax.servlet"},
	{version: "9.2", image: "jetty:9.2-jre7", platform: "linux/amd64", targetJDK: 6, javaPrefix: "1.7.", classMajor: 51, servletAPI: "javax.servlet"},
	{version: "9.3", image: "reajason/jetty:9.3", platform: "linux/amd64", components: jettyCustomizerComponents, targetJDK: 8, javaPrefix: "1.8.", classMajor: 52, servletAPI: "javax.servlet"},
	{version: "9.4.57", image: "jetty:9.4.57-jre8", components: jettyCustomizerComponents, targetJDK: 8, javaPrefix: "1.8.", classMajor: 52, servletAPI: "javax.servlet", fullPlugins: true, expectedPluginVariants: withJavaContainerVariant(java8LinuxPluginVariants, "java5-jetty")},
	{version: "10.0.25", image: "jetty:10.0.25-jre11", components: jettyCustomizerComponents, targetJDK: 11, javaPrefix: "11.", classMajor: 55, servletAPI: "javax.servlet"},
	{version: "11.0.25", image: "jetty:11.0.25-jre17", targetJDK: 17, jakarta: true, javaPrefix: "17.", classMajor: 61, servletAPI: "jakarta.servlet"},
	{version: "12.0-ee8", image: "reajason/jetty:12.0-jre21-ee8", targetJDK: 21, javaPrefix: "21.", classMajor: 65, servletAPI: "javax.servlet"},
	{version: "12.0-ee9", image: "reajason/jetty:12.0-jre21-ee9", targetJDK: 21, jakarta: true, javaPrefix: "21.", classMajor: 65, servletAPI: "jakarta.servlet"},
	{version: "12.0-ee10", image: "reajason/jetty:12.0-jre21-ee10", targetJDK: 21, jakarta: true, javaPrefix: "21.", classMajor: 65, servletAPI: "jakarta.servlet", fullPlugins: true, expectedPluginVariants: withJavaContainerVariant(java11LinuxPluginVariants, "java5-jetty")},
	{version: "12.1-ee11", image: "reajason/jetty:12.1-jre21-ee11", targetJDK: 21, jakarta: true, javaPrefix: "21.", classMajor: 65, servletAPI: "jakarta.servlet"},
}

func startJettyMatrixContainer(t *testing.T, ctx context.Context, target javaMatrixTarget) *javaMatrixContainer {
	t.Helper()
	layout, ok := jettyLayouts[target.version]
	if !ok {
		t.Fatalf("missing jetty layout for %s", target.version)
	}
	deployDir := layout.webappsDir + "/" + jettyAppName
	webXML := jettyJavaxWebXML
	if target.jakarta {
		webXML = jettyJakartaWebXML
	}
	files := []testcontainers.ContainerFile{
		{
			Reader:            strings.NewReader(webXML),
			ContainerFilePath: deployDir + "/WEB-INF/web.xml",
			FileMode:          0o644,
		},
		{
			Reader:            strings.NewReader(javaMatrixBusinessPage),
			ContainerFilePath: deployDir + "/" + javaMatrixBusinessName,
			FileMode:          0o644,
		},
		// Pre-create a subdirectory for runtime JSP writes so top-level app dir mtime stays unchanged
		// and Jetty's ScanningAppProvider (scanInterval=1, scanDepth=1) does not hot-redeploy the context.
		{
			Reader:            strings.NewReader(""),
			ContainerFilePath: deployDir + "/j/.keep",
			FileMode:          0o644,
		},
	}
	return startJavaMatrixContainer(t, ctx, target, javaMatrixContainerSpec{
		contextPath:  jettyContextPath,
		deployDir:    deployDir,
		injectSubdir: "j",
		removeUser:   layout.removeUser,
		files:        files,
	})
}

func TestJettyMatrixScriptToDiagnostics(t *testing.T) {
	runJavaContainerMatrix(t, javaMatrixSuiteConfig{
		sitePrefix:        "Jetty",
		container:         "jetty",
		gateValue:         jettyGateValue,
		concurrencyEnv:    jettyConcurrencyEnv,
		expectedContainer: "Eclipse Jetty",
		targets:           jettyTargets,
		components:        jettyDefaultComponents,
		start:             startJettyMatrixContainer,
	})
}
