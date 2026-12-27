package cmdexec

import (
	"bytes"
	"testing"
)

func TestPTYOpenMetadataRoundTrip(t *testing.T) {
	raw, err := EncodePTYOpenMetadata(PTYOpenRequest{
		Cols:  120,
		Rows:  40,
		Shell: "/bin/bash",
		Cwd:   "/srv/app",
		Env: map[string]string{
			"Z_VAR": "2",
			"A_VAR": "1",
		},
		AllowPipeFallback: true,
	})
	if err != nil {
		t.Fatalf("EncodePTYOpenMetadata: %v", err)
	}
	decoded, err := DecodePTYOpenMetadata(raw)
	if err != nil {
		t.Fatalf("DecodePTYOpenMetadata: %v", err)
	}
	if decoded.Cols != 120 || decoded.Rows != 40 || decoded.Shell != "/bin/bash" ||
		decoded.Cwd != "/srv/app" || decoded.Term != DefaultPTYTerm || !decoded.AllowPipeFallback ||
		decoded.Env["A_VAR"] != "1" || decoded.Env["Z_VAR"] != "2" {
		t.Fatalf("decoded metadata mismatch: %+v", decoded)
	}

	defRaw, err := EncodePTYOpenMetadata(PTYOpenRequest{})
	if err != nil {
		t.Fatalf("EncodePTYOpenMetadata(default): %v", err)
	}
	defDecoded, err := DecodePTYOpenMetadata(defRaw)
	if err != nil {
		t.Fatalf("DecodePTYOpenMetadata(default): %v", err)
	}
	if defDecoded.Cols != DefaultPTYCols || defDecoded.Rows != DefaultPTYRows || defDecoded.Term != DefaultPTYTerm || defDecoded.AllowPipeFallback {
		t.Fatalf("default metadata mismatch: %+v", defDecoded)
	}

	if _, err := EncodePTYOpenMetadata(PTYOpenRequest{Env: map[string]string{"BAD=KEY": "1"}}); err == nil {
		t.Fatal("expected error for invalid env key")
	}
}

func TestPTYSubframesAndSignals(t *testing.T) {
	inFrame := EncodePTYInputFrame([]byte("ls -la\n"))
	upIn, err := DecodePTYUpstreamFrame(inFrame)
	if err != nil || upIn.SubType != PtySubInput || !bytes.Equal(upIn.Input, []byte("ls -la\n")) {
		t.Fatalf("DecodePTYUpstreamFrame(input) = (%+v, %v)", upIn, err)
	}

	resizeFrame, err := EncodePTYResizeFrame(132, 50)
	if err != nil {
		t.Fatalf("EncodePTYResizeFrame: %v", err)
	}
	upResize, err := DecodePTYUpstreamFrame(resizeFrame)
	if err != nil || upResize.SubType != PtySubResize || upResize.Cols != 132 || upResize.Rows != 50 {
		t.Fatalf("DecodePTYUpstreamFrame(resize) = (%+v, %v)", upResize, err)
	}

	sig, err := NormalizePTYSignal(0, "SIGINT")
	if err != nil || sig != PtySignalINT {
		t.Fatalf("NormalizePTYSignal(SIGINT) = (%d, %v)", sig, err)
	}
	upSig, err := DecodePTYUpstreamFrame(EncodePTYSignalFrame(sig))
	if err != nil || upSig.SubType != PtySubSignal || upSig.Signal != PtySignalINT {
		t.Fatalf("DecodePTYUpstreamFrame(signal) = (%+v, %v)", upSig, err)
	}

	readyFrame, err := EncodePTYReadyFrame(PTYReadyInfo{PTYMode: "pty", PID: 4321, Shell: "/bin/sh", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("EncodePTYReadyFrame: %v", err)
	}
	downReady, err := DecodePTYDownstreamFrame(readyFrame)
	if err != nil || downReady.Ready == nil || downReady.Ready.PID != 4321 || downReady.Ready.PTYMode != "pty" {
		t.Fatalf("DecodePTYDownstreamFrame(ready) = (%+v, %v)", downReady, err)
	}

	downOut, err := DecodePTYDownstreamFrame(EncodePTYOutputFrame([]byte("uid=0(root)\n")))
	if err != nil || string(downOut.Output) != "uid=0(root)\n" {
		t.Fatalf("DecodePTYDownstreamFrame(output) = (%+v, %v)", downOut, err)
	}

	downExit, err := DecodePTYDownstreamFrame(EncodePTYExitFrame(-1, "terminated"))
	if err != nil || downExit.Exit == nil || downExit.Exit.ExitCode != -1 || downExit.Exit.Message != "terminated" {
		t.Fatalf("DecodePTYDownstreamFrame(exit) = (%+v, %v)", downExit, err)
	}
}
