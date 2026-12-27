package javaclass

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func findExplicitJDK25PlusToolchain(t *testing.T) (javacBin, javaBin string, ok bool) {
	t.Helper()
	if jc, jv, found := findJDK25PlusToolchain(t); found {
		return jc, jv, true
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", "", false
	}
	patterns := []string{
		filepath.Join(home, ".gradle", "jdks", "*", "*", "Contents", "Home", "bin"),
		filepath.Join(home, ".gradle", "jdks", "*", "bin"),
		"/opt/homebrew/opt/openjdk@27/bin",
		"/opt/homebrew/opt/openjdk@25/bin",
	}
	var candidates []string
	for _, pat := range patterns {
		if strings.Contains(pat, "*") {
			if matches, gerr := filepath.Glob(pat); gerr == nil {
				candidates = append(candidates, matches...)
			}
		} else {
			candidates = append(candidates, pat)
		}
	}
	for _, binDir := range candidates {
		jc := filepath.Join(binDir, "javac")
		jv := filepath.Join(binDir, "java")
		if _, serr := os.Stat(jc); serr != nil {
			continue
		}
		if _, serr := os.Stat(jv); serr != nil {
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
		majorStr, _, _ := strings.Cut(fields[1], ".")
		if majorStr >= "25" && len(majorStr) >= 2 {
			return jc, jv, true
		}
	}
	return "", "", false
}

func TestMajor69ComplexInnerLambdaRecordRenameAndRealJVMExecution(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real JDK 25 complex bytecode test in -short mode")
	}
	javacBin, javaBin, ok := findExplicitJDK25PlusToolchain(t)
	if !ok {
		t.Skip("no JDK 25+ toolchain installed on host")
	}

	tmpDir := t.TempDir()
	srcPath := filepath.Join(tmpDir, "ComplexMajor69Payload.java")
	src := `package demo.complex25;

import java.util.List;
import java.util.function.Function;

public record ComplexMajor69Payload(String label, int weight, ComplexMajor69Payload next) {
    public ComplexMajor69Payload(String label, int weight) {
        this(label, weight, null);
    }

    public static String runSelf() {
        Function<String, String> upper = s -> s.toUpperCase();
        int count = 0;
        for (String _ : List.of("a", "b")) {
            count++;
        }
        Object item = new ComplexMajor69Payload("jdk25", count, new ComplexMajor69Payload("tail", 1));
        String switched = switch (item) {
            case ComplexMajor69Payload(String lbl, int w, ComplexMajor69Payload nx) when w > 1 && nx != null ->
                upper.apply(lbl) + ":" + w + ":" + nx.label();
            default -> "other";
        };
        return switched + "|" + ComplexMajor69Payload.class.getName();
    }
}
`
	if err := os.WriteFile(srcPath, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(javacBin, "--release", "25", "-g", "-d", tmpDir, srcPath).CombinedOutput(); err != nil {
		t.Fatalf("javac --release 25 failed: %v\n%s", err, string(out))
	}

	origBytes, err := os.ReadFile(filepath.Join(tmpDir, "demo", "complex25", "ComplexMajor69Payload.class"))
	if err != nil {
		t.Fatal(err)
	}
	if major, _, err := ReadClassVersion(origBytes); err != nil || major != 69 {
		t.Fatalf("main class version = (%d, %v), want 69", major, err)
	}

	renamedBytes, targetFQCN, err := RandomizeClassName(origBytes, "Task")
	if err != nil {
		t.Fatalf("RandomizeClassName(complex major 69): %v", err)
	}
	gotMajor, _, err := ReadClassVersion(renamedBytes)
	if err != nil || gotMajor != 69 {
		t.Fatalf("renamed class version = (%d, %v), want 69", gotMajor, err)
	}

	renamedPath := filepath.Join(tmpDir, "renamed_complex_69.class")
	if err := os.WriteFile(renamedPath, renamedBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	harnessPath := filepath.Join(tmpDir, "ComplexHarness.java")
	harnessSrc := `import java.lang.reflect.Method;
import java.nio.file.Files;
import java.nio.file.Paths;

public class ComplexHarness {
    static final class MemLoader extends ClassLoader {
        MemLoader(ClassLoader parent) { super(parent); }
        Class<?> loadBytes(String name, byte[] b) {
            return defineClass(name, b, 0, b.length);
        }
    }

    public static void main(String[] args) throws Exception {
        byte[] raw = Files.readAllBytes(Paths.get(args[0]));
        String fqcn = args[1];
        MemLoader loader = new MemLoader(ComplexHarness.class.getClassLoader());
        Class<?> cls = loader.loadBytes(fqcn, raw);
        Method m = cls.getMethod("runSelf");
        System.out.println(m.invoke(null));
    }
}
`
	if err := os.WriteFile(harnessPath, []byte(harnessSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(javacBin, "--release", "25", "-d", tmpDir, harnessPath).CombinedOutput(); err != nil {
		t.Fatalf("javac ComplexHarness failed: %v\n%s", err, string(out))
	}

	runOut, err := exec.Command(javaBin, "-cp", tmpDir, "ComplexHarness", renamedPath, targetFQCN).CombinedOutput()
	if err != nil {
		t.Fatalf("java ComplexHarness failed: %v\n%s", err, string(runOut))
	}
	want := "JDK25:2:tail|" + targetFQCN
	if got := strings.TrimSpace(string(runOut)); got != want {
		t.Fatalf("ComplexHarness output = %q, want %q", got, want)
	}
}
