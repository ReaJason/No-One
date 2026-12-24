package hooks

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/traffic"
)

const (
	testNnep3Ver           = 4
	testSuiteAes128Gcm     = 1
	testSuiteAes128CtrHmac = 2
	testHeaderSize         = 48
	testTagSize            = 16
	testMinFrameSize       = 64
	testFlagResponse       = 0x01
	testFlagFIN            = 0x02
	testFlagError          = 0x10
	testFlagBootstrap      = 0x20
	testFlagDuplex         = 0x40
	testSessFlagResponse   = 0x01
	testSessFlagFIN        = 0x02
	testSessFlagError      = 0x04
)

type testDotNetArtifacts struct {
	conn35 []byte
	conn8  []byte
	mux35  []byte
	mux8   []byte
	bridge []byte
}

var (
	testDotNetArtifactsOnce sync.Once
	testDotNetArtifactsVal  testDotNetArtifacts
	testDotNetArtifactsErr  error
)

func buildFreshDotNetArtifacts(t *testing.T) testDotNetArtifacts {
	t.Helper()
	testDotNetArtifactsOnce.Do(func() {
		dotnetBin, err := exec.LookPath("dotnet")
		if err != nil {
			testDotNetArtifactsErr = err
			return
		}
		root, err := filepath.Abs(filepath.Join("..", "..", ".."))
		if err != nil {
			testDotNetArtifactsErr = err
			return
		}
		outRoot, err := os.MkdirTemp("", "noone-dotnet-hooks-artifacts-*")
		if err != nil {
			testDotNetArtifactsErr = err
			return
		}
		specs := []struct {
			proj string
			out  string
			dll  string
			dst  *[]byte
		}{
			{filepath.Join(root, "connectors", "dotnet", "NoOneConnector.csproj"), "c35", "NoOneConnector.dll", &testDotNetArtifactsVal.conn35},
			{filepath.Join(root, "connectors", "dotnet", "NoOneConnectorModern.csproj"), "c8", "NoOneConnector_net8.dll", &testDotNetArtifactsVal.conn8},
			{filepath.Join(root, "connectors", "dotnet", "mux", "NoOneMuxEngine.csproj"), "m35", "NoOneMuxEngine.dll", &testDotNetArtifactsVal.mux35},
			{filepath.Join(root, "connectors", "dotnet", "mux", "NoOneMuxEngineModern.csproj"), "m8", "NoOneMuxEngine_net8.dll", &testDotNetArtifactsVal.mux8},
			{filepath.Join(root, "connectors", "dotnet", "bridge", "DotNetCoreStreamBridge.csproj"), "br", "DotNetCoreStreamBridge.dll", &testDotNetArtifactsVal.bridge},
		}
		for _, s := range specs {
			outDir := filepath.Join(outRoot, s.out)
			cmd := exec.Command(dotnetBin, "build", s.proj, "-c", "Release", "-o", outDir, "--nologo", "-v", "quiet")
			if out, err := cmd.CombinedOutput(); err != nil {
				testDotNetArtifactsErr = fmt.Errorf("dotnet build %s: %v\n%s", s.proj, err, out)
				return
			}
			data, err := os.ReadFile(filepath.Join(outDir, s.dll))
			if err != nil {
				testDotNetArtifactsErr = err
				return
			}
			*s.dst = data
		}
	})
	if testDotNetArtifactsErr != nil {
		t.Fatalf("build fresh dotnet artifacts: %v", testDotNetArtifactsErr)
	}
	return testDotNetArtifactsVal
}

type testNnep3Keys struct {
	siteBaseID [12]byte
	prk        []byte
	magic      [2]byte
	c2eEnc     []byte
	c2eMac     []byte
	e2cEnc     []byte
	e2cMac     []byte
}

func testDefaultSiteBaseID(psk []byte) [12]byte {
	h := sha256.New()
	h.Write([]byte("NNEP2-EP"))
	h.Write(psk)
	var id [12]byte
	copy(id[:], h.Sum(nil)[:12])
	return id
}

func testHMAC(key, msg []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(msg)
	return mac.Sum(nil)
}

func testDeriveNnep3Keys(psk []byte, siteBaseID [12]byte) testNnep3Keys {
	prk := testHMAC(siteBaseID[:], psk)
	magic := testHMAC(prk, []byte("nnep4/magic\x01"))
	var k testNnep3Keys
	k.siteBaseID = siteBaseID
	k.prk = prk
	copy(k.magic[:], magic[:2])
	k.c2eEnc = testHMAC(prk, []byte("nnep4/c2e/enc\x01"))[:16]
	k.c2eMac = testHMAC(prk, []byte("nnep4/c2e/mac\x01"))
	k.e2cEnc = testHMAC(prk, []byte("nnep4/e2c/enc\x01"))[:16]
	k.e2cMac = testHMAC(prk, []byte("nnep4/e2c/mac\x01"))
	return k
}

func testAesCtrXor(key16, nonce12, src []byte) ([]byte, error) {
	block, err := aes.NewCipher(key16)
	if err != nil {
		return nil, err
	}
	var iv [16]byte
	copy(iv[:12], nonce12)
	binary.BigEndian.PutUint32(iv[12:16], 1)
	dst := make([]byte, len(src))
	cipher.NewCTR(block, iv[:]).XORKeyStream(dst, src)
	return dst, nil
}

func testPackStateless(k testNnep3Keys, mode, flags, suite uint8, trace [12]byte, unixSec uint32, plain []byte) ([]byte, error) {
	var nonce [12]byte
	if _, err := rand.Read(nonce[4:]); err != nil {
		return nil, err
	}
	binary.BigEndian.PutUint32(nonce[0:4], unixSec)
	wire := make([]byte, testHeaderSize+len(plain)+testTagSize)
	wire[0], wire[1] = k.magic[0], k.magic[1]
	wire[2] = (testNnep3Ver << 4) | (mode & 0x0F)
	wire[3] = flags
	wire[4] = suite
	wire[5] = byte(len(plain) >> 16)
	wire[6] = byte(len(plain) >> 8)
	wire[7] = byte(len(plain))
	copy(wire[8:20], k.siteBaseID[:])
	copy(wire[24:36], nonce[:])
	copy(wire[36:48], trace[:])
	if suite == testSuiteAes128Gcm {
		block, err := aes.NewCipher(k.c2eEnc)
		if err != nil {
			return nil, err
		}
		gcm, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		sealed := gcm.Seal(nil, nonce[:], plain, wire[:testHeaderSize])
		copy(wire[testHeaderSize:], sealed)
	} else {
		ct, err := testAesCtrXor(k.c2eEnc, nonce[:], plain)
		if err != nil {
			return nil, err
		}
		copy(wire[testHeaderSize:testHeaderSize+len(plain)], ct)
		tag := testHMAC(k.c2eMac, wire[:testHeaderSize+len(plain)])
		copy(wire[testHeaderSize+len(plain):], tag[:testTagSize])
	}
	return wire, nil
}

type testStatelessHeader struct {
	Mode   uint8
	Flags  uint8
	Suite  uint8
	Trace  [12]byte
	Nonce  [12]byte
	Length int
}

func testUnpackStateless(k testNnep3Keys, wire []byte) (testStatelessHeader, []byte, error) {
	var h testStatelessHeader
	if len(wire) < testMinFrameSize {
		return h, nil, fmt.Errorf("short frame: %d", len(wire))
	}
	if wire[0] != k.magic[0] || wire[1] != k.magic[1] || (wire[2]>>4) != testNnep3Ver {
		return h, nil, fmt.Errorf("bad magic/ver: %x", wire[:3])
	}
	h.Mode = wire[2] & 0x0F
	h.Flags = wire[3]
	h.Suite = wire[4]
	h.Length = (int(wire[5]) << 16) | (int(wire[6]) << 8) | int(wire[7])
	if len(wire) != testMinFrameSize+h.Length {
		return h, nil, fmt.Errorf("length mismatch: wire=%d payload=%d", len(wire), h.Length)
	}
	copy(h.Nonce[:], wire[24:36])
	copy(h.Trace[:], wire[36:48])
	var (
		plain []byte
		err   error
	)
	if h.Suite == testSuiteAes128Gcm {
		block, cErr := aes.NewCipher(k.e2cEnc)
		if cErr != nil {
			return h, nil, cErr
		}
		gcm, gErr := cipher.NewGCM(block)
		if gErr != nil {
			return h, nil, gErr
		}
		plain, err = gcm.Open(nil, h.Nonce[:], wire[testHeaderSize:], wire[:testHeaderSize])
	} else {
		tag := testHMAC(k.e2cMac, wire[:testHeaderSize+h.Length])
		if !hmac.Equal(tag[:testTagSize], wire[testHeaderSize+h.Length:]) {
			return h, nil, fmt.Errorf("stateless HMAC mismatch")
		}
		plain, err = testAesCtrXor(k.e2cEnc, h.Nonce[:], wire[testHeaderSize:testHeaderSize+h.Length])
	}
	if err == nil && (h.Flags&0x08) != 0 && (h.Flags&testFlagBootstrap) == 0 && len(plain) > 0 {
		zr, zErr := gzip.NewReader(bytes.NewReader(plain))
		if zErr != nil {
			return h, nil, zErr
		}
		var out bytes.Buffer
		_, zErr = out.ReadFrom(zr)
		_ = zr.Close()
		if zErr != nil {
			return h, nil, zErr
		}
		plain = out.Bytes()
	}
	return h, plain, err
}

type testNnep3Session struct {
	suite  uint8
	c2eEnc []byte
	c2eMac []byte
	c2eIv  [12]byte
	e2cEnc []byte
	e2cMac []byte
	e2cIv  [12]byte
	sendSq uint64
	recvSq uint64
}

func testNewNnep3Session(k testNnep3Keys, suite uint8, clientSalt, serverSalt []byte) *testNnep3Session {
	seed := append(append([]byte(nil), clientSalt...), serverSalt...)
	derive := func(label string) []byte {
		return testHMAC(k.prk, append([]byte(label), seed...))
	}
	s := &testNnep3Session{
		suite:  suite,
		c2eEnc: derive("nnep4/sess/c2e/enc")[:16],
		c2eMac: derive("nnep4/sess/c2e/mac"),
		e2cEnc: derive("nnep4/sess/e2c/enc")[:16],
		e2cMac: derive("nnep4/sess/e2c/mac"),
	}
	copy(s.c2eIv[:], derive("nnep4/sess/c2e/iv")[:12])
	copy(s.e2cIv[:], derive("nnep4/sess/e2c/iv")[:12])
	return s
}

func testSessionNonce(iv [12]byte, seq uint64) [12]byte {
	n := iv
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], seq)
	for i := 0; i < 8; i++ {
		n[4+i] ^= b[i]
	}
	return n
}

func (s *testNnep3Session) Seal(mode, flags uint8, streamID uint32, plain []byte) ([]byte, error) {
	frame := make([]byte, 25+len(plain))
	frame[0] = ((mode & 0x0F) << 4) | (flags & 0x0F)
	binary.BigEndian.PutUint32(frame[1:5], streamID)
	binary.BigEndian.PutUint32(frame[5:9], uint32(len(plain)))
	nonce := testSessionNonce(s.c2eIv, s.sendSq)
	s.sendSq++
	if s.suite == testSuiteAes128Gcm {
		block, err := aes.NewCipher(s.c2eEnc)
		if err != nil {
			return nil, err
		}
		gcm, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		sealed := gcm.Seal(nil, nonce[:], plain, frame[:9])
		copy(frame[9:], sealed)
	} else {
		ct, err := testAesCtrXor(s.c2eEnc, nonce[:], plain)
		if err != nil {
			return nil, err
		}
		copy(frame[9:9+len(plain)], ct)
		mac := hmac.New(sha256.New, s.c2eMac)
		mac.Write(nonce[:])
		mac.Write(frame[:9+len(plain)])
		copy(frame[9+len(plain):], mac.Sum(nil)[:16])
	}
	return frame, nil
}

func (s *testNnep3Session) Open(frame []byte) (mode, flags uint8, streamID uint32, plain []byte, err error) {
	if len(frame) < 25 {
		return 0, 0, 0, nil, fmt.Errorf("short session frame: %d", len(frame))
	}
	mode = (frame[0] >> 4) & 0x0F
	flags = frame[0] & 0x0F
	streamID = binary.BigEndian.Uint32(frame[1:5])
	plen := int(binary.BigEndian.Uint32(frame[5:9]))
	if len(frame) != 25+plen {
		return 0, 0, 0, nil, fmt.Errorf("session frame len mismatch: %d vs %d", len(frame), 25+plen)
	}
	nonce := testSessionNonce(s.e2cIv, s.recvSq)
	s.recvSq++
	if s.suite == testSuiteAes128Gcm {
		block, bErr := aes.NewCipher(s.e2cEnc)
		if bErr != nil {
			return 0, 0, 0, nil, bErr
		}
		gcm, gErr := cipher.NewGCM(block)
		if gErr != nil {
			return 0, 0, 0, nil, gErr
		}
		plain, err = gcm.Open(nil, nonce[:], frame[9:], frame[:9])
		return mode, flags, streamID, plain, err
	}
	mac := hmac.New(sha256.New, s.e2cMac)
	mac.Write(nonce[:])
	mac.Write(frame[:9+plen])
	if !hmac.Equal(mac.Sum(nil)[:16], frame[9+plen:]) {
		return 0, 0, 0, nil, fmt.Errorf("session HMAC mismatch")
	}
	plain, err = testAesCtrXor(s.e2cEnc, nonce[:], frame[9:9+plen])
	return mode, flags, streamID, plain, err
}

func TestDotNetGeneratedBootstrapInlineProtocol(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping .NET bootstrap integration in short mode")
	}
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet not installed")
	}
	artifacts := buildFreshDotNetArtifacts(t)
	for _, tc := range []struct {
		name      string
		targetVer string
		suite     uint8
		connector []byte
		wantFlags uint32
	}{
		{"net8_gcm", DotNetTargetNet8, testSuiteAes128Gcm, artifacts.conn8, 7 | DotNetFlagNet8},
		{"net35_ctr_hmac", DotNetTargetNet35, testSuiteAes128CtrHmac, artifacts.conn35, 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			psk := bytes.Repeat([]byte{0x42}, 32)
			siteID := testDefaultSiteBaseID(psk)
			keys := testDeriveNnep3Keys(psk, siteID)
			generated, genErr := GenerateDotNetWithOptions(hex.EncodeToString(psk), "inline-protocol", hex.EncodeToString(siteID[:]), traffic.DefaultTrafficProfile(), &DotNetOptions{TargetVersion: tc.targetVer})
			if genErr != nil {
				t.Fatal(genErr)
			}
			var compressed bytes.Buffer
			writer := gzip.NewWriter(&compressed)
			if _, err = writer.Write(tc.connector); err != nil {
				t.Fatal(err)
			}
			if err = writer.Close(); err != nil {
				t.Fatal(err)
			}
			bundle := tc.connector
			gzipFlag := byte(0)
			if compressed.Len() < len(bundle) {
				bundle = compressed.Bytes()
				gzipFlag = 1
			}
			directory := t.TempDir()
			project := `<Project Sdk="Microsoft.NET.Sdk.Web"><PropertyGroup><OutputType>Exe</OutputType><TargetFramework>net8.0</TargetFramework><ImplicitUsings>disable</ImplicitUsings><Nullable>disable</Nullable></PropertyGroup></Project>`
			program := `using System;
using System.IO;
using System.Reflection;
using NoOne.Management;
var method = typeof(NoOneManagementExtensions).GetMethod("ProcessFrame", BindingFlags.NonPublic | BindingFlags.Static);
foreach (string encoded in File.ReadLines(args[0])) {
    string[] parts = encoded.Split(':');
    byte[] request = Convert.FromHexString(parts[1]);
    byte[] response = (byte[])method.Invoke(null, new object[] { request });
    Console.WriteLine(parts[0] + ":" + (response == null ? "" : Convert.ToHexString(response)));
}`
			for name, content := range map[string]string{"Protocol.csproj": project, "Program.cs": program, "NoOneMiddleware.cs": generated.Content} {
				if err = os.WriteFile(filepath.Join(directory, name), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			if output, buildErr := exec.CommandContext(ctx, dotnetBin, "build", "--nologo", filepath.Join(directory, "Protocol.csproj")).CombinedOutput(); buildErr != nil {
				t.Fatalf("bootstrap protocol build failed: %v\n%s", buildErr, output)
			}

			digest := sha256.Sum256(tc.connector)
			payload := bytes.Repeat([]byte{0x5a}, 8192)
			innerPlain, err := ntlv.EncodeMap(map[string]any{"op": "echo", "data": payload})
			if err != nil {
				t.Fatal(err)
			}
			var traceID [12]byte
			_, _ = rand.Read(traceID[:])
			nowSec := uint32(time.Now().Unix())
			innerWire, err := testPackStateless(keys, 0, 0, tc.suite, traceID, nowSec, innerPlain)
			if err != nil {
				t.Fatal(err)
			}
			stage := make([]byte, 56, 56+4+len(bundle)+len(innerWire))
			copy(stage[:6], []byte{'N', 'N', 'B', 'S', 4, 2})
			stage[6] = gzipFlag
			binary.BigEndian.PutUint16(stage[18:20], 1)
			binary.BigEndian.PutUint32(stage[20:24], uint32(len(bundle)))
			copy(stage[24:56], digest[:])
			stage = binary.BigEndian.AppendUint32(stage, uint32(len(bundle)))
			stage = append(stage, bundle...)
			stage = append(stage, innerWire...)

			pack := func(k testNnep3Keys, flags uint8, p []byte, ts uint32) []byte {
				w, pErr := testPackStateless(k, 0, flags, tc.suite, traceID, ts, p)
				if pErr != nil {
					t.Fatal(pErr)
				}
				return w
			}
			bootstrapWire := pack(keys, testFlagBootstrap, stage, nowSec)
			badDigest := append([]byte(nil), stage...)
			badDigest[24] ^= 1
			badPSK := bytes.Repeat([]byte{0x43}, 32)
			badKeys := testDeriveNnep3Keys(badPSK, testDefaultSiteBaseID(badPSK))
			chunkSize := (len(bundle) + 1) / 2
			chunkStage := func(index, total int) []byte {
				end := (index + 1) * chunkSize
				if end > len(bundle) {
					end = len(bundle)
				}
				plain := make([]byte, 56)
				copy(plain, []byte{'N', 'N', 'B', 'S', 4, 1})
				plain[6] = gzipFlag
				copy(plain[8:16], []byte("two-part"))
				binary.BigEndian.PutUint16(plain[16:18], uint16(index))
				binary.BigEndian.PutUint16(plain[18:20], uint16(total))
				binary.BigEndian.PutUint32(plain[20:24], uint32(len(bundle)))
				copy(plain[24:56], digest[:])
				return append(plain, bundle[index*chunkSize:end]...)
			}
			cases := []struct {
				name string
				wire []byte
			}{
				{"inline", bootstrapWire},
				{"replay", bootstrapWire},
				{"digest", pack(keys, testFlagBootstrap, badDigest, nowSec)},
				{"wrong_key", pack(badKeys, testFlagBootstrap, stage, nowSec)},
				{"expired", pack(keys, testFlagBootstrap, stage, nowSec-121)},
				{"challenge", pack(keys, 0, []byte("challenge"), nowSec)},
				{"chunk0", pack(keys, testFlagBootstrap, chunkStage(0, 2), nowSec)},
				{"chunk1", pack(keys, testFlagBootstrap, chunkStage(1, 2), nowSec)},
				{"chunk0_replay", pack(keys, testFlagBootstrap, chunkStage(0, 2), nowSec)},
				{"business", innerWire},
			}
			var input bytes.Buffer
			for _, testCase := range cases {
				fmt.Fprintf(&input, "%s:%s\n", testCase.name, hex.EncodeToString(testCase.wire))
			}
			inputPath := filepath.Join(directory, "cases.txt")
			if err = os.WriteFile(inputPath, input.Bytes(), 0o600); err != nil {
				t.Fatal(err)
			}
			output, err := exec.CommandContext(ctx, dotnetBin, filepath.Join(directory, "bin", "Debug", "net8.0", "Protocol.dll"), inputPath).CombinedOutput()
			if err != nil {
				t.Fatalf("bootstrap protocol execution failed: %v\n%s", err, output)
			}
			responses := map[string][]byte{}
			for _, line := range bytes.Split(bytes.TrimSpace(output), []byte{'\n'}) {
				parts := bytes.SplitN(bytes.TrimSpace(line), []byte{':'}, 2)
				if len(parts) != 2 {
					t.Fatalf("unexpected protocol output: %q", output)
				}
				if len(parts[1]) > 0 {
					responses[string(parts[0])], err = hex.DecodeString(string(parts[1]))
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			header, plain, err := testUnpackStateless(keys, responses["inline"])
			if err != nil {
				t.Fatalf("inline business response: %v", err)
			}
			if header.Flags&testFlagBootstrap != 0 || header.Trace != traceID {
				t.Fatalf("inline unexpected header=%+v plain=%q", header, plain)
			}
			decoded, err := ntlv.DecodeMap(plain)
			if err != nil {
				t.Fatal(err)
			}
			if echoed, _ := ntlv.GetBytes(decoded, "data"); !bytes.Equal(echoed, payload) {
				t.Fatalf("inline echo length = %d, want %d", len(echoed), len(payload))
			}
			for _, name := range []string{"replay", "wrong_key", "expired"} {
				if len(responses[name]) != 0 {
					t.Fatalf("%s request was accepted", name)
				}
			}
			// Verify NNBS\x03 challenge payload & RuntimeFlags!
			chHdr, chPlain, err := testUnpackStateless(keys, responses["challenge"])
			if err != nil {
				t.Fatalf("challenge unpack: %v", err)
			}
			if len(chPlain) != 24 || string(chPlain[:5]) != "NNBS\x04" || chPlain[5] != 2 || binary.BigEndian.Uint32(chPlain[8:12]) != tc.wantFlags {
				t.Fatalf("NNBSv3 challenge mismatch: hdr=%+v plain=%x wantFlags=%d", chHdr, chPlain, tc.wantFlags)
			}
			for index, name := range []string{"chunk0", "chunk1"} {
				hdr, ackPlain, ackErr := testUnpackStateless(keys, responses[name])
				if ackErr != nil {
					t.Fatalf("%s ack: %v", name, ackErr)
				}
				if hdr.Flags != testFlagBootstrap|testFlagResponse {
					t.Fatalf("%s ack flags = %#x", name, hdr.Flags)
				}
				want := []byte{'N', 'N', 'B', 'S', 4, 1, 0, 0}
				if index == 0 {
					want[5] = 0
					want[7] = 1
				}
				if !bytes.Equal(ackPlain, want) {
					t.Fatalf("%s ack = %x, want %x", name, ackPlain, want)
				}
			}
			busHdr, _, err := testUnpackStateless(keys, responses["business"])
			if err != nil || busHdr.Flags&testFlagBootstrap != 0 || busHdr.Trace != traceID {
				t.Fatalf("staged business response failed: hdr=%+v err=%v", busHdr, err)
			}
		})
	}
}
