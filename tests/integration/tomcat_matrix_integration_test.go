package integration_test

import (
	"context"
	"maps"
	"strings"
	"testing"

	"github.com/testcontainers/testcontainers-go"

	"noone/internal/assets"
)

const (
	tomcatGateValue      = "tomcat-matrix-gate"
	tomcatWebappsRoot    = "/usr/local/tomcat/webapps/ROOT"
	tomcatConcurrencyEnv = "NOONE_TOMCAT_MATRIX_CONCURRENCY"
	tomcatCatalinaErrors = "for f in /usr/local/tomcat/logs/localhost*.log; do [ -f \"$f\" ] || continue; grep -h -v '^[[:space:]]*at ' \"$f\" | tail -n 20; done"
)

var (
	java5PluginVariants = map[string]string{
		assets.PluginIDDiagSysInfo:       "java5-universal",
		assets.PluginIDFsManager:         "java5-universal",
		assets.PluginIDCmdExec:           "java5-universal",
		assets.PluginIDPortScan:          "java5-universal",
		assets.PluginIDProcNet:           "java5-universal",
		assets.PluginIDHttpRepeater:      "java5-universal",
		assets.PluginIDHTTPDownload:      "java5-universal",
		assets.PluginIDJavaContainer:     "java5-tomcat",
		assets.PluginIDJavaInspector:     "java5-universal",
		assets.PluginIDArchivePack:       "java5-universal",
		assets.PluginIDDesktopScreenshot: "java5-universal",
		assets.PluginIDRecon:             "java5-universal",
		assets.PluginIDMemoryDump:        "java5-universal",
		assets.PluginIDBytecodeLoader:    "java5-universal",
		assets.PluginIDShiroKey:          "java5-universal",
		assets.PluginIDDBManager:         "java5-universal",
		assets.PluginIDDBInspector:       "java5-universal",
		assets.PluginIDLinuxPrivAudit:    "java5-linux",
	}
	java8LinuxPluginVariants = map[string]string{
		assets.PluginIDDiagSysInfo:       "java5-universal",
		assets.PluginIDFsManager:         "java8-unix",
		assets.PluginIDCmdExec:           "java8-unix",
		assets.PluginIDPortScan:          "java5-universal",
		assets.PluginIDProcNet:           "java8-linux",
		assets.PluginIDHttpRepeater:      "java8-universal",
		assets.PluginIDHTTPDownload:      "java5-universal",
		assets.PluginIDJavaContainer:     "java5-tomcat",
		assets.PluginIDJavaInspector:     "java5-universal",
		assets.PluginIDArchivePack:       "java5-universal",
		assets.PluginIDDesktopScreenshot: "java5-universal",
		assets.PluginIDRecon:             "java5-universal",
		assets.PluginIDMemoryDump:        "java5-universal",
		assets.PluginIDBytecodeLoader:    "java5-universal",
		assets.PluginIDShiroKey:          "java5-universal",
		assets.PluginIDDBManager:         "java5-universal",
		assets.PluginIDDBInspector:       "java5-universal",
		assets.PluginIDLinuxPrivAudit:    "java5-linux",
	}
	java11LinuxPluginVariants = map[string]string{
		assets.PluginIDDiagSysInfo:       "java5-universal",
		assets.PluginIDFsManager:         "java8-unix",
		assets.PluginIDCmdExec:           "java11-unix",
		assets.PluginIDPortScan:          "java5-universal",
		assets.PluginIDProcNet:           "java11-linux",
		assets.PluginIDHttpRepeater:      "java8-universal",
		assets.PluginIDHTTPDownload:      "java5-universal",
		assets.PluginIDJavaContainer:     "java5-tomcat",
		assets.PluginIDJavaInspector:     "java5-universal",
		assets.PluginIDArchivePack:       "java5-universal",
		assets.PluginIDDesktopScreenshot: "java5-universal",
		assets.PluginIDRecon:             "java5-universal",
		assets.PluginIDMemoryDump:        "java5-universal",
		assets.PluginIDBytecodeLoader:    "java5-universal",
		assets.PluginIDShiroKey:          "java5-universal",
		assets.PluginIDDBManager:         "java5-universal",
		assets.PluginIDDBInspector:       "java5-universal",
		assets.PluginIDLinuxPrivAudit:    "java5-linux",
	}
)

func withJavaContainerVariant(base map[string]string, containerVariant string) map[string]string {
	cloned := maps.Clone(base)
	cloned[assets.PluginIDJavaContainer] = containerVariant
	return cloned
}

// reajason/tomcat:5-jdk6 and reajason/tomcat:6-jdk6 are linux/amd64-only images.
// Representative targets per Java plugin variant tier (5.5/JDK6 -> java5-universal,
// 8/JDK8 -> java8-*, 11.0/JDK21 -> java11-*) run the full plugin action suite.
var tomcatTargets = []javaMatrixTarget{
	{version: "5.5", image: "reajason/tomcat:5-jdk6", platform: "linux/amd64", targetJDK: 6, javaPrefix: "1.6.", classMajor: 50, servletAPI: "javax.servlet", fullPlugins: true, expectedPluginVariants: java5PluginVariants},
	{version: "6", image: "reajason/tomcat:6-jdk6", platform: "linux/amd64", targetJDK: 6, javaPrefix: "1.6.", classMajor: 50, servletAPI: "javax.servlet"},
	{version: "7", image: "tomcat:7.0.85-jre7", targetJDK: 6, javaPrefix: "1.7.", classMajor: 51, servletAPI: "javax.servlet"},
	{version: "8", image: "tomcat:8.0.53-jre8", targetJDK: 8, javaPrefix: "1.8.", classMajor: 52, servletAPI: "javax.servlet", fullPlugins: true, expectedPluginVariants: java8LinuxPluginVariants},
	{version: "9", image: "tomcat:9-jre9", targetJDK: 8, javaPrefix: "9.", classMajor: 53, servletAPI: "javax.servlet"},
	{version: "10.1", image: "tomcat:10.1-jre11", targetJDK: 11, jakarta: true, javaPrefix: "11.", classMajor: 55, servletAPI: "jakarta.servlet"},
	{version: "11.0", image: "tomcat:11.0-jre21", targetJDK: 21, jakarta: true, javaPrefix: "21.", classMajor: 65, servletAPI: "jakarta.servlet", fullPlugins: true, expectedPluginVariants: java11LinuxPluginVariants},
	{version: "11.0-jre25", image: "tomcat:11.0-jre25", targetJDK: 21, jakarta: true, javaPrefix: "25.", classMajor: 69, servletAPI: "jakarta.servlet"},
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
