package hooks

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/traffic"
)

func TestDotNetGeneratedBootstrapInlineProtocol(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping .NET bootstrap integration in short mode")
	}
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet not installed")
	}
	connector, err := dotNetTestConnectorArtifact()
	if err != nil {
		t.Fatal(err)
	}
	psk := bytes.Repeat([]byte{0x42}, envelope.KeySize)
	siteID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, siteID)
	if err != nil {
		t.Fatal(err)
	}
	generated := GenerateDotNetWithTrafficProfile(hex.EncodeToString(psk), "inline-protocol", hex.EncodeToString(siteID[:]), traffic.DefaultTrafficProfile())
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err = writer.Write(connector); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	bundle := connector
	gzipFlag := byte(0)
	if compressed.Len() < len(bundle) {
		bundle = compressed.Bytes()
		gzipFlag = 1
	}
	digest := sha256.Sum256(connector)
	payload := bytes.Repeat([]byte{0x5a}, 8192)
	innerPlain, err := ntlv.EncodeMap(map[string]any{"op": "echo", "data": payload})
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
	innerWire, err := envelope.PackFrame(keys, envelope.Header{Mode: envelope.ModeUnaryRPC, EndpointID: envelope.MakeEndpointID(keys.SiteBaseID, [envelope.WorkerSubIDSize]byte{}), Nonce: nonce, TraceID: traceID}, innerPlain)
	if err != nil {
		t.Fatal(err)
	}
	stage := make([]byte, 56, 56+4+len(bundle)+len(innerWire))
	copy(stage[:6], []byte{'N', 'N', 'B', 'S', 1, 2})
	stage[6] = gzipFlag
	binary.BigEndian.PutUint16(stage[18:20], 1)
	binary.BigEndian.PutUint32(stage[20:24], uint32(len(bundle)))
	copy(stage[24:56], digest[:])
	stage = binary.BigEndian.AppendUint32(stage, uint32(len(bundle)))
	stage = append(stage, bundle...)
	stage = append(stage, innerWire...)
	t.Logf("inline connector raw=%d transmitted=%d inner=%d", len(connector), len(bundle), len(innerWire))
	bootstrapWire := packDotNetBootstrapTestFrame(t, keys, traceID, envelope.FlagBootstrap, stage, uint32(time.Now().Unix()))

	directory := t.TempDir()
	project := `<Project Sdk="Microsoft.NET.Sdk.Web"><PropertyGroup><OutputType>Exe</OutputType><TargetFramework>net8.0</TargetFramework><ImplicitUsings>disable</ImplicitUsings><Nullable>disable</Nullable></PropertyGroup></Project>`
	program := `using System;
using System.IO;
using System.Reflection;
using System.Text;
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
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if output, buildErr := exec.CommandContext(ctx, dotnetBin, "build", "--nologo", filepath.Join(directory, "Protocol.csproj")).CombinedOutput(); buildErr != nil {
		t.Fatalf("bootstrap protocol build failed: %v\n%s", buildErr, output)
	}
	badDigest := append([]byte(nil), stage...)
	badDigest[24] ^= 1
	badPSK := bytes.Repeat([]byte{0x43}, envelope.KeySize)
	badSiteID, err := envelope.DefaultSiteBaseID(badPSK)
	if err != nil {
		t.Fatal(err)
	}
	badKeys, err := envelope.DeriveKeys(badPSK, badSiteID)
	if err != nil {
		t.Fatal(err)
	}
	badKeyWire := packDotNetBootstrapTestFrame(t, badKeys, traceID, envelope.FlagBootstrap, stage, uint32(time.Now().Unix()))
	oldWire := packDotNetBootstrapTestFrame(t, keys, traceID, envelope.FlagBootstrap, stage, uint32(time.Now().Unix()-121))
	nonBootstrap := packDotNetBootstrapTestFrame(t, keys, traceID, 0, []byte("challenge"), uint32(time.Now().Unix()))
	chunkSize := (len(bundle) + 1) / 2
	chunkStage := func(index, total int) []byte {
		end := (index + 1) * chunkSize
		if end > len(bundle) {
			end = len(bundle)
		}
		plain := make([]byte, 56)
		copy(plain, []byte{'N', 'N', 'B', 'S', 1, 1})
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
		{"digest", packDotNetBootstrapTestFrame(t, keys, traceID, envelope.FlagBootstrap, badDigest, uint32(time.Now().Unix()))},
		{"wrong_key", badKeyWire},
		{"expired", oldWire},
		{"challenge", nonBootstrap},
		{"chunk0", packDotNetBootstrapTestFrame(t, keys, traceID, envelope.FlagBootstrap, chunkStage(0, 2), uint32(time.Now().Unix()))},
		{"chunk1", packDotNetBootstrapTestFrame(t, keys, traceID, envelope.FlagBootstrap, chunkStage(1, 2), uint32(time.Now().Unix()))},
		{"chunk0_replay", packDotNetBootstrapTestFrame(t, keys, traceID, envelope.FlagBootstrap, chunkStage(0, 2), uint32(time.Now().Unix()))},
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
	header, plain, err := envelope.UnpackFrame(keys, responses["inline"], envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
	if err != nil {
		t.Fatalf("inline business response: %v", err)
	}
	if header.Flags&envelope.FlagBootstrap != 0 {
		t.Fatalf("inline bootstrap rejection: %q", plain)
	}
	if header.TraceID != traceID {
		t.Fatalf("inline response is not the business response: %+v", header)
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
	if len(responses["digest"]) == 0 || len(responses["challenge"]) == 0 {
		t.Fatalf("digest rejection or challenge missing: %q", output)
	}
	if len(responses["chunk0_replay"]) == 0 {
		t.Fatal("duplicate chunk was not rejected")
	}
	for index, name := range []string{"chunk0", "chunk1"} {
		if len(responses[name]) == 0 {
			t.Fatalf("%s acknowledgement missing", name)
		}
		header, plain, err := envelope.UnpackFrame(keys, responses[name], envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
		if err != nil {
			t.Fatalf("%s acknowledgement: %v", name, err)
		}
		if header.Mode != envelope.ModeUnaryRPC || header.TraceID != traceID {
			t.Fatalf("%s acknowledgement header: %+v", name, header)
		}
		if header.Flags&envelope.FlagError != 0 {
			t.Fatalf("%s rejection: %q", name, plain)
		}
		if header.Flags != envelope.FlagBootstrap|envelope.FlagResponse {
			t.Fatalf("%s acknowledgement header: %+v", name, header)
		}
		want := []byte{'N', 'N', 'B', 'S', 1, 1, 0, 0}
		if index == 0 {
			want[5] = 0
			want[6] = 0
			want[7] = 1
		}
		if !bytes.Equal(plain, want) {
			t.Fatalf("%s acknowledgement = %x, want %x", name, plain, want)
		}
	}
	businessHeader, businessPlain, err := envelope.UnpackFrame(keys, responses["business"], envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
	if err != nil {
		t.Fatalf("staged business response: %v", err)
	}
	if businessHeader.Flags&envelope.FlagBootstrap != 0 || businessHeader.TraceID != traceID {
		t.Fatalf("staged business rejection: %q header=%+v", businessPlain, businessHeader)
	}
}

func packDotNetBootstrapTestFrame(t *testing.T, keys envelope.DerivedKeys, traceID [envelope.TraceIDSize]byte, flags uint8, plain []byte, unix uint32) []byte {
	t.Helper()
	nonce, err := envelope.MakeStatelessNonce(unix)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := envelope.PackFrame(keys, envelope.Header{Mode: envelope.ModeUnaryRPC, Flags: flags, EndpointID: envelope.MakeEndpointID(keys.SiteBaseID, [envelope.WorkerSubIDSize]byte{}), Nonce: nonce, TraceID: traceID}, plain)
	if err != nil {
		t.Fatal(err)
	}
	return wire
}
