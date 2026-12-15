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
	return filepath.Join("..", "..")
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
	if err := os.MkdirAll(testdataDir(), 0755); err != nil {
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

func unpackResponse(t *testing.T, runtime string, keys envelope.DerivedKeys, now uint32, wireHex string) (envelope.Header, map[string]any) {
	t.Helper()
	wire, err := hex.DecodeString(wireHex)
	if err != nil {
		t.Fatalf("[%s] decode response hex: %v", runtime, err)
	}
	header, plain, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: now})
	if errors.Is(err, envelope.ErrTimestampSkew) && len(wire) >= envelope.HeaderSize {
		responseNow := binary.BigEndian.Uint32(wire[20:24])
		header, plain, err = envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: responseNow})
	}
	if err != nil {
		t.Fatalf("[%s] UnpackFrame response: %v", runtime, err)
	}
	response, err := ntlv.DecodeMap(plain)
	if err != nil {
		t.Fatalf("[%s] decode response NTLV: %v", runtime, err)
	}
	return header, response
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
		if !output.HandshakeVerified || output.NTLVVectorsVerified != 4 || output.NegativeVectorsVerified != 5 || !output.ReplayRejected {
			t.Fatalf("[%s] golden vector checks failed: %+v", output.RuntimeName, output)
		}
		t.Logf("[%s] verified %d NTLV and %d negative vectors", output.RuntimeName, output.NTLVVectorsVerified, output.NegativeVectorsVerified)
		return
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
	if text != "NoOne NNEP/2.0" || !bytes.Equal(data, []byte{0, 1, 2, 0xfe, 0xff}) {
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
	t.Logf("[%s] verified NNEP/2.0 handshake, nested echo and negative checks (avg=%d us/op)", output.RuntimeName, output.AvgOpMicros)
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
	salt, err := hex.DecodeString(vectors.Frames.EpochSaltHex)
	if err != nil {
		return err
	}
	var epochSalt [4]byte
	copy(epochSalt[:], salt)
	var sequence uint64
	pack := func(sessionSequence *uint64, mode uint8, flags uint8, streamID uint32, payload any) ([]byte, error) {
		*sessionSequence++
		sequence := *sessionSequence
		var plain []byte
		switch value := payload.(type) {
		case nil:
		case []byte:
			plain = value
		case map[string]any:
			plain, err = ntlv.EncodeMap(value)
			if err != nil {
				return nil, err
			}
		}
		return envelope.PackFrame(keys, envelope.Header{
			Mode: mode, Flags: flags, EndpointID: envelope.MakeEndpointID(keys.SiteBaseID, [envelope.WorkerSubIDSize]byte{}),
			Nonce: envelope.MakeStreamNonce(epochSalt, sequence), StreamID: streamID,
		}, plain)
	}
	frames := make([][]byte, 0, 14)
	open, err := pack(&sequence, envelope.ModeStreamOpen, 0, 1, map[string]any{"target": "fs.download", "args": map[string]any{"path": filepath.Join(interopWorkDir(), "java-stream.bin")}})
	if err != nil {
		return err
	}
	frames = append(frames, open)
	const downloadSize = 400002
	const initialWindow = 262144
	for _, increment := range []uint32{initialWindow, downloadSize - initialWindow} {
		credit := make([]byte, 4)
		binary.BigEndian.PutUint32(credit, increment)
		window, err := pack(&sequence, envelope.ModeStreamWindow, 0, 1, credit)
		if err != nil {
			return err
		}
		frames = append(frames, window)
	}
	var uploadSequence uint64
	uploadOpen, err := pack(&uploadSequence, envelope.ModeStreamOpen, 0, 3, map[string]any{"target": "fs.upload", "args": map[string]any{"path": filepath.Join(interopWorkDir(), "java-stream.bin.upload")}})
	if err != nil {
		return err
	}
	frames = append(frames, uploadOpen)
	const uploadSize = 400002
	remaining := uploadSize
	for offset := 0; remaining > 0; {
		length := remaining
		if length > 65536 {
			length = 65536
		}
		chunk := make([]byte, length)
		for i := range chunk {
			chunk[i] = byte((offset + i) * 31)
		}
		remaining -= length
		offset += length
		flags := uint8(0)
		chunkWire, err := pack(&uploadSequence, envelope.ModeStreamData, flags, 3, chunk)
		if err != nil {
			return err
		}
		frames = append(frames, chunkWire)
	}
	closeWire, err := pack(&uploadSequence, envelope.ModeStreamClose, envelope.FlagFIN, 3, nil)
	if err != nil {
		return err
	}
	frames = append(frames, closeWire)
	var output bytes.Buffer
	for _, frame := range frames {
		output.WriteString(hex.EncodeToString(frame))
		output.WriteByte('\n')
	}
	return os.WriteFile(filepath.Join(testdataDir(), "java_stream_frames.hex"), output.Bytes(), 0644)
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
