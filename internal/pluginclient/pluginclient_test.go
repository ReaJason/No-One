package pluginclient_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"noone/internal/comm/session"
	"noone/internal/pluginclient"
)

type alphaTag struct{}
type betaTag struct{}

type alphaError = pluginclient.CodedError[alphaTag]
type betaError = pluginclient.CodedError[betaTag]

type recordingSession struct {
	session.EndpointSession
	gotCtx  context.Context
	gotReq  session.PluginExecRequest
	resp    *session.PluginExecResponse
	respErr error
}

func (s *recordingSession) InvokePlugin(ctx context.Context, req session.PluginExecRequest) (*session.PluginExecResponse, error) {
	s.gotCtx = ctx
	s.gotReq = req
	return s.resp, s.respErr
}

func gzipBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		t.Fatalf("gzip.NewWriterLevel: %v", err)
	}
	if _, err := gw.Write(raw); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func TestCodedErrorDistinctTypesAndSerialization(t *testing.T) {
	var err error = &alphaError{Code: " invalid_input ", Message: "bad value"}

	if got := err.Error(); got != " invalid_input : bad value" {
		t.Fatalf("Error() = %q, want %q", got, " invalid_input : bad value")
	}

	ae, ok := errors.AsType[*alphaError](err)
	if !ok || ae == nil {
		t.Fatalf("expected errors.AsType[*alphaError] to match %T", err)
	}
	if got := ae.ErrorCode(); got != "invalid_input" {
		t.Fatalf("ErrorCode() = %q, want %q", got, "invalid_input")
	}
	if _, ok := errors.AsType[*betaError](err); ok {
		t.Fatal("expected errors.AsType[*betaError] not to match *alphaError")
	}

	wrapped := fmt.Errorf("wrapped: %w", err)
	if _, ok := errors.AsType[*alphaError](wrapped); !ok {
		t.Fatal("expected wrapped *alphaError to match")
	}
	if _, ok := errors.AsType[*betaError](wrapped); ok {
		t.Fatal("expected wrapped *alphaError not to match *betaError")
	}

	var nilErr *alphaError
	if nilErr.Error() != "" || nilErr.ErrorCode() != "" {
		t.Fatalf("nil receiver Error/ErrorCode should be empty, got %q / %q", nilErr.Error(), nilErr.ErrorCode())
	}

	codeOnly := &betaError{Code: "timeout"}
	if codeOnly.Error() != "timeout" {
		t.Fatalf("code-only Error() = %q, want %q", codeOnly.Error(), "timeout")
	}

	raw, marshalErr := json.Marshal(&alphaError{Code: "decode_failed", Message: "broken"})
	if marshalErr != nil {
		t.Fatalf("json.Marshal: %v", marshalErr)
	}
	var decoded map[string]string
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if decoded["error_code"] != "decode_failed" || decoded["error_message"] != "broken" {
		t.Fatalf("unexpected JSON payload: %s", string(raw))
	}
}

func TestInvokerBuildsRequestAndHandlesOptions(t *testing.T) {
	payload := []byte("plugin-bytecode-payload")
	rec := &recordingSession{
		resp: &session.PluginExecResponse{OK: true, Data: map[string]any{"ok": "1"}},
	}

	inv := pluginclient.NewInvoker(rec, "test.plugin", "1.2.3", payload, "Main")
	wantSHA := session.ComputePluginSHA256(payload)
	if !bytes.Equal(inv.SHA256, wantSHA) {
		t.Fatalf("SHA256 mismatch: got %x, want %x", inv.SHA256, wantSHA)
	}

	// Nil context should default to context.Background() and options should propagate.
	var nilCtx context.Context
	resp, err := inv.Invoke(nilCtx, map[string]any{"a": "probe"}, 12000, pluginclient.InvokeOptions{
		Internal: true,
		Cache:    new(false),
	})
	if err != nil {
		t.Fatalf("Invoke returned error: %v", err)
	}
	if !resp.OK {
		t.Fatal("expected OK response")
	}
	if rec.gotCtx == nil {
		t.Fatal("expected nil context to default to non-nil context")
	}
	if rec.gotReq.PluginID != "test.plugin" || rec.gotReq.PluginVer != "1.2.3" || rec.gotReq.Entry != "Main" {
		t.Fatalf("unexpected plugin metadata: %+v", rec.gotReq)
	}
	if !bytes.Equal(rec.gotReq.Payload, payload) || !bytes.Equal(rec.gotReq.SHA256, wantSHA) {
		t.Fatal("payload or sha256 did not propagate")
	}
	if !rec.gotReq.Internal || rec.gotReq.Cache == nil || *rec.gotReq.Cache {
		t.Fatalf("expected Internal=true and Cache=false, got Internal=%v Cache=%v", rec.gotReq.Internal, rec.gotReq.Cache)
	}
	if rec.gotReq.TimeoutMS != 12000 {
		t.Fatalf("TimeoutMS = %d, want 12000", rec.gotReq.TimeoutMS)
	}

	// Non-OK response through InvokeCoded should yield a tagged *CodedError.
	rec.resp = &session.PluginExecResponse{
		OK:           false,
		ErrorCode:    "exec_failed",
		ErrorMessage: "boom",
	}
	_, err = pluginclient.InvokeCoded[alphaTag](t.Context(), inv, map[string]any{"a": "run"}, 5000)
	ae, ok := errors.AsType[*alphaError](err)
	if !ok || ae.Code != "exec_failed" || ae.Message != "boom" {
		t.Fatalf("got err=%v, want *alphaError{exec_failed, boom}", err)
	}
	if _, ok := errors.AsType[*betaError](err); ok {
		t.Fatal("expected *betaError not to match *alphaError")
	}
}

func TestUnpackEnvelopeAndGzipBoundaries(t *testing.T) {
	// Uncompressed byte and string payloads with d vs data preference.
	got, err := pluginclient.UnpackEnvelope(map[string]any{
		"ok":   "1",
		"d":    []byte("from-d"),
		"data": "from-data",
	}, pluginclient.UnpackOptions{})
	if err != nil || string(got) != "from-d" {
		t.Fatalf("default preference got (%q, %v), want (from-d, nil)", got, err)
	}

	got, err = pluginclient.UnpackEnvelope(map[string]any{
		"ok":   "1",
		"z":    "0",
		"d":    []byte("from-d"),
		"data": "from-data",
	}, pluginclient.UnpackOptions{PreferDataField: true})
	if err != nil || string(got) != "from-data" {
		t.Fatalf("PreferDataField got (%q, %v), want (from-data, nil)", got, err)
	}

	// Exact limit boundary succeeds; limit+1 fails with payload_too_large.
	const limit = 4096
	exactPayload := bytes.Repeat([]byte{'x'}, limit)
	got, err = pluginclient.UnpackEnvelope(map[string]any{
		"ok": "1",
		"z":  "g",
		"d":  gzipBytes(t, exactPayload),
	}, pluginclient.UnpackOptions{MaxDecompressedBytes: limit})
	if err != nil || !bytes.Equal(got, exactPayload) {
		t.Fatalf("exact boundary unpack failed: len=%d err=%v", len(got), err)
	}

	oversizedPayload := bytes.Repeat([]byte{'y'}, limit+1)
	_, err = pluginclient.UnpackEnvelopeCoded[alphaTag](map[string]any{
		"ok": "1",
		"z":  "g",
		"d":  gzipBytes(t, oversizedPayload),
	}, pluginclient.UnpackOptions{MaxDecompressedBytes: limit})
	ae, ok := errors.AsType[*alphaError](err)
	if !ok || ae.Code != "payload_too_large" {
		t.Fatalf("oversized unpack got %v, want *alphaError{payload_too_large}", err)
	}

	// Non-OK envelope preserves rollback_guide and default error code.
	_, err = pluginclient.UnpackEnvelope(map[string]any{
		"ok":             "0",
		"error":          "fallback error text",
		"rollback_guide": "restore web.config",
	}, pluginclient.UnpackOptions{DefaultErrorCode: "container_error"})
	ee, ok := errors.AsType[*pluginclient.EnvelopeError](err)
	if !ok || ee.Code != "container_error" || ee.Message != "fallback error text" || ee.RollbackGuide != "restore web.config" {
		t.Fatalf("unexpected envelope error: %+v", err)
	}

	// Invalid gzip stream, unsupported compression flag, and invalid payload type.
	for _, tc := range []struct {
		name string
		data map[string]any
	}{
		{"invalid_gzip", map[string]any{"ok": "1", "z": "g", "d": []byte("not-gzip")}},
		{"unsupported_z", map[string]any{"ok": "1", "z": "br", "d": []byte("abc")}},
		{"invalid_field_type", map[string]any{"ok": "1", "d": 12345}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := pluginclient.UnpackEnvelopeCoded[betaTag](tc.data, pluginclient.UnpackOptions{})
			be, ok := errors.AsType[*betaError](err)
			if !ok || be.Code != "decode_failed" {
				t.Fatalf("got %v, want *betaError{decode_failed}", err)
			}
		})
	}
}

func TestStripHexWhitespace(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"deadbeef", "deadbeef"},
		{" de ad\tbe\nef\r01\f02\v03 ", "deadbeef010203"},
		{" \t\n\r\f\v ", ""},
	}
	for _, tc := range cases {
		if got := pluginclient.StripHexWhitespace(tc.in); got != tc.want {
			t.Errorf("StripHexWhitespace(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
