package traffic

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	// Use a valid NNEP/3.0 wire frame.
	sampleWire := make([]byte, envelope.MinFrameSize+32)
	for i := range sampleWire {
		sampleWire[i] = byte(i)
	}
	_ = v

	profiles := BuiltinTrafficProfiles()
	if len(profiles) != 9 {
		t.Fatalf("expected 9 builtin profiles, got %d", len(profiles))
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

func TestDubboTrafficProfileValidationAndRequestHeaderExpansion(t *testing.T) {
	profile := DefaultTrafficProfile()
	profile.Hash = ""
	profile.Protocol = ProtocolDubbo
	profile.Request.Headers = map[string]string{
		"X-Profile": "profile-{{body_sha256}}",
		"X-Shared":  "profile-wins",
	}
	profile.Request.Match = []MatchRule{
		{Location: "header", Name: "X-Matched", Op: "exact", Value: "matched"},
		{Location: "header", Name: "X-Profile", Op: "exists"},
	}
	profile.Request.Random = &RandomTrafficSpec{
		Enabled:     true,
		Headers:     2,
		NameLength:  6,
		ValueLength: 10,
		Alphabet:    "abcdef0123456789",
	}
	if err := profile.Validate(); err != nil {
		t.Fatalf("Dubbo traffic profile validation: %v", err)
	}
	if got := profile.EffectiveProtocol(); got != ProtocolDubbo {
		t.Fatalf("EffectiveProtocol() = %q, want %q", got, ProtocolDubbo)
	}

	wire := []byte("dubbo-nnep-wire")
	now := time.Unix(1800000000, 0).UTC()
	headers, err := profile.DubboRequestHeaders(wire, now, map[string]string{
		"x-site":   "site-{{body_sha256}}",
		"x-shared": "site-loses",
		"x-time":   "{{timestamp}}",
	})
	if err != nil {
		t.Fatalf("DubboRequestHeaders: %v", err)
	}
	bodySum := sha256.Sum256(wire)
	bodyHash := hex.EncodeToString(bodySum[:])
	if headers["X-Profile"] != "profile-"+bodyHash {
		t.Fatalf("X-Profile = %q, want body hash", headers["X-Profile"])
	}
	if headers["X-Site"] != "site-"+bodyHash {
		t.Fatalf("X-Site = %q, want body hash", headers["X-Site"])
	}
	if headers["X-Shared"] != "profile-wins" {
		t.Fatalf("X-Shared = %q, want profile value", headers["X-Shared"])
	}
	if headers["X-Matched"] != "matched" {
		t.Fatalf("X-Matched = %q", headers["X-Matched"])
	}
	if headers["X-Time"] != "1800000000" {
		t.Fatalf("X-Time = %q", headers["X-Time"])
	}
	known := map[string]struct{}{
		"X-Profile": {},
		"X-Shared":  {},
		"X-Matched": {},
		"X-Site":    {},
		"X-Time":    {},
	}
	randomHeaders := 0
	for name := range headers {
		if _, ok := known[name]; !ok {
			randomHeaders++
		}
	}
	if randomHeaders != 2 {
		t.Fatalf("random Dubbo headers = %d, want 2; headers=%#v", randomHeaders, headers)
	}

	conflicting := profile
	conflicting.Request.Match = []MatchRule{
		{Location: "header", Name: "X-Profile", Op: "exact", Value: "ignored"},
	}
	if err := conflicting.Validate(); err == nil ||
		!strings.Contains(err.Error(), "encoded request does not satisfy its match rules") {
		t.Fatalf("conflicting Dubbo profile validation error = %v", err)
	}

	shorthand := DefaultDubboTrafficProfile()
	shorthand.Hash = ""
	shorthand.Request.Random = &RandomTrafficSpec{Enabled: true}
	normalized := shorthand.Normalized()
	if normalized.Request.Random == nil ||
		normalized.Request.Random.Headers != 1 ||
		normalized.Request.Random.QueryParams != 0 ||
		normalized.Request.Random.Cookies != 0 {
		t.Fatalf("normalized Dubbo shorthand random = %+v, want headers=1 query=0 cookies=0", normalized.Request.Random)
	}
	shorthandHeaders, err := normalized.DubboRequestHeaders(wire, now, nil)
	if err != nil {
		t.Fatalf("DubboRequestHeaders(shorthand): %v", err)
	}
	wantShorthandCount := len(DefaultDubboTrafficProfile().Request.Headers) + 1
	if len(shorthandHeaders) != wantShorthandCount {
		t.Fatalf("DubboRequestHeaders(shorthand) count = %d, want %d (builtin headers + 1 random header): %#v", len(shorthandHeaders), wantShorthandCount, shorthandHeaders)
	}
}

func TestDubboTrafficProfileRandomShorthandDefaultsToHeaders(t *testing.T) {
	var random RandomTrafficSpec
	if err := json.Unmarshal([]byte(`{"enabled":true}`), &random); err != nil {
		t.Fatalf("unmarshal Dubbo random shorthand: %v", err)
	}
	profile := DefaultDubboTrafficProfile()
	profile.Hash = ""
	profile.Request.Random = &random
	normalized := profile.Normalized()
	if normalized.Request.Random == nil {
		t.Fatal("normalized Dubbo random is nil")
	}
	if normalized.Request.Random.Headers != 1 ||
		normalized.Request.Random.QueryParams != 0 ||
		normalized.Request.Random.Cookies != 0 {
		t.Fatalf("normalized Dubbo shorthand random = %+v, want headers=1 query=0 cookies=0", normalized.Request.Random)
	}

	var httpRandom RandomTrafficSpec
	if err := json.Unmarshal([]byte(`{"enabled":true}`), &httpRandom); err != nil {
		t.Fatalf("unmarshal HTTP random shorthand: %v", err)
	}
	httpProfile := DefaultTrafficProfile()
	httpProfile.Hash = ""
	httpProfile.Request.Random = &httpRandom
	normalizedHTTP := httpProfile.Normalized()
	if normalizedHTTP.Request.Random == nil ||
		normalizedHTTP.Request.Random.QueryParams != 1 ||
		normalizedHTTP.Request.Random.Headers != 0 ||
		normalizedHTTP.Request.Random.Cookies != 0 {
		t.Fatalf("normalized HTTP shorthand random = %+v, want headers=0 query=1 cookies=0", normalizedHTTP.Request.Random)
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

func TestPreviewHTTPExchangeDeduplicatesContentType(t *testing.T) {
	p := DefaultTrafficProfile()
	p.Response.ContentType = "application/json; charset=utf-8"
	sampleWire := make([]byte, envelope.MinFrameSize)
	preview, err := PreviewHTTPExchange(p, sampleWire, time.Unix(1800000000, 0))
	if err != nil {
		t.Fatalf("PreviewHTTPExchange: %v", err)
	}
	for label, raw := range map[string]string{"request": preview.RequestText, "response": preview.ResponseText} {
		headerBlock, _, _ := strings.Cut(raw, "\r\n\r\n")
		count := 0
		for line := range strings.SplitSeq(headerBlock, "\r\n") {
			if strings.HasPrefix(strings.ToLower(line), "content-type:") {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("%s preview emitted %d Content-Type headers, want 1:\n%s", label, count, headerBlock)
		}
	}

	h := http.Header{"content-type": {"text/plain"}, "Content-Type": {"application/json"}}
	deleteHTTPHeaderFold(h, "Content-Type")
	h.Set("Content-Type", "application/json")
	if len(h) != 1 || h.Get("Content-Type") != "application/json" {
		t.Fatalf("deleteHTTPHeaderFold failed to deduplicate headers: %+v", h)
	}
}

func TestRandHexRangePlaceholderValidationAndExpansion(t *testing.T) {
	validCases := []string{
		"{{rand_hex:1}}",
		"{{rand_hex:16}}",
		"{{rand_hex:256}}",
		"{{rand_hex:8-8}}",
		"{{rand_hex:8-64}}",
		"{{rand_hex:1-256}}",
	}
	for _, tpl := range validCases {
		if err := validatePlaceholders(tpl, false, false, true); err != nil {
			t.Fatalf("validatePlaceholders(%q) unexpected error: %v", tpl, err)
		}
	}

	invalidCases := []string{
		"{{rand_hex:0}}",
		"{{rand_hex:257}}",
		"{{rand_hex:0-16}}",
		"{{rand_hex:16-8}}",
		"{{rand_hex:8-257}}",
		"{{rand_hex:-8}}",
		"{{rand_hex:8-}}",
		"{{rand_hex:8-16-24}}",
		"{{rand_hex:abc}}",
	}
	for _, tpl := range invalidCases {
		if err := validatePlaceholders(tpl, false, false, true); err == nil {
			t.Fatalf("validatePlaceholders(%q) expected error, got nil", tpl)
		}
	}

	if err := validatePlaceholders("{{rand_hex:8-16}}", false, false, false); err == nil {
		t.Fatal("expected response dynamic rand_hex range placeholder to be rejected")
	}

	now := time.Unix(1800000000, 123000000)
	seenLengths := make(map[int]bool)
	seenValues := make(map[string]bool)
	for range 64 {
		expanded := ExpandTemplate("{{rand_hex:8-32}}", now)
		if len(expanded) < 8 || len(expanded) > 32 {
			t.Fatalf("expanded length %d outside [8,32]: %q", len(expanded), expanded)
		}
		for i := range len(expanded) {
			c := expanded[i]
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				t.Fatalf("expanded char %q is not lowercase hex in %q", c, expanded)
			}
		}
		seenLengths[len(expanded)] = true
		seenValues[expanded] = true
	}
	if len(seenLengths) < 2 {
		t.Fatalf("expected variable lengths across 64 samples, got %v", seenLengths)
	}
	if len(seenValues) < 60 {
		t.Fatalf("expected high uniqueness across 64 samples, got %d unique values", len(seenValues))
	}

	multi := ExpandTemplate("a={{rand_hex:8-12}}&b={{rand_hex:16-24}}", now)
	if strings.Contains(multi, "{{") {
		t.Fatalf("multi rand_hex expansion left unexpanded placeholder: %q", multi)
	}
	parts := strings.Split(multi, "&")
	if len(parts) != 2 || len(strings.TrimPrefix(parts[0], "a=")) < 8 || len(strings.TrimPrefix(parts[0], "a=")) > 12 ||
		len(strings.TrimPrefix(parts[1], "b=")) < 16 || len(strings.TrimPrefix(parts[1], "b=")) > 24 {
		t.Fatalf("unexpected multi rand_hex expansion: %q", multi)
	}
}

func TestChunkDelayValidationAndContractHashInvariance(t *testing.T) {
	base := DefaultTrafficProfile()
	baseHash, err := base.ContractHash()
	if err != nil {
		t.Fatalf("base ContractHash: %v", err)
	}

	withDelay := base
	withDelay.Hash = ""
	withDelay.Request.ChunkDelayMinMS = 10
	withDelay.Request.ChunkDelayMaxMS = 60
	if err := withDelay.Validate(); err != nil {
		t.Fatalf("valid chunk delay failed Validate: %v", err)
	}
	delayHash, err := withDelay.ContractHash()
	if err != nil || delayHash != baseHash {
		t.Fatalf("chunk delay drifted ContractHash: got %q want %q err=%v", delayHash, baseHash, err)
	}

	equalDelay := base
	equalDelay.Hash = ""
	equalDelay.Request.ChunkDelayMinMS = 25
	equalDelay.Request.ChunkDelayMaxMS = 25
	if err := equalDelay.Validate(); err != nil {
		t.Fatalf("equal chunk delay failed Validate: %v", err)
	}

	for _, tc := range []struct {
		name  string
		minMS int
		maxMS int
	}{
		{name: "negative_min", minMS: -1, maxMS: 10},
		{name: "negative_max", minMS: 0, maxMS: -1},
		{name: "min_gt_max", minMS: 50, maxMS: 10},
		{name: "min_without_max", minMS: 20, maxMS: 0},
		{name: "exceeds_cap", minMS: 0, maxMS: MaxChunkDelayMS + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := base
			p.Hash = ""
			p.Request.ChunkDelayMinMS = tc.minMS
			p.Request.ChunkDelayMaxMS = tc.maxMS
			if err := p.Validate(); err == nil {
				t.Fatalf("expected chunk delay (%d..%d) to fail Validate", tc.minMS, tc.maxMS)
			}
		})
	}
}

func TestAllBuiltinProfilesEmitDynamicRandomValues(t *testing.T) {
	wire := make([]byte, envelope.MinFrameSize+16)
	now := time.Unix(1800000000, 456000000)

	var foundStealth bool
	for _, p := range BuiltinTrafficProfiles() {
		if p.ID == "nnep-json-stealth-v1" {
			foundStealth = true
			if p.Request.ChunkDelayMinMS != 10 || p.Request.ChunkDelayMaxMS != 60 {
				t.Fatalf("unexpected stealth chunk delay: %d..%d", p.Request.ChunkDelayMinMS, p.Request.ChunkDelayMaxMS)
			}
		}

		codec := HTTPFrameCodec{Profile: p}
		first, err := codec.EncodeRequest(wire, now)
		if err != nil {
			t.Fatalf("%s first EncodeRequest: %v", p.ID, err)
		}
		second, err := codec.EncodeRequest(wire, now)
		if err != nil {
			t.Fatalf("%s second EncodeRequest: %v", p.ID, err)
		}

		firstDump, _ := json.Marshal(first)
		secondDump, _ := json.Marshal(second)
		if strings.Contains(string(firstDump), "{{") || strings.Contains(string(first.Body), "{{") ||
			strings.Contains(string(secondDump), "{{") || strings.Contains(string(second.Body), "{{") {
			t.Fatalf("%s left unexpanded placeholder in encoded request: body=%q meta=%s", p.ID, first.Body, firstDump)
		}
		if bytes.Equal(firstDump, secondDump) {
			t.Fatalf("%s produced identical requests across two calls; expected template random values", p.ID)
		}
		if p.Request.Carrier.Type == CarrierTemplate && isJSONContentType(p.Request.ContentType) {
			if !json.Valid(first.Body) || !json.Valid(second.Body) {
				t.Fatalf("%s produced invalid JSON body: %s", p.ID, first.Body)
			}
		}
		if p.EffectiveProtocol() == ProtocolDubbo {
			h1, err := p.DubboRequestHeaders(wire, now, nil)
			if err != nil {
				t.Fatalf("%s DubboRequestHeaders 1: %v", p.ID, err)
			}
			h2, err := p.DubboRequestHeaders(wire, now, nil)
			if err != nil {
				t.Fatalf("%s DubboRequestHeaders 2: %v", p.ID, err)
			}
			d1, _ := json.Marshal(h1)
			d2, _ := json.Marshal(h2)
			if strings.Contains(string(d1), "{{") || bytes.Equal(d1, d2) {
				t.Fatalf("%s DubboRequestHeaders did not emit fresh random values: %s vs %s", p.ID, d1, d2)
			}
		}
	}
	if !foundStealth {
		t.Fatal("builtin profile nnep-json-stealth-v1 not found")
	}
}
