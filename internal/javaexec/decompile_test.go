package javaexec

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"noone/internal/javagen"
)

func TestDecompileClassesRealJavaGenCLI(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping external runtime/OS tool test in short mode")
	}
	javagenDir := strings.TrimSpace(os.Getenv("NOONE_JAVAGEN_DIR"))
	if javagenDir == "" {
		wd, err := os.Getwd()
		if err == nil {
			cand := filepath.Clean(filepath.Join(wd, "..", "..", "build", "javagen"))
			if isRegularFile(filepath.Join(cand, "javagen-cli.jar")) {
				javagenDir = cand
			}
		}
	}
	if javagenDir == "" {
		t.Skip("build/javagen/javagen-cli.jar not built yet; run ./scripts/build-javagen.sh build/javagen")
	}
	t.Setenv("NOONE_JAVAGEN_DIR", javagenDir)

	ctx := context.Background()
	compiled, err := javagen.DefaultRunner().CompileSnippet(ctx, javagen.SnippetCompileCLIRequest{
		Source: `package sample.cfr;
import java.util.Arrays;
import java.util.stream.Collectors;
public class DecompileTarget {
    public static class Helper {
        public final String label;
        public Helper(String label) { this.label = label; }
    }
    public String format() {
        String joined = Arrays.asList("one", "two").stream()
            .map(s -> s.toUpperCase())
            .collect(Collectors.joining("-"));
        return new Helper(joined).label;
    }
}
`,
		SourceName:    "DecompileTarget.java",
		TargetRelease: 8,
	}, 20*time.Second)
	if err != nil {
		t.Fatalf("CompileSnippet: %v", err)
	}
	if !compiled.OK || len(compiled.Classes) < 2 {
		t.Fatalf("CompileSnippet failed or missing inner class: ok=%v err=%s classes=%d", compiled.OK, compiled.ErrorMessage, len(compiled.Classes))
	}

	inputs := make([]DecompileClassInput, 0, len(compiled.Classes))
	for _, cls := range compiled.Classes {
		inputs = append(inputs, DecompileClassInput{
			ClassName:     cls.ClassName,
			ClassBytesB64: cls.ClassBytesB64,
		})
	}

	resp, err := DecompileClasses(ctx, DecompileRequest{
		PrimaryClassName: "sample.cfr.DecompileTarget",
		Classes:          inputs,
	}, 20*time.Second)
	if err != nil {
		t.Fatalf("DecompileClasses: %v", err)
	}
	if !resp.OK || resp.Decompiler != "cfr-0.152" {
		t.Fatalf("unexpected decompile response: %+v", resp)
	}
	if !strings.Contains(resp.SourceCode, "class DecompileTarget") || !strings.Contains(resp.SourceCode, "class Helper") {
		t.Fatalf("expected DecompileTarget and inner Helper in CFR output:\n%s", resp.SourceCode)
	}

	// Verify invalid bytecode fails cleanly with structured error code.
	_, badErr := DecompileClasses(ctx, DecompileRequest{
		PrimaryClassName: "sample.Broken",
		Classes: []DecompileClassInput{{
			ClassName:     "sample.Broken",
			ClassBytesB64: base64.StdEncoding.EncodeToString([]byte("0123456789abcdef")),
		}},
	}, 10*time.Second)
	if code, ok := IsErrorCode(badErr); !ok || code != "invalid_bytecode" {
		t.Fatalf("expected invalid_bytecode error, got %v", badErr)
	}
}
