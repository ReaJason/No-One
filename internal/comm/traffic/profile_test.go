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
	if len(profiles) != 7 {
		t.Fatalf("expected 7 builtin profiles, got %d", len(profiles))
	}

	now := time.Unix(1800000000, 0)
	for _, p := range profiles {
		if err := p.Validate(); err != nil {
			t.Fatalf("builtin profile %s failed Validate: %v", p.ID, err)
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

func TestSOAPTrafficProfileCompatibility(t *testing.T) {
	profiles := BuiltinTrafficProfiles()
	var soapProfile TrafficProfile
	for _, profile := range profiles {
		if profile.ID == "nnep-soap-v1" {
			soapProfile = profile
			break
		}
	}
	if soapProfile.ID == "" {
		t.Fatal("nnep-soap-v1 not found")
	}
	if !IsSOAPCompatible(soapProfile) {
		t.Fatal("expected builtin SOAP profile to be compatible")
	}
	if IsSOAPCompatible(DefaultTrafficProfile()) {
		t.Fatal("expected raw profile to be incompatible")
	}
	sampleWire := make([]byte, envelope.MinFrameSize)
	preview, err := PreviewHTTPExchange(soapProfile, sampleWire, time.Unix(1800000000, 0))
	if err != nil {
		t.Fatalf("PreviewHTTPExchange(soap): %v", err)
	}
	for _, expected := range []string{
		"POST / HTTP/1.1",
		"Content-Type: text/xml; charset=utf-8",
		http.CanonicalHeaderKey("SOAPAction") + `: "http://tempuri.org/Execute"`,
		"<soap:Envelope",
		"<ExecuteResponse",
	} {
		if !strings.Contains(preview.RequestText+preview.ResponseText, expected) {
			t.Fatalf("SOAP preview missing %q:\nREQ:\n%s\nRESP:\n%s", expected, preview.RequestText, preview.ResponseText)
		}
	}
	if soapProfile.Response.FallbackStatus != http.StatusOK ||
		!strings.Contains(soapProfile.Response.FallbackContentType, "xml") ||
		!strings.Contains(soapProfile.Response.FallbackBody, "<ExecuteResult>ok</ExecuteResult>") {
		t.Fatalf("unexpected builtin SOAP fallback: status=%d type=%q body=%q", soapProfile.Response.FallbackStatus, soapProfile.Response.FallbackContentType, soapProfile.Response.FallbackBody)
	}

	testCases := []struct {
		name   string
		mutate func(*TrafficProfile)
		want   bool
	}{
		{
			name: "soap 1.2 namespace",
			mutate: func(profile *TrafficProfile) {
				profile.Request.Carrier.Template = strings.ReplaceAll(profile.Request.Carrier.Template, "http://schemas.xmlsoap.org/soap/envelope/", "http://www.w3.org/2003/05/soap-envelope")
				profile.Response.Carrier.Template = strings.ReplaceAll(profile.Response.Carrier.Template, "http://schemas.xmlsoap.org/soap/envelope/", "http://www.w3.org/2003/05/soap-envelope")
			},
			want: true,
		},
		{
			name: "application xml content type",
			mutate: func(profile *TrafficProfile) {
				profile.Request.ContentType = "application/xml; charset=utf-8"
			},
			want: true,
		},
		{
			name: "plus xml content type",
			mutate: func(profile *TrafficProfile) {
				profile.Request.ContentType = "application/vnd.example+xml"
			},
			want: true,
		},
		{
			name: "content type gate only",
			mutate: func(profile *TrafficProfile) {
				profile.Request.Match = []MatchRule{{Location: "content_type", Op: "contains", Value: "xml"}}
			},
			want: false,
		},
		{
			name: "query gate",
			mutate: func(profile *TrafficProfile) {
				profile.Request.Match = []MatchRule{{Location: "query", Name: "channel", Op: "exact", Value: "soap"}}
			},
			want: true,
		},
		{
			name: "body gate",
			mutate: func(profile *TrafficProfile) {
				profile.Request.Match = []MatchRule{{Location: "content_type", Op: "exact", Value: "text/xml"}}
			},
			want: false,
		},
		{
			name: "raw response carrier",
			mutate: func(profile *TrafficProfile) {
				profile.Response.Carrier = CarrierSpec{Type: CarrierRawBody}
			},
			want: false,
		},
		{
			name: "malformed envelope",
			mutate: func(profile *TrafficProfile) {
				profile.Request.Carrier.Template = `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body>{{payload}}</soap:Body>`
			},
			want: false,
		},
		{
			name: "wrong root",
			mutate: func(profile *TrafficProfile) {
				profile.Request.Carrier.Template = `<Envelope xmlns="http://example.com/soap"><Body>{{payload}}</Body></Envelope>`
			},
			want: false,
		},
		{
			name: "nested body",
			mutate: func(profile *TrafficProfile) {
				profile.Request.Carrier.Template = `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Header><soap:Body>{{payload}}</soap:Body></soap:Header></soap:Envelope>`
			},
			want: false,
		},
		{
			name: "missing body",
			mutate: func(profile *TrafficProfile) {
				profile.Request.Carrier.Template = `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Header>{{payload}}</soap:Header></soap:Envelope>`
			},
			want: false,
		},
		{
			name: "illegal xml entity",
			mutate: func(profile *TrafficProfile) {
				profile.Request.Carrier.Template = `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><x>&bogus;</x>{{payload}}</soap:Body></soap:Envelope>`
			},
			want: false,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			profile := soapProfile
			profile.Hash = ""
			testCase.mutate(&profile)
			if got := IsSOAPCompatible(profile); got != testCase.want {
				t.Fatalf("IsSOAPCompatible() = %v, want %v", got, testCase.want)
			}
		})
	}
}

func TestValidateAllowsCredentialHeadersAndRejectsInvalidCarrier(t *testing.T) {
	p := DefaultTrafficProfile()
	p.Hash = ""
	p.Request.Headers = map[string]string{"Authorization": "Bearer secret"}
	if err := p.Validate(); err != nil {
		t.Fatalf("expected Validate to allow Authorization header, got %v", err)
	}

	baseHash, err := p.ContractHash()
	if err != nil {
		t.Fatalf("base ContractHash: %v", err)
	}
	p.TLSFingerprint = "firefox"
	fpHash, err := p.ContractHash()
	if err != nil || fpHash != baseHash {
		t.Fatalf("TLSFingerprint changed ContractHash: got %s (err=%v), want %s", fpHash, err, baseHash)
	}
	p.TLSFingerprint = "custom"
	p.TLSJA3 = "771,4865-4866-4867-49195-49199,0-23-65281-10-11-16-13-51-45-43,29-23-24,0"
	ja3Hash, err := p.ContractHash()
	if err != nil || ja3Hash != baseHash {
		t.Fatalf("TLSJA3 changed ContractHash: got %s (err=%v), want %s", ja3Hash, err, baseHash)
	}
	p.TLSJA3 = "bad-ja3"
	if err := p.Validate(); err == nil {
		t.Fatal("expected invalid TLSJA3 to fail Validate")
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
	if err := wsBuiltin.Validate(); err != nil {
		t.Fatalf("builtin ws profile failed Validate: %v", err)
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
	if err := wsTemplate.Validate(); err != nil {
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

func TestProfilePasswordAndPSKDerivation(t *testing.T) {
	pw, err := GenerateProfilePassword()
	if err != nil {
		t.Fatalf("GenerateProfilePassword: %v", err)
	}
	if !strings.HasPrefix(pw, "noone-") || len(pw) != 30 {
		t.Fatalf("unexpected generated password format: %q", pw)
	}

	raw1, hex1, err := DerivePSKFromPassword("  my-shared-pass  ")
	if err != nil {
		t.Fatalf("DerivePSKFromPassword: %v", err)
	}
	raw2, hex2, err := DerivePSKFromPassword("my-shared-pass")
	if err != nil {
		t.Fatalf("DerivePSKFromPassword repeat: %v", err)
	}
	if len(raw1) != 32 || !bytes.Equal(raw1, raw2) || hex1 != hex2 {
		t.Fatalf("expected deterministic 32-byte PSK derivation: %q vs %q", hex1, hex2)
	}

	directHex := strings.Repeat("Ab", 32)
	directRaw, gotHex, err := DerivePSKFromPassword(directHex)
	if err != nil {
		t.Fatalf("DerivePSKFromPassword raw hex: %v", err)
	}
	if len(directRaw) != 32 || !strings.EqualFold(gotHex, directHex) || gotHex != strings.ToLower(gotHex) {
		t.Fatalf("expected lowercase raw 64-hex passthrough, got %q", gotHex)
	}

	for _, bad := range []string{"", "   ", "bad\npassword", "bad\x00key", "bad\x7fkey"} {
		if _, _, err := DerivePSKFromPassword(bad); err == nil {
			t.Errorf("expected DerivePSKFromPassword(%q) to fail", bad)
		}
	}

	base := DefaultTrafficProfile()
	hashBefore, err := base.ContractHash()
	if err != nil {
		t.Fatalf("ContractHash before: %v", err)
	}
	withA, err := base.WithCredentials("alpha-pass")
	if err != nil {
		t.Fatalf("WithCredentials(alpha): %v", err)
	}
	withB, err := base.WithCredentials("beta-pass")
	if err != nil {
		t.Fatalf("WithCredentials(beta): %v", err)
	}
	if withA.PSKHex == withB.PSKHex {
		t.Fatalf("expected different passwords to derive different PSKs")
	}
	hashA, err := withA.ContractHash()
	if err != nil {
		t.Fatalf("ContractHash A: %v", err)
	}
	hashB, err := withB.ContractHash()
	if err != nil {
		t.Fatalf("ContractHash B: %v", err)
	}
	if hashA != hashBefore || hashB != hashBefore {
		t.Fatalf("ContractHash must remain invariant across password changes: base=%s A=%s B=%s", hashBefore, hashA, hashB)
	}
	if err := withA.Validate(); err != nil {
		t.Fatalf("withA.Validate failed: %v", err)
	}
	resolvedRaw, resolvedHex, err := withA.ResolvePSK()
	if err != nil || len(resolvedRaw) != 32 || resolvedHex != withA.PSKHex {
		t.Fatalf("withA.ResolvePSK mismatch: hex=%q want=%q err=%v", resolvedHex, withA.PSKHex, err)
	}
	withHexOnly := base
	withHexOnly.Password = ""
	withHexOnly.PSKHex = strings.Repeat("12", 32)
	withHexCreds, err := withHexOnly.WithCredentials("")
	if err != nil || withHexCreds.Password != withHexOnly.PSKHex || withHexCreds.PSKHex != withHexOnly.PSKHex {
		t.Fatalf("WithCredentials hex-only mismatch: %+v err=%v", withHexCreds, err)
	}
}
