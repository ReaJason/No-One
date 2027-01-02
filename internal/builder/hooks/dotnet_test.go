package hooks

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/http2"

	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/traffic"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf.Bytes()...)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type dotnetMuxHost struct {
	baseURL string
	grpcURL string
	stderr  *syncBuffer
}

type dotnetHookRestoreEntry struct {
	once   sync.Once
	objDir string
	err    error
}

var (
	dotnetHookRestoreMu      sync.Mutex
	dotnetHookRestoreRoot    string
	dotnetHookRestoreRootErr error
	dotnetHookRestoreEntries = map[string]*dotnetHookRestoreEntry{}
)

func ensureDotNetHookRestoredObj(dotnetBin, sdk string) (string, error) {
	dotnetHookRestoreMu.Lock()
	if dotnetHookRestoreRoot == "" && dotnetHookRestoreRootErr == nil {
		dotnetHookRestoreRoot, dotnetHookRestoreRootErr = os.MkdirTemp("", "noone-dotnet-hook-restore-*")
	}
	rootDir := dotnetHookRestoreRoot
	rootErr := dotnetHookRestoreRootErr
	entry := dotnetHookRestoreEntries[sdk]
	if entry == nil {
		entry = &dotnetHookRestoreEntry{}
		dotnetHookRestoreEntries[sdk] = entry
	}
	dotnetHookRestoreMu.Unlock()
	if rootErr != nil {
		return "", rootErr
	}

	entry.once.Do(func() {
		tmplDir := filepath.Join(rootDir, strings.ReplaceAll(sdk, ".", "_"))
		if mkErr := os.MkdirAll(tmplDir, 0o700); mkErr != nil {
			entry.err = mkErr
			return
		}
		projPath := filepath.Join(tmplDir, "Harness.csproj")
		xml := `<Project Sdk="` + sdk + `">
  <PropertyGroup>
    <OutputType>Exe</OutputType>
    <TargetFramework>net8.0</TargetFramework>
    <EnableDefaultCompileItems>false</EnableDefaultCompileItems>
  </PropertyGroup>
</Project>
`
		if wErr := os.WriteFile(projPath, []byte(xml), 0o600); wErr != nil {
			entry.err = wErr
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		out, rErr := exec.CommandContext(ctx, dotnetBin, "restore", "--nologo", "-v", "quiet", projPath).CombinedOutput()
		if rErr != nil {
			entry.err = fmt.Errorf("dotnet restore (%s) failed: %w\n%s", sdk, rErr, out)
			return
		}
		entry.objDir = filepath.Join(tmplDir, "obj")
	})
	return entry.objDir, entry.err
}

func seedDotNetHookRestoredObj(t *testing.T, dotnetBin, sdk, dstDir string) {
	t.Helper()
	srcObj, err := ensureDotNetHookRestoredObj(dotnetBin, sdk)
	if err != nil {
		t.Fatal(err)
	}
	dstObj := filepath.Join(dstDir, "obj")
	if err := os.MkdirAll(dstObj, 0o700); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(srcObj)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, rErr := os.ReadFile(filepath.Join(srcObj, entry.Name()))
		if rErr != nil {
			t.Fatal(rErr)
		}
		if wErr := os.WriteFile(filepath.Join(dstObj, entry.Name()), data, 0o600); wErr != nil {
			t.Fatal(wErr)
		}
	}
}

func TestDotNetTargetVersionValidationMatrix(t *testing.T) {
	cases := []struct {
		profile string
		opts    *DotNetOptions
		wantVer string
		wantErr bool
	}{
		{"aspnet-core", nil, DotNetTargetNet8, false},
		{"aspnet-core", &DotNetOptions{TargetVersion: ""}, DotNetTargetNet8, false},
		{"aspnet-core", &DotNetOptions{TargetVersion: "net8"}, DotNetTargetNet8, false},
		{"aspnet-core", &DotNetOptions{TargetVersion: "net35"}, DotNetTargetNet35, false},
		{"aspnet-core", &DotNetOptions{TargetVersion: "net45"}, "", true},
		{"aspnet-core", &DotNetOptions{TargetVersion: "net9"}, "", true},
		{"iis-ashx", nil, DotNetTargetNet35, false},
		{"iis-ashx", &DotNetOptions{TargetVersion: "net35"}, DotNetTargetNet35, false},
		{"iis-ashx", &DotNetOptions{TargetVersion: "net45"}, DotNetTargetNet45, false},
		{"iis-ashx", &DotNetOptions{TargetVersion: "net8"}, "", true},
		{"iis-aspx", nil, DotNetTargetNet35, false},
		{"iis-aspx", &DotNetOptions{TargetVersion: "net45"}, DotNetTargetNet45, false},
		{"iis-aspx", &DotNetOptions{TargetVersion: "net8"}, "", true},
		{"iis-asmx", nil, DotNetTargetNet35, false},
		{"iis-asmx", &DotNetOptions{TargetVersion: "net45"}, DotNetTargetNet45, false},
		{"iis-asmx", &DotNetOptions{TargetVersion: "net8"}, "", true},
	}
	for _, tc := range cases {
		got, err := ResolveDotNetTargetVersion(tc.profile, tc.opts)
		if tc.wantErr {
			if err == nil || !errors.Is(err, ErrInvalidInput) {
				t.Errorf("ResolveDotNetTargetVersion(%q, %+v) = (%q, %v), want ErrInvalidInput", tc.profile, tc.opts, got, err)
			}
			continue
		}
		if err != nil || got != tc.wantVer {
			t.Errorf("ResolveDotNetTargetVersion(%q, %+v) = (%q, %v), want (%q, nil)", tc.profile, tc.opts, got, err, tc.wantVer)
		}
	}
	if tier, suite := DotNetTargetTier("net8"); tier != "net8_modern" || suite != 0x01 {
		t.Errorf("DotNetTargetTier(net8) = (%q, %d)", tier, suite)
	}
	if tier, suite := DotNetTargetTier("net45"); tier != "net45_iis_ws" || suite != 0x02 {
		t.Errorf("DotNetTargetTier(net45) = (%q, %d)", tier, suite)
	}
	if tier, suite := DotNetTargetTier("net35"); tier != "net35_baseline" || suite != 0x02 {
		t.Errorf("DotNetTargetTier(net35) = (%q, %d)", tier, suite)
	}
}

func TestDotNetGeneratedBootstrapSourceContract(t *testing.T) {
	soapProfile := hookBuiltinTrafficProfileForTest(t, "nnep-soap-v1")
	rawProfile := traffic.DefaultTrafficProfile()
	pskHex := strings.Repeat("19", 32)
	siteHex := strings.Repeat("01", 12)
	generators := []struct {
		name      string
		profile   string
		wantFlags string
		build     func() (*BuildResult, error)
	}{
		{"aspnet-core/net8", "aspnet-core", "RuntimeFlags = 519", func() (*BuildResult, error) {
			return GenerateDotNetWithOptions(pskHex, "size-contract", siteHex, rawProfile, &DotNetOptions{TargetVersion: "net8"})
		}},
		{"aspnet-core/net35", "aspnet-core", "RuntimeFlags = 7", func() (*BuildResult, error) {
			return GenerateDotNetWithOptions(pskHex, "size-contract", siteHex, rawProfile, &DotNetOptions{TargetVersion: "net35"})
		}},
		{"iis-ashx/net35", "iis-ashx", "RuntimeFlags = 4", func() (*BuildResult, error) {
			return GenerateDotNetAshxWithOptions(pskHex, "size-contract", siteHex, rawProfile, &DotNetOptions{TargetVersion: "net35"})
		}},
		{"iis-ashx/net45", "iis-ashx", "RuntimeFlags = 260", func() (*BuildResult, error) {
			return GenerateDotNetAshxWithOptions(pskHex, "size-contract", siteHex, rawProfile, &DotNetOptions{TargetVersion: "net45"})
		}},
		{"iis-aspx/net35", "iis-aspx", "RuntimeFlags = 8", func() (*BuildResult, error) {
			return GenerateDotNetAspxWithOptions(pskHex, "size-contract", siteHex, rawProfile, &DotNetOptions{TargetVersion: "net35"})
		}},
		{"iis-aspx/net45", "iis-aspx", "RuntimeFlags = 264", func() (*BuildResult, error) {
			return GenerateDotNetAspxWithOptions(pskHex, "size-contract", siteHex, rawProfile, &DotNetOptions{TargetVersion: "net45"})
		}},
		{"iis-asmx/net35", "iis-asmx", "RuntimeFlags = 16", func() (*BuildResult, error) {
			return GenerateDotNetAsmxWithOptions(pskHex, "size-contract", siteHex, soapProfile, &DotNetOptions{TargetVersion: "net35"})
		}},
		{"iis-asmx/net45", "iis-asmx", "RuntimeFlags = 272", func() (*BuildResult, error) {
			return GenerateDotNetAsmxWithOptions(pskHex, "size-contract", siteHex, soapProfile, &DotNetOptions{TargetVersion: "net45"})
		}},
	}
	for _, tc := range generators {
		t.Run(tc.name, func(t *testing.T) {
			generated, err := tc.build()
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("generated .NET %s bytes=%d", tc.name, len(generated.Content))
			if len(generated.Content) > 24576 {
				t.Fatalf("generated stub bytes=%d, limit=24576", len(generated.Content))
			}
			for _, forbidden := range []string{"ConnectorB64", "class NoOneConnector", "ChaCha20", "X-NNEP-Upgrade", "X-NNEP-Duplex", "application/grpc+nnep", "nnep2/", "new AesCryptoServiceProvider"} {
				if strings.Contains(generated.Content, forbidden) {
					t.Errorf("generated stub contains forbidden symbol %q", forbidden)
				}
			}
			for _, required := range []string{"FrameMin=76", "StageHead = 56", "RawMax = 262144", "ActiveMax = 4", "PartMax = 64", "Seen = new byte[256][]", "GZipStream", "new byte[24]", "plain[4] = 5", "nnep5/magic", "AesCtrXor", tc.wantFlags} {
				if !strings.Contains(generated.Content, required) {
					t.Errorf("generated stub missing %q", required)
				}
			}
			if tc.name == "aspnet-core/net8" && !strings.Contains(generated.Content, "new AesGcm") {
				t.Error("aspnet-core net8 stub missing AesGcm")
			}
			if tc.name == "iis-ashx/net45" {
				for _, req := range []string{"IsWebSocketRequest", "AcceptWebSocketRequest", "AspNetWebSocketContext", `"handle_ws"`} {
					if !strings.Contains(generated.Content, req) {
						t.Errorf("iis-ashx net45 stub missing %q", req)
					}
				}
			}
			if tc.profile == "iis-aspx" || tc.profile == "iis-asmx" {
				for _, forbidden := range []string{"HostHook", "StreamHost", "HandleDuplex"} {
					if strings.Contains(generated.Content, forbidden) {
						t.Errorf("%s stub contains stream feature %q", tc.name, forbidden)
					}
				}
			}
		})
	}
}

func TestDotNetBootstrapIsolationSourceContracts(t *testing.T) {
	pskHex := strings.Repeat("19", 32)
	siteHex := strings.Repeat("01", 12)
	rawProfile := traffic.DefaultTrafficProfile()
	soapProfile := hookBuiltinTrafficProfileForTest(t, "nnep-soap-v1")
	cases := []struct {
		name      string
		build     func() (*BuildResult, error)
		required  []string
		forbidden []string
	}{
		{
			name: "aspnet-core",
			build: func() (*BuildResult, error) {
				return GenerateDotNetWithOptions(pskHex, "isolation", siteHex, rawProfile, &DotNetOptions{TargetVersion: DotNetTargetNet8})
			},
			required: []string{
				"static readonly object HandledKey=new object();",
				"context.Items.Remove(HandledKey)",
				"Create(raw,true,out inlineCtx)",
				"if(inline)return Activator.CreateInstance(connectorType,new object[]{Psk,Site,RuntimeFlags,null})",
				"if(inlineCtx!=null)((AssemblyLoadContext)inlineCtx).Unload()",
				"Connector!=null&&Equal(ConnectorDigest,digest)",
				"StreamHost.Uninstall()",
				"oldConn.Equals(new object[]{\"shutdown\"})",
			},
			forbidden: []string{
				`"NoOne.Management.Handled"`,
				`"__noone"`,
			},
		},
		{
			name: "iis-ashx",
			build: func() (*BuildResult, error) {
				return GenerateDotNetAshxWithOptions(pskHex, "isolation", siteHex, rawProfile, &DotNetOptions{TargetVersion: DotNetTargetNet35})
			},
			required: []string{
				"private static readonly object HandledKey=new object();",
				"public bool TryProcessRequest(HttpContext context)",
				"HandleDuplex(HttpContext context,byte[]wire,byte[][]ack)",
				"HostHook hook=inline?null:new HostHook();",
				"Connector!=null&&Equal(ConnectorDigest,digest)",
				"oldConn.Equals(new object[]{\"shutdown\"})",
				"if(oldConn!=null)FillRandom(BootID)",
			},
			forbidden: []string{
				`"NoOne.Management.Handled"`,
				`"__noone"`,
			},
		},
		{
			name: "iis-aspx",
			build: func() (*BuildResult, error) {
				return GenerateDotNetAspxWithOptions(pskHex, "isolation", siteHex, rawProfile, &DotNetOptions{TargetVersion: DotNetTargetNet35})
			},
			required: []string{
				"Connector!=null&&Equal(ConnectorDigest,digest)",
				"oldConn.Equals(new object[]{\"shutdown\"})",
				"FillRandom(BootID)",
			},
			forbidden: []string{
				`"NoOne.Management.Handled"`,
				`"__noone"`,
			},
		},
		{
			name: "iis-asmx",
			build: func() (*BuildResult, error) {
				return GenerateDotNetAsmxWithOptions(pskHex, "isolation", siteHex, soapProfile, &DotNetOptions{TargetVersion: DotNetTargetNet35})
			},
			required: []string{
				"static readonly object HandledKey=new object();",
				"context.Items.Remove(HandledKey)",
				"Connector!=null&&Equal(ConnectorDigest,digest)",
				"oldConn.Equals(new object[]{\"shutdown\"})",
				"FillRandom(BootID)",
			},
			forbidden: []string{
				`"NoOne.Management.Handled"`,
				`"__noone"`,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			generated, err := tc.build()
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range tc.required {
				if !strings.Contains(generated.Content, item) {
					t.Errorf("generated source missing %q", item)
				}
			}
			for _, item := range tc.forbidden {
				if strings.Contains(generated.Content, item) {
					t.Errorf("generated source retains forbidden string key %q", item)
				}
			}
		})
	}
}

func TestDotNetGeneratedHostInlineIsolationAndDigestHotReplacement(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping generated ASP.NET Core runtime isolation test in -short mode")
	}
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet not installed")
	}
	artifacts := buildFreshDotNetArtifacts(t)
	psk := bytes.Repeat([]byte{0x42}, 32)
	siteID := testDefaultSiteBaseID(psk)
	keys := testDeriveNnep3Keys(psk, siteID)
	generated, err := GenerateDotNetWithOptions(hex.EncodeToString(psk), "hot-replace", hex.EncodeToString(siteID[:]), traffic.DefaultTrafficProfile(), &DotNetOptions{TargetVersion: DotNetTargetNet8})
	if err != nil {
		t.Fatal(err)
	}
	suite := uint8(testSuiteAes128CtrHmac)
	nowSec := uint32(time.Now().Unix())
	pack := func(flags uint8, trace [12]byte, plain []byte) []byte {
		wire, packErr := testPackStateless(keys, 0, flags, suite, trace, nowSec, plain)
		if packErr != nil {
			t.Fatal(packErr)
		}
		return wire
	}
	stageWire := func(name string, connector []byte, trace [12]byte) []byte {
		digest := sha256.Sum256(connector)
		plain := make([]byte, 56+len(connector))
		copy(plain[:6], []byte{'N', 'N', 'B', 'S', 5, 1})
		copy(plain[8:16], []byte(name))
		binary.BigEndian.PutUint16(plain[18:20], 1)
		binary.BigEndian.PutUint32(plain[20:24], uint32(len(connector)))
		copy(plain[24:56], digest[:])
		copy(plain[56:], connector)
		return pack(testFlagBootstrap, trace, plain)
	}
	var traceA, traceB, traceInline [12]byte
	copy(traceA[:], []byte("stage-a-0001"))
	copy(traceB[:], []byte("stage-b-0001"))
	copy(traceInline[:], []byte("inline-00001"))
	stageA := stageWire("stage-a-", artifacts.conn8, traceA)
	stageB := stageWire("stage-b-", artifacts.conn35, traceB)
	stageB2 := stageWire("stage-b-", artifacts.conn35, traceB)
	innerPlain, err := ntlv.EncodeMap(map[string]any{"op": "echo", "data": []byte("inline-isolation")})
	if err != nil {
		t.Fatal(err)
	}
	innerWire, err := testPackStateless(keys, 0, 0, suite, traceInline, nowSec, innerPlain)
	if err != nil {
		t.Fatal(err)
	}
	inlinePayload := binary.BigEndian.AppendUint32(nil, uint32(len(artifacts.conn8)))
	inlinePayload = append(inlinePayload, artifacts.conn8...)
	inlinePayload = append(inlinePayload, innerWire...)

	tmpDir := t.TempDir()
	casesPath := filepath.Join(tmpDir, "cases.txt")
	caseLines := strings.Join([]string{
		hex.EncodeToString(stageA),
		hex.EncodeToString(stageB),
		hex.EncodeToString(stageB2),
		hex.EncodeToString(inlinePayload),
	}, "\n") + "\n"
	if err := os.WriteFile(casesPath, []byte(caseLines), 0o600); err != nil {
		t.Fatal(err)
	}
	connAPath := filepath.Join(tmpDir, "conn-a.dll")
	connBPath := filepath.Join(tmpDir, "conn-b.dll")
	if err := os.WriteFile(connAPath, artifacts.conn8, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(connBPath, artifacts.conn35, 0o600); err != nil {
		t.Fatal(err)
	}
	program := `using System;
using System.IO;
using System.Linq;
using System.Reflection;
using System.Runtime.Loader;
using System.Security.Cryptography;
using NoOne.Management;

public sealed class BridgeSentinel
{
    public bool Shutdown;
    public override bool Equals(object value)
    {
        object[] args = value as object[];
        if (args != null && args.Length > 0 && (args[0] as string) == "shutdown") Shutdown = true;
        return false;
    }
    public override int GetHashCode() { return 0; }
}

public static class Program
{
    static void Require(bool condition, string message)
    {
        if (!condition) throw new InvalidOperationException(message);
    }

    public static int Main(string[] args)
    {
        string[] lines = File.ReadAllLines(args[0]);
        byte[] stageA = Convert.FromHexString(lines[0]);
        byte[] stageB = Convert.FromHexString(lines[1]);
        byte[] stageB2 = Convert.FromHexString(lines[2]);
        byte[] inlinePayload = Convert.FromHexString(lines[3]);
        byte[] connA = File.ReadAllBytes(args[1]);
        byte[] connB = File.ReadAllBytes(args[2]);
        byte[] digestA = SHA256.HashData(connA);
        byte[] digestB = SHA256.HashData(connB);
        Type mgmt = typeof(NoOneManagementExtensions);
        MethodInfo process = mgmt.GetMethod("ProcessFrame", BindingFlags.NonPublic | BindingFlags.Static);
        FieldInfo connectorField = mgmt.GetField("Connector", BindingFlags.NonPublic | BindingFlags.Static);
        FieldInfo digestField = mgmt.GetField("ConnectorDigest", BindingFlags.NonPublic | BindingFlags.Static);
        FieldInfo loadField = mgmt.GetField("LoadContext", BindingFlags.NonPublic | BindingFlags.Static);
        FieldInfo bootField = mgmt.GetField("BootID", BindingFlags.NonPublic | BindingFlags.Static);
        Type streamHost = mgmt.GetNestedType("StreamHost", BindingFlags.NonPublic | BindingFlags.Public);
        Require(process != null && connectorField != null && digestField != null && loadField != null && bootField != null && streamHost != null, "generated members missing");
        FieldInfo bridgeField = streamHost.GetField("_streamBridge", BindingFlags.NonPublic | BindingFlags.Static);
        Require(bridgeField != null, "StreamHost._streamBridge missing");

        byte[] ackA = (byte[])process.Invoke(null, new object[] { stageA });
        Require(ackA != null && ackA.Length > 0, "stage A failed");
        object connBefore = connectorField.GetValue(null);
        AssemblyLoadContext ctxBefore = (AssemblyLoadContext)loadField.GetValue(null);
        byte[] bootBefore = (byte[])((byte[])bootField.GetValue(null)).Clone();
        byte[] digestBefore = (byte[])digestField.GetValue(null);
        Require(connBefore != null && ctxBefore != null && bootBefore != null && digestBefore != null, "stage A state missing");
        Require(digestBefore.SequenceEqual(digestA), "stage A digest mismatch");

        BridgeSentinel sentinel = new BridgeSentinel();
        bridgeField.SetValue(null, sentinel);
        Type frameType = mgmt.GetNestedType("Frame", BindingFlags.NonPublic);
        MethodInfo inline = mgmt.GetMethod("Inline", BindingFlags.NonPublic | BindingFlags.Static);
        Require(frameType != null && inline != null, "inline members missing");
        object frame = Activator.CreateInstance(frameType);
        frameType.GetField("Mode").SetValue(frame, 0);
        frameType.GetField("Suite").SetValue(frame, 2);
        frameType.GetField("Worker").SetValue(frame, new byte[4]);
        frameType.GetField("Nonce").SetValue(frame, new byte[12]);
        frameType.GetField("Trace").SetValue(frame, new byte[12]);
        frameType.GetField("Text").SetValue(frame, new byte[0]);
        byte[] inlineResp = (byte[])inline.Invoke(null, new object[] { frame, inlinePayload, connA.Length, false, digestA });
        Require(inlineResp != null && inlineResp.Length > 0, "inline execution failed");
        Require(object.ReferenceEquals(connectorField.GetValue(null), connBefore), "inline replaced active connector");
        Require(object.ReferenceEquals(loadField.GetValue(null), ctxBefore), "inline replaced active LoadContext");
        Require(((byte[])bootField.GetValue(null)).SequenceEqual(bootBefore), "inline rotated BootID");
        Require(((byte[])digestField.GetValue(null)).SequenceEqual(digestBefore), "inline changed ConnectorDigest");
        Require(object.ReferenceEquals(bridgeField.GetValue(null), sentinel), "inline replaced StreamHost bridge");
        Require(!sentinel.Shutdown, "inline shut down StreamHost bridge");

        byte[] ackB = (byte[])process.Invoke(null, new object[] { stageB });
        Require(ackB != null && ackB.Length > 0, "stage B failed");
        object connAfter = connectorField.GetValue(null);
        Require(connAfter != null && !object.ReferenceEquals(connAfter, connBefore), "stage B did not replace connector");
        Require(!object.ReferenceEquals(loadField.GetValue(null), ctxBefore), "stage B did not replace LoadContext");
        byte[] bootAfterB = (byte[])((byte[])bootField.GetValue(null)).Clone();
        Require(!bootAfterB.SequenceEqual(bootBefore), "stage B did not rotate BootID");
        Require(((byte[])digestField.GetValue(null)).SequenceEqual(digestB), "stage B digest mismatch");
        Require(sentinel.Shutdown, "stage B did not shut down old bridge");
        Require(bridgeField.GetValue(null) == null, "stage B did not clear old bridge");

        byte[] ackB2 = (byte[])process.Invoke(null, new object[] { stageB2 });
        Require(ackB2 != null && ackB2.Length > 0, "stage B2 failed");
        Require(object.ReferenceEquals(connectorField.GetValue(null), connAfter), "same digest replaced connector");
        Require(((byte[])bootField.GetValue(null)).SequenceEqual(bootAfterB), "same digest rotated BootID");
        Console.WriteLine("ok");
        return 0;
    }
}
`
	files := map[string]string{
		"NoOneMiddleware.cs": generated.Content,
		"Program.cs":         program,
		"Harness.csproj": `<Project Sdk="Microsoft.NET.Sdk.Web">
<PropertyGroup><OutputType>Exe</OutputType><TargetFramework>net8.0</TargetFramework><ImplicitUsings>disable</ImplicitUsings><Nullable>disable</Nullable><EnableDefaultCompileItems>false</EnableDefaultCompileItems></PropertyGroup>
<ItemGroup><Compile Include="NoOneMiddleware.cs" /><Compile Include="Program.cs" /></ItemGroup>
</Project>`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(tmpDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	seedDotNetHookRestoredObj(t, dotnetBin, "Microsoft.NET.Sdk.Web", tmpDir)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if output, buildErr := exec.CommandContext(ctx, dotnetBin, "build", "--no-restore", "--nologo", filepath.Join(tmpDir, "Harness.csproj")).CombinedOutput(); buildErr != nil {
		t.Fatalf("isolation harness build failed: %v\n%s", buildErr, output)
	}
	output, err := exec.CommandContext(ctx, dotnetBin, filepath.Join(tmpDir, "bin", "Debug", "net8.0", "Harness.dll"), casesPath, connAPath, connBPath).CombinedOutput()
	if err != nil || strings.TrimSpace(string(output)) != "ok" {
		t.Fatalf("isolation harness failed: %v\n%s", err, output)
	}
}

func TestDotNetGeneratedIisAshxPreservesHTTPDuplex(t *testing.T) {
	generated := GenerateDotNetAshxWithTrafficProfile(
		strings.Repeat("19", 32),
		"integration",
		strings.Repeat("00", 12),
		traffic.DefaultTrafficProfile(),
	)
	if !strings.Contains(generated.Content, "Invoke(active, wire)") {
		t.Fatal("IIS Unary invocation changed")
	}
	for _, action := range []string{`"mux_open"`, `"mux_feed"`, `"mux_close"`, `"X-NNEP-Duplex"`, `"X-NNEP-Upgrade"`, `"transport_stage"`, `"transport_unstage"`} {
		if strings.Contains(generated.Content, action) {
			t.Fatalf("IIS generated host contains forbidden feature %s", action)
		}
	}
	if !strings.Contains(generated.Content, `"handle_duplex"`) || !strings.Contains(generated.Content, "install_ashx_bridge") {
		t.Fatal("IIS generated host omits dynamic duplex bridge mounting slot")
	}
}

func TestDotNetGeneratedIisAshxHTTPDuplexRuntime(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping generated ASHX integration test in -short mode")
	}
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet not installed")
	}
	artifacts := buildFreshDotNetArtifacts(t)
	generated := GenerateDotNetAshxWithTrafficProfile(strings.Repeat("00", 32), "integration", strings.Repeat("01", 12), traffic.DefaultTrafficProfile())
	tmpDir := t.TempDir()
	lineEnd := strings.IndexByte(generated.Content, '\n')
	if lineEnd < 0 {
		t.Fatal("generated ASHX has no directive line")
	}
	files := map[string]string{
		"GeneratedAshx.cs": generated.Content[lineEnd+1:],
		"Harness.csproj": `<Project Sdk="Microsoft.NET.Sdk">
<PropertyGroup><OutputType>Exe</OutputType><TargetFramework>net8.0</TargetFramework><ImplicitUsings>disable</ImplicitUsings><Nullable>disable</Nullable><EnableDefaultCompileItems>false</EnableDefaultCompileItems></PropertyGroup>
<ItemGroup><Compile Include="GeneratedAshx.cs" /><Compile Include="HttpAbstractions.cs" /><Compile Include="GeneratedAshxHarness.cs" /><Compile Include="TestWire.cs" /></ItemGroup>
</Project>`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(tmpDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeGeneratedAshxHttpAbstractions(t, tmpDir)
	for _, name := range []string{"GeneratedAshxHarness.cs", "TestWire.cs"} {
		content, err := os.ReadFile(filepath.Join("..", "..", "..", "tests", "interop", "dotnet", "test", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmpDir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	seedDotNetHookRestoredObj(t, dotnetBin, "Microsoft.NET.Sdk", tmpDir)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if output, err := exec.CommandContext(ctx, dotnetBin, "build", "--no-restore", "--nologo", filepath.Join(tmpDir, "Harness.csproj")).CombinedOutput(); err != nil {
		t.Fatalf("generated ASHX build failed: %v\n%s", err, output)
	}
	muxPath := filepath.Join(tmpDir, "NoOneMuxEngine.dll")
	if err := os.WriteFile(muxPath, artifacts.mux35, 0o600); err != nil {
		t.Fatal(err)
	}
	connectorPath := filepath.Join(tmpDir, "NoOneConnector.dll")
	if err := os.WriteFile(connectorPath, artifacts.conn35, 0o600); err != nil {
		t.Fatal(err)
	}
	run := exec.CommandContext(ctx, dotnetBin, filepath.Join(tmpDir, "bin", "Debug", "net8.0", "Harness.dll"), muxPath, connectorPath)
	run.Dir = tmpDir
	run.Env = append(os.Environ(), "NOONE_TEST_CONNECTOR_PATH="+connectorPath)
	if output, err := run.CombinedOutput(); err != nil {
		t.Fatalf("generated ASHX harness failed: %v\n%s", err, output)
	}
}

func TestDotNetGeneratedIisAshxNet45WebSocketRuntime(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping generated net45 ASHX WebSocket test in -short mode")
	}
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet not installed")
	}
	artifacts := buildFreshDotNetArtifacts(t)
	generated, err := GenerateDotNetAshxWithOptions(strings.Repeat("00", 32), "net45-ws", strings.Repeat("01", 12), traffic.DefaultTrafficProfile(), &DotNetOptions{TargetVersion: DotNetTargetNet45})
	if err != nil {
		t.Fatal(err)
	}
	tmpDir := t.TempDir()
	lineEnd := strings.IndexByte(generated.Content, '\n')
	if lineEnd < 0 {
		t.Fatal("generated net45 ASHX has no directive line")
	}
	program := `using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Net;
using System.Net.Sockets;
using System.Net.WebSockets;
using System.Reflection;
using System.Security.Cryptography;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using System.Web;
using System.Web.WebSockets;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Hosting;
using Microsoft.AspNetCore.Hosting.Server;
using Microsoft.AspNetCore.Hosting.Server.Features;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Hosting;
using Microsoft.Extensions.Logging;

public static class Net45WsHarness
{
    public static async Task<int> Main(string[] args)
    {
        var handler = new NoOneAspNetHandler();
        byte[] connBytes = File.ReadAllBytes(args[0]);
        byte[] muxBytes = File.ReadAllBytes(args[1]);
        // Load connector via NNBSv3 chunked bootstrap
        byte[] psk = new byte[32];
        byte[] site = new byte[12];
        for (int i = 0; i < 12; i++) site[i] = 1;
        byte[] root = HMACSHA256.HashData(site, psk);
        byte[] magic = HMACSHA256.HashData(root, Encoding.ASCII.GetBytes("nnep5/magic\u0001"))[..2];
        byte[] c2eEnc = HMACSHA256.HashData(root, Encoding.ASCII.GetBytes("nnep5/c2e/enc\u0001"))[..16];
        byte[] c2eMac = HMACSHA256.HashData(root, Encoding.ASCII.GetBytes("nnep5/c2e/mac\u0001"));
        byte[] digest = SHA256.HashData(connBytes);
        byte[] plain = new byte[56 + connBytes.Length];
        Buffer.BlockCopy(new byte[] { 78, 78, 66, 83, 5, 1 }, 0, plain, 0, 6);
        plain[8] = 0x55;
        plain[18] = 0; plain[19] = 1;
        TestWire.W32(plain, 20, (uint)connBytes.Length);
        Buffer.BlockCopy(digest, 0, plain, 24, 32);
        Buffer.BlockCopy(connBytes, 0, plain, 56, connBytes.Length);
        byte[] nonce = new byte[12];
        byte[] outer = new byte[12];
        RandomNumberGenerator.Fill(nonce);
        RandomNumberGenerator.Fill(outer);
        TestWire.W32(nonce, 0, (uint)DateTimeOffset.UtcNow.ToUnixTimeSeconds());
        byte[] inner = new byte[48 + plain.Length];
        inner[0] = magic[0]; inner[1] = magic[1]; inner[2] = 0x50; inner[3] = 0x20; inner[4] = 2;
        TestWire.W24(inner, 5, plain.Length);
        Buffer.BlockCopy(site, 0, inner, 8, 12);
        Buffer.BlockCopy(nonce, 0, inner, 24, 12);
        Buffer.BlockCopy(plain, 0, inner, 48, plain.Length);
        byte[] aad = TestWire.BuildImplicitAAD(0x50, 0, 2, inner.Length, outer);
        byte[] ct = TestWire.AesCtrXor(c2eEnc, outer, inner, 0, inner.Length);
        byte[] macInput = new byte[aad.Length + ct.Length];
        Buffer.BlockCopy(aad, 0, macInput, 0, aad.Length);
        Buffer.BlockCopy(ct, 0, macInput, aad.Length, ct.Length);
        byte[] wire = new byte[12 + ct.Length + 16];
        Buffer.BlockCopy(outer, 0, wire, 0, 12);
        Buffer.BlockCopy(ct, 0, wire, 12, ct.Length);
        Buffer.BlockCopy(HMACSHA256.HashData(c2eMac, macInput), 0, wire, 12 + ct.Length, 16);
        var bootCtx = new HttpContext { Request = new HttpRequest { HttpMethod = "POST", ContentType = "application/octet-stream", InputStream = new MemoryStream(wire) } };
        handler.ProcessRequest(bootCtx);
        if (bootCtx.Response.StatusCode != 200) throw new InvalidOperationException("net45 boot failed");

        object connector = typeof(NoOneAspNetHandler).GetField("Connector", BindingFlags.Static | BindingFlags.NonPublic).GetValue(null);
        MethodInfo encode = connector.GetType().GetMethod("EncodeMap");
        MethodInfo decode = connector.GetType().GetMethod("DecodeMap");

        // Stage mux + AshxStreamBridge
        var stage = new Dictionary<string, object> { { "op", "transport_stage" }, { "mux_payload", muxBytes }, { "mux_sha256", SHA256.HashData(muxBytes) } };
        var stageCtx = new HttpContext { Request = new HttpRequest { HttpMethod = "POST", ContentType = "application/octet-stream", InputStream = new MemoryStream(TestWire.Pack(connector, 0, (byte[])encode.Invoke(null, new object[] { stage }))) } };
        handler.ProcessRequest(stageCtx);
        var stageResp = (Dictionary<string, object>)decode.Invoke(null, new object[] { TestWire.Unpack(connector, ((MemoryStream)stageCtx.Response.OutputStream).ToArray(), 0) });
        if ((string)stageResp["status"] != "ok") throw new InvalidOperationException("net45 stage failed");
        var caps = (Dictionary<string, object>)stageResp["capabilities"];
        if (!(bool)caps["websocket_upgrade"] || (string)caps["runtime_tier"] != "net45")
            throw new InvalidOperationException("net45 capabilities mismatch");

        // Verify ProcessRequest intercepts IsWebSocketRequest and bridges real WebSocket via AcceptWebSocketRequest -> NoOneAshxStreamBridge.handle_ws
        using var host = Host.CreateDefaultBuilder().ConfigureWebHostDefaults(web =>
        {
            web.UseUrls("http://127.0.0.1:0").ConfigureLogging(l => l.ClearProviders()).Configure(app =>
            {
                app.UseWebSockets();
                app.Run(async kCtx =>
                {
                    using var ws = await kCtx.WebSockets.AcceptWebSocketAsync();
                    var iisCtx = new HttpContext { IsWebSocketRequest = true };
                    handler.ProcessRequest(iisCtx);
                    if (iisCtx.AcceptedWebSocketHandler == null) throw new InvalidOperationException("AcceptWebSocketRequest not called");
                    var wsCtx = new AspNetWebSocketContext { WebSocket = ws };
                    await iisCtx.AcceptedWebSocketHandler(wsCtx);
                });
            });
        }).Build();
        await host.StartAsync();
        try
        {
            string url = host.Services.GetRequiredService<IServer>().Features.Get<IServerAddressesFeature>().Addresses.Single();
            using var client = new ClientWebSocket();
            using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(15));
            await client.ConnectAsync(new Uri(url.Replace("http://", "ws://")), cts.Token);

            byte[] clientSalt = new byte[16];
            RandomNumberGenerator.Fill(clientSalt);
            var openReq = new Dictionary<string, object> { { "op", "session_open" }, { "suites", new byte[] { 2 } }, { "client_salt", clientSalt } };
            await client.SendAsync(TestWire.Pack(connector, 1, (byte[])encode.Invoke(null, new object[] { openReq })), WebSocketMessageType.Binary, true, cts.Token);
            byte[] buf = new byte[4096];
            var r = await client.ReceiveAsync(buf, cts.Token);
            var openResp = (Dictionary<string, object>)decode.Invoke(null, new object[] { TestWire.Unpack(connector, buf[..r.Count], 1) });
            var codec = new TestWire.SessionCodec(connector, 2, clientSalt, (byte[])openResp["server_salt"]);

            // MUX_HELLO should report tier=5 (net45)
            byte[] hello = new byte[29];
            TestWire.W16(hello, 0, 5);
            await client.SendAsync(codec.Seal(1, 0, hello), WebSocketMessageType.Binary, true, cts.Token);
            r = await client.ReceiveAsync(buf, cts.Token);
            byte[] helloResp = codec.Open(buf[..r.Count], out int m, out _, out uint sid);
            if (m != 1 || sid != 0 || helloResp.Length != 29 || helloResp[2] != 5)
                throw new InvalidOperationException("net45 MUX_HELLO tier mismatch: got " + helloResp[2]);

            // Echo over net45 IIS WebSocket
            await client.SendAsync(codec.Seal(2, 1, TestWire.BuildGenericOpen("echo", null)), WebSocketMessageType.Binary, true, cts.Token);
            await client.SendAsync(codec.Seal(3, 1, Encoding.ASCII.GetBytes("iis-net45-ws"), 0x02), WebSocketMessageType.Binary, true, cts.Token);
            r = await client.ReceiveAsync(buf, cts.Token);
            byte[] echoed = codec.Open(buf[..r.Count], out m, out _, out sid);
            if (m != 3 || sid != 1 || Encoding.ASCII.GetString(echoed) != "iis-net45-ws")
                throw new InvalidOperationException("net45 WS echo mismatch");
            await client.CloseAsync(WebSocketCloseStatus.NormalClosure, "done", cts.Token);
            Console.WriteLine("Verified net45 IIS ASHX AcceptWebSocketRequest -> NoOneAshxStreamBridge full-duplex NNEP/3.0");
            return 0;
        }
        finally { await host.StopAsync(); }
    }
}
`
	files := map[string]string{
		"GeneratedAshx.cs": generated.Content[lineEnd+1:],
		"Program.cs":       program,
		"Harness.csproj": `<Project Sdk="Microsoft.NET.Sdk.Web">
<PropertyGroup><OutputType>Exe</OutputType><TargetFramework>net8.0</TargetFramework><ImplicitUsings>disable</ImplicitUsings><Nullable>disable</Nullable><EnableDefaultCompileItems>false</EnableDefaultCompileItems></PropertyGroup>
<ItemGroup><Compile Include="GeneratedAshx.cs" /><Compile Include="HttpAbstractions.cs" /><Compile Include="Program.cs" /><Compile Include="TestWire.cs" /></ItemGroup>
</Project>`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(tmpDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeGeneratedAshxHttpAbstractions(t, tmpDir)
	for _, name := range []string{"TestWire.cs"} {
		content, err := os.ReadFile(filepath.Join("..", "..", "..", "tests", "interop", "dotnet", "test", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmpDir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	seedDotNetHookRestoredObj(t, dotnetBin, "Microsoft.NET.Sdk.Web", tmpDir)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if output, err := exec.CommandContext(ctx, dotnetBin, "build", "--no-restore", "--nologo", filepath.Join(tmpDir, "Harness.csproj")).CombinedOutput(); err != nil {
		t.Fatalf("net45 ASHX WS harness build failed: %v\n%s", err, output)
	}
	connPath := filepath.Join(tmpDir, "NoOneConnector.dll")
	muxPath := filepath.Join(tmpDir, "NoOneMuxEngine.dll")
	if err := os.WriteFile(connPath, artifacts.conn35, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(muxPath, artifacts.mux35, 0o600); err != nil {
		t.Fatal(err)
	}
	run := exec.CommandContext(ctx, dotnetBin, filepath.Join(tmpDir, "bin", "Debug", "net8.0", "Harness.dll"), connPath, muxPath)
	if output, err := run.CombinedOutput(); err != nil {
		t.Fatalf("net45 ASHX WS harness failed: %v\n%s", err, output)
	}
}

func TestDotNetGeneratedHostMuxIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping dotnet integration test in -short mode")
	}
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet not installed")
	}
	artifacts := buildFreshDotNetArtifacts(t)
	psk := bytes.Repeat([]byte{0x19}, 32)
	siteBaseID := testDefaultSiteBaseID(psk)
	keys := testDeriveNnep3Keys(psk, siteBaseID)
	tp := traffic.DefaultTrafficProfile()
	generated, err := GenerateDotNetWithOptions(hex.EncodeToString(psk), "integration", hex.EncodeToString(siteBaseID[:]), tp, &DotNetOptions{TargetVersion: DotNetTargetNet8})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	host := startDotNetMuxHost(t, ctx, dotnetBin, generated.Content)

	postUnary := func(endpoint string, wire []byte) (*http.Response, []byte) {
		req, rErr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(wire))
		if rErr != nil {
			t.Fatal(rErr)
		}
		req.Header.Set("Content-Type", "application/octet-stream")
		resp, dErr := http.DefaultClient.Do(req)
		if dErr != nil {
			t.Fatalf("POST %s: %v (stderr=%s)", endpoint, dErr, host.stderr)
		}
		body, rdErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if rdErr != nil {
			t.Fatal(rdErr)
		}
		return resp, body
	}

	var trace [12]byte
	_, _ = rand.Read(trace[:])

	// 1. Trigger NNBS\x03 challenge -> verify RuntimeFlags == 7 | DotNetFlagNet8 (519)
	probeWire, err := testPackStateless(keys, 1, 0, testSuiteAes128Gcm, trace, uint32(time.Now().Unix()), []byte("probe"))
	if err != nil {
		t.Fatal(err)
	}
	resp, body := postUnary(host.baseURL, probeWire)
	if resp.StatusCode != 200 {
		t.Fatalf("probe status=%d", resp.StatusCode)
	}
	_, chPlain, err := testUnpackStateless(keys, body)
	if err != nil || len(chPlain) != 24 || string(chPlain[:5]) != "NNBS\x05" || binary.BigEndian.Uint32(chPlain[8:12]) != (7|DotNetFlagNet8) {
		t.Fatalf("unexpected NNBSv5 challenge: err=%v plain=%x", err, chPlain)
	}

	// 2. Stage NoOneConnector_net8.dll via NNBS\x05 chunked bootstrap
	connDigest := sha256.Sum256(artifacts.conn8)
	stagePlain := make([]byte, 56+len(artifacts.conn8))
	copy(stagePlain[:6], []byte{'N', 'N', 'B', 'S', 5, 1})
	copy(stagePlain[8:16], []byte("one-part"))
	binary.BigEndian.PutUint16(stagePlain[18:20], 1)
	binary.BigEndian.PutUint32(stagePlain[20:24], uint32(len(artifacts.conn8)))
	copy(stagePlain[24:56], connDigest[:])
	copy(stagePlain[56:], artifacts.conn8)
	stageBootWire, err := testPackStateless(keys, 0, testFlagBootstrap, testSuiteAes128Gcm, trace, uint32(time.Now().Unix()), stagePlain)
	if err != nil {
		t.Fatal(err)
	}
	_, ackBody := postUnary(host.baseURL, stageBootWire)
	_, ackPlain, err := testUnpackStateless(keys, ackBody)
	if err != nil || !bytes.Equal(ackPlain, []byte{'N', 'N', 'B', 'S', 5, 1, 0, 0}) {
		t.Fatalf("bootstrap stage ack: err=%v plain=%x", err, ackPlain)
	}

	// 3. Handshake ver=3 & stage NoOneMuxEngine_net8.dll + DotNetCoreStreamBridge.dll
	callUnary := func(mode uint8, m map[string]any) map[string]any {
		p, eErr := ntlv.EncodeMap(m)
		if eErr != nil {
			t.Fatal(eErr)
		}
		w, pErr := testPackStateless(keys, mode, 0, testSuiteAes128Gcm, trace, uint32(time.Now().Unix()), p)
		if pErr != nil {
			t.Fatal(pErr)
		}
		r, b := postUnary(host.baseURL, w)
		if r.StatusCode != 200 {
			t.Fatalf("unary status=%d body=%q", r.StatusCode, b)
		}
		_, rp, uErr := testUnpackStateless(keys, b)
		if uErr != nil {
			t.Fatalf("unary unpack: %v", uErr)
		}
		dm, dErr := ntlv.DecodeMap(rp)
		if dErr != nil {
			t.Fatal(dErr)
		}
		return dm
	}
	hs := callUnary(1, map[string]any{"ver": 5})
	caps, _ := ntlv.GetMap(hs, "capabilities")
	if tier, _ := ntlv.GetString(caps, "runtime_tier"); tier != "net8" {
		t.Fatalf("runtime_tier = %q, want net8", tier)
	}
	muxDigest := sha256.Sum256(artifacts.mux8)
	brDigest := sha256.Sum256(artifacts.bridge)
	staged := callUnary(0, map[string]any{
		"op":             "transport_stage",
		"mux_payload":    artifacts.mux8,
		"mux_sha256":     muxDigest[:],
		"bridge_payload": artifacts.bridge,
		"bridge_sha256":  brDigest[:],
	})
	if st, _ := ntlv.GetString(staged, "status"); st != "ok" {
		t.Fatalf("transport_stage failed: %v", staged)
	}

	// 4. Test raw_binary HTTPDuplex + binary uplink + reorder window + tunnel echo!
	var token [16]byte
	_, _ = rand.Read(token[:])
	channelHex := hex.EncodeToString(token[:])
	var clientSalt [16]byte
	_, _ = rand.Read(clientSalt[:])
	openMap, _ := ntlv.EncodeMap(map[string]any{
		"op": "duplex_open", "channel": channelHex, "suites": []byte{1, 2}, "client_salt": clientSalt[:], "raw_binary": true,
	})
	openWire, err := testPackStateless(keys, 0, testFlagDuplex, testSuiteAes128Gcm, trace, uint32(time.Now().Unix()), openMap)
	if err != nil {
		t.Fatal(err)
	}
	downReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, host.baseURL, bytes.NewReader(openWire))
	downReq.Header.Set("Content-Type", "application/octet-stream")
	downResp, err := http.DefaultClient.Do(downReq)
	if err != nil {
		t.Fatalf("duplex_open: %v", err)
	}
	defer downResp.Body.Close()
	if downResp.StatusCode != 200 || downResp.Header.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("duplex_open status=%d ct=%q", downResp.StatusCode, downResp.Header.Get("Content-Type"))
	}
	lenPrefix := make([]byte, 4)
	if _, rErr := io.ReadFull(downResp.Body, lenPrefix); rErr != nil {
		t.Fatalf("read downlink init length: %v", rErr)
	}
	lenMask := envelope.DeriveDuplexInitLenMask(keys.env.PRK, clientSalt)
	for i := range 4 {
		lenPrefix[i] ^= lenMask[i]
	}
	hsWire := make([]byte, binary.BigEndian.Uint32(lenPrefix))
	if _, rErr := io.ReadFull(downResp.Body, hsWire); rErr != nil {
		t.Fatalf("read downlink handshake: %v", rErr)
	}
	_, hsPlain, err := testUnpackStateless(keys, hsWire)
	if err != nil {
		t.Fatalf("duplex handshake unpack: %v", err)
	}
	hsMap, _ := ntlv.DecodeMap(hsPlain)
	serverSalt, _ := ntlv.GetBytes(hsMap, "server_salt")
	suiteVal, _ := ntlv.GetInt64(hsMap, "suite")
	if suiteVal != testSuiteAes128Gcm {
		t.Fatalf("negotiated suite = %d, want 1 (AES-128-GCM)", suiteVal)
	}
	sess := testNewNnep3Session(keys, uint8(suiteVal), clientSalt[:], serverSalt)
	readStateful := func() []byte {
		hdr := make([]byte, 9)
		if _, rErr := io.ReadFull(downResp.Body, hdr); rErr != nil {
			t.Fatalf("read downlink stateful header: %v", rErr)
		}
		plen, pErr := sess.PeekServerPayloadLen(hdr)
		if pErr != nil {
			t.Fatalf("peek downlink stateful header: %v", pErr)
		}
		rest := make([]byte, plen+16)
		if _, rErr := io.ReadFull(downResp.Body, rest); rErr != nil {
			t.Fatalf("read downlink stateful body: %v", rErr)
		}
		return append(hdr, rest...)
	}

	postBinUp := func(batchSeq uint64, frames ...[]byte) int {
		framesLen := 0
		for _, f := range frames {
			framesLen += len(f)
		}
		hdr52, hErr := envelope.PackDuplexUplinkHeader(keys.env, envelope.SuiteAES128GCM, token, batchSeq, framesLen)
		if hErr != nil {
			t.Fatal(hErr)
		}
		buf := make([]byte, 0, 52+framesLen)
		buf = append(buf, hdr52[:]...)
		for _, f := range frames {
			buf = append(buf, f...)
		}
		r, _ := postUnary(host.baseURL, buf)
		return r.StatusCode
	}
	// Start a loopback TCP echo server and dial it through the net8 MuxEngine!
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, aErr := ln.Accept()
		if aErr != nil {
			return
		}
		defer conn.Close()
		_, _ = io.Copy(conn, conn)
	}()
	tcpPort := uint16(ln.Addr().(*net.TCPAddr).Port)
	tunnelOpen := make([]byte, 16+len("127.0.0.1"))
	tunnelOpen[0] = 0x01
	tunnelOpen[1] = 0x01
	tunnelOpen[2] = 4
	binary.BigEndian.PutUint16(tunnelOpen[3:5], tcpPort)
	binary.BigEndian.PutUint32(tunnelOpen[7:11], 5000)
	binary.BigEndian.PutUint32(tunnelOpen[11:15], 30000)
	tunnelOpen[15] = byte(len("127.0.0.1"))
	copy(tunnelOpen[16:], "127.0.0.1")

	f0, _ := sess.Seal(2, 0, 1, tunnelOpen)
	f1, _ := sess.Seal(3, testSessFlagFIN, 1, []byte("go-to-net8-tunnel"))
	// Send batch 1 BEFORE batch 0 to exercise reorder window!
	if code := postBinUp(1, f1); code != 204 {
		t.Fatalf("binary uplink batch 1 status = %d", code)
	}
	if code := postBinUp(0, f0); code != 204 {
		t.Fatalf("binary uplink batch 0 status = %d", code)
	}

	m, fl, sid, p, err := sess.Open(readStateful())
	if err != nil || m != 2 || fl&testSessFlagResponse == 0 || sid != 1 || len(p) != 0 {
		t.Fatalf("tunnel open ACK mismatch: m=%d fl=%#x sid=%d p=%x err=%v", m, fl, sid, p, err)
	}
	m, _, sid, p, err = sess.Open(readStateful())
	if err != nil || m != 3 || sid != 1 || string(p) != "go-to-net8-tunnel" {
		t.Fatalf("tunnel echo mismatch: m=%d sid=%d p=%q err=%v", m, sid, p, err)
	}
	m, fl, sid, _, err = sess.Open(readStateful())
	if err != nil || m != 5 || fl&testSessFlagFIN == 0 || sid != 1 {
		t.Fatalf("tunnel FIN mismatch: m=%d fl=%#x sid=%d err=%v", m, fl, sid, err)
	}
	if code := postBinUp(^uint64(0)); code != 204 {
		t.Fatalf("close sentinel status = %d", code)
	}

	// 5. Unknown binary uplink returns 403 without reaching downstream
	var unknownTok [16]byte
	_, _ = rand.Read(unknownTok[:])
	unknownHdr, err := envelope.PackDuplexUplinkHeader(keys.env, envelope.SuiteAES128GCM, unknownTok, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	rUnk, _ := postUnary(host.baseURL, unknownHdr[:])
	if rUnk.StatusCode != http.StatusForbidden || rUnk.Header.Get("X-Downstream") != "" {
		t.Fatalf("unknown binary uplink status=%d downstream=%q", rUnk.StatusCode, rUnk.Header.Get("X-Downstream"))
	}

	// 6. HTTP/2 gRPC invalid LPM record returns grpc-status: 3 without mutating started response
	h2Client := &http.Client{Transport: &http2.Transport{
		AllowHTTP: true,
		DialTLSContext: func(ctx context.Context, network, address string, _ *tls.Config) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, address)
		},
	}}
	for _, badRec := range [][]byte{{0, 0, 0, 0, 1}, {0, 0}} {
		hsP, _ := ntlv.EncodeMap(map[string]any{"ver": 5})
		upg, _ := testPackStateless(keys, 1, 0, testSuiteAes128Gcm, trace, uint32(time.Now().Unix()), hsP)
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, host.grpcURL, bytes.NewReader(badRec))
		req.Header.Set("Content-Type", "application/grpc+nnep")
		req.Header.Set("TE", "trailers")
		req.Header.Set("X-NNEP-Upgrade", base64.RawURLEncoding.EncodeToString(upg))
		gResp, gErr := h2Client.Do(req)
		if gErr != nil {
			t.Fatalf("gRPC bad record: %v", gErr)
		}
		_, _ = io.ReadAll(gResp.Body)
		_ = gResp.Body.Close()
		if gResp.StatusCode != 200 || gResp.Trailer.Get("grpc-status") != "3" {
			t.Fatalf("gRPC bad record status=%d trailer=%q", gResp.StatusCode, gResp.Trailer.Get("grpc-status"))
		}
	}
}

func startDotNetMuxHost(t *testing.T, ctx context.Context, dotnetBin, source string) *dotnetMuxHost {
	t.Helper()
	tmpDir := t.TempDir()
	project := `<Project Sdk="Microsoft.NET.Sdk.Web">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
    <ImplicitUsings>disable</ImplicitUsings>
    <Nullable>disable</Nullable>
  </PropertyGroup>
</Project>
`
	program := `using System;
using System.Linq;
using System.Net;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Hosting;
using Microsoft.AspNetCore.Hosting.Server;
using Microsoft.AspNetCore.Hosting.Server.Features;
using Microsoft.AspNetCore.Http;
using Microsoft.AspNetCore.Server.Kestrel.Core;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Hosting;
using Microsoft.Extensions.Logging;
using NoOne.Management;

var builder = WebApplication.CreateBuilder(args);
builder.Logging.ClearProviders();
builder.Logging.AddConsole(options => options.LogToStandardErrorThreshold = LogLevel.Trace);
builder.WebHost.ConfigureKestrel(options =>
{
    options.Listen(IPAddress.Loopback, 0, endpoint => endpoint.Protocols = HttpProtocols.Http1);
    options.Listen(IPAddress.Loopback, 0, endpoint => endpoint.Protocols = HttpProtocols.Http2);
});
var app = builder.Build();
app.UseWebSockets();
RequestDelegate business = async context =>
{
    context.Response.Headers["X-Downstream"] = "reached";
    await context.Response.WriteAsync("business");
};
app.Run(business.UseNoOneManagement());
await app.StartAsync();
var server = app.Services.GetRequiredService<IServer>();
var addresses = server.Features.Get<IServerAddressesFeature>().Addresses.ToArray();
Console.WriteLine("READY:" + addresses[0]);
Console.WriteLine("GRPC:" + addresses[1]);
Console.Out.Flush();
await app.WaitForShutdownAsync();
`
	for name, content := range map[string]string{
		"Harness.csproj":     project,
		"Program.cs":         program,
		"NoOneMiddleware.cs": source,
	} {
		if err := os.WriteFile(filepath.Join(tmpDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	seedDotNetHookRestoredObj(t, dotnetBin, "Microsoft.NET.Sdk.Web", tmpDir)
	build := exec.CommandContext(ctx, dotnetBin, "build", "--no-restore", "--nologo", filepath.Join(tmpDir, "Harness.csproj"))
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("dotnet build failed: %v\n%s", err, output)
	}
	cmd := exec.CommandContext(ctx, dotnetBin, filepath.Join(tmpDir, "bin", "Debug", "net8.0", "Harness.dll"))
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	host := &dotnetMuxHost{stderr: &syncBuffer{}}
	cmd.Stderr = host.stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var waitOnce sync.Once
	stop := func() {
		waitOnce.Do(func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		})
	}
	t.Cleanup(stop)
	reader := bufio.NewReader(stdout)
	line, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "READY:") {
		t.Fatalf("dotnet host did not become ready: line=%q err=%v stderr=%s", line, err, host.stderr)
	}
	host.baseURL = strings.TrimSpace(strings.TrimPrefix(line, "READY:"))
	grpcLine, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(grpcLine, "GRPC:") {
		t.Fatalf("dotnet gRPC endpoint did not become ready: line=%q err=%v stderr=%s", grpcLine, err, host.stderr)
	}
	host.grpcURL = strings.TrimSpace(strings.TrimPrefix(grpcLine, "GRPC:"))
	return host
}

func writeGeneratedAshxHttpAbstractions(t *testing.T, tmpDir string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "tests", "interop", "dotnet", "test", "HttpAbstractions.cs"))
	if err != nil {
		t.Fatal(err)
	}
	enriched := strings.Replace(
		string(raw),
		"public sealed class HttpContext\n    {\n",
		"public sealed class HttpApplication\n    {\n        public bool RequestCompleted;\n        public void CompleteRequest() { RequestCompleted = true; }\n    }\n\n    public sealed class HttpContext\n    {\n        public readonly System.Collections.IDictionary Items = new System.Collections.Hashtable();\n        public HttpApplication ApplicationInstance = new HttpApplication();\n",
		1,
	)
	if !strings.Contains(enriched, "CompleteRequest()") {
		t.Fatal("failed to inject HttpApplication.CompleteRequest into test HttpAbstractions.cs")
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "HttpAbstractions.cs"), []byte(enriched), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDotNetGeneratedAshxTryProcessRequestReentrancyPassthroughAndExplicitDuplexContext(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping generated ASHX runtime verification in -short mode")
	}
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet not installed")
	}
	artifacts := buildFreshDotNetArtifacts(t)
	tp := traffic.DefaultTrafficProfile()
	tp.Response.FallbackStatus = 418
	tp.Response.FallbackBody = "fallback-marker"
	generated, err := GenerateDotNetAshxWithOptions(
		strings.Repeat("00", 32),
		"try-process",
		strings.Repeat("01", 12),
		tp,
		&DotNetOptions{
			TargetVersion:  DotNetTargetNet45,
			AllowedMethods: []string{"PUT", "POST"},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	lineEnd := strings.IndexByte(generated.Content, '\n')
	if lineEnd < 0 {
		t.Fatal("generated ASHX missing directive line")
	}
	tmpDir := t.TempDir()
	writeGeneratedAshxHttpAbstractions(t, tmpDir)
	testWire, err := os.ReadFile(filepath.Join("..", "..", "..", "tests", "interop", "dotnet", "test", "TestWire.cs"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "TestWire.cs"), testWire, 0o600); err != nil {
		t.Fatal(err)
	}
	program := `using System;
using System.Collections.Generic;
using System.IO;
using System.Reflection;
using System.Security.Cryptography;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using System.Web;

public static class TryProcessAshxHarness
{
    static void Require(bool cond, string msg)
    {
        if (!cond) throw new InvalidOperationException(msg);
    }

    static byte[] BootstrapPack(byte[] plain, byte flags)
    {
        byte[] psk = new byte[32];
        byte[] site = new byte[12];
        for (int i = 0; i < site.Length; i++) site[i] = 1;
        byte[] root = HMACSHA256.HashData(site, psk);
        byte[] magic = HMACSHA256.HashData(root, Encoding.ASCII.GetBytes("nnep5/magic\u0001"))[..2];
        byte[] encKey = HMACSHA256.HashData(root, Encoding.ASCII.GetBytes("nnep5/c2e/enc\u0001"))[..16];
        byte[] macKey = HMACSHA256.HashData(root, Encoding.ASCII.GetBytes("nnep5/c2e/mac\u0001"));
        byte[] nonce = new byte[12];
        byte[] outer = new byte[12];
        RandomNumberGenerator.Fill(nonce);
        RandomNumberGenerator.Fill(outer);
        TestWire.W32(nonce, 0, (uint)DateTimeOffset.UtcNow.ToUnixTimeSeconds());
        byte[] inner = new byte[48 + plain.Length];
        inner[0] = magic[0]; inner[1] = magic[1]; inner[2] = 0x50; inner[3] = flags; inner[4] = 2;
        TestWire.W24(inner, 5, plain.Length);
        Buffer.BlockCopy(site, 0, inner, 8, site.Length);
        Buffer.BlockCopy(nonce, 0, inner, 24, nonce.Length);
        Buffer.BlockCopy(plain, 0, inner, 48, plain.Length);
        byte[] aad = TestWire.BuildImplicitAAD(0x50, 0, 2, inner.Length, outer);
        byte[] ct = TestWire.AesCtrXor(encKey, outer, inner, 0, inner.Length);
        byte[] macInput = new byte[aad.Length + ct.Length];
        Buffer.BlockCopy(aad, 0, macInput, 0, aad.Length);
        Buffer.BlockCopy(ct, 0, macInput, aad.Length, ct.Length);
        byte[] wire = new byte[12 + ct.Length + 16];
        Buffer.BlockCopy(outer, 0, wire, 0, 12);
        Buffer.BlockCopy(ct, 0, wire, 12, ct.Length);
        byte[] tag = HMACSHA256.HashData(macKey, macInput);
        Buffer.BlockCopy(tag, 0, wire, 12 + ct.Length, 16);
        return wire;
    }

    public static int Main(string[] args)
    {
        HttpContext.Current = null;
        var handler = new NoOneAspNetHandler();

        Require(!handler.TryProcessRequest(null), "null context must return false");

        // 1. Business request with byte[3] having bit 0x40 set ('a' = 0x61) must pass through untouched and rewind stream.
        byte[] bizPayload = Encoding.UTF8.GetBytes("{\"name\":\"alice-business-request-payload-longer-than-64-bytes-for-passthrough-check\"}");
        Require((bizPayload[3] & 0x40) != 0, "expected test business payload byte[3] to have 0x40 bit set");
        var bizCtx = new HttpContext();
        bizCtx.Request.HttpMethod = "PUT";
        bizCtx.Request.ContentType = "application/octet-stream";
        bizCtx.Request.InputStream = new MemoryStream(bizPayload);
        Require(!handler.TryProcessRequest(bizCtx), "business request must return false");
        Require(bizCtx.Request.InputStream.Position == 0, "business InputStream must rewind to 0");
        Require(((MemoryStream)bizCtx.Response.OutputStream).Length == 0, "business response must not be touched");
        Require(!bizCtx.ApplicationInstance.RequestCompleted, "business request must not call CompleteRequest");

        // Standalone ProcessRequest still writes fallback when unmatched.
        var fbCtx = new HttpContext();
        fbCtx.Request.HttpMethod = "GET";
        handler.ProcessRequest(fbCtx);
        string fbBody = Encoding.UTF8.GetString(((MemoryStream)fbCtx.Response.OutputStream).ToArray());
        Require(fbCtx.Response.StatusCode == 418 && fbBody == "fallback-marker", "standalone fallback mismatch: " + fbCtx.Response.StatusCode + " body=" + fbBody);

        // 2. Valid NNEP PUT probe succeeds, marks HandledKey, calls CompleteRequest, and resists reentrant ProcessRequest.
        var probeCtx = new HttpContext();
        probeCtx.Request.HttpMethod = "PUT";
        probeCtx.Request.ContentType = "application/octet-stream";
        probeCtx.Request.InputStream = new MemoryStream(BootstrapPack(Encoding.ASCII.GetBytes("probe"), 0));
        Require(handler.TryProcessRequest(probeCtx), "valid PUT NNEP probe must return true");
        byte[] probeOut = ((MemoryStream)probeCtx.Response.OutputStream).ToArray();
        Require(probeCtx.Response.StatusCode == 200 && probeOut.Length == 100, "unexpected NNEP challenge length: " + probeOut.Length);
        Require(probeCtx.ApplicationInstance.RequestCompleted, "CompleteRequest must be called after WriteResponse");

        // Reentrant call via TryProcessRequest AND ProcessRequest must not overwrite or clear already-written response.
        Require(handler.TryProcessRequest(probeCtx), "reentrant TryProcessRequest must return true");
        handler.ProcessRequest(probeCtx);
        byte[] afterReentry = ((MemoryStream)probeCtx.Response.OutputStream).ToArray();
        Require(afterReentry.Length == probeOut.Length && probeCtx.Response.StatusCode == 200, "reentrant ProcessRequest corrupted response");

        // 3. Stage connector & mux, then run duplex_open + binary uplink with HttpContext.Current == null!
        byte[] connRaw = File.ReadAllBytes(args[1]);
        byte[] digest = SHA256.HashData(connRaw);
        byte[] stagePlain = new byte[56 + connRaw.Length];
        Buffer.BlockCopy(new byte[] { 78, 78, 66, 83, 5, 1 }, 0, stagePlain, 0, 6);
        stagePlain[8] = 0x71;
        stagePlain[18] = 0; stagePlain[19] = 1;
        TestWire.W32(stagePlain, 20, (uint)connRaw.Length);
        Buffer.BlockCopy(digest, 0, stagePlain, 24, 32);
        Buffer.BlockCopy(connRaw, 0, stagePlain, 56, connRaw.Length);
        var bootCtx = new HttpContext();
        bootCtx.Request.HttpMethod = "PUT";
        bootCtx.Request.ContentType = "application/octet-stream";
        bootCtx.Request.InputStream = new MemoryStream(BootstrapPack(stagePlain, 0x20));
        Require(handler.TryProcessRequest(bootCtx) && bootCtx.Response.StatusCode == 200, "connector stage via PUT failed");

        object connector = typeof(NoOneAspNetHandler).GetField("Connector", BindingFlags.Static | BindingFlags.NonPublic).GetValue(null);
        MethodInfo encode = connector.GetType().GetMethod("EncodeMap");
        MethodInfo decode = connector.GetType().GetMethod("DecodeMap");

        byte[] muxRaw = File.ReadAllBytes(args[0]);
        var stageMap = new Dictionary<string, object> { { "op", "transport_stage" }, { "mux_payload", muxRaw }, { "mux_sha256", SHA256.HashData(muxRaw) } };
        var stageMuxCtx = new HttpContext();
        stageMuxCtx.Request.HttpMethod = "POST";
        stageMuxCtx.Request.ContentType = "application/octet-stream";
        stageMuxCtx.Request.InputStream = new MemoryStream(TestWire.Pack(connector, 0, (byte[])encode.Invoke(null, new object[] { stageMap })));
        Require(handler.TryProcessRequest(stageMuxCtx), "transport_stage via POST failed");

        byte[] token = new byte[16];
        RandomNumberGenerator.Fill(token);
        string channel = Convert.ToHexString(token).ToLowerInvariant();
        byte[] clientSalt = new byte[16];
        RandomNumberGenerator.Fill(clientSalt);

        var openMap = new Dictionary<string, object> {
            { "op", "duplex_open" }, { "channel", channel }, { "suites", new byte[] { 2 } }, { "client_salt", clientSalt }, { "raw_binary", true }
        };
        var down = new HttpContext();
        down.Request.HttpMethod = "PUT";
        down.Request.ContentType = "application/octet-stream";
        down.Request.InputStream = new MemoryStream(TestWire.Pack(connector, 0, (byte[])encode.Invoke(null, new object[] { openMap }), 0x40));
        Task<bool> downlink = Task.Run(() =>
        {
            HttpContext.Current = null;
            return handler.TryProcessRequest(down);
        });

        for (int i = 0; i < 500 && ((MemoryStream)down.Response.OutputStream).Length < 80; i++) Thread.Sleep(10);
        byte[] initialDown = ((MemoryStream)down.Response.OutputStream).ToArray();
        Require(initialDown.Length >= 80, "explicit-context duplex downlink failed to write handshake");
        int hsLen = TestWire.UnmaskInitLen(connector, clientSalt, initialDown[..4]);
        for (int i = 0; i < 500 && ((MemoryStream)down.Response.OutputStream).Length < 4 + hsLen; i++) Thread.Sleep(10);
        initialDown = ((MemoryStream)down.Response.OutputStream).ToArray();
        var hsResp = (Dictionary<string, object>)decode.Invoke(null, new object[] { TestWire.Unpack(connector, initialDown[4..(4 + hsLen)], 1) });
        var codec = new TestWire.SessionCodec(connector, (byte)Convert.ToInt32(hsResp["suite"]), clientSalt, (byte[])hsResp["server_salt"]);

        HttpContext.Current = null;
        var up = new HttpContext();
        up.Request.HttpMethod = "PUT";
        up.Request.ContentType = "application/octet-stream";
        up.Request.InputStream = new MemoryStream(TestWire.PackDuplexUplink(connector, token, 0,
            codec.Seal(2, 1, TestWire.BuildGenericOpen("echo", null)),
            codec.Seal(3, 1, Encoding.ASCII.GetBytes("explicit-ctx-duplex")),
            codec.Seal(5, 1, new byte[0], 0x02)));
        Require(handler.TryProcessRequest(up) && up.Response.StatusCode == 204, "explicit-context binary uplink failed");

        var closeCtx = new HttpContext();
        closeCtx.Request.HttpMethod = "POST";
        closeCtx.Request.ContentType = "application/octet-stream";
        closeCtx.Request.InputStream = new MemoryStream(TestWire.PackDuplexUplink(connector, token, ulong.MaxValue));
        HttpContext.Current = null;
        Require(handler.TryProcessRequest(closeCtx), "explicit-context close uplink failed");
        Require(downlink.Wait(3000) && downlink.Result, "explicit-context downlink task did not complete cleanly");

        Console.WriteLine("ok");
        return 0;
    }
}
`
	files := map[string]string{
		"GeneratedAshx.cs": generated.Content[lineEnd+1:],
		"Program.cs":       program,
		"Harness.csproj": `<Project Sdk="Microsoft.NET.Sdk">
<PropertyGroup><OutputType>Exe</OutputType><TargetFramework>net8.0</TargetFramework><ImplicitUsings>disable</ImplicitUsings><Nullable>disable</Nullable><EnableDefaultCompileItems>false</EnableDefaultCompileItems></PropertyGroup>
<ItemGroup><Compile Include="GeneratedAshx.cs" /><Compile Include="HttpAbstractions.cs" /><Compile Include="Program.cs" /><Compile Include="TestWire.cs" /></ItemGroup>
</Project>`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(tmpDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	seedDotNetHookRestoredObj(t, dotnetBin, "Microsoft.NET.Sdk", tmpDir)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if out, buildErr := exec.CommandContext(ctx, dotnetBin, "build", "--no-restore", "--nologo", filepath.Join(tmpDir, "Harness.csproj")).CombinedOutput(); buildErr != nil {
		t.Fatalf("build TryProcessAshxHarness failed: %v\n%s", buildErr, out)
	}
	muxPath := filepath.Join(tmpDir, "NoOneMuxEngine.dll")
	connPath := filepath.Join(tmpDir, "NoOneConnector.dll")
	if err := os.WriteFile(muxPath, artifacts.mux35, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(connPath, artifacts.conn35, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(ctx, dotnetBin, filepath.Join(tmpDir, "bin", "Debug", "net8.0", "Harness.dll"), muxPath, connPath).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("TryProcessAshxHarness failed: %v\n%s", err, out)
	}
}

func TestDotNetGeneratedCoreHostHookCachesRootServicesWhenCurrentContextNull(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping ASP.NET Core HostHook root services fallback test in -short mode")
	}
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet not installed")
	}
	generated, err := GenerateDotNetWithOptions(
		strings.Repeat("19", 32),
		"root-sp",
		strings.Repeat("01", 12),
		traffic.DefaultTrafficProfile(),
		&DotNetOptions{TargetVersion: DotNetTargetNet8},
	)
	if err != nil {
		t.Fatal(err)
	}
	tmpDir := t.TempDir()
	program := `using System;
using System.Collections.Generic;
using System.Linq;
using System.Net;
using System.Net.Http;
using System.Reflection;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Hosting;
using Microsoft.AspNetCore.Hosting.Server;
using Microsoft.AspNetCore.Hosting.Server.Features;
using Microsoft.AspNetCore.Http;
using Microsoft.AspNetCore.Routing;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Logging;
using NoOne.Management;

public static class Program
{
    static void Require(bool cond, string msg)
    {
        if (!cond) throw new InvalidOperationException(msg);
    }

    public static async Task<int> Main(string[] args)
    {
        var builder = WebApplication.CreateBuilder(args);
        builder.Logging.ClearProviders();
        builder.WebHost.UseUrls("http://127.0.0.1:0");
        var app = builder.Build();
        app.Use(next => next.UseNoOneManagement());
        app.MapGet("/app/ping", () => Results.Text("pong"));
        await app.StartAsync();
        try
        {
            string baseUrl = app.Services.GetRequiredService<IServer>().Features.Get<IServerAddressesFeature>().Addresses.Single();
            using (var client = new HttpClient())
            {
                string body = await client.GetStringAsync(baseUrl + "/app/ping");
                Require(body == "pong", "unexpected ping body: " + body);
            }

            // Now on a background thread with CurrentContext.Value == null and the HTTP request scope already disposed,
            // verify HostHook resolves cached root IServiceProvider and EndpointDataSource collection!
            await Task.Run(() =>
            {
                Type streamHost = typeof(NoOneManagementExtensions).GetNestedType("StreamHost", BindingFlags.NonPublic | BindingFlags.Public);
                FieldInfo currentCtxField = streamHost.GetField("CurrentContext", BindingFlags.NonPublic | BindingFlags.Public | BindingFlags.Static);
                object asyncLocal = currentCtxField.GetValue(null);
                object currentVal = asyncLocal.GetType().GetProperty("Value").GetValue(asyncLocal, null);
                Require(currentVal == null, "expected CurrentContext.Value to be null on background thread");

                Type hookType = streamHost.GetNestedType("HostHook", BindingFlags.NonPublic | BindingFlags.Public);
                object hook = Activator.CreateInstance(hookType);

                object[] ctxOut = new object[2];
                Require(hook.Equals(new object[] { "container_context", ctxOut }), "container_context should succeed via cached root services");
                Require(ctxOut[0] == null && ctxOut[1] is IServiceProvider, "container_context should return null HttpContext and non-null IServiceProvider");

                object[] epOut = new object[1];
                Require(hook.Equals(new object[] { "container_endpoint_sources", epOut }), "container_endpoint_sources should succeed via cached root services");
                var sources = epOut[0] as IEnumerable<EndpointDataSource>;
                Require(sources != null && sources.SelectMany(s => s.Endpoints).Any(e => e.DisplayName != null && e.DisplayName.Contains("/app/ping")),
                    "container_endpoint_sources did not expose /app/ping endpoint");
            });

            Console.WriteLine("ok");
            return 0;
        }
        finally
        {
            await app.StopAsync();
        }
    }
}
`
	files := map[string]string{
		"NoOneMiddleware.cs": generated.Content,
		"Program.cs":         program,
		"Harness.csproj": `<Project Sdk="Microsoft.NET.Sdk.Web">
<PropertyGroup><OutputType>Exe</OutputType><TargetFramework>net8.0</TargetFramework><ImplicitUsings>disable</ImplicitUsings><Nullable>disable</Nullable><EnableDefaultCompileItems>false</EnableDefaultCompileItems></PropertyGroup>
<ItemGroup><Compile Include="NoOneMiddleware.cs" /><Compile Include="Program.cs" /></ItemGroup>
</Project>`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(tmpDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	seedDotNetHookRestoredObj(t, dotnetBin, "Microsoft.NET.Sdk.Web", tmpDir)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if out, buildErr := exec.CommandContext(ctx, dotnetBin, "build", "--no-restore", "--nologo", filepath.Join(tmpDir, "Harness.csproj")).CombinedOutput(); buildErr != nil {
		t.Fatalf("build root-services harness failed: %v\n%s", buildErr, out)
	}
	out, err := exec.CommandContext(ctx, dotnetBin, filepath.Join(tmpDir, "bin", "Debug", "net8.0", "Harness.dll")).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("root-services harness failed: %v\n%s", err, out)
	}
}
