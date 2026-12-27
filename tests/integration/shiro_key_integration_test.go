package integration_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type shiroKeyDependencyTarget struct {
	name              string
	javaMajor         int
	javaRelease       int
	shiroVersion      string
	springVersion     string
	tomcatVersion     string
	servletVersion    string
	servletGroup      string
	servletArtifact   string
	servletAPI        string
	webXMLNamespace   string
	webXMLVersion     string
	webXMLSchema      string
	addOpensForTomcat bool
}

var shiroKeyDependencyTargets = []shiroKeyDependencyTarget{
	{
		name:              "javax_shiro1_spring5_tomcat9",
		javaMajor:         8,
		javaRelease:       8,
		shiroVersion:      "1.13.0",
		springVersion:     "5.3.39",
		tomcatVersion:     "9.0.112",
		servletVersion:    "4.0.1",
		servletGroup:      "javax.servlet",
		servletArtifact:   "javax.servlet-api",
		servletAPI:        "javax.servlet",
		webXMLNamespace:   "http://xmlns.jcp.org/xml/ns/javaee",
		webXMLVersion:     "4.0",
		webXMLSchema:      "http://xmlns.jcp.org/xml/ns/javaee/web-app_4_0.xsd",
		addOpensForTomcat: false,
	},
	{
		name:              "jakarta10_shiro3_spring6_tomcat10",
		javaMajor:         17,
		javaRelease:       17,
		shiroVersion:      "3.0.0",
		springVersion:     "6.2.19",
		tomcatVersion:     "10.1.54",
		servletVersion:    "6.0.0",
		servletGroup:      "jakarta.servlet",
		servletArtifact:   "jakarta.servlet-api",
		servletAPI:        "jakarta.servlet",
		webXMLNamespace:   "https://jakarta.ee/xml/ns/jakartaee",
		webXMLVersion:     "6.0",
		webXMLSchema:      "https://jakarta.ee/xml/ns/jakartaee/web-app_6_0.xsd",
		addOpensForTomcat: true,
	},
	{
		name:              "jakarta11_shiro3_spring7_tomcat11",
		javaMajor:         17,
		javaRelease:       17,
		shiroVersion:      "3.0.0",
		springVersion:     "7.0.8",
		tomcatVersion:     "11.0.22",
		servletVersion:    "6.1.0",
		servletGroup:      "jakarta.servlet",
		servletArtifact:   "jakarta.servlet-api",
		servletAPI:        "jakarta.servlet",
		webXMLNamespace:   "https://jakarta.ee/xml/ns/jakartaee",
		webXMLVersion:     "6.1",
		webXMLSchema:      "https://jakarta.ee/xml/ns/jakartaee/web-app_6_1.xsd",
		addOpensForTomcat: true,
	},
}

func TestShiroKeyRealDependencyIntegration(t *testing.T) {
	mavenBin, err := exec.LookPath("mvn")
	if err != nil {
		t.Skip("Maven is unavailable; install Maven to run the Shiro real-dependency integration suite")
	}
	modernJava, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java is unavailable; install a JDK to run the Shiro real-dependency integration suite")
	}
	modernMajor, err := javaMajorVersion(modernJava)
	if err != nil {
		t.Fatalf("detect Java version for %s: %v", modernJava, err)
	}

	root := repoRoot(t)
	fixtureDir := filepath.Join(root, "tests", "integration", "testdata", "shiro_key")
	pluginPath := filepath.Join(root, "internal", "assets", "dist", "plugins", "ShiroKeyPlugin.class")
	if _, err := os.Stat(pluginPath); err != nil {
		t.Fatalf("ShiroKeyPlugin.class is unavailable at %s: %v", pluginPath, err)
	}
	java8 := resolveShiroKeyJava8()

	for _, target := range shiroKeyDependencyTargets {
		t.Run(target.name, func(t *testing.T) {
			runtimeJava := modernJava
			if target.javaMajor == 8 {
				if java8 == "" {
					t.Skip("JDK 8 runtime is unavailable; set JDK8_HOME or JAVA8_HOME to run the javax matrix")
				}
				runtimeJava = java8
			} else if modernMajor < target.javaMajor {
				t.Skipf("Java %d+ is unavailable; active Java is %d", target.javaMajor, modernMajor)
			}

			projectDir := stageShiroKeyDependencyProject(t, fixtureDir, target)
			runShiroKeyMavenPackage(t, mavenBin, projectDir)
			classpath, tomcatClasspath := shiroKeyDependencyClasspaths(t, projectDir)
			docBase := prepareShiroKeyContainerDocBase(t, fixtureDir, projectDir, target)

			for _, mode := range []string{"spring_root", "spring_request", "tomcat", "container"} {
				runShiroKeyFixtureMode(
					t, runtimeJava, projectDir, pluginPath, docBase, classpath, tomcatClasspath,
					mode, target.addOpensForTomcat && mode == "tomcat",
				)
			}
		})
	}
}

func stageShiroKeyDependencyProject(
	t *testing.T, fixtureDir string, target shiroKeyDependencyTarget,
) string {
	t.Helper()
	projectDir := t.TempDir()
	pomRaw, err := os.ReadFile(filepath.Join(fixtureDir, "Pom.xml"))
	if err != nil {
		t.Fatalf("read Shiro fixture POM: %v", err)
	}
	pom := strings.NewReplacer(
		"@JAVA_RELEASE@", strconv.Itoa(target.javaRelease),
		"@SHIRO_VERSION@", target.shiroVersion,
		"@SPRING_VERSION@", target.springVersion,
		"@TOMCAT_VERSION@", target.tomcatVersion,
		"@SERVLET_VERSION@", target.servletVersion,
		"@SERVLET_GROUP@", target.servletGroup,
		"@SERVLET_ARTIFACT@", target.servletArtifact,
	).Replace(string(pomRaw))
	if err := os.WriteFile(filepath.Join(projectDir, "pom.xml"), []byte(pom), 0o644); err != nil {
		t.Fatalf("write staged Shiro fixture pom.xml: %v", err)
	}

	for _, fileName := range []string{
		"PluginRuntime.java",
		"SpringTomcatFixture.java",
		"WebappShiroBinding.java",
		"WebappKeyServlet.java",
		"ContainerFixture.java",
	} {
		raw, err := os.ReadFile(filepath.Join(fixtureDir, fileName))
		if err != nil {
			t.Fatalf("read Shiro fixture source %s: %v", fileName, err)
		}
		source := strings.ReplaceAll(string(raw), "@SERVLET_API@", target.servletAPI)
		packageName, err := javaPackageName(source)
		if err != nil {
			t.Fatalf("parse package from %s: %v", fileName, err)
		}
		sourceDir := filepath.Join(append([]string{projectDir, "src", "main", "java"}, strings.Split(packageName, ".")...)...)
		if err := os.MkdirAll(sourceDir, 0o755); err != nil {
			t.Fatalf("create fixture source directory %s: %v", sourceDir, err)
		}
		if err := os.WriteFile(filepath.Join(sourceDir, fileName), []byte(source), 0o644); err != nil {
			t.Fatalf("write staged Shiro fixture source %s: %v", fileName, err)
		}
	}
	return projectDir
}

func javaPackageName(source string) (string, error) {
	for line := range strings.SplitSeq(source, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "package ") || !strings.HasSuffix(trimmed, ";") {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(trimmed, "package "), ";")
		name = strings.TrimSpace(name)
		if name == "" {
			return "", fmt.Errorf("empty package declaration")
		}
		return name, nil
	}
	return "", fmt.Errorf("package declaration missing")
}

func runShiroKeyMavenPackage(t *testing.T, mavenBin, projectDir string) {
	t.Helper()
	const fallbackMirrorURL = "https://maven-central.storage-download.googleapis.com/maven2"

	root := repoRoot(t)
	settingsTemplatePath := filepath.Join(root, "tests", "integration", "testdata", "spring_matrix", "maven-settings.xml")
	settingsTemplate, err := os.ReadFile(settingsTemplatePath)
	if err != nil {
		t.Fatalf("read Maven settings template %s: %v", settingsTemplatePath, err)
	}

	configuredRepo := strings.TrimRight(strings.TrimSpace(os.Getenv(springMatrixMavenRepoEnv)), "/")
	var mirrorCandidates []string
	if configuredRepo != "" {
		mirrorCandidates = []string{configuredRepo}
		if configuredRepo != fallbackMirrorURL {
			mirrorCandidates = append(mirrorCandidates, fallbackMirrorURL)
		}
	} else {
		mirrorCandidates = []string{"", fallbackMirrorURL}
	}

	logDir := filepath.Join(projectDir, "target")
	logPath := filepath.Join(logDir, "maven-package.log")
	var lastOutput []byte
	var lastErr error
	for idx, mirrorURL := range mirrorCandidates {
		if idx > 0 {
			time.Sleep(time.Duration(idx) * 2 * time.Second)
		}
		args := []string{
			"--batch-mode",
			"--no-transfer-progress",
			"-Daether.syncContext.named.factory=file-lock",
			"-Daether.syncContext.named.nameMapper=file-gav",
			"-Daether.syncContext.named.time=120",
			"-Dmaven.wagon.http.retryHandler.count=3",
			"-Dmaven.test.skip=true",
			"-Dstyle.color=never",
		}
		if mirrorURL != "" {
			settingsPath := filepath.Join(projectDir, "maven-settings.xml")
			rendered := strings.ReplaceAll(string(settingsTemplate), "@MAVEN_REPO_URL@", mirrorURL)
			if writeErr := os.WriteFile(settingsPath, []byte(rendered), 0o644); writeErr != nil {
				t.Fatalf("write Maven settings %s: %v", settingsPath, writeErr)
			}
			args = append(args, "-s", settingsPath)
		}
		args = append(args, "package")

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		command := exec.CommandContext(ctx, mavenBin, args...)
		command.Dir = projectDir
		command.Env = append(os.Environ(), "MAVEN_OPTS=-XX:TieredStopAtLevel=1 -Xmx768m")
		output, runErr := command.CombinedOutput()
		cancel()

		lastOutput = output
		lastErr = runErr
		if mkdirErr := os.MkdirAll(logDir, 0o755); mkdirErr != nil {
			t.Fatalf("create Maven log directory: %v", mkdirErr)
		}
		if writeErr := os.WriteFile(logPath, output, 0o644); writeErr != nil {
			t.Fatalf("write Maven log %s: %v", logPath, writeErr)
		}
		if runErr == nil {
			t.Logf("Maven package completed (attempt %d, mirror=%q); raw log: %s", idx+1, mirrorURL, logPath)
			return
		}
		t.Logf("Maven package attempt %d failed (mirror=%q): %v", idx+1, mirrorURL, runErr)
	}
	t.Fatalf("Maven package failed for %s after %d attempts: %v\n%s", projectDir, len(mirrorCandidates), lastErr, lastOutput)
}

func shiroKeyDependencyClasspaths(t *testing.T, projectDir string) (string, string) {
	t.Helper()
	classesDir := filepath.Join(projectDir, "target", "classes")
	dependencyDir := filepath.Join(projectDir, "target", "dependency")
	entries, err := os.ReadDir(dependencyDir)
	if err != nil {
		t.Fatalf("read Maven dependency directory %s: %v", dependencyDir, err)
	}
	fullParts := []string{classesDir}
	containerParts := []string{classesDir}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jar") {
			continue
		}
		jarPath := filepath.Join(dependencyDir, entry.Name())
		fullParts = append(fullParts, jarPath)
		if strings.HasPrefix(entry.Name(), "tomcat-") {
			containerParts = append(containerParts, jarPath)
		}
	}
	if len(containerParts) == 1 {
		t.Fatalf("Maven dependencies contain no Tomcat runtime JAR in %s", dependencyDir)
	}
	return strings.Join(fullParts, string(os.PathListSeparator)),
		strings.Join(containerParts, string(os.PathListSeparator))
}

func prepareShiroKeyContainerDocBase(
	t *testing.T, fixtureDir, projectDir string, target shiroKeyDependencyTarget,
) string {
	t.Helper()
	docBase := filepath.Join(projectDir, "webapp")
	classesDir := filepath.Join(docBase, "WEB-INF", "classes", "fixture", "webapp")
	libDir := filepath.Join(docBase, "WEB-INF", "lib")
	if err := os.MkdirAll(classesDir, 0o755); err != nil {
		t.Fatalf("create webapp classes directory: %v", err)
	}
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatalf("create webapp library directory: %v", err)
	}

	webappClasses := filepath.Join(projectDir, "target", "classes", "fixture", "webapp")
	webappEntries, err := os.ReadDir(webappClasses)
	if err != nil {
		t.Fatalf("read compiled webapp classes: %v", err)
	}
	for _, entry := range webappEntries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".class") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(webappClasses, entry.Name()))
		if err != nil {
			t.Fatalf("read compiled webapp class %s: %v", entry.Name(), err)
		}
		if err := os.WriteFile(filepath.Join(classesDir, entry.Name()), data, 0o644); err != nil {
			t.Fatalf("write webapp class %s: %v", entry.Name(), err)
		}
	}

	dependencies := filepath.Join(projectDir, "target", "dependency")
	dependencyEntries, err := os.ReadDir(dependencies)
	if err != nil {
		t.Fatalf("read dependency directory for webapp: %v", err)
	}
	for _, entry := range dependencyEntries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jar") {
			continue
		}
		lowerName := strings.ToLower(entry.Name())
		if strings.HasPrefix(lowerName, "tomcat-") ||
			strings.HasPrefix(lowerName, "spring-") ||
			strings.Contains(lowerName, "servlet-api") ||
			strings.Contains(lowerName, "jsp-api") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dependencies, entry.Name()))
		if err != nil {
			t.Fatalf("read webapp dependency %s: %v", entry.Name(), err)
		}
		if err := os.WriteFile(filepath.Join(libDir, entry.Name()), data, 0o644); err != nil {
			t.Fatalf("write webapp dependency %s: %v", entry.Name(), err)
		}
	}

	webXMLRaw, err := os.ReadFile(filepath.Join(fixtureDir, "web.xml"))
	if err != nil {
		t.Fatalf("read web.xml template: %v", err)
	}
	webXML := strings.NewReplacer(
		"@WEB_XML_NAMESPACE@", target.webXMLNamespace,
		"@WEB_XML_VERSION@", target.webXMLVersion,
		"@WEB_XML_SCHEMA@", target.webXMLSchema,
	).Replace(string(webXMLRaw))
	if err := os.WriteFile(filepath.Join(docBase, "WEB-INF", "web.xml"), []byte(webXML), 0o644); err != nil {
		t.Fatalf("write web.xml: %v", err)
	}
	return docBase
}

func runShiroKeyFixtureMode(
	t *testing.T,
	javaBin, projectDir, pluginPath, docBase, classpath, containerClasspath string,
	mode string,
	addOpens bool,
) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	workDir := filepath.Join(projectDir, "target", "runs", mode)
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatalf("create fixture work directory %s: %v", workDir, err)
	}
	args := make([]string, 0, 12)
	if addOpens {
		args = append(args, "--add-opens=java.base/java.lang=ALL-UNNAMED")
	}
	if mode == "container" {
		args = append(
			args, "-cp", containerClasspath, "fixture.container.ContainerFixture",
			pluginPath, docBase, workDir,
		)
	} else {
		args = append(
			args, "-cp", classpath, "fixture.springtomcat.SpringTomcatFixture",
			mode, pluginPath, workDir,
		)
	}
	command := exec.CommandContext(ctx, javaBin, args...)
	command.Dir = projectDir
	output, err := command.CombinedOutput()
	logDir := filepath.Join(projectDir, "target", "logs")
	if mkdirErr := os.MkdirAll(logDir, 0o755); mkdirErr != nil {
		t.Fatalf("create JVM log directory: %v", mkdirErr)
	}
	logPath := filepath.Join(logDir, mode+".log")
	if writeErr := os.WriteFile(logPath, output, 0o644); writeErr != nil {
		t.Fatalf("write JVM log %s: %v", logPath, writeErr)
	}
	if err != nil {
		t.Fatalf("Shiro fixture %s failed: %v\n%s", mode, err, output)
	}
	expectedMarker := "SHIRO_KEY_FIXTURE_OK " + mode
	if !bytes.Contains(output, []byte(expectedMarker)) {
		t.Fatalf("Shiro fixture %s did not report %q:\n%s", mode, expectedMarker, output)
	}
	t.Logf("%s fixture passed; raw JVM log: %s", mode, logPath)
}

func resolveShiroKeyJava8() string {
	for _, envName := range []string{"JDK8_HOME", "JAVA8_HOME"} {
		home := os.Getenv(envName)
		if home == "" {
			continue
		}
		candidate := filepath.Join(home, "bin", "java")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	if javaHome, err := exec.Command("/usr/libexec/java_home", "-v", "1.8").Output(); err == nil {
		candidate := filepath.Join(strings.TrimSpace(string(javaHome)), "bin", "java")
		if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

func javaMajorVersion(javaBin string) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, javaBin, "-version").CombinedOutput()
	if err != nil {
		return 0, fmt.Errorf("run %s -version: %w: %s", javaBin, err, output)
	}
	text := string(output)
	first := strings.Index(text, "\"")
	if first < 0 {
		return 0, fmt.Errorf("unexpected java -version output: %s", text)
	}
	last := strings.Index(text[first+1:], "\"")
	if last < 0 {
		return 0, fmt.Errorf("unexpected java -version output: %s", text)
	}
	version := text[first+1 : first+1+last]
	parts := strings.Split(version, ".")
	majorText := parts[0]
	if majorText == "1" && len(parts) > 1 {
		majorText = parts[1]
	}
	major, err := strconv.Atoi(majorText)
	if err != nil {
		return 0, fmt.Errorf("parse Java major version from %q: %w", version, err)
	}
	return major, nil
}
