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

	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/traffic"
)

const (
	testNnep3Ver           = 5
	testSuiteAes128Gcm     = 1
	testSuiteAes128CtrHmac = 2
	testHeaderSize         = 48
	testTagSize            = 16
	testMinFrameSize       = 76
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
			{filepath.Join(root, "runtimes", "connectors", "dotnet", "NoOneConnector.csproj"), "c35", "NoOneConnector.dll", &testDotNetArtifactsVal.conn35},
			{filepath.Join(root, "runtimes", "connectors", "dotnet", "NoOneConnectorModern.csproj"), "c8", "NoOneConnector_net8.dll", &testDotNetArtifactsVal.conn8},
			{filepath.Join(root, "runtimes", "connectors", "dotnet", "mux", "NoOneMuxEngine.csproj"), "m35", "NoOneMuxEngine.dll", &testDotNetArtifactsVal.mux35},
			{filepath.Join(root, "runtimes", "connectors", "dotnet", "mux", "NoOneMuxEngineModern.csproj"), "m8", "NoOneMuxEngine_net8.dll", &testDotNetArtifactsVal.mux8},
			{filepath.Join(root, "runtimes", "connectors", "dotnet", "bridge", "DotNetCoreStreamBridge.csproj"), "br", "DotNetCoreStreamBridge.dll", &testDotNetArtifactsVal.bridge},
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
	env        envelope.DerivedKeys
	siteBaseID [12]byte
	prk        []byte
	magic      [2]byte
	c2eEnc     []byte
	c2eMac     []byte
	e2cEnc     []byte
	e2cMac     []byte
}

func testDefaultSiteBaseID(psk []byte) [12]byte {
	id, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		panic(err)
	}
	return id
}

func testHMAC(key, msg []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(msg)
	return mac.Sum(nil)
}

func testDeriveNnep3Keys(psk []byte, siteBaseID [12]byte) testNnep3Keys {
	env, err := envelope.DeriveKeys(psk, siteBaseID)
	if err != nil {
		panic(err)
	}
	return testNnep3Keys{
		env:        env,
		siteBaseID: env.SiteBaseID,
		prk:        append([]byte(nil), env.PRK[:]...),
		magic:      env.Magic,
		c2eEnc:     append([]byte(nil), env.C2EEncKey[:16]...),
		c2eMac:     append([]byte(nil), env.C2EMacKey[:]...),
		e2cEnc:     append([]byte(nil), env.E2CEncKey[:16]...),
		e2cMac:     append([]byte(nil), env.E2CMacKey[:]...),
	}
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
	nonce, err := envelope.MakeStatelessNonce(unixSec)
	if err != nil {
		return nil, err
	}
	return envelope.PackFrame(k.env, envelope.Header{
		Version:     envelope.ProtocolVer,
		Mode:        mode,
		Flags:       flags,
		CipherSuite: envelope.CipherSuite(suite),
		EndpointID:  envelope.MakeEndpointID(k.siteBaseID, [4]byte{}),
		Nonce:       nonce,
		TraceID:     trace,
	}, plain)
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
	hdr, plain, err := envelope.UnpackFrame(k.env, wire, envelope.UnpackOptions{
		ExpectResponse:     true,
		SkipTimestampCheck: true,
	})
	if err != nil {
		return testStatelessHeader{}, nil, err
	}
	h := testStatelessHeader{
		Mode:   hdr.Mode,
		Flags:  hdr.Flags,
		Suite:  uint8(hdr.CipherSuite),
		Trace:  hdr.TraceID,
		Nonce:  hdr.Nonce,
		Length: int(hdr.PayloadLen),
	}
	if (h.Flags&0x08) != 0 && (h.Flags&testFlagBootstrap) == 0 && len(plain) > 0 {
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
	return h, plain, nil
}

type testNnep3Session struct {
	sc *envelope.SessionCodec
}

func testNewNnep3Session(k testNnep3Keys, suite uint8, clientSalt, serverSalt []byte) *testNnep3Session {
	var cs, ss [16]byte
	copy(cs[:], clientSalt)
	copy(ss[:], serverSalt)
	sk, err := envelope.DeriveSessionKeys(k.env.PRK, envelope.CipherSuite(suite), cs, ss)
	if err != nil {
		panic(err)
	}
	sc, err := envelope.NewSessionCodec(sk, true)
	if err != nil {
		panic(err)
	}
	return &testNnep3Session{sc: sc}
}

func (s *testNnep3Session) PeekServerPayloadLen(maskedHdr9 []byte) (int, error) {
	h, err := s.sc.PeekRecvHeader(maskedHdr9)
	if err != nil {
		return 0, err
	}
	return int(h.PayloadLen), nil
}

func (s *testNnep3Session) Seal(mode, flags uint8, streamID uint32, plain []byte) ([]byte, error) {
	return s.sc.SealFrame(mode, flags, streamID, plain)
}

func (s *testNnep3Session) Open(frame []byte) (mode, flags uint8, streamID uint32, plain []byte, err error) {
	hdr, p, err := s.sc.OpenFrame(frame)
	if err != nil {
		return 0, 0, 0, nil, err
	}
	return hdr.Mode, hdr.Flags, hdr.StreamID, p, nil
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
			copy(stage[:6], []byte{'N', 'N', 'B', 'S', 5, 2})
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
				end := min((index+1)*chunkSize, len(bundle))
				plain := make([]byte, 56)
				copy(plain, []byte{'N', 'N', 'B', 'S', 5, 1})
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
			for line := range bytes.SplitSeq(bytes.TrimSpace(output), []byte{'\n'}) {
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
			if len(chPlain) != 24 || string(chPlain[:5]) != "NNBS\x05" || chPlain[5] != 2 || binary.BigEndian.Uint32(chPlain[8:12]) != tc.wantFlags {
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
				want := []byte{'N', 'N', 'B', 'S', 5, 1, 0, 0}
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
