package traffic

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
)

func TestBuiltinProfilesRoundTripNNEP2Envelope(t *testing.T) {
	v, _, err := ntlv.BuildGoldenVectors()
	if err != nil {
		t.Fatalf("BuildGoldenVectors: %v", err)
	}
	// Use a valid 72+ byte NNEP/2.0 wire frame.
	sampleWire := make([]byte, envelope.MinFrameSize+32)
	for i := range sampleWire {
		sampleWire[i] = byte(i)
	}
	_ = v

	profiles := BuiltinTrafficProfiles()
	if len(profiles) != 6 {
		t.Fatalf("expected 6 builtin profiles, got %d", len(profiles))
	}

	now := time.Unix(1800000000, 0)
	for _, p := range profiles {
		if err := p.ValidateForStorage(); err != nil {
			t.Fatalf("builtin profile %s failed ValidateForStorage: %v", p.ID, err)
		}
		codec := HTTPFrameCodec{Profile: p}
		reqFrame, err := codec.EncodeRequest(sampleWire, now)
		if err != nil {
			t.Fatalf("profile %s EncodeRequest: %v", p.ID, err)
		}
		if reqFrame.Method == "" {
			t.Fatalf("profile %s produced empty method", p.ID)
		}

		// Simulate response round-trip through DecodeResponse
		respPayload, err := EncodePayload(sampleWire, p.Response.Encoding)
		if err != nil {
			t.Fatalf("profile %s EncodePayload: %v", p.ID, err)
		}
		respBody, respHeaders, respCookies := encodeResponsePreview(p.Response, respPayload, now)
		if p.Response.ContentType != "" {
			respHeaders.Set("Content-Type", p.Response.ContentType)
		}
		decoded, err := codec.DecodeResponse(FrameResponse{
			StatusCode: p.Response.StatusCode,
			Headers:    respHeaders,
			Body:       respBody,
			Cookies:    respCookies,
		})
		if err != nil {
			t.Fatalf("profile %s DecodeResponse: %v", p.ID, err)
		}
		if !bytes.Equal(decoded, sampleWire) {
			t.Fatalf("profile %s round-trip mismatch", p.ID)
		}

		preview, err := PreviewHTTPExchange(p, sampleWire, now)
		if err != nil {
			t.Fatalf("profile %s PreviewHTTPExchange: %v", p.ID, err)
		}
		if preview.ContractHash != p.Hash {
			t.Fatalf("profile %s preview hash mismatch", p.ID)
		}
	}
}

func TestValidateForStorageRejectsCredentials(t *testing.T) {
	p := DefaultTrafficProfile()
	p.Hash = ""
	p.Request.Headers = map[string]string{"Authorization": "Bearer secret"}
	if err := p.ValidateForStorage(); err == nil {
		t.Fatal("expected ValidateForStorage to reject Authorization header")
	}

	p2 := DefaultTrafficProfile()
	p2.Hash = ""
	p2.Request.Match = []MatchRule{{Location: "header", Name: "X-Custom", Op: "exact", Value: "{{secret.token}}"}}
	if err := p2.ValidateForStorage(); err == nil {
		t.Fatal("expected ValidateForStorage to reject {{secret}} match rule")
	}

	p3 := DefaultTrafficProfile()
	p3.Hash = ""
	p3.Request.Method = http.MethodGet
	p3.Request.Carrier = CarrierSpec{Type: CarrierRawBody}
	if err := p3.Validate(); err == nil {
		t.Fatal("expected Validate to reject GET with body carrier")
	}
}

func TestWebSocketTrafficProfileValidationAndPreview(t *testing.T) {
	profiles := BuiltinTrafficProfiles()
	wsBuiltin := profiles[len(profiles)-1]
	if wsBuiltin.ID != "nnep-ws-channel-v1" || wsBuiltin.EffectiveProtocol() != ProtocolWS {
		t.Fatalf("unexpected builtin ws profile: id=%q protocol=%q", wsBuiltin.ID, wsBuiltin.Protocol)
	}
	if err := wsBuiltin.ValidateForStorage(); err != nil {
		t.Fatalf("builtin ws profile failed ValidateForStorage: %v", err)
	}

	sampleWire := make([]byte, 80)
	preview, err := PreviewHTTPExchange(wsBuiltin, sampleWire, time.Unix(1800000000, 0))
	if err != nil {
		t.Fatalf("PreviewHTTPExchange(ws): %v", err)
	}
	if !bytes.Contains([]byte(preview.RequestText), []byte("Upgrade: websocket")) ||
		!bytes.Contains([]byte(preview.RequestText), []byte("X-Ws-Channel: live")) ||
		bytes.Contains([]byte(preview.RequestText), []byte("POST / HTTP/1.1")) ||
		!bytes.Contains([]byte(preview.ResponseText), []byte("101 Switching Protocols")) {
		t.Fatalf("unexpected ws preview output:\nREQ:\n%s\nRESP:\n%s", preview.RequestText, preview.ResponseText)
	}

	// Reject GET method for ws protocol.
	badMethod := wsBuiltin
	badMethod.Hash = ""
	badMethod.Request.Method = http.MethodGet
	badMethod.Request.Carrier = CarrierSpec{Type: CarrierHeader, FieldName: "X-Data"}
	badMethod.Request.Encoding = EncodingBase64URL
	if err := badMethod.Validate(); err == nil {
		t.Fatal("expected ws profile with GET method to fail validation")
	}

	// Reject HTTP form_field carrier for ws protocol.
	badCarrier := wsBuiltin
	badCarrier.Hash = ""
	badCarrier.Request.Carrier = CarrierSpec{Type: CarrierFormField, FieldName: "payload"}
	badCarrier.Request.Encoding = EncodingBase64URL
	if err := badCarrier.Validate(); err == nil {
		t.Fatal("expected ws profile with form_field carrier to fail validation")
	}

	// Reject content_type match rule for ws protocol.
	badMatch := wsBuiltin
	badMatch.Hash = ""
	badMatch.Request.Match = []MatchRule{{Location: "content_type", Op: "contains", Value: "json"}}
	if err := badMatch.Validate(); err == nil {
		t.Fatal("expected ws profile with content_type match rule to fail validation")
	}

	// Allow template carrier with base64url encoding for ws protocol.
	wsTemplate := TrafficProfile{
		Name:     "WS JSON Bootstrap",
		Protocol: ProtocolWS,
		Request: RequestSpec{
			Method:      http.MethodPost,
			ContentType: "application/json",
			Match:       []MatchRule{{Location: "header", Name: "X-WS-Channel", Op: "exact", Value: "live"}},
			Headers:     map[string]string{"X-WS-Channel": "live"},
			Carrier:     CarrierSpec{Type: CarrierTemplate, Template: `{"frame":"{{payload}}"}`},
			Encoding:    EncodingBase64URL,
		},
		Response: ResponseSpec{
			StatusCode:  http.StatusOK,
			ContentType: "application/json",
			Carrier:     CarrierSpec{Type: CarrierTemplate, Template: `{"ack":"{{payload}}"}`},
			Encoding:    EncodingBase64URL,
		},
	}
	if err := wsTemplate.ValidateForStorage(); err != nil {
		t.Fatalf("expected valid ws template profile, got %v", err)
	}
}

func TestTrafficProfileRejectsReservedNNEPHeadersAndUnifiesPlaceholderErrors(t *testing.T) {
	for _, headerName := range []string{"X-NNEP-Upgrade", "X-NNEP-Duplex", "X-NNEP-Channel", "x-nnep-test"} {
		reqProfile := DefaultTrafficProfile()
		reqProfile.Request.Headers = map[string]string{headerName: "value"}
		if err := reqProfile.Validate(); err == nil || !strings.Contains(err.Error(), "reserved by NNEP protocol") {
			t.Fatalf("request header %q: err=%v, want reserved by NNEP protocol", headerName, err)
		}
		respProfile := DefaultTrafficProfile()
		respProfile.Response.Headers = map[string]string{headerName: "value"}
		if err := respProfile.Validate(); err == nil || !strings.Contains(err.Error(), "reserved by NNEP protocol") {
			t.Fatalf("response header %q: err=%v, want reserved by NNEP protocol", headerName, err)
		}
	}

	cases := []struct {
		name     string
		text     string
		payload  bool
		sha      bool
		dynamic  bool
		contains string
	}{
		{name: "unclosed", text: "prefix {{payload", payload: true, contains: "unclosed placeholder {{"},
		{name: "disallowed_payload", text: "{{payload}}", payload: false, contains: "placeholder {{payload}}"},
		{name: "disallowed_sha", text: "{{body_sha256}}", sha: false, contains: "placeholder {{body_sha256}}"},
		{name: "disallowed_dynamic", text: "{{timestamp}}", dynamic: false, contains: "dynamic placeholder {{timestamp}}"},
		{name: "bad_rand_hex", text: "{{rand_hex:0}}", dynamic: true, contains: "invalid rand_hex length in placeholder {{rand_hex:0}}"},
		{name: "unsupported", text: "{{unknown}}", dynamic: true, contains: "unsupported placeholder {{unknown}}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validatePlaceholders(tc.text, tc.payload, tc.sha, tc.dynamic)
			if err == nil || !strings.Contains(err.Error(), tc.contains) {
				t.Fatalf("validatePlaceholders(%q) = %v, want substring %q", tc.text, err, tc.contains)
			}
		})
	}
}
