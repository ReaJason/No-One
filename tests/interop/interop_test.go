//go:build interop

package interop

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"noone/internal/nnep"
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

func TestGenerateFixture(t *testing.T) {
	fix, _, err := nnep.BuildDeterministicFixture()
	if err != nil {
		t.Fatalf("BuildDeterministicFixture: %v", err)
	}
	outDir := testdataDir()
	if err := os.MkdirAll(outDir, 0755); err != nil {
		t.Fatalf("mkdir testdata: %v", err)
	}
	outPath := filepath.Join(outDir, "fixture.json")
	if err := nnep.WriteJSONFile(outPath, fix); err != nil {
		t.Fatalf("write fixture.json: %v", err)
	}
	t.Logf("Generated cross-language fixture at %s (Magic=%s)", outPath, fix.MagicHex)
}

func strictInteropMode() bool {
	v := os.Getenv("NOONE_STRICT_INTEROP")
	return v == "1" || v == "true"
}

func verifyEndpointOutputFile(t *testing.T, path string) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		if strictInteropMode() {
			t.Fatalf("required interop output file %s not generated (NOONE_STRICT_INTEROP=1)", path)
		}
		t.Skipf("output file %s not generated yet", path)
		return
	}
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var out nnep.EndpointTestOutput
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}

	fix, keys, err := nnep.BuildDeterministicFixture()
	if err != nil {
		t.Fatalf("BuildDeterministicFixture: %v", err)
	}
	if !out.PassThroughRejected || !out.TamperRejected || !out.ReplayRejected {
		t.Fatalf("[%s] security boundary checks failed: %+v", out.RuntimeName, out)
	}

	// 1. Verify ping response
	pingRespWire, err := hex.DecodeString(out.PingRespWireHex)
	if err != nil {
		t.Fatalf("[%s] decode ping_resp_wire_hex: %v", out.RuntimeName, err)
	}
	_, pingKV, err := nnep.UnpackFrame(keys, true, pingRespWire, fix.TimestampUnix)
	if err != nil {
		t.Fatalf("[%s] Unpack ping response failed: %v", out.RuntimeName, err)
	}
	if string(pingKV["status"]) != "ok" || string(pingKV["pong"]) != "1" || len(pingKV["runtime"]) == 0 {
		t.Fatalf("[%s] unexpected ping payload: %v", out.RuntimeName, pingKV)
	}

	// 2. Verify echo response (binary round-trip)
	echoRespWire, err := hex.DecodeString(out.EchoRespWireHex)
	if err != nil {
		t.Fatalf("[%s] decode echo_resp_wire_hex: %v", out.RuntimeName, err)
	}
	_, echoKV, err := nnep.UnpackFrame(keys, true, echoRespWire, fix.TimestampUnix)
	if err != nil {
		t.Fatalf("[%s] Unpack echo response failed: %v", out.RuntimeName, err)
	}
	wantBin := []byte{0x00, 0x01, 0x02, 0x03, 0xfe, 0xff}
	if string(echoKV["status"]) != "ok" || !bytes.Equal(echoKV["data"], wantBin) {
		t.Fatalf("[%s] echo round-trip mismatch: %v", out.RuntimeName, echoKV)
	}

	// 3. Verify relay response
	relayRespWire, err := hex.DecodeString(out.RelayRespWireHex)
	if err != nil {
		t.Fatalf("[%s] decode relay_resp_wire_hex: %v", out.RuntimeName, err)
	}
	_, relayKV, err := nnep.UnpackFrame(keys, true, relayRespWire, fix.TimestampUnix)
	if err != nil {
		t.Fatalf("[%s] Unpack relay response failed: %v", out.RuntimeName, err)
	}
	wantFwd := fmt.Sprintf("%d", fix.RelayInnerLen)
	if string(relayKV["status"]) != "ok" || string(relayKV["forwarded_bytes"]) != wantFwd {
		t.Fatalf("[%s] relay response mismatch: got %q want %q", out.RuntimeName, string(relayKV["forwarded_bytes"]), wantFwd)
	}

	t.Logf("[%s] Verified ping + echo + relay (runtime=%s, avg=%d us/op)",
		out.RuntimeName, string(pingKV["runtime"]), out.AvgOpMicros)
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
