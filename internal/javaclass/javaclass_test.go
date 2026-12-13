package javaclass

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"noone/internal/assets"
	"noone/internal/nnep"
)

func TestSampleClassNameProperties(t *testing.T) {
	seenConn := make(map[string]struct{})
	for range 32 {
		name, err := SampleClassName("Connector")
		if err != nil {
			t.Fatalf("SampleClassName(Connector): %v", err)
		}
		if !strings.HasSuffix(name, "Connector") {
			t.Fatalf("Connector name %q missing suffix", name)
		}
		if !reJavaFQCN.MatchString(name) || !strings.Contains(name, ".") {
			t.Fatalf("invalid FQCN %q", name)
		}
		if strings.HasPrefix(name, "java.") || strings.Contains(name, "NoOne") {
			t.Fatalf("unexpected prefix or fixed token in %q", name)
		}
		seenConn[name] = struct{}{}
	}
	if len(seenConn) < 20 {
		t.Fatalf("expected high entropy across 32 Connector samples, got %d unique names", len(seenConn))
	}

	seenPlugin := make(map[string]struct{})
	for range 32 {
		name, err := SampleClassName("Plugin")
		if err != nil {
			t.Fatalf("SampleClassName(Plugin): %v", err)
		}
		if !strings.HasSuffix(name, "Plugin") {
			t.Fatalf("Plugin name %q missing suffix", name)
		}
		if !reJavaFQCN.MatchString(name) || !strings.Contains(name, ".") {
			t.Fatalf("invalid FQCN %q", name)
		}
		seenPlugin[name] = struct{}{}
	}
	if len(seenPlugin) < 20 {
		t.Fatalf("expected high entropy across 32 Plugin samples, got %d unique names", len(seenPlugin))
	}

	for _, bad := range []string{"", "connector", "123Plugin", "Bad-Suffix", strings.Repeat("A", 64)} {
		if _, err := Sample(bad); err == nil {
			t.Fatalf("Sample(%q) unexpectedly succeeded", bad)
		}
	}
}

func TestWordlistsMatchUpstreamCommonJar(t *testing.T) {
	matches, err := filepath.Glob(filepath.Join("..", "..", "build", "javagen", "lib", "memshell-party-common-*.jar"))
	if err != nil || len(matches) == 0 {
		t.Skip("local build/javagen/lib/memshell-party-common-*.jar not present")
	}
	zr, err := zip.OpenReader(matches[0])
	if err != nil {
		t.Fatalf("open %s: %v", matches[0], err)
	}
	defer zr.Close()

	want := map[string]string{
		"com/reajason/javaweb/naming/package-words.txt":  packageWordsRaw,
		"com/reajason/javaweb/naming/class-prefixes.txt": classPrefixesRaw,
		"com/reajason/javaweb/naming/class-middles.txt":  classMiddlesRaw,
	}
	found := 0
	for _, f := range zr.File {
		expected, ok := want[f.Name]
		if !ok {
			continue
		}
		found++
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open entry %s: %v", f.Name, err)
		}
		var buf bytes.Buffer
		if _, err := buf.ReadFrom(rc); err != nil {
			_ = rc.Close()
			t.Fatalf("read entry %s: %v", f.Name, err)
		}
		_ = rc.Close()
		if buf.String() != expected {
			t.Fatalf("embedded wordlist %s drifted from %s", f.Name, matches[0])
		}
	}
	if found != len(want) {
		t.Fatalf("found %d/%d naming resources in %s", found, len(want), matches[0])
	}
}

func TestRenameAllEmbeddedJavaArtifactsAndRunInRealJVM(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real JVM verification in -short mode")
	}
	javacBin, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("javac not installed")
	}
	javaBin, err := exec.LookPath("java")
	if err != nil {
		t.Skip("java not installed")
	}

	rawConn, err := assets.ConnectorArtifact("java")
	if err != nil {
		t.Fatal(err)
	}
	renamedConn, connName, err := RandomizeClassName(rawConn, "Connector")
	if err != nil {
		t.Fatalf("RandomizeClassName(connector): %v", err)
	}
	gotConnName, err := ReadClassName(renamedConn)
	if err != nil {
		t.Fatalf("ReadClassName(connector): %v", err)
	}
	if gotConnName != connName {
		t.Fatalf("connector class name = %q, want %q", gotConnName, connName)
	}
	if major := binary.BigEndian.Uint16(renamedConn[6:8]); major != 49 {
		t.Fatalf("connector major version = %d, want 49", major)
	}

	type pluginFixture struct {
		id      string
		ver     string
		orig    string
		load    func(string) ([]byte, string, error)
		args    map[string][]byte
		wantKey string
	}
	plugins := []pluginFixture{
		{
			id:      "diag.sys_info",
			ver:     "1.0.0",
			orig:    "DiagSysInfoPlugin",
			load:    assets.DiagPluginArtifact,
			args:    map[string][]byte{"scope": []byte("handshake")},
			wantKey: "data",
		},
		{
			id:      "fs.manager",
			ver:     "1.0.0",
			orig:    "FsManagerPlugin",
			load:    assets.FsManagerPluginArtifact,
			args:    map[string][]byte{"action": []byte("list"), "path": []byte(".")},
			wantKey: "ok",
		},
		{
			id:      "cmd.exec",
			ver:     "1.0.0",
			orig:    "CmdExecPlugin",
			load:    assets.CmdExecPluginArtifact,
			args:    map[string][]byte{"cmd": []byte("echo javaclass-ok")},
			wantKey: "ok",
		},
	}

	pskHex := "404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f"
	pskBytes, _ := hex.DecodeString(pskHex)
	keys, err := nnep.DeriveKeys(pskBytes)
	if err != nil {
		t.Fatal(err)
	}
	nowUnix := uint32(1796800000)

	pingFrame, err := nnep.PackFrame(keys, false, map[string][]byte{"op": []byte("ping")}, nowUnix, nil)
	if err != nil {
		t.Fatal(err)
	}

	type encodedExec struct {
		id       string
		wantKey  string
		fqcn     string
		reqFrame []byte
	}
	var execFrames []encodedExec
	for _, p := range plugins {
		raw, _, err := p.load("java")
		if err != nil {
			t.Fatalf("load %s: %v", p.id, err)
		}
		origName, err := ReadClassName(raw)
		if err != nil || origName != p.orig {
			t.Fatalf("orig %s class = %q (err=%v), want %q", p.id, origName, err, p.orig)
		}
		renamed, pluginName, err := RandomizeClassName(raw, "Plugin")
		if err != nil {
			t.Fatalf("RandomizeClassName(%s): %v", p.id, err)
		}
		gotName, err := ReadClassName(renamed)
		if err != nil || gotName != pluginName {
			t.Fatalf("renamed %s class = %q (err=%v), want %q", p.id, gotName, err, pluginName)
		}
		if gotName == p.orig {
			t.Fatalf("renamed %s class did not change from %q", p.id, p.orig)
		}
		if major := binary.BigEndian.Uint16(renamed[6:8]); major != 49 {
			t.Fatalf("plugin %s major version = %d, want 49", p.id, major)
		}

		kv, err := nnep.EncodePluginExecKV(nnep.PluginExecRequest{
			PluginID:  p.id,
			PluginVer: p.ver,
			Payload:   renamed,
			Cache:     true,
			Args:      p.args,
		})
		if err != nil {
			t.Fatal(err)
		}
		frame, err := nnep.PackFrame(keys, false, kv, nowUnix, nil)
		if err != nil {
			t.Fatal(err)
		}
		execFrames = append(execFrames, encodedExec{
			id:       p.id,
			wantKey:  p.wantKey,
			fqcn:     pluginName,
			reqFrame: frame,
		})
	}

	tmpDir := t.TempDir()
	harnessSrc := fmt.Sprintf(`import java.io.*;
import java.nio.file.*;
import java.util.*;

public class VerifyRenamedHarness {
    static final class MemLoader extends ClassLoader {
        MemLoader(ClassLoader parent) { super(parent); }
        Class<?> loadBytes(String name, byte[] b) { return defineClass(name, b, 0, b.length); }
    }

    public static void main(String[] args) throws Exception {
        byte[] connBytes = Files.readAllBytes(Paths.get(args[0]));
        String connName = args[1];
        byte[] psk = hexToBytes("%s");
        int nowSec = %d;

        MemLoader loader = new MemLoader(VerifyRenamedHarness.class.getClassLoader());
        Class<?> cls = loader.loadBytes(connName, connBytes);
        if (!connName.equals(cls.getName())) {
            throw new IllegalStateException("loaded class name mismatch: " + cls.getName());
        }
        Object connector = cls.getConstructor(byte[].class).newInstance((Object) psk);

        for (int i = 2; i < args.length; i++) {
            byte[] req = Files.readAllBytes(Paths.get(args[i]));
            byte[][] outHolder = new byte[1][];
            boolean ok = connector.equals(new Object[]{req, outHolder, Integer.valueOf(nowSec)});
            if (!ok || outHolder[0] == null) {
                throw new IllegalStateException("connector rejected frame " + i);
            }
            System.out.println(Base64.getEncoder().encodeToString(outHolder[0]));
        }
    }

    private static byte[] hexToBytes(String h) {
        byte[] out = new byte[h.length() / 2];
        for (int i = 0; i < out.length; i++) {
            out[i] = (byte) Integer.parseInt(h.substring(i * 2, i * 2 + 2), 16);
        }
        return out;
    }
}
`, pskHex, nowUnix)

	javaSrc := filepath.Join(tmpDir, "VerifyRenamedHarness.java")
	if err := os.WriteFile(javaSrc, []byte(harnessSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(javacBin, "-d", tmpDir, javaSrc).CombinedOutput(); err != nil {
		t.Fatalf("javac harness failed: %v\n%s", err, string(out))
	}

	connPath := filepath.Join(tmpDir, "connector.class")
	if err := os.WriteFile(connPath, renamedConn, 0o600); err != nil {
		t.Fatal(err)
	}
	pingPath := filepath.Join(tmpDir, "ping.bin")
	if err := os.WriteFile(pingPath, pingFrame, 0o600); err != nil {
		t.Fatal(err)
	}

	runArgs := []string{"-cp", tmpDir, "VerifyRenamedHarness", connPath, connName, pingPath}
	for i, ef := range execFrames {
		p := filepath.Join(tmpDir, fmt.Sprintf("plugin_%d.bin", i))
		if err := os.WriteFile(p, ef.reqFrame, 0o600); err != nil {
			t.Fatal(err)
		}
		runArgs = append(runArgs, p)
	}

	out, err := exec.Command(javaBin, runArgs...).CombinedOutput()
	if err != nil {
		t.Fatalf("java harness failed: %v\n%s", err, string(out))
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 1+len(execFrames) {
		t.Fatalf("got %d responses, want %d\noutput:\n%s", len(lines), 1+len(execFrames), string(out))
	}

	pingRespWire, err := base64.StdEncoding.DecodeString(strings.TrimSpace(lines[0]))
	if err != nil {
		t.Fatalf("decode ping response: %v", err)
	}
	_, pingKV, err := nnep.UnpackFrame(keys, true, pingRespWire, nowUnix)
	if err != nil {
		t.Fatalf("unpack ping response: %v", err)
	}
	if string(pingKV["status"]) != "ok" || string(pingKV["pong"]) != "1" {
		t.Fatalf("unexpected ping response: status=%q pong=%q", pingKV["status"], pingKV["pong"])
	}

	for i, ef := range execFrames {
		respWire, err := base64.StdEncoding.DecodeString(strings.TrimSpace(lines[i+1]))
		if err != nil {
			t.Fatalf("decode %s response: %v", ef.id, err)
		}
		_, respKV, err := nnep.UnpackFrame(keys, true, respWire, nowUnix)
		if err != nil {
			t.Fatalf("unpack %s response: %v", ef.id, err)
		}
		parsed, err := nnep.DecodePluginExecKV(respKV)
		if err != nil {
			t.Fatalf("DecodePluginExecKV(%s, class=%s): %v", ef.id, ef.fqcn, err)
		}
		if len(parsed.Result[ef.wantKey]) == 0 {
			t.Fatalf("plugin %s (class=%s) missing expected key %q in result %v", ef.id, ef.fqcn, ef.wantKey, parsed.Result)
		}
	}
}
