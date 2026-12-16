package hooks

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
	php, phpErr := exec.LookPath("php")
	tmpDir := t.TempDir()
	for _, profile := range traffic.BuiltinTrafficProfiles() {
		for _, prepend := range []bool{false, true} {
			generated := GeneratePHPWithTrafficProfile(pskHex, hex.EncodeToString(siteBaseID[:]), prepend, profile)
			if len(generated.Content) > 18432 {
				t.Fatalf("generated PHP profile=%s prepend=%t size = %d, want <= 18432", profile.ID, prepend, len(generated.Content))
			}
			if strings.Contains(generated.Content, "class NoOneConnector") || strings.Contains(generated.Content, "ntlvBody") || strings.Contains(generated.Content, "@mux") {
				t.Fatal("generated PHP embeds connector implementation")
			}
			for _, required := range []string{"function_exists('random_bytes')", "call_user_func('random_bytes'", "LOCK_EX | LOCK_NB", "zlib.output_compression", `DIRECTORY_SEPARATOR === '\\'`} {
				if !strings.Contains(generated.Content, required) {
					t.Fatalf("generated PHP profile=%s prepend=%t missing %q", profile.ID, prepend, required)
				}
			}
			if strings.Contains(generated.Content, "finally") {
				t.Fatalf("generated PHP profile=%s prepend=%t uses PHP 5.5+ finally keyword", profile.ID, prepend)
			}
			if phpErr == nil {
				path := filepath.Join(tmpDir, profile.ID+"_"+strconv.FormatBool(prepend)+"_"+generated.Filename)
				if err := os.WriteFile(path, []byte(generated.Content), 0o600); err != nil {
					t.Fatal(err)
				}
				if output, err := exec.Command(php, "-l", path).CombinedOutput(); err != nil {
					t.Fatalf("php -l (%s prepend=%t): %v\n%s", profile.ID, prepend, err, output)
				}
			}
		}
	}
	if phpErr != nil {
		t.Skip("php is not installed")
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

	// Locate the isolated .nn_* slot directory and remove its replay cache created during staging.
	slotDir := findPHPSlotDir(t, cacheDir)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(slotDir)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o700 {
			t.Fatalf("slot dir perm = %o, want 0700", info.Mode().Perm())
		}
	}
	replayPath := filepath.Join(slotDir, "replay")
	if _, err := os.Stat(replayPath); err != nil {
		t.Fatalf("expected replay file inside slot dir: %v", err)
	}
	if err := os.Remove(replayPath); err != nil {
		t.Fatal(err)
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

	if _, err := os.Stat(replayPath); !os.IsNotExist(err) {
		t.Fatalf("staged PHP business frame recreated bootstrap replay file %q (err=%v)", replayPath, err)
	}
}

func findPHPSlotDir(t *testing.T, cacheDir string) string {
	t.Helper()
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	var found string
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), ".nn_") {
			if found != "" {
				t.Fatalf("expected single .nn_* slot dir, found multiple in %s", cacheDir)
			}
			found = filepath.Join(cacheDir, entry.Name())
		}
	}
	if found == "" {
		t.Fatalf("expected .nn_* slot dir in %s", cacheDir)
	}
	return found
}

func TestPHPBootstrapChunkedBodyAndOuterOutputBufferIsolation(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php is not installed")
	}
	pskHex := strings.Repeat("44", 32)
	psk, _ := hex.DecodeString(pskHex)
	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, siteBaseID)
	if err != nil {
		t.Fatal(err)
	}
	tp := traffic.DefaultTrafficProfile()
	tp.Request.Match = []traffic.MatchRule{{Location: "header", Name: "X-Gate", Op: "exact", Value: "1"}}
	generated := GeneratePHPWithTrafficProfile(pskHex, hex.EncodeToString(siteBaseID[:]), true, tp)

	tmpDir := t.TempDir()
	cacheDir := filepath.Join(tmpDir, "cache")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}

	runPrepend := func(wire []byte, contentLengthExpr string, gateHeader bool) []byte {
		t.Helper()
		reqPath := filepath.Join(tmpDir, "req.bin")
		if err := os.WriteFile(reqPath, wire, 0o600); err != nil {
			t.Fatal(err)
		}
		cliScript := strings.Replace(generated.Content, `'php://input'`, QuotePHPString(filepath.ToSlash(reqPath)), 1)
		cliPath := filepath.Join(tmpDir, "noone_prepend_cli.php")
		if err := os.WriteFile(cliPath, []byte(cliScript), 0o600); err != nil {
			t.Fatal(err)
		}
		wrapper := filepath.Join(tmpDir, "invoke_prepend.php")
		var b strings.Builder
		b.WriteString("<?php\n")
		b.WriteString("ob_start();\necho 'STRAY_OUTER_BUFFER';\n")
		b.WriteString("$_SERVER['REQUEST_METHOD']='POST';\n")
		b.WriteString("$_SERVER['CONTENT_TYPE']='application/octet-stream';\n")
		if gateHeader {
			b.WriteString("$_SERVER['HTTP_X_GATE']='1';\n")
		}
		if contentLengthExpr != "" {
			b.WriteString("$_SERVER['CONTENT_LENGTH']=" + contentLengthExpr + ";\n")
		}
		b.WriteString("require " + QuotePHPString(filepath.ToSlash(cliPath)) + ";\n")
		b.WriteString("echo '|HOST_FALLTHROUGH';\n")
		if err := os.WriteFile(wrapper, []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(php, "-d", `sys_temp_dir="`+filepath.ToSlash(cacheDir)+`"`, "-d", "apc.enable_cli=0", "-d", "display_errors=1", wrapper)
		cmd.Env = append(os.Environ(), "TMPDIR="+cacheDir, "TMP="+cacheDir, "TEMP="+cacheDir)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("php invocation failed: %v stderr=%s", err, stderr.String())
		}
		return stdout.Bytes()
	}

	// 1. Unmatched prepend request must preserve outer output buffer and avoid creating temp slot dir.
	unmatchedOut := runPrepend([]byte("hello"), "''", false)
	if string(unmatchedOut) != "STRAY_OUTER_BUFFER|HOST_FALLTHROUGH" {
		t.Fatalf("unmatched prepend stdout = %q, want %q", string(unmatchedOut), "STRAY_OUTER_BUFFER|HOST_FALLTHROUGH")
	}
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("unmatched prepend request created cache entries: %v", entries)
	}

	// 2. Empty CONTENT_LENGTH (nginx FastCGI chunked request) must still read php://input and strip outer OB on auth response.
	pingPlain, err := ntlv.EncodeMap(map[string]any{"op": "ping"})
	if err != nil {
		t.Fatal(err)
	}
	nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	if err != nil {
		t.Fatal(err)
	}
	traceID, err := envelope.NewTraceID()
	if err != nil {
		t.Fatal(err)
	}
	pingWire, err := envelope.PackFrame(keys, envelope.Header{
		Mode:       envelope.ModeUnaryRPC,
		EndpointID: envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{}),
		Nonce:      nonce,
		TraceID:    traceID,
	}, pingPlain)
	if err != nil {
		t.Fatal(err)
	}
	challengeWire := runPrepend(pingWire, "''", true)
	if bytes.Contains(challengeWire, []byte("STRAY_OUTER_BUFFER")) || bytes.Contains(challengeWire, []byte("HOST_FALLTHROUGH")) {
		t.Fatalf("authenticated response leaked outer buffer or host fallthrough: %q", string(challengeWire))
	}
	hdr, chPlain, err := envelope.UnpackFrame(keys, challengeWire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
	if err != nil {
		t.Fatalf("chunked request challenge unpack failed: %v", err)
	}
	if hdr.Flags != (envelope.FlagResponse|envelope.FlagBootstrap|envelope.FlagError) || !bytes.HasPrefix(chPlain, []byte("NNBS\x01\x04")) {
		t.Fatalf("unexpected challenge flags=%#x plain=%x", hdr.Flags, chPlain)
	}

	// 3. Oversized chunked stream (missing CONTENT_LENGTH) must abort early and fall through without executing bootstrap.
	oversized := bytes.Repeat([]byte("A"), tp.MaxEncodedRequestBytes()+1024)
	overOut := runPrepend(oversized, "", true)
	if string(overOut) != "STRAY_OUTER_BUFFER|HOST_FALLTHROUGH" {
		t.Fatalf("oversized chunked stdout = %q, want host fallthrough", string(overOut))
	}
}

func TestPHPBootstrapBoundedLockTimeout(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php is not installed")
	}
	pskHex := strings.Repeat("55", 32)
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

	packPing := func() []byte {
		t.Helper()
		plain, err := ntlv.EncodeMap(map[string]any{"op": "ping"})
		if err != nil {
			t.Fatal(err)
		}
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
			EndpointID: envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{}),
			Nonce:      nonce,
			TraceID:    traceID,
		}, plain)
		if err != nil {
			t.Fatal(err)
		}
		return wire
	}

	invoke := func(wire []byte) []byte {
		t.Helper()
		reqPath := filepath.Join(tmpDir, "req_lock.bin")
		if err := os.WriteFile(reqPath, wire, 0o600); err != nil {
			t.Fatal(err)
		}
		cliScript := strings.Replace(generated.Content, `'php://input'`, QuotePHPString(filepath.ToSlash(reqPath)), 1)
		cliPath := filepath.Join(tmpDir, "noone_lock_cli.php")
		if err := os.WriteFile(cliPath, []byte(cliScript), 0o600); err != nil {
			t.Fatal(err)
		}
		wrapper := filepath.Join(tmpDir, "invoke_lock.php")
		code := "<?php\n$_SERVER['REQUEST_METHOD']='POST';$_SERVER['CONTENT_TYPE']='application/octet-stream';$_SERVER['CONTENT_LENGTH']='" +
			strconv.Itoa(len(wire)) + "';$_SERVER['SCRIPT_FILENAME']=" + QuotePHPString(filepath.ToSlash(cliPath)) + ";require " + QuotePHPString(filepath.ToSlash(cliPath)) + ";"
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

	// Prime the slot directory and lock file via an initial uncontended challenge request.
	firstResp := invoke(packPing())
	if _, _, err := envelope.UnpackFrame(keys, firstResp, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())}); err != nil {
		t.Fatalf("initial challenge failed: %v", err)
	}
	slotDir := findPHPSlotDir(t, cacheDir)
	lockPath := filepath.Join(slotDir, "lock")
	if runtime.GOOS != "windows" {
		info, err := os.Stat(lockPath)
		if err != nil {
			t.Fatalf("expected lock file: %v", err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("lock file perm = %o, want 0600", info.Mode().Perm())
		}
	}

	// Hold an exclusive flock from a separate PHP process and verify the request times out rather than blocking indefinitely.
	readyPath := filepath.Join(tmpDir, "lock.ready")
	holderScript := filepath.Join(tmpDir, "hold_lock.php")
	holderCode := "<?php\n$fp = fopen(" + QuotePHPString(filepath.ToSlash(lockPath)) + ", 'c');\nflock($fp, LOCK_EX);\nfile_put_contents(" + QuotePHPString(filepath.ToSlash(readyPath)) + ", '1');\nsleep(8);\nflock($fp, LOCK_UN);\nfclose($fp);\n"
	if err := os.WriteFile(holderScript, []byte(holderCode), 0o600); err != nil {
		t.Fatal(err)
	}
	holder := exec.Command(php, holderScript)
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = holder.Process.Kill()
		_ = holder.Wait()
	}()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(readyPath); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("lock holder did not acquire flock in time")
		}
		time.Sleep(20 * time.Millisecond)
	}

	start := time.Now()
	contendedResp := invoke(packPing())
	elapsed := time.Since(start)
	if elapsed < 1500*time.Millisecond || elapsed > 6*time.Second {
		t.Fatalf("bounded lock wait elapsed = %v, want within [1.5s, 6s]", elapsed)
	}
	if _, _, err := envelope.UnpackFrame(keys, contendedResp, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())}); err == nil {
		t.Fatal("expected contended lock timeout to fail closed without returning a valid NNEP frame")
	}
}
