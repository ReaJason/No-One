package javaclass

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func findJDK25PlusToolchain(t *testing.T) (javacBin, javaBin string, ok bool) {
	t.Helper()
	var candidates []string
	if envBin := strings.TrimSpace(os.Getenv("NOONE_JDK25_HOME")); envBin != "" {
		candidates = append(candidates, filepath.Join(envBin, "bin"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if entries, err := filepath.Glob(filepath.Join(home, ".local", "share", "mise", "installs", "java", "*", "bin")); err == nil {
			candidates = append(candidates, entries...)
		}
	}
	if p, err := exec.LookPath("javac"); err == nil {
		candidates = append(candidates, filepath.Dir(p))
	}
	for _, binDir := range candidates {
		jc := filepath.Join(binDir, "javac")
		jv := filepath.Join(binDir, "java")
		if _, err := os.Stat(jc); err != nil {
			continue
		}
		if _, err := os.Stat(jv); err != nil {
			continue
		}
		out, err := exec.Command(jc, "-version").CombinedOutput()
		if err != nil {
			continue
		}
		fields := strings.Fields(string(out))
		if len(fields) < 2 {
			continue
		}
		ver := fields[1]
		majorStr, _, _ := strings.Cut(ver, ".")
		major, err := strconv.Atoi(majorStr)
		if err != nil || major < 25 {
			continue
		}
		return jc, jv, true
	}
	return "", "", false
}

func TestMajor69JDK25ClassRenameAndRealJVMExecution(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real JDK 25 bytecode test in -short mode")
	}
	javacBin, javaBin, ok := findJDK25PlusToolchain(t)
	if !ok {
		t.Skip("no JDK 25+ toolchain installed on host")
	}

	tmpDir := t.TempDir()
	srcPath := filepath.Join(tmpDir, "Jdk25Payload.java")
	src := `package demo.jdk25;

import java.util.List;

public record Jdk25Payload(String label, Jdk25Payload next) {
    public Jdk25Payload(String label) {
        this(label, null);
    }

    public String describe() {
        Object obj = List.of(label, next == null ? "leaf" : next.label());
        return switch (obj) {
            case List<?> items when !items.isEmpty() -> {
                String _ = "unnamed-var-jdk22-plus";
                yield "ok:" + items.get(0) + ":" + items.get(1);
            }
            default -> "empty";
        };
    }

    public static String runSelf() {
        Jdk25Payload child = new Jdk25Payload("child");
        Jdk25Payload root = new Jdk25Payload("root", child);
        return root.describe() + "|" + Jdk25Payload.class.getName();
    }
}
`
	if err := os.WriteFile(srcPath, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(javacBin, "--release", "25", "-g", "-d", tmpDir, srcPath).CombinedOutput(); err != nil {
		t.Fatalf("javac --release 25 failed: %v\n%s", err, string(out))
	}

	classPath := filepath.Join(tmpDir, "demo", "jdk25", "Jdk25Payload.class")
	origBytes, err := os.ReadFile(classPath)
	if err != nil {
		t.Fatal(err)
	}
	major, minor, err := ReadClassVersion(origBytes)
	if err != nil {
		t.Fatalf("ReadClassVersion: %v", err)
	}
	if major != 69 || minor != 0 {
		t.Fatalf("compiled class version = %d.%d, want 69.0", major, minor)
	}
	origName, err := ReadClassName(origBytes)
	if err != nil || origName != "demo.jdk25.Jdk25Payload" {
		t.Fatalf("ReadClassName = (%q, %v), want demo.jdk25.Jdk25Payload", origName, err)
	}

	renamedBytes, targetFQCN, err := RandomizeClassName(origBytes, "Task")
	if err != nil {
		t.Fatalf("RandomizeClassName(major 69): %v", err)
	}
	gotMajor, _, err := ReadClassVersion(renamedBytes)
	if err != nil || gotMajor != 69 {
		t.Fatalf("renamed class version = (%d, %v), want 69", gotMajor, err)
	}
	gotName, err := ReadClassName(renamedBytes)
	if err != nil || gotName != targetFQCN {
		t.Fatalf("renamed ReadClassName = (%q, %v), want %q", gotName, err, targetFQCN)
	}

	renamedFile := filepath.Join(tmpDir, "renamed_69.class")
	if err := os.WriteFile(renamedFile, renamedBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	harnessPath := filepath.Join(tmpDir, "VerifyMajor69Harness.java")
	harnessSrc := `import java.lang.reflect.*;
import java.nio.file.*;

public class VerifyMajor69Harness {
    static final class MemLoader extends ClassLoader {
        Class<?> loadBytes(String name, byte[] b) {
            return defineClass(name, b, 0, b.length);
        }
    }

    public static void main(String[] args) throws Exception {
        byte[] raw = Files.readAllBytes(Paths.get(args[0]));
        String fqcn = args[1];
        Class<?> cls = new MemLoader().loadBytes(fqcn, raw);
        if (!cls.isRecord()) {
            throw new IllegalStateException("expected record class");
        }
        RecordComponent[] comps = cls.getRecordComponents();
        if (comps.length != 2 || comps[1].getType() != cls) {
            throw new IllegalStateException("self-referencing record component type mismatch: " + comps[1].getType());
        }
        Method m = cls.getMethod("runSelf");
        String out = (String) m.invoke(null);
        System.out.println(out);
    }
}
`
	if err := os.WriteFile(harnessPath, []byte(harnessSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(javacBin, "--release", "25", "-d", tmpDir, harnessPath).CombinedOutput(); err != nil {
		t.Fatalf("javac harness failed: %v\n%s", err, string(out))
	}

	runOut, err := exec.Command(javaBin, "-cp", tmpDir, "VerifyMajor69Harness", renamedFile, targetFQCN).CombinedOutput()
	if err != nil {
		t.Fatalf("java VerifyMajor69Harness failed: %v\n%s", err, string(runOut))
	}
	wantOut := "ok:root:child|" + targetFQCN
	if got := strings.TrimSpace(string(runOut)); got != wantOut {
		t.Fatalf("JVM output = %q, want %q", got, wantOut)
	}
}
