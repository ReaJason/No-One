package integration_test

import (
	"context"
	"strings"
	"testing"

	"github.com/testcontainers/testcontainers-go"
)

const resinConcurrencyEnv = "NOONE_RESIN_MATRIX_CONCURRENCY"

type resinLayout struct {
	webappsDir string
	targetJDK  int
}

var resinLayouts = map[string]resinLayout{
	"2.1.17": {webappsDir: "/usr/local/resin2/webapps", targetJDK: 6},
	"3.1.8":  {webappsDir: "/usr/local/resin3/webapps", targetJDK: 6},
	"3.1.16": {webappsDir: "/usr/local/resin3/webapps", targetJDK: 6},
	"4.0.58": {webappsDir: "/usr/local/resin4/webapps", targetJDK: 8},
	"4.0.67": {webappsDir: "/usr/local/resin4/webapps", targetJDK: 8},
}

var resinTargets = []javaMatrixTarget{
	{version: "2.1.17", image: "reajason/resin:2.1.17-jdk6", platform: "linux/amd64", container: "resin2", targetJDK: 6, javaPrefix: "1.6.", classMajor: 50, servletAPI: "javax.servlet", fullPlugins: true, expectedPluginVariants: withJavaContainerVariant(java5PluginVariants, "java5-resin2")},
	{version: "3.1.8", image: "reajason/resin:3.1.8-jdk7", platform: "linux/amd64", targetJDK: 6, javaPrefix: "1.7.", classMajor: 51, servletAPI: "javax.servlet"},
	{version: "3.1.16", image: "reajason/resin:3.1.16", platform: "linux/amd64", targetJDK: 6, javaPrefix: "1.8.", classMajor: 52, servletAPI: "javax.servlet"},
	{version: "4.0.58", image: "reajason/resin:4.0.58", platform: "linux/amd64", targetJDK: 8, javaPrefix: "1.8.", classMajor: 52, servletAPI: "javax.servlet", fullPlugins: true, expectedPluginVariants: withJavaContainerVariant(java8LinuxPluginVariants, "java5-resin")},
	{version: "4.0.67", image: "reajason/resin:4.0.67-jdk11", platform: "linux/amd64", targetJDK: 8, javaPrefix: "11.", classMajor: 55, servletAPI: "javax.servlet"},
}

var resinComponents = []javaMatrixComponent{
	{name: "filter"},
	{name: "servlet", standalone: true},
	{name: "raw_websocket", rawWS: true},
}

var resin2Components = []javaMatrixComponent{
	{name: "filter"},
	{name: "servlet", standalone: true},
}

var resin3Components = []javaMatrixComponent{
	{name: "filter"},
	{name: "servlet", standalone: true},
}

func startResinMatrixContainer(t *testing.T, ctx context.Context, target javaMatrixTarget) *javaMatrixContainer {
	t.Helper()
	layout, ok := resinLayouts[target.version]
	if !ok {
		t.Fatalf("missing Resin layout for %s", target.version)
	}
	target.targetJDK = layout.targetJDK
	deployDir := layout.webappsDir + "/ROOT"
	files := []testcontainers.ContainerFile{
		{
			Reader:            strings.NewReader(javaMatrixBusinessPage),
			ContainerFilePath: deployDir + "/" + javaMatrixBusinessName,
			FileMode:          0o644,
		},
	}
	return startJavaMatrixContainer(t, ctx, target, javaMatrixContainerSpec{
		deployDir: deployDir,
		logCmd:    "find " + layout.webappsDir + "/.. -name '*.log' -type f -exec tail -n 20 {} \\; 2>/dev/null",
		files:     files,
	})
}

func TestResinMatrixScriptToDiagnostics(t *testing.T) {
	targets := append([]javaMatrixTarget(nil), resinTargets...)
	targets[0].components = resin2Components
	targets[1].components = resin3Components
	targets[2].components = resin3Components
	runJavaContainerMatrix(t, javaMatrixSuiteConfig{
		sitePrefix:        "Resin",
		container:         "resin",
		expectedContainer: "Resin",
		gateValue:         "resin-matrix-gate",
		concurrencyEnv:    resinConcurrencyEnv,
		targets:           targets,
		components:        resinComponents,
		start:             startResinMatrixContainer,
	})
}
