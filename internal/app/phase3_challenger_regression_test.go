package app_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func findJDK22PlusHome(t *testing.T) string {
	t.Helper()
	candidates := []string{
		os.Getenv("NOONE_TEST_JDK25_HOME"),
		os.Getenv("JAVA_HOME"),
		"/opt/homebrew/opt/openjdk/libexec/openjdk.jdk/Contents/Home",
		"/opt/homebrew/opt/openjdk@27/libexec/openjdk.jdk/Contents/Home",
		"/opt/homebrew/opt/openjdk@25/libexec/openjdk.jdk/Contents/Home",
	}
	if p, err := exec.LookPath("java"); err == nil {
		if resolved, rerr := filepath.EvalSymlinks(p); rerr == nil {
			p = resolved
		}
		candidates = append(candidates, filepath.Dir(filepath.Dir(p)))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		miseJava := filepath.Join(home, ".local", "share", "mise", "installs", "java")
		if entries, err := os.ReadDir(miseJava); err == nil {
			for _, e := range entries {
				name := e.Name()
				if strings.Contains(name, "22") || strings.Contains(name, "23") ||
					strings.Contains(name, "24") || strings.Contains(name, "25") ||
					strings.Contains(name, "26") || strings.Contains(name, "27") {
					candidates = append(candidates, filepath.Join(miseJava, name))
				}
			}
		}
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		javaBin := filepath.Join(c, "bin", "java")
		javacBin := filepath.Join(c, "bin", "javac")
		if _, err := os.Stat(javaBin); err != nil {
			continue
		}
		if _, err := os.Stat(javacBin); err != nil {
			continue
		}
		out, err := exec.Command(javaBin, "-version").CombinedOutput()
		if err != nil {
			continue
		}
		verText := string(out)
		for _, major := range []string{`"22`, `"23`, `"24`, `"25`, `"26`, `"27`} {
			if strings.Contains(verText, major) {
				return c
			}
		}
	}
	t.Skip("JDK 22+ with FFM not found; skipping FFM/JNA CmdExec large-output regression test")
	return ""
}

// TestCmdExecLargeOutputFfmAndJnaNoPipeDeadlock reproduces the pipe-buffer deadlock
// in CmdExecPlugin (execWithFfm and execWithJna) when child stdout exceeds 64 KiB:
// waitpid(WNOHANG) waits for child exit before draining outReadFd/errReadFd, causing
// a deterministic hang until timeout_ms expires.
func TestCmdExecLargeOutputFfmAndJnaNoPipeDeadlock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX pipe deadlock regression test only applies to Unix targets")
	}
	jdkHome := findJDK22PlusHome(t)
	root := repoRootForJavaExecTest(t)
	pluginsDir := filepath.Join(root, "internal", "assets", "dist", "plugins")
	jnaJar := filepath.Join(root, "runtimes", "javagen-cli", "build", "javagen-dist", "lib", "jna-5.13.0.jar")
	if _, err := os.Stat(jnaJar); err != nil {
		t.Skipf("jna-5.13.0.jar unavailable at %s: %v", jnaJar, err)
	}

	tmpDir := t.TempDir()
	harnessSrc := `
import java.io.ByteArrayOutputStream;
import java.io.FileInputStream;
import java.util.Hashtable;

public class CmdExecLargeOutputProbe extends ClassLoader {
    private byte[] loadBytes(String path) throws Exception {
        try (FileInputStream fis = new FileInputStream(path)) {
            ByteArrayOutputStream bos = new ByteArrayOutputStream();
            byte[] buf = new byte[4096];
            int n;
            while ((n = fis.read(buf)) >= 0) bos.write(buf, 0, n);
            return bos.toByteArray();
        }
    }

    public static void main(String[] args) throws Exception {
        String classFile = args[0];
        String className = args[1];
        String backend = args[2];
        CmdExecLargeOutputProbe loader = new CmdExecLargeOutputProbe();
        byte[] raw = loader.loadBytes(classFile);
        Class<?> cls = loader.defineClass(className, raw, 0, raw.length);
        Object plugin = cls.getDeclaredConstructor().newInstance();

        Hashtable<String, Object> in = new Hashtable<>();
        // Emit 131072 bytes (>64 KiB OS pipe buffer) without relying on python3
        in.put("cmd", "awk 'BEGIN{for(i=0;i<16384;i++)printf \"AAAAAAAA\"}'");
        in.put("backend", backend);
        in.put("timeout_ms", "2000");

        Hashtable<String, Object> out = new Hashtable<>();
        plugin.equals(new Object[]{"exec", in, out});

        String ok = out.get("ok") instanceof byte[] ? new String((byte[]) out.get("ok"), "UTF-8") : String.valueOf(out.get("ok"));
        String errCode = out.get("error_code") instanceof byte[] ? new String((byte[]) out.get("error_code"), "UTF-8") : String.valueOf(out.get("error_code"));
        String errMsg = out.get("error_message") instanceof byte[] ? new String((byte[]) out.get("error_message"), "UTF-8") : String.valueOf(out.get("error_message"));
        int stdoutLen = out.get("stdout") instanceof byte[] ? ((byte[]) out.get("stdout")).length : -1;
        System.out.println("ok=" + ok + " err=" + errCode + " len=" + stdoutLen + " msg=" + errMsg);
        if (!"1".equals(ok) || stdoutLen != 131072) {
            System.exit(2);
        }
    }
}
`
	javaSrcPath := filepath.Join(tmpDir, "CmdExecLargeOutputProbe.java")
	if err := os.WriteFile(javaSrcPath, []byte(harnessSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	javacBin := filepath.Join(jdkHome, "bin", "javac")
	javaBin := filepath.Join(jdkHome, "bin", "java")
	if out, err := exec.Command(javacBin, "-d", tmpDir, javaSrcPath).CombinedOutput(); err != nil {
		t.Fatalf("javac failed: %v\n%s", err, string(out))
	}

	variants := []struct {
		className string
		fileName  string
	}{
		{"CmdExecPlugin", "CmdExecPlugin.class"},
		{"CmdExecPlugin_j8_unix", "CmdExecPlugin_j8_unix.class"},
		{"CmdExecPlugin_j11_unix", "CmdExecPlugin_j11_unix.class"},
	}

	for _, v := range variants {
		classPath := filepath.Join(pluginsDir, v.fileName)
		for _, backend := range []string{"process_builder", "ffm", "jna"} {
			t.Run(fmt.Sprintf("%s/%s", v.className, backend), func(t *testing.T) {
				cp := tmpDir + string(os.PathListSeparator) + jnaJar
				cmd := exec.Command(javaBin, "--enable-native-access=ALL-UNNAMED", "-cp", cp, "CmdExecLargeOutputProbe", classPath, v.className, backend)
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("%s backend=%s failed (expected ok=1, stdout_len=131072): %v\noutput: %s",
						v.className, backend, err, strings.TrimSpace(string(out)))
				}
			})
		}
	}
}

// TestCmdExecMixedLargeStdoutStderrFfmAndJnaNoHang guards against blocking read()
// deadlocks on mixed >64 KiB stdout + >64 KiB stderr (e.g., when variadic fcntl(F_SETFL)
// fails to enable O_NONBLOCK on darwin-arm64 AAPCS64 and loopAll=true blocks inside read()).
func TestCmdExecMixedLargeStdoutStderrFfmAndJnaNoHang(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX pipe regression test only applies to Unix targets")
	}
	jdkHome := findJDK22PlusHome(t)
	root := repoRootForJavaExecTest(t)
	pluginsDir := filepath.Join(root, "internal", "assets", "dist", "plugins")
	jnaJar := filepath.Join(root, "runtimes", "javagen-cli", "build", "javagen-dist", "lib", "jna-5.13.0.jar")
	if _, err := os.Stat(jnaJar); err != nil {
		t.Skipf("jna-5.13.0.jar unavailable at %s: %v", jnaJar, err)
	}

	tmpDir := t.TempDir()
	harnessSrc := `
import java.io.ByteArrayOutputStream;
import java.io.FileInputStream;
import java.util.Hashtable;

public class CmdExecMixedOutputProbe extends ClassLoader {
    private byte[] loadBytes(String path) throws Exception {
        try (FileInputStream fis = new FileInputStream(path)) {
            ByteArrayOutputStream bos = new ByteArrayOutputStream();
            byte[] buf = new byte[4096];
            int n;
            while ((n = fis.read(buf)) >= 0) bos.write(buf, 0, n);
            return bos.toByteArray();
        }
    }

    public static void main(String[] args) throws Exception {
        String classFile = args[0];
        String className = args[1];
        String backend = args[2];
        CmdExecMixedOutputProbe loader = new CmdExecMixedOutputProbe();
        byte[] raw = loader.loadBytes(classFile);
        Class<?> cls = loader.defineClass(className, raw, 0, raw.length);
        Object plugin = cls.getDeclaredConstructor().newInstance();

        Hashtable<String, Object> in = new Hashtable<>();
        in.put("cmd", "awk 'BEGIN{for(i=0;i<16384;i++){printf \"AAAAAAAA\"; printf \"BBBBBBBB\" > \"/dev/stderr\"}}'");
        in.put("backend", backend);
        in.put("timeout_ms", "1500");

        Hashtable<String, Object> out = new Hashtable<>();
        plugin.equals(new Object[]{"exec", in, out});

        String ok = out.get("ok") instanceof byte[] ? new String((byte[]) out.get("ok"), "UTF-8") : String.valueOf(out.get("ok"));
        int stdoutLen = out.get("stdout") instanceof byte[] ? ((byte[]) out.get("stdout")).length : -1;
        int stderrLen = out.get("stderr") instanceof byte[] ? ((byte[]) out.get("stderr")).length : -1;
        System.out.println("ok=" + ok + " stdout=" + stdoutLen + " stderr=" + stderrLen);
        if (!"1".equals(ok) || stdoutLen != 131072 || stderrLen != 131072) {
            System.exit(2);
        }
    }
}
`
	javaSrcPath := filepath.Join(tmpDir, "CmdExecMixedOutputProbe.java")
	if err := os.WriteFile(javaSrcPath, []byte(harnessSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	javacBin := filepath.Join(jdkHome, "bin", "javac")
	javaBin := filepath.Join(jdkHome, "bin", "java")
	if out, err := exec.Command(javacBin, "-d", tmpDir, javaSrcPath).CombinedOutput(); err != nil {
		t.Fatalf("javac failed: %v\n%s", err, string(out))
	}

	variants := []struct {
		className string
		fileName  string
	}{
		{"CmdExecPlugin", "CmdExecPlugin.class"},
		{"CmdExecPlugin_j8_unix", "CmdExecPlugin_j8_unix.class"},
		{"CmdExecPlugin_j11_unix", "CmdExecPlugin_j11_unix.class"},
	}

	for _, v := range variants {
		classPath := filepath.Join(pluginsDir, v.fileName)
		for _, backend := range []string{"ffm", "jna"} {
			t.Run(fmt.Sprintf("%s/%s", v.className, backend), func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
				defer cancel()
				cp := tmpDir + string(os.PathListSeparator) + jnaJar
				cmd := exec.CommandContext(ctx, javaBin, "--enable-native-access=ALL-UNNAMED", "-cp", cp, "CmdExecMixedOutputProbe", classPath, v.className, backend)
				out, err := cmd.CombinedOutput()
				if ctx.Err() == context.DeadlineExceeded {
					t.Fatalf("%s backend=%s hung indefinitely (>4s, ignoring timeout_ms=1500) on mixed 128KB stdout+stderr",
						v.className, backend)
				}
				if err != nil {
					t.Fatalf("%s backend=%s failed: %v\noutput: %s",
						v.className, backend, err, strings.TrimSpace(string(out)))
				}
			})
		}
	}
}
