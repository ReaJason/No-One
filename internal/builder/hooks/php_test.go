package hooks

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"noone/internal/comm/bootstrap"
	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/traffic"
)

func TestPHPBootstrapTemplateIsMinimalAndSyntacticallyValid(t *testing.T) {
	pskHex := strings.Repeat("01", 32)
	psk, _ := hex.DecodeString(pskHex)
	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	for _, profile := range traffic.BuiltinTrafficProfiles() {
		for _, prepend := range []bool{false, true} {
			generated := GeneratePHPWithTrafficProfile(pskHex, hex.EncodeToString(siteBaseID[:]), prepend, profile)
			if len(generated.Content) > 18432 {
				t.Fatalf("generated PHP profile=%s prepend=%t size = %d, want <= 18432", profile.ID, prepend, len(generated.Content))
			}
			if strings.Contains(generated.Content, "class NoOneConnector") || strings.Contains(generated.Content, "ntlvBody") || strings.Contains(generated.Content, "@mux") {
				t.Fatal("generated PHP embeds connector implementation")
			}
		}
	}
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php is not installed")
	}
	generated := GeneratePHPWithTrafficProfile(pskHex, hex.EncodeToString(siteBaseID[:]), false, traffic.DefaultTrafficProfile())
	path := filepath.Join(t.TempDir(), generated.Filename)
	if err := os.WriteFile(path, []byte(generated.Content), 0o600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(php, "-l", path).CombinedOutput(); err != nil {
		t.Fatalf("php -l: %v\n%s", err, output)
	}
}

func TestPHPBootstrapSkipsReplayCacheForStagedBusinessFrames(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php is not installed")
	}
	pskHex := strings.Repeat("33", 32)
	psk, _ := hex.DecodeString(pskHex)
	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, siteBaseID)
	if err != nil {
		t.Fatal(err)
	}
	generated := GeneratePHPWithTrafficProfile(pskHex, hex.EncodeToString(siteBaseID[:]), false, traffic.DefaultTrafficProfile())
	tmpDir := t.TempDir()
	cacheDir := filepath.Join(tmpDir, "cache")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}

	execPHP := func(wire []byte) []byte {
		t.Helper()
		reqPath := filepath.Join(tmpDir, "req.bin")
		if err := os.WriteFile(reqPath, wire, 0o600); err != nil {
			t.Fatal(err)
		}
		cliScript := strings.Replace(generated.Content, `'php://input'`, QuotePHPString(filepath.ToSlash(reqPath)), 1)
		cliPath := filepath.Join(tmpDir, "noone_cli.php")
		if err := os.WriteFile(cliPath, []byte(cliScript), 0o600); err != nil {
			t.Fatal(err)
		}
		cliQuoted := QuotePHPString(filepath.ToSlash(cliPath))
		wrapper := filepath.Join(tmpDir, "invoke.php")
		code := "<?php\n$_SERVER['REQUEST_METHOD']='POST';$_SERVER['CONTENT_TYPE']='application/octet-stream';$_SERVER['CONTENT_LENGTH']='" +
			strconv.Itoa(len(wire)) + "';$_SERVER['SCRIPT_FILENAME']=" + cliQuoted + ";require " + cliQuoted + ";"
		if err := os.WriteFile(wrapper, []byte(code), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(php, "-d", `sys_temp_dir="`+filepath.ToSlash(cacheDir)+`"`, "-d", "apc.enable_cli=0", wrapper)
		cmd.Env = append(os.Environ(), "TMPDIR="+cacheDir, "TMP="+cacheDir, "TEMP="+cacheDir)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("php invocation failed: %v stderr=%s", err, stderr.String())
		}
		return stdout.Bytes()
	}

	pack := func(flags uint8, plain []byte) []byte {
		t.Helper()
		nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		if err != nil {
			t.Fatal(err)
		}
		traceID, err := envelope.NewTraceID()
		if err != nil {
			t.Fatal(err)
		}
		wire, err := envelope.PackFrame(keys, envelope.Header{
			Mode:       envelope.ModeUnaryRPC,
			Flags:      flags,
			EndpointID: envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{}),
			Nonce:      nonce,
			TraceID:    traceID,
		}, plain)
		if err != nil {
			t.Fatal(err)
		}
		return wire
	}

	bundle, err := bootstrap.PrepareConnectorBundle(bootstrap.RuntimePHP, bootstrap.CapPersistEncryptedTemp)
	if err != nil {
		t.Fatal(err)
	}
	stage := make([]byte, 56)
	copy(stage, "NNBS\x01")
	stage[5] = bootstrap.OpStageChunk
	binary.BigEndian.PutUint16(stage[18:20], 1)
	binary.BigEndian.PutUint32(stage[20:24], uint32(len(bundle.Payload)))
	copy(stage[24:56], bundle.RawSHA256[:])
	stage = append(stage, bundle.Payload...)

	ackWire := execPHP(pack(envelope.FlagBootstrap, stage))
	_, ackPlain, err := envelope.UnpackFrame(keys, ackWire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
	if err != nil || string(ackPlain) != "NNBS\x01\x01\x00\x00" {
		t.Fatalf("stage ack = %x, err = %v", ackPlain, err)
	}

	// Remove bootstrap replay cache files created during staging; a subsequent staged business frame must not recreate them.
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), "_replay") {
			if err := os.Remove(filepath.Join(cacheDir, entry.Name())); err != nil {
				t.Fatal(err)
			}
		}
	}

	pingPlain, err := ntlv.EncodeMap(map[string]any{"op": "ping"})
	if err != nil {
		t.Fatal(err)
	}
	respWire := execPHP(pack(0, pingPlain))
	_, respPlain, err := envelope.UnpackFrame(keys, respWire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
	if err != nil {
		t.Fatalf("business ping unpack: %v", err)
	}
	values, err := ntlv.DecodeMap(respPlain)
	if err != nil {
		t.Fatal(err)
	}
	if pong, _ := ntlv.GetString(values, "pong"); pong != "1" {
		t.Fatalf("business ping pong = %q", pong)
	}

	entries, err = os.ReadDir(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), "_replay") {
			t.Fatalf("staged PHP business frame recreated bootstrap replay file %q", entry.Name())
		}
	}
}
