package integration_test

import (
	"archive/zip"
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/testcontainers/testcontainers-go"
)

const (
	glassfishGateValue      = "glassfish-matrix-gate"
	glassfishAppName        = "nooneapp"
	glassfishContextPath    = "/" + glassfishAppName
	glassfishConcurrencyEnv = "NOONE_GLASSFISH_MATRIX_CONCURRENCY"
	payaraDeploymentsDir    = "/opt/payara/deployments"
	payaraDomainDir         = "/opt/payara/appserver/glassfish/domains/domain1"
)

type glassfishLayout struct {
	domainDir   string
	asadminBin  string
	explodedDir string
	removeUser  string
	env         map[string]string
}

var glassfishLayouts = map[string]glassfishLayout{
	"glassfish-3.1.2.2": {domainDir: "/usr/local/glassfish3/glassfish/domains/domain1", asadminBin: "/usr/local/glassfish3/bin/asadmin"},
	"glassfish-4.1.2":   {domainDir: "/usr/local/glassfish4/glassfish/domains/domain1", asadminBin: "/usr/local/glassfish4/bin/asadmin"},
	"glassfish-5.0.1":   {domainDir: "/usr/local/glassfish5/glassfish/domains/domain1", asadminBin: "/usr/local/glassfish5/bin/asadmin"},
	"glassfish-5.1.0":   {domainDir: "/usr/local/glassfish5/glassfish/domains/domain1", asadminBin: "/usr/local/glassfish5/bin/asadmin"},
	// OpenJDK 11.0.16 (6.2.6) and 17.0.2 (7.0.20) hit JDK-8287073 CgroupV2Subsystem NPE on cgroup v2 without -XX:-UseContainerSupport.
	"glassfish-6.2.6": {
		domainDir:  "/usr/local/glassfish6/glassfish/domains/domain1",
		asadminBin: "/usr/local/glassfish6/bin/asadmin",
		env:        map[string]string{"JAVA_TOOL_OPTIONS": "-XX:-UseContainerSupport"},
	},
	"glassfish-7.0.20": {
		domainDir:  "/usr/local/glassfish7/glassfish/domains/domain1",
		asadminBin: "/usr/local/glassfish7/bin/asadmin",
		env:        map[string]string{"JAVA_TOOL_OPTIONS": "-XX:-UseContainerSupport"},
	},
	"glassfish-7.1.1": {domainDir: "/usr/local/glassfish7/glassfish/domains/domain1", asadminBin: "/usr/local/glassfish7/bin/asadmin"},
	"glassfish-8.0.3": {domainDir: "/usr/local/glassfish8/glassfish/domains/domain1", asadminBin: "/usr/local/glassfish8/bin/asadmin"},
	"payara-5.201":    {domainDir: "/usr/local/payara5/glassfish/domains/domain1", asadminBin: "/usr/local/payara5/bin/asadmin"},
	"payara-5.2022.5": {domainDir: "/usr/local/payara5/glassfish/domains/domain1", asadminBin: "/usr/local/payara5/bin/asadmin"},
	"payara-6.2022.2": {
		domainDir:  "/usr/local/payara6/glassfish/domains/domain1",
		asadminBin: "/usr/local/payara6/bin/asadmin",
		env: map[string]string{
			"JAVA_TOOL_OPTIONS": "-Djdk.util.zip.disableZip64ExtraFieldValidation=true --add-opens=java.base/java.io=ALL-UNNAMED",
		},
	},
	"payara-6.2023.12": {domainDir: payaraDomainDir, explodedDir: payaraDeploymentsDir + "/" + glassfishAppName, removeUser: "root"},
	"payara-6.2024.12": {domainDir: payaraDomainDir, explodedDir: payaraDeploymentsDir + "/" + glassfishAppName, removeUser: "root"},
	"payara-6.2025.11": {domainDir: payaraDomainDir, explodedDir: payaraDeploymentsDir + "/" + glassfishAppName, removeUser: "root"},
	"payara-7.2026.6":  {domainDir: payaraDomainDir, explodedDir: payaraDeploymentsDir + "/" + glassfishAppName, removeUser: "root"},
}

// reajason/glassfish:3.1.2.2-jdk6 and payara/server-web:6.2023.12 are linux/amd64-only images.
var glassfishTargets = []javaMatrixTarget{
	{version: "glassfish-3.1.2.2", image: "reajason/glassfish:3.1.2.2-jdk6", platform: "linux/amd64", targetJDK: 6, javaPrefix: "1.6.", classMajor: 50, servletAPI: "javax.servlet"},
	{version: "glassfish-4.1.2", image: "reajason/glassfish:4.1.2-quick", targetJDK: 8, javaPrefix: "1.8.", classMajor: 52, servletAPI: "javax.servlet"},
	{version: "glassfish-5.0.1", image: "reajason/glassfish:5.0.1", targetJDK: 8, javaPrefix: "1.8.", classMajor: 52, servletAPI: "javax.servlet"},
	{version: "glassfish-5.1.0", image: "reajason/glassfish:5.1.0", targetJDK: 8, javaPrefix: "1.8.", classMajor: 52, servletAPI: "javax.servlet", fullPlugins: true, expectedPluginVariants: withJavaContainerVariant(java8LinuxPluginVariants, "java5-glassfish")},
	{version: "glassfish-6.2.6", image: "reajason/glassfish:6.2.6-jdk11", targetJDK: 11, jakarta: true, javaPrefix: "11.", classMajor: 55, servletAPI: "jakarta.servlet"},
	{version: "glassfish-7.0.20", image: "reajason/glassfish:7.0.20-jdk17", targetJDK: 17, jakarta: true, javaPrefix: "17.", classMajor: 61, servletAPI: "jakarta.servlet"},
	{version: "glassfish-7.1.1", image: "reajason/glassfish:7.1.1-jdk21", targetJDK: 21, jakarta: true, javaPrefix: "21.", classMajor: 65, servletAPI: "jakarta.servlet"},
	{version: "glassfish-8.0.3", image: "reajason/glassfish:8.0.3-jdk21", targetJDK: 21, jakarta: true, javaPrefix: "21.", classMajor: 65, servletAPI: "jakarta.servlet"},
	{version: "payara-5.201", image: "reajason/payara:5.201", targetJDK: 8, javaPrefix: "1.8.", classMajor: 52, servletAPI: "javax.servlet"},
	{version: "payara-5.2022.5", image: "reajason/payara:5.2022.5", targetJDK: 8, javaPrefix: "1.8.", classMajor: 52, servletAPI: "javax.servlet"},
	{version: "payara-6.2022.2", image: "reajason/payara:6.2022.2-jdk11", targetJDK: 11, jakarta: true, javaPrefix: "11.", classMajor: 55, servletAPI: "jakarta.servlet"},
	{version: "payara-6.2023.12", image: "payara/server-web:6.2023.12", platform: "linux/amd64", targetJDK: 11, jakarta: true, javaPrefix: "11.", classMajor: 55, servletAPI: "jakarta.servlet"},
	{version: "payara-6.2024.12", image: "payara/server-web:6.2024.12-jdk17", targetJDK: 17, jakarta: true, javaPrefix: "17.", classMajor: 61, servletAPI: "jakarta.servlet", fullPlugins: true, expectedPluginVariants: withJavaContainerVariant(java11LinuxPluginVariants, "java5-glassfish")},
	{version: "payara-6.2025.11", image: "payara/server-web:6.2025.11-jdk21", targetJDK: 21, jakarta: true, javaPrefix: "21.", classMajor: 65, servletAPI: "jakarta.servlet"},
	{version: "payara-7.2026.6", image: "payara/server-web:7.2026.6", targetJDK: 21, jakarta: true, javaPrefix: "21.", classMajor: 65, servletAPI: "jakarta.servlet"},
}

var glassfishComponents = []javaMatrixComponent{
	{name: "filter"},
	{name: "valve"},
	{name: "raw_websocket", rawWS: true},
}

func buildGlassFishBusinessWAR(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(javaMatrixBusinessName)
	if err != nil {
		t.Fatalf("create WAR entry %s: %v", javaMatrixBusinessName, err)
	}
	if _, err := w.Write([]byte(javaMatrixBusinessPage)); err != nil {
		t.Fatalf("write WAR entry %s: %v", javaMatrixBusinessName, err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close WAR archive: %v", err)
	}
	return buf.Bytes()
}

func startGlassFishMatrixContainer(t *testing.T, ctx context.Context, target javaMatrixTarget) *javaMatrixContainer {
	t.Helper()
	layout, ok := glassfishLayouts[target.version]
	if !ok {
		t.Fatalf("missing glassfish layout for %s", target.version)
	}
	logCmd := "grep -h -v '^[[:space:]]*at ' " + layout.domainDir + "/logs/server.log 2>/dev/null | tail -n 30"
	if layout.explodedDir != "" {
		// Official payara/server-web deploys directories in $DEPLOY_DIR in-place via post-boot commands.
		files := []testcontainers.ContainerFile{
			{
				Reader:            strings.NewReader(javaMatrixBusinessPage),
				ContainerFilePath: layout.explodedDir + "/" + javaMatrixBusinessName,
				FileMode:          0o644,
			},
		}
		return startJavaMatrixContainer(t, ctx, target, javaMatrixContainerSpec{
			contextPath: glassfishContextPath,
			deployDir:   layout.explodedDir,
			removeUser:  layout.removeUser,
			logCmd:      logCmd,
			files:       files,
		})
	}

	var extraOpts []testcontainers.ContainerCustomizer
	if layout.asadminBin != "" {
		// Bypass /docker-entrypoint.sh's start-domain -> stop-domain -> start-domain sequence so the readiness probe never races a restart.
		extraOpts = append(extraOpts,
			testcontainers.WithEntrypoint(layout.asadminBin),
			testcontainers.WithCmd("start-domain", "--verbose"),
		)
	}
	if len(layout.env) > 0 {
		extraOpts = append(extraOpts, testcontainers.WithEnv(layout.env))
	}

	files := []testcontainers.ContainerFile{
		{
			Reader:            bytes.NewReader(buildGlassFishBusinessWAR(t)),
			ContainerFilePath: layout.domainDir + "/autodeploy/" + glassfishAppName + ".war",
			FileMode:          0o644,
		},
	}
	return startJavaMatrixContainer(t, ctx, target, javaMatrixContainerSpec{
		contextPath: glassfishContextPath,
		deployDir:   layout.domainDir + "/applications/" + glassfishAppName,
		removeUser:  layout.removeUser,
		logCmd:      logCmd,
		files:       files,
		extraOpts:   extraOpts,
	})
}

func TestGlassFishMatrixScriptToDiagnostics(t *testing.T) {
	runJavaContainerMatrix(t, javaMatrixSuiteConfig{
		sitePrefix:     "GlassFish",
		container:      "glassfish",
		gateValue:      glassfishGateValue,
		concurrencyEnv: glassfishConcurrencyEnv,
		targets:        glassfishTargets,
		components:     glassfishComponents,
		start:          startGlassFishMatrixContainer,
	})
}
