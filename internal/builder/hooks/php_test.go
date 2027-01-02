package hooks

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/chacha20"
	"golang.org/x/crypto/chacha20poly1305"

	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/traffic"
)

const (
	nnep3Ver              = 5
	nnep3HeaderSize       = 48
	nnep3TagSize          = 16
	nnep3MinFrameSize     = 76
	nnep3SessHeaderSize   = 9
	nnep3SessMinFrameSize = 25
	nnep3SuiteAESGCM      = 0x01
	nnep3SuiteAESCTRHMAC  = 0x02
	nnep3SuiteChaChaPoly  = 0x03
	nnep3SuiteChaChaHMAC  = 0x04
	nnep3FlagResponse     = 0x01
	nnep3FlagFIN          = 0x02
	nnep3FlagError        = 0x10
	nnep3FlagBootstrap    = 0x20
	nnep3FlagDuplex       = 0x40
	nnep3ModeUnary        = 0x00
	nnep3ModeHandshake    = 0x01
	nnep3ModeStreamOpen   = 0x02
	nnep3ModeStreamData   = 0x03
	nnep3ModeStreamWindow = 0x04
	nnep3ModeStreamClose  = 0x05
	nnep3ModeStreamReset  = 0x06
	nnep3ModeKeepalive    = 0x07
	nnep3ModePolicySync   = 0x08
)

type nnep3TestKeys struct {
	Env        envelope.DerivedKeys
	SiteBaseID [12]byte
	PRK        [32]byte
	Magic      [2]byte
	C2EEnc     [32]byte
	C2EMac     [32]byte
	E2CEnc     [32]byte
	E2CMac     [32]byte
}

type nnep3SessionKeys struct {
	Suite    byte
	C2EEnc   []byte
	C2EMac   []byte
	C2EIV    [12]byte
	C2EHdr   []byte
	C2EHdrIV [12]byte
	E2CEnc   []byte
	E2CMac   []byte
	E2CIV    [12]byte
	E2CHdr   []byte
	E2CHdrIV [12]byte
}

func nnep3HMAC(key, msg []byte) [32]byte {
	m := hmac.New(sha256.New, key)
	m.Write(msg)
	var out [32]byte
	copy(out[:], m.Sum(nil))
	return out
}

func nnep3DefaultSiteBaseID(psk []byte) [12]byte {
	id, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		panic(err)
	}
	return id
}

func nnep3DeriveKeys(psk []byte, siteBaseID [12]byte) nnep3TestKeys {
	env, err := envelope.DeriveKeys(psk, siteBaseID)
	if err != nil {
		panic(err)
	}
	return nnep3TestKeys{
		Env:        env,
		SiteBaseID: env.SiteBaseID,
		PRK:        env.PRK,
		Magic:      env.Magic,
		C2EEnc:     env.C2EEncKey,
		C2EMac:     env.C2EMacKey,
		E2CEnc:     env.E2CEncKey,
		E2CMac:     env.E2CMacKey,
	}
}

func nnep3DeriveSessionKeys(prk [32]byte, clientSalt, serverSalt []byte, suite byte) nnep3SessionKeys {
	var cs, ss [16]byte
	copy(cs[:], clientSalt)
	copy(ss[:], serverSalt)
	envSk, err := envelope.DeriveSessionKeys(prk, envelope.CipherSuite(suite), cs, ss)
	if err != nil {
		panic(err)
	}
	keyLen := envelope.SuiteKeyLen(envelope.CipherSuite(suite))
	return nnep3SessionKeys{
		Suite:    suite,
		C2EEnc:   append([]byte(nil), envSk.C2EEncKey[:keyLen]...),
		C2EMac:   append([]byte(nil), envSk.C2EMacKey[:]...),
		C2EIV:    envSk.C2EIV,
		C2EHdr:   append([]byte(nil), envSk.C2EHdrKey[:keyLen]...),
		C2EHdrIV: envSk.C2EHdrIV,
		E2CEnc:   append([]byte(nil), envSk.E2CEncKey[:keyLen]...),
		E2CMac:   append([]byte(nil), envSk.E2CMacKey[:]...),
		E2CIV:    envSk.E2CIV,
		E2CHdr:   append([]byte(nil), envSk.E2CHdrKey[:keyLen]...),
		E2CHdrIV: envSk.E2CHdrIV,
	}
}

func nnep3Seal(suite byte, encKey, macKey, nonce, aad, plain []byte, bindNonce bool) ([]byte, []byte, error) {
	switch suite {
	case nnep3SuiteAESGCM:
		blk, err := aes.NewCipher(encKey[:16])
		if err != nil {
			return nil, nil, err
		}
		aead, err := cipher.NewGCM(blk)
		if err != nil {
			return nil, nil, err
		}
		sealed := aead.Seal(nil, nonce, plain, aad)
		return sealed[:len(sealed)-16], sealed[len(sealed)-16:], nil
	case nnep3SuiteAESCTRHMAC:
		ct := make([]byte, len(plain))
		if len(plain) > 0 {
			blk, err := aes.NewCipher(encKey[:16])
			if err != nil {
				return nil, nil, err
			}
			var iv [16]byte
			copy(iv[:12], nonce)
			binary.BigEndian.PutUint32(iv[12:], 1)
			cipher.NewCTR(blk, iv[:]).XORKeyStream(ct, plain)
		}
		m := hmac.New(sha256.New, macKey)
		if bindNonce {
			m.Write(nonce)
		}
		m.Write(aad)
		m.Write(ct)
		return ct, m.Sum(nil)[:16], nil
	case nnep3SuiteChaChaPoly:
		aead, err := chacha20poly1305.New(encKey[:32])
		if err != nil {
			return nil, nil, err
		}
		sealed := aead.Seal(nil, nonce, plain, aad)
		return sealed[:len(sealed)-16], sealed[len(sealed)-16:], nil
	case nnep3SuiteChaChaHMAC:
		ct := make([]byte, len(plain))
		if len(plain) > 0 {
			c, err := chacha20.NewUnauthenticatedCipher(encKey[:32], nonce)
			if err != nil {
				return nil, nil, err
			}
			c.SetCounter(1)
			c.XORKeyStream(ct, plain)
		}
		m := hmac.New(sha256.New, macKey)
		if bindNonce {
			m.Write(nonce)
		}
		m.Write(aad)
		m.Write(ct)
		return ct, m.Sum(nil)[:16], nil
	default:
		return nil, nil, fmt.Errorf("unsupported suite %#x", suite)
	}
}

func nnep3Open(suite byte, encKey, macKey, nonce, aad, ct, tag []byte, bindNonce bool) ([]byte, error) {
	switch suite {
	case nnep3SuiteAESGCM:
		blk, err := aes.NewCipher(encKey[:16])
		if err != nil {
			return nil, err
		}
		aead, err := cipher.NewGCM(blk)
		if err != nil {
			return nil, err
		}
		combined := make([]byte, len(ct)+len(tag))
		copy(combined, ct)
		copy(combined[len(ct):], tag)
		return aead.Open(nil, nonce, combined, aad)
	case nnep3SuiteAESCTRHMAC:
		m := hmac.New(sha256.New, macKey)
		if bindNonce {
			m.Write(nonce)
		}
		m.Write(aad)
		m.Write(ct)
		if !hmac.Equal(m.Sum(nil)[:16], tag) {
			return nil, fmt.Errorf("hmac mismatch")
		}
		plain := make([]byte, len(ct))
		if len(ct) > 0 {
			blk, err := aes.NewCipher(encKey[:16])
			if err != nil {
				return nil, err
			}
			var iv [16]byte
			copy(iv[:12], nonce)
			binary.BigEndian.PutUint32(iv[12:], 1)
			cipher.NewCTR(blk, iv[:]).XORKeyStream(plain, ct)
		}
		return plain, nil
	case nnep3SuiteChaChaPoly:
		aead, err := chacha20poly1305.New(encKey[:32])
		if err != nil {
			return nil, err
		}
		combined := make([]byte, len(ct)+len(tag))
		copy(combined, ct)
		copy(combined[len(ct):], tag)
		return aead.Open(nil, nonce, combined, aad)
	case nnep3SuiteChaChaHMAC:
		m := hmac.New(sha256.New, macKey)
		if bindNonce {
			m.Write(nonce)
		}
		m.Write(aad)
		m.Write(ct)
		if !hmac.Equal(m.Sum(nil)[:16], tag) {
			return nil, fmt.Errorf("hmac mismatch")
		}
		plain := make([]byte, len(ct))
		if len(ct) > 0 {
			c, err := chacha20.NewUnauthenticatedCipher(encKey[:32], nonce)
			if err != nil {
				return nil, err
			}
			c.SetCounter(1)
			c.XORKeyStream(plain, ct)
		}
		return plain, nil
	default:
		return nil, fmt.Errorf("unsupported suite %#x", suite)
	}
}

func nnep3PackStateless(k nnep3TestKeys, mode, flags, suite byte, plain []byte) ([]byte, error) {
	nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	if err != nil {
		return nil, err
	}
	trace, err := envelope.NewTraceID()
	if err != nil {
		return nil, err
	}
	return envelope.PackFrame(k.Env, envelope.Header{
		Version:     envelope.ProtocolVer,
		Mode:        mode,
		Flags:       flags,
		CipherSuite: envelope.CipherSuite(suite),
		EndpointID:  envelope.MakeEndpointID(k.SiteBaseID, [4]byte{}),
		Nonce:       nonce,
		TraceID:     trace,
	}, plain)
}

func nnep3UnpackStatelessResp(k nnep3TestKeys, wire []byte) (mode, flags, suite byte, plain []byte, err error) {
	hdr, p, err := envelope.UnpackFrame(k.Env, wire, envelope.UnpackOptions{
		ExpectResponse:     true,
		SkipTimestampCheck: true,
	})
	if err != nil {
		return 0, 0, 0, nil, err
	}
	if (hdr.Flags&0x08) != 0 && (hdr.Flags&nnep3FlagBootstrap) == 0 && len(p) > 0 {
		p, err = envelope.DecompressGzipLimited(p, 1048576)
	}
	return hdr.Mode, hdr.Flags, byte(hdr.CipherSuite), p, err
}

func nnep3SeqNonce(iv [12]byte, seq uint64) [12]byte {
	out := iv
	var seqBuf [8]byte
	binary.BigEndian.PutUint64(seqBuf[:], seq)
	for i := range 8 {
		out[4+i] ^= seqBuf[i]
	}
	return out
}

func nnep3HeaderMask(suite byte, hdrKey []byte, hdrIV [12]byte, seq uint64) ([9]byte, error) {
	var mask [9]byte
	nonce := nnep3SeqNonce(hdrIV, seq)
	if suite == nnep3SuiteAESGCM || suite == nnep3SuiteAESCTRHMAC {
		blk, err := aes.NewCipher(hdrKey[:16])
		if err != nil {
			return mask, err
		}
		var in, out [16]byte
		copy(in[:12], nonce[:])
		binary.BigEndian.PutUint32(in[12:], 1)
		blk.Encrypt(out[:], in[:])
		copy(mask[:], out[:9])
		return mask, nil
	}
	c, err := chacha20.NewUnauthenticatedCipher(hdrKey[:32], nonce[:])
	if err != nil {
		return mask, err
	}
	c.SetCounter(1)
	c.XORKeyStream(mask[:], mask[:])
	return mask, nil
}

func nnep3PeekServerHeaderLen(sk nnep3SessionKeys, seq uint64, masked9 []byte) (int, error) {
	mask, err := nnep3HeaderMask(sk.Suite, sk.E2CHdr, sk.E2CHdrIV, seq)
	if err != nil {
		return 0, err
	}
	var plain [9]byte
	for i := range 9 {
		plain[i] = masked9[i] ^ mask[i]
	}
	return int(binary.BigEndian.Uint32(plain[5:9])), nil
}

func nnep3PackStateful(sk nnep3SessionKeys, seq uint64, mode, flags byte, streamID uint32, plain []byte) ([]byte, error) {
	hdr := make([]byte, nnep3SessHeaderSize)
	hdr[0] = (mode << 4) | (flags & 0x0f)
	binary.BigEndian.PutUint32(hdr[1:5], streamID)
	binary.BigEndian.PutUint32(hdr[5:9], uint32(len(plain)))
	mask, err := nnep3HeaderMask(sk.Suite, sk.C2EHdr, sk.C2EHdrIV, seq)
	if err != nil {
		return nil, err
	}
	for i := range 9 {
		hdr[i] ^= mask[i]
	}
	nonce := nnep3SeqNonce(sk.C2EIV, seq)
	ct, tag, err := nnep3Seal(sk.Suite, sk.C2EEnc, sk.C2EMac, nonce[:], hdr, plain, true)
	if err != nil {
		return nil, err
	}
	wire := make([]byte, 0, nnep3SessMinFrameSize+len(ct))
	wire = append(wire, hdr...)
	wire = append(wire, ct...)
	wire = append(wire, tag...)
	return wire, nil
}

func nnep3UnpackStateful(sk nnep3SessionKeys, seq uint64, wire []byte) (mode, flags byte, streamID uint32, plain []byte, err error) {
	if len(wire) < nnep3SessMinFrameSize {
		return 0, 0, 0, nil, fmt.Errorf("short stateful frame %d", len(wire))
	}
	mask, err := nnep3HeaderMask(sk.Suite, sk.E2CHdr, sk.E2CHdrIV, seq)
	if err != nil {
		return 0, 0, 0, nil, err
	}
	var plainHdr [9]byte
	for i := range 9 {
		plainHdr[i] = wire[i] ^ mask[i]
	}
	mode = plainHdr[0] >> 4
	flags = plainHdr[0] & 0x0f
	streamID = binary.BigEndian.Uint32(plainHdr[1:5])
	plen := int(binary.BigEndian.Uint32(plainHdr[5:9]))
	if len(wire) != nnep3SessMinFrameSize+plen {
		return 0, 0, 0, nil, fmt.Errorf("stateful length mismatch %d vs %d", len(wire), nnep3SessMinFrameSize+plen)
	}
	nonce := nnep3SeqNonce(sk.E2CIV, seq)
	plain, err = nnep3Open(sk.Suite, sk.E2CEnc, sk.E2CMac, nonce[:], wire[:9], wire[9:9+plen], wire[9+plen:], true)
	return mode, flags, streamID, plain, err
}

func TestPHPBootstrapTemplateIsMinimalAndSyntacticallyValid(t *testing.T) {
	pskHex := strings.Repeat("01", 32)
	psk, _ := hex.DecodeString(pskHex)
	siteBaseID := nnep3DefaultSiteBaseID(psk)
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
	siteBaseID := nnep3DefaultSiteBaseID(psk)
	keys := nnep3DeriveKeys(psk, siteBaseID)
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

	rawPHP, err := os.ReadFile(filepath.Join("..", "..", "..", "runtimes", "connectors", "php", "NoOneConnector.php"))
	if err != nil {
		t.Fatal(err)
	}
	coreSrc := strings.TrimPrefix(strings.TrimSpace(string(rawPHP)), "<?php")
	coreBytes := []byte(strings.TrimSpace(coreSrc))
	digest := sha256.Sum256(coreBytes)

	stage := make([]byte, 56)
	copy(stage, "NNBS\x05")
	stage[5] = 1 // OpStageChunk
	binary.BigEndian.PutUint16(stage[18:20], 1)
	binary.BigEndian.PutUint32(stage[20:24], uint32(len(coreBytes)))
	copy(stage[24:56], digest[:])
	stage = append(stage, coreBytes...)

	stageWire, err := nnep3PackStateless(keys, nnep3ModeUnary, nnep3FlagBootstrap, nnep3SuiteAESGCM, stage)
	if err != nil {
		t.Fatal(err)
	}
	ackWire := execPHP(stageWire)
	_, _, _, ackPlain, err := nnep3UnpackStatelessResp(keys, ackWire)
	if err != nil || string(ackPlain) != "NNBS\x05\x01\x00\x00" {
		t.Fatalf("stage ack = %x, err = %v", ackPlain, err)
	}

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
	for _, suite := range []byte{nnep3SuiteAESGCM, nnep3SuiteAESCTRHMAC, nnep3SuiteChaChaHMAC} {
		reqWire, err := nnep3PackStateless(keys, nnep3ModeUnary, 0, suite, pingPlain)
		if err != nil {
			t.Fatal(err)
		}
		respWire := execPHP(reqWire)
		_, _, gotSuite, respPlain, err := nnep3UnpackStatelessResp(keys, respWire)
		if err != nil {
			t.Fatalf("business ping unpack (suite=%#x): %v", suite, err)
		}
		if gotSuite != suite {
			t.Fatalf("response suite = %#x, want %#x", gotSuite, suite)
		}
		values, err := ntlv.DecodeMap(respPlain)
		if err != nil {
			t.Fatal(err)
		}
		if pong, _ := ntlv.GetString(values, "pong"); pong != "1" {
			t.Fatalf("business ping pong = %q (suite=%#x)", pong, suite)
		}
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
	siteBaseID := nnep3DefaultSiteBaseID(psk)
	keys := nnep3DeriveKeys(psk, siteBaseID)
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

	pingPlain, err := ntlv.EncodeMap(map[string]any{"op": "ping"})
	if err != nil {
		t.Fatal(err)
	}
	pingWire, err := nnep3PackStateless(keys, nnep3ModeUnary, 0, nnep3SuiteAESGCM, pingPlain)
	if err != nil {
		t.Fatal(err)
	}
	challengeWire := runPrepend(pingWire, "''", true)
	if bytes.Contains(challengeWire, []byte("STRAY_OUTER_BUFFER")) || bytes.Contains(challengeWire, []byte("HOST_FALLTHROUGH")) {
		t.Fatalf("authenticated response leaked outer buffer or host fallthrough: %q", string(challengeWire))
	}
	_, flags, _, chPlain, err := nnep3UnpackStatelessResp(keys, challengeWire)
	if err != nil {
		t.Fatalf("chunked request challenge unpack failed: %v", err)
	}
	if flags != (nnep3FlagResponse|nnep3FlagBootstrap|nnep3FlagError) || !bytes.HasPrefix(chPlain, []byte("NNBS\x05\x04")) {
		t.Fatalf("unexpected challenge flags=%#x plain=%x", flags, chPlain)
	}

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
	siteBaseID := nnep3DefaultSiteBaseID(psk)
	keys := nnep3DeriveKeys(psk, siteBaseID)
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
		wire, err := nnep3PackStateless(keys, nnep3ModeUnary, 0, nnep3SuiteAESGCM, plain)
		if err != nil {
			t.Fatal(err)
		}
		return wire
	}

	lockToken := "$lf($C,2.0)"
	if !strings.Contains(generated.Content, lockToken) {
		lockToken = "$lf($cfg, 2.0)"
	}
	if !strings.Contains(generated.Content, lockToken) {
		t.Fatalf("generated PHP missing expected 2.0s lock timeout parameter")
	}
	fastTimeoutContent := strings.Replace(generated.Content, lockToken, strings.Replace(lockToken, "2.0", "0.06", 1), 1)

	invoke := func(wire []byte) []byte {
		t.Helper()
		reqPath := filepath.Join(tmpDir, "req_lock.bin")
		if err := os.WriteFile(reqPath, wire, 0o600); err != nil {
			t.Fatal(err)
		}
		cliScript := strings.Replace(fastTimeoutContent, `'php://input'`, QuotePHPString(filepath.ToSlash(reqPath)), 1)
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

	firstResp := invoke(packPing())
	if _, _, _, _, err := nnep3UnpackStatelessResp(keys, firstResp); err != nil {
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

	readyPath := filepath.Join(tmpDir, "lock.ready")
	holderScript := filepath.Join(tmpDir, "hold_lock.php")
	holderCode := "<?php\n$fp = fopen(" + QuotePHPString(filepath.ToSlash(lockPath)) + ", 'c');\nflock($fp, LOCK_EX);\nfile_put_contents(" + QuotePHPString(filepath.ToSlash(readyPath)) + ", '1');\nusleep(800000);\nflock($fp, LOCK_UN);\nfclose($fp);\n"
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
		time.Sleep(5 * time.Millisecond)
	}

	start := time.Now()
	contendedResp := invoke(packPing())
	elapsed := time.Since(start)
	if elapsed < 40*time.Millisecond || elapsed > 1500*time.Millisecond {
		t.Fatalf("bounded lock wait elapsed = %v, want within [40ms, 1.5s]", elapsed)
	}
	if _, _, _, _, err := nnep3UnpackStatelessResp(keys, contendedResp); err == nil {
		t.Fatal("expected contended lock timeout to fail closed without returning a valid NNEP frame")
	}
}

func TestPHPBootstrapNoGlobalFunctionsAndNoUnmatchedStorage(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php is not installed")
	}
	pskHex := strings.Repeat("66", 32)
	generated := GeneratePHPWithTrafficProfile(pskHex, strings.Repeat("02", 12), true, traffic.DefaultTrafficProfile())
	tmpDir := t.TempDir()
	cacheDir := filepath.Join(tmpDir, "cache")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cliPath := filepath.Join(tmpDir, "noone_cli.php")
	if err := os.WriteFile(cliPath, []byte(generated.Content), 0o600); err != nil {
		t.Fatal(err)
	}
	invokePath := filepath.Join(tmpDir, "invoke.php")
	code := "<?php\n" +
		"$before = get_defined_functions()['user'];\n" +
		"$_SERVER['REQUEST_METHOD'] = 'GET';\n" +
		"$_SERVER['SCRIPT_FILENAME'] = " + QuotePHPString(filepath.ToSlash(cliPath)) + ";\n" +
		"require " + QuotePHPString(filepath.ToSlash(cliPath)) + ";\n" +
		"$after = get_defined_functions()['user'];\n" +
		"$new = array_values(array_diff($after, $before));\n" +
		"$dirs = array();\n" +
		"foreach (scandir(" + QuotePHPString(filepath.ToSlash(cacheDir)) + ") as $entry) if (strpos($entry, '.nn_') === 0) $dirs[] = $entry;\n" +
		"echo json_encode(array('new' => $new, 'dirs' => $dirs));\n"
	if err := os.WriteFile(invokePath, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(php, "-d", `sys_temp_dir="`+filepath.ToSlash(cacheDir)+`"`, "-d", "apc.enable_cli=0", invokePath)
	cmd.Env = append(os.Environ(), "TMPDIR="+cacheDir, "TMP="+cacheDir, "TEMP="+cacheDir)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("php invocation failed: %v stderr=%s", err, stderr.String())
	}
	var result struct {
		New  []string `json:"new"`
		Dirs []string `json:"dirs"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("decode php result %q: %v", stdout.String(), err)
	}
	if len(result.New) != 0 {
		t.Fatalf("generated PHP defined global user functions: %v", result.New)
	}
	if len(result.Dirs) != 0 {
		t.Fatalf("unmatched PHP request created storage directories: %v", result.Dirs)
	}
}

func TestPHPBootstrapConnectorDigestHotReplacementAndCoexistence(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php is not installed")
	}
	pskHex := strings.Repeat("77", 32)
	psk, _ := hex.DecodeString(pskHex)
	siteBaseID := nnep3DefaultSiteBaseID(psk)
	keys := nnep3DeriveKeys(psk, siteBaseID)
	generated := GeneratePHPWithTrafficProfile(pskHex, hex.EncodeToString(siteBaseID[:]), false, traffic.DefaultTrafficProfile())

	rawPHP, err := os.ReadFile(filepath.Join("..", "..", "..", "runtimes", "connectors", "php", "NoOneConnector.php"))
	if err != nil {
		t.Fatal(err)
	}
	coreSrc := strings.TrimPrefix(strings.TrimSpace(string(rawPHP)), "<?php")
	payloadOne := []byte(strings.TrimSpace(coreSrc))
	payloadTwo := append(append([]byte(nil), payloadOne...), []byte("\n// hot-replace-variant\n")...)
	digestOne := sha256.Sum256(payloadOne)
	digestTwo := sha256.Sum256(payloadTwo)
	classOne := "NN_C_" + hex.EncodeToString(digestOne[:])[:12]
	classTwo := "NN_C_" + hex.EncodeToString(digestTwo[:])[:12]

	stageFrame := func(payload []byte) []byte {
		digest := sha256.Sum256(payload)
		frame := make([]byte, 56)
		copy(frame, "NNBS\x05")
		frame[5] = 1
		binary.BigEndian.PutUint16(frame[18:20], 1)
		binary.BigEndian.PutUint32(frame[20:24], uint32(len(payload)))
		copy(frame[24:56], digest[:])
		return append(frame, payload...)
	}
	stageOneWire, err := nnep3PackStateless(keys, nnep3ModeUnary, nnep3FlagBootstrap, nnep3SuiteAESGCM, stageFrame(payloadOne))
	if err != nil {
		t.Fatal(err)
	}
	stageTwoWire, err := nnep3PackStateless(keys, nnep3ModeUnary, nnep3FlagBootstrap, nnep3SuiteAESGCM, stageFrame(payloadTwo))
	if err != nil {
		t.Fatal(err)
	}
	pingPlain, err := ntlv.EncodeMap(map[string]any{"op": "ping"})
	if err != nil {
		t.Fatal(err)
	}
	pingWire, err := nnep3PackStateless(keys, nnep3ModeUnary, 0, nnep3SuiteAESGCM, pingPlain)
	if err != nil {
		t.Fatal(err)
	}

	tmpDir := t.TempDir()
	cacheDir := filepath.Join(tmpDir, "cache")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	wirePaths := []string{
		filepath.Join(tmpDir, "stage1.bin"),
		filepath.Join(tmpDir, "stage2.bin"),
		filepath.Join(tmpDir, "ping.bin"),
	}
	for index, wire := range [][]byte{stageOneWire, stageTwoWire, pingWire} {
		if err := os.WriteFile(wirePaths[index], wire, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	outputPaths := []string{
		filepath.Join(tmpDir, "out1.bin"),
		filepath.Join(tmpDir, "out2.bin"),
		filepath.Join(tmpDir, "out3.bin"),
	}

	patched := strings.ReplaceAll(generated.Content, "exit;", "return;")
	patched = strings.Replace(patched, `'php://input'`, `$GLOBALS['nn_req']`, 1)
	if !strings.Contains(patched, "echo $rb;") {
		t.Fatalf("generated PHP missing response echo anchor")
	}
	patched = strings.Replace(patched, "echo $rb;", `file_put_contents($GLOBALS['nn_out'], $rb);`, 1)
	cliPath := filepath.Join(tmpDir, "noone_multi.php")
	if err := os.WriteFile(cliPath, []byte(patched), 0o600); err != nil {
		t.Fatal(err)
	}
	resultPath := filepath.Join(tmpDir, "result.json")
	invokePath := filepath.Join(tmpDir, "invoke_multi.php")
	code := "<?php\n" +
		"$wires = array(" + QuotePHPString(filepath.ToSlash(wirePaths[0])) + ", " +
		QuotePHPString(filepath.ToSlash(wirePaths[1])) + ", " +
		QuotePHPString(filepath.ToSlash(wirePaths[2])) + ");\n" +
		"$outs = array(" + QuotePHPString(filepath.ToSlash(outputPaths[0])) + ", " +
		QuotePHPString(filepath.ToSlash(outputPaths[1])) + ", " +
		QuotePHPString(filepath.ToSlash(outputPaths[2])) + ");\n" +
		"$boots = array();\n" +
		"for ($i = 0; $i < 3; $i++) {\n" +
		"    $_SERVER['REQUEST_METHOD'] = 'POST';\n" +
		"    $_SERVER['CONTENT_TYPE'] = 'application/octet-stream';\n" +
		"    $_SERVER['CONTENT_LENGTH'] = (string) filesize($wires[$i]);\n" +
		"    $_SERVER['SCRIPT_FILENAME'] = " + QuotePHPString(filepath.ToSlash(cliPath)) + ";\n" +
		"    $GLOBALS['nn_req'] = $wires[$i];\n" +
		"    $GLOBALS['nn_out'] = $outs[$i];\n" +
		"    require " + QuotePHPString(filepath.ToSlash(cliPath)) + ";\n" +
		"    $dirs = glob(" + QuotePHPString(filepath.ToSlash(cacheDir)) + " . '/.nn_*');\n" +
		"    $boots[$i] = ($dirs && is_file($dirs[0] . '/boot')) ? base64_encode(file_get_contents($dirs[0] . '/boot')) : '';\n" +
		"}\n" +
		"$dirs = glob(" + QuotePHPString(filepath.ToSlash(cacheDir)) + " . '/.nn_*');\n" +
		"$source = ($dirs && is_file($dirs[0] . '/source')) ? base64_encode(file_get_contents($dirs[0] . '/source')) : '';\n" +
		"$result = array('boots' => $boots, 'source' => $source, 'c1' => class_exists(" + QuotePHPString(classOne) + ", false), 'c2' => class_exists(" + QuotePHPString(classTwo) + ", false));\n" +
		"file_put_contents(" + QuotePHPString(filepath.ToSlash(resultPath)) + ", json_encode($result));\n"
	if err := os.WriteFile(invokePath, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(php, "-d", `sys_temp_dir="`+filepath.ToSlash(cacheDir)+`"`, "-d", "apc.enable_cli=0", invokePath)
	cmd.Env = append(os.Environ(), "TMPDIR="+cacheDir, "TMP="+cacheDir, "TEMP="+cacheDir)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("php multi-request invocation failed: %v output=%s", err, output)
	}
	rawResult, err := os.ReadFile(resultPath)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Boots  []string `json:"boots"`
		Source string   `json:"source"`
		C1     bool     `json:"c1"`
		C2     bool     `json:"c2"`
	}
	if err := json.Unmarshal(rawResult, &result); err != nil {
		t.Fatalf("decode multi-request result %q: %v", string(rawResult), err)
	}
	if !result.C1 || !result.C2 {
		t.Fatalf("connector classes did not coexist: class1=%t class2=%t", result.C1, result.C2)
	}
	if len(result.Boots) != 3 {
		t.Fatalf("unexpected boot snapshots: %v", result.Boots)
	}
	ackOne := readFileBytes(t, outputPaths[0])
	if _, _, _, plain, err := nnep3UnpackStatelessResp(keys, ackOne); err != nil || string(plain) != "NNBS\x05\x01\x00\x00" {
		t.Fatalf("first stage ack failed: plain=%x err=%v", plain, err)
	}
	ackTwo := readFileBytes(t, outputPaths[1])
	if _, _, _, plain, err := nnep3UnpackStatelessResp(keys, ackTwo); err != nil || string(plain) != "NNBS\x05\x01\x00\x00" {
		t.Fatalf("second stage ack failed: plain=%x err=%v", plain, err)
	}
	pingResp := readFileBytes(t, outputPaths[2])
	if _, _, _, plain, err := nnep3UnpackStatelessResp(keys, pingResp); err != nil {
		t.Fatalf("hot-replaced connector ping unpack failed: %v", err)
	} else {
		values, decodeErr := ntlv.DecodeMap(plain)
		if decodeErr != nil {
			t.Fatal(decodeErr)
		}
		if pong, _ := ntlv.GetString(values, "pong"); pong != "1" {
			t.Fatalf("hot-replaced connector ping pong = %q", pong)
		}
	}
	decryptDisk := func(encoded string) []byte {
		t.Helper()
		raw, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) < 28 {
			t.Fatalf("short disk blob %d", len(raw))
		}
		body := raw[:len(raw)-16]
		mac := hmac.New(sha256.New, keys.E2CMac[:])
		mac.Write(body)
		if !hmac.Equal(mac.Sum(nil)[:16], raw[len(raw)-16:]) {
			t.Fatal("disk blob mac mismatch")
		}
		stream, err := chacha20.NewUnauthenticatedCipher(keys.E2CEnc[:], body[:12])
		if err != nil {
			t.Fatal(err)
		}
		stream.SetCounter(1)
		plain := make([]byte, len(body)-12)
		stream.XORKeyStream(plain, body[12:])
		return plain
	}
	bootOne := decryptDisk(result.Boots[0])
	bootTwo := decryptDisk(result.Boots[1])
	bootThree := decryptDisk(result.Boots[2])
	if len(bootOne) != 8 || len(bootTwo) != 8 || len(bootThree) != 8 {
		t.Fatalf("unexpected boot lengths: %d %d %d", len(bootOne), len(bootTwo), len(bootThree))
	}
	if bytes.Equal(bootOne, bootTwo) {
		t.Fatal("digest hot replacement did not rotate boot")
	}
	if !bytes.Equal(bootTwo, bootThree) {
		t.Fatal("business ping unexpectedly rotated boot")
	}
	if storedSource := decryptDisk(result.Source); !bytes.Equal(storedSource, payloadTwo) {
		t.Fatalf("stored connector source did not switch to the replacement digest (len=%d want=%d)", len(storedSource), len(payloadTwo))
	}
}

func readFileBytes(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestPHPBootstrapPreservesTrafficProfileStringLiterals(t *testing.T) {
	pskHex := strings.Repeat("88", 32)
	tp := traffic.TrafficProfile{
		ID:   "php-literal-preservation",
		Name: "PHP literal preservation",
		Request: traffic.RequestSpec{
			Method:      "POST",
			ContentType: "application/x-www-form-urlencoded",
			Match: []traffic.MatchRule{
				{Location: "query", Name: "mode", Op: "exact", Value: "status"},
			},
			Carrier:  traffic.CarrierSpec{Type: traffic.CarrierQuery, FieldName: "mode"},
			Encoding: traffic.EncodingBase64URL,
		},
		Response: traffic.ResponseSpec{
			StatusCode:     200,
			ContentType:    "text/plain",
			Headers:        map[string]string{"X-Result": "plain"},
			Carrier:        traffic.CarrierSpec{Type: traffic.CarrierRawBody},
			Encoding:       traffic.EncodingRaw,
			FallbackStatus: 200,
			FallbackBody:   "headers",
		},
	}
	generated := GeneratePHPWithTrafficProfile(pskHex, strings.Repeat("03", 12), false, tp)
	for _, literal := range []string{"mode", "status", "plain", "headers"} {
		quoted := QuotePHPString(literal)
		if !strings.Contains(generated.Content, quoted) {
			t.Fatalf("generated PHP altered traffic profile string %s", quoted)
		}
	}
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php is not installed")
	}
	tmpDir := t.TempDir()
	scriptPath := filepath.Join(tmpDir, generated.Filename)
	if err := os.WriteFile(scriptPath, []byte(generated.Content), 0o600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(php, "-l", scriptPath).CombinedOutput(); err != nil {
		t.Fatalf("php -l: %v\n%s", err, output)
	}
	cmd := exec.Command(php, scriptPath)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("php execution failed: %v stdout=%q stderr=%q", err, stdout.String(), stderr.String())
	}
	if stdout.String() != "headers" {
		t.Fatalf("fallback body output = %q, want %q", stdout.String(), "headers")
	}
}
