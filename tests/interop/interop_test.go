//go:build interop

package interop

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
)

func repoRoot() string {
	abs, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		return filepath.Join("..", "..")
	}
	return abs
}

func interopWorkDir() string {
	if dir := os.Getenv("NOONE_INTEROP_WORK_DIR"); dir != "" {
		return dir
	}
	return filepath.Join(repoRoot(), ".interop-work")
}

func testdataDir() string {
	return filepath.Join(interopWorkDir(), "testdata")
}

func goldenVectors(t *testing.T) (ntlv.GoldenVectors, envelope.DerivedKeys) {
	t.Helper()
	vectors, keys, err := ntlv.BuildGoldenVectors()
	if err != nil {
		t.Fatalf("BuildGoldenVectors: %v", err)
	}
	return vectors, keys
}

func TestGenerateFixture(t *testing.T) {
	if err := os.MkdirAll(testdataDir(), 0o755); err != nil {
		t.Fatalf("mkdir testdata: %v", err)
	}
	if err := ntlv.WriteGoldenVectorsJSON(filepath.Join(testdataDir(), "vectors.json")); err != nil {
		t.Fatalf("write vectors.json: %v", err)
	}
	if err := generateJavaStreamFixture(t); err != nil {
		t.Fatalf("write Java stream fixture: %v", err)
	}
}

func strictInteropMode() bool {
	value := os.Getenv("NOONE_STRICT_INTEROP")
	return value == "1" || value == "true"
}

type endpointTestOutput struct {
	RuntimeName             string `json:"runtime_name"`
	ProtocolVersion         int    `json:"protocol_version"`
	PassThroughRejected     bool   `json:"pass_through_rejected"`
	TamperRejected          bool   `json:"tamper_rejected"`
	ReplayRejected          bool   `json:"replay_rejected"`
	HandshakeVerified       bool   `json:"handshake_verified"`
	NTLVVectorsVerified     int    `json:"ntlv_vectors_verified"`
	NegativeVectorsVerified int    `json:"negative_vectors_verified"`
	NestedNTLV              bool   `json:"nested_ntlv"`
	HandshakeDeterministic  bool   `json:"handshake_deterministic"`
	HandshakeRespWireHex    string `json:"handshake_resp_wire_hex"`
	EchoRespWireHex         string `json:"echo_resp_wire_hex"`
	NTLVAllTagsHex          string `json:"ntlv_all_tags_hex"`
	NTLVIntBoundariesHex    string `json:"ntlv_int_boundaries_hex"`
	AvgOpMicros             int64  `json:"avg_op_micros"`
}

func unpackResponseBytes(t *testing.T, label string, keys envelope.DerivedKeys, now uint32, wire []byte) (envelope.Header, map[string]any) {
	t.Helper()
	header, plain, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: now})
	if errors.Is(err, envelope.ErrTimestampSkew) && len(wire) >= envelope.HeaderSize {
		responseNow := binary.BigEndian.Uint32(wire[24:28])
		header, plain, err = envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: responseNow})
	}
	if err != nil {
		t.Fatalf("[%s] UnpackFrame response: %v", label, err)
	}
	if (header.Flags&envelope.FlagGzip) != 0 && (header.Flags&envelope.FlagBootstrap) == 0 && len(plain) > 0 {
		plain, err = envelope.DecompressGzipLimited(plain, envelope.MaxFramePayloadBytes)
		if err != nil {
			t.Fatalf("[%s] DecompressGzipLimited response: %v", label, err)
		}
	}
	response, err := ntlv.DecodeMap(plain)
	if err != nil {
		t.Fatalf("[%s] decode response NTLV: %v", label, err)
	}
	return header, response
}

func unpackResponse(t *testing.T, runtime string, keys envelope.DerivedKeys, now uint32, wireHex string) (envelope.Header, map[string]any) {
	t.Helper()
	wire, err := hex.DecodeString(wireHex)
	if err != nil {
		t.Fatalf("[%s] decode response hex: %v", runtime, err)
	}
	return unpackResponseBytes(t, runtime, keys, now, wire)
}

func verifyEndpointOutputFile(t *testing.T, path string) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		if strictInteropMode() {
			t.Fatalf("required interop output file %s not generated (NOONE_STRICT_INTEROP=1)", path)
		}
		t.Skipf("output file %s not generated yet", path)
	}
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var output endpointTestOutput
	if err := json.Unmarshal(raw, &output); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	vectors, keys := goldenVectors(t)
	if output.RuntimeName == "" {
		t.Fatal("runtime_name is empty")
	}
	if output.ProtocolVersion == envelope.ProtocolVer {
		if !output.HandshakeVerified || output.NTLVVectorsVerified != 4 || output.NegativeVectorsVerified != 5 {
			t.Fatalf("[%s] golden vector checks failed: %+v", output.RuntimeName, output)
		}
	}
	if !output.PassThroughRejected || !output.TamperRejected || !output.ReplayRejected {
		t.Fatalf("[%s] security boundary checks failed: %+v", output.RuntimeName, output)
	}
	if output.NTLVAllTagsHex != "" && output.NTLVAllTagsHex != vectors.NTLV.AllTagsHex {
		t.Fatalf("[%s] all-tag NTLV mismatch", output.RuntimeName)
	}
	if output.NTLVIntBoundariesHex != "" && output.NTLVIntBoundariesHex != vectors.NTLV.IntBoundariesHex {
		t.Fatalf("[%s] integer boundary NTLV mismatch", output.RuntimeName)
	}
	if output.HandshakeDeterministic == false && output.ProtocolVersion == 0 && output.NestedNTLV == false && output.NTLVAllTagsHex == "" {
		t.Logf("[%s] frame responses verified; runtime-specific NTLV summary is absent", output.RuntimeName)
	}

	hsHeader, handshake := unpackResponse(t, output.RuntimeName, keys, vectors.Frames.TimestampUnix, output.HandshakeRespWireHex)
	if hsHeader.Mode != envelope.ModeHandshake || hsHeader.TraceID != traceID(t, vectors.Frames.TraceIDHex) {
		t.Fatalf("[%s] handshake response header mismatch: %+v", output.RuntimeName, hsHeader)
	}
	if status, _ := ntlv.GetString(handshake, "status"); status != "ok" {
		t.Fatalf("[%s] handshake failed: %v", output.RuntimeName, handshake)
	}
	runtimeInfo, ok := ntlv.GetMap(handshake, "runtime")
	if !ok || len(runtimeInfo) == 0 {
		t.Fatalf("[%s] handshake runtime missing: %v", output.RuntimeName, handshake)
	}

	echoHeader, echo := unpackResponse(t, output.RuntimeName, keys, vectors.Frames.TimestampUnix, output.EchoRespWireHex)
	if echoHeader.Mode != envelope.ModeUnaryRPC || echoHeader.TraceID != traceID(t, vectors.Frames.TraceIDHex) {
		t.Fatalf("[%s] echo response header mismatch: %+v", output.RuntimeName, echoHeader)
	}
	text, _ := ntlv.GetString(echo, "text")
	data, _ := ntlv.GetBytes(echo, "data")
	if text != "NoOne NNEP/4.0" || !bytes.Equal(data, []byte{0, 1, 2, 0xfe, 0xff}) {
		t.Fatalf("[%s] echo response mismatch: %v", output.RuntimeName, echo)
	}
	meta, ok := ntlv.GetMap(echo, "meta")
	if !ok {
		t.Fatalf("[%s] nested echo response missing: %v", output.RuntimeName, echo)
	}
	items, ok := meta["items"].([]any)
	if !ok || len(items) != 3 || items[0] != int32(1) || items[1] != int64(9007199254740991) || items[2] != true {
		t.Fatalf("[%s] nested echo values mismatch: %#v", output.RuntimeName, meta)
	}
	t.Logf("[%s] verified NNEP/4.0 handshake, nested echo and negative checks (avg=%d us/op)", output.RuntimeName, output.AvgOpMicros)
}

func traceID(t *testing.T, value string) [envelope.TraceIDSize]byte {
	t.Helper()
	raw, err := hex.DecodeString(value)
	if err != nil || len(raw) != envelope.TraceIDSize {
		t.Fatalf("invalid trace ID vector: %v", err)
	}
	var id [envelope.TraceIDSize]byte
	copy(id[:], raw)
	return id
}

func generateJavaStreamFixture(t *testing.T) error {
	t.Helper()
	vectors, keys := goldenVectors(t)
	clientSalt, err := hex.DecodeString(vectors.Frames.ClientSaltHex)
	if err != nil {
		return err
	}
	hsPlain, err := ntlv.EncodeMap(map[string]any{
		"op":          "session_open",
		"suites":      []byte{byte(envelope.SuiteAES128CTRHMACSHA256)},
		"client_salt": clientSalt,
	})
	if err != nil {
		return err
	}
	nonce, err := envelope.MakeStatelessNonce(vectors.Frames.TimestampUnix)
	if err != nil {
		return err
	}
	traceID, err := envelope.NewTraceID()
	if err != nil {
		return err
	}
	sessionOpen, err := envelope.PackFrame(keys, envelope.Header{
		Mode:        envelope.ModeHandshake,
		CipherSuite: envelope.SuiteAES128CTRHMACSHA256,
		EndpointID:  envelope.MakeEndpointID(keys.SiteBaseID, [envelope.WorkerSubIDSize]byte{}),
		Nonce:       nonce,
		TraceID:     traceID,
	}, hsPlain)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(testdataDir(), "java_stream_frames.hex"), []byte(hex.EncodeToString(sessionOpen)+"\n"), 0o644)
}

func TestVerifyJava8Interop(t *testing.T) {
	verifyEndpointOutputFile(t, filepath.Join(testdataDir(), "out_java8.json"))
}

func TestVerifyJava27Interop(t *testing.T) {
	verifyEndpointOutputFile(t, filepath.Join(testdataDir(), "out_java27.json"))
}

func TestVerifyPHPInterop(t *testing.T) {
	verifyEndpointOutputFile(t, filepath.Join(testdataDir(), "out_php.json"))
}

func TestVerifyNodeInterop(t *testing.T) {
	verifyEndpointOutputFile(t, filepath.Join(testdataDir(), "out_node.json"))
}

func TestVerifyDotNetInterop(t *testing.T) {
	verifyEndpointOutputFile(t, filepath.Join(testdataDir(), "out_dotnet.json"))
}

func TestVerifyMonoInterop(t *testing.T) {
	verifyEndpointOutputFile(t, filepath.Join(testdataDir(), "out_mono.json"))
}

func TestVerifyASPInterop(t *testing.T) {
	verifyEndpointOutputFile(t, filepath.Join(testdataDir(), "out_asp.json"))
}
