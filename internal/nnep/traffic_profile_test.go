package nnep

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTrafficProfileTemplateRoundTrip(t *testing.T) {
	profile := TrafficProfile{
		Request: RequestSpec{
			Method:      http.MethodPost,
			ContentType: "application/json; charset=utf-8",
			Match:       []MatchRule{{Location: "header", Name: "X-Trace", Op: "prefix", Value: "trace-"}},
			Carrier: CarrierSpec{
				Type:        CarrierTemplate,
				Template:    `{"code":0,"ts":"{{timestamp}}","data":"{{payload}}"}`,
				LeftAnchor:  `"data":"`,
				RightAnchor: `"`,
			},
			Encoding: EncodingBase64URL,
			Headers:  map[string]string{"X-Trace": "trace-{{rand_hex:8}}"},
		},
		Response: ResponseSpec{
			StatusCode:  http.StatusCreated,
			ContentType: "application/json",
			Carrier:     CarrierSpec{Type: CarrierTemplate, Template: `{"data":"{{payload}}"}`, LeftAnchor: `"data":"`, RightAnchor: `"`},
			Encoding:    EncodingBase64URL,
		},
	}

	codec := HTTPFrameCodec{Profile: profile}
	wire := []byte{0, 1, 2, 3, 250, 251}
	req, err := codec.EncodeRequest(wire, time.Unix(1700000000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != http.MethodPost || req.ContentType != "application/json; charset=utf-8" {
		t.Fatalf("unexpected request metadata: %+v", req)
	}
	if !strings.Contains(string(req.Body), `"code":0`) || !strings.Contains(string(req.Body), `"ts":"1700000000"`) {
		t.Fatalf("request template was not expanded: %s", req.Body)
	}
	if !strings.HasPrefix(req.Headers["X-Trace"], "trace-") || len(req.Headers["X-Trace"]) != len("trace-")+8 {
		t.Fatalf("request header template was not expanded: %q", req.Headers["X-Trace"])
	}
	if !codec.MatchRequest(requestFromFrame(req)) {
		t.Fatal("request gate did not match encoded request")
	}

	responseBody := []byte(`{"status":"ok","data":"AAECA_r7"}`)
	decoded, err := codec.DecodeResponse(FrameResponse{
		StatusCode: http.StatusCreated,
		Headers:    http.Header{"Content-Type": []string{"application/json; charset=utf-8"}},
		Body:       responseBody,
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(decoded) != string(wire) {
		t.Fatalf("decoded response %v, want %v", decoded, wire)
	}
}

func TestTrafficProfileCarrierFormsAndHeaders(t *testing.T) {
	tests := []struct {
		name    string
		carrier CarrierSpec
		want    string
	}{
		{name: "form", carrier: CarrierSpec{Type: CarrierFormField, FieldName: "payload"}, want: "payload=AQI"},
		{name: "header", carrier: CarrierSpec{Type: CarrierHeader, FieldName: "X-Payload"}, want: "AQI"},
		{name: "query", carrier: CarrierSpec{Type: CarrierQuery, FieldName: "payload"}, want: "AQI"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			profile := TrafficProfile{
				Request:  RequestSpec{Method: http.MethodPost, Carrier: tt.carrier, Encoding: EncodingBase64URL},
				Response: ResponseSpec{Carrier: CarrierSpec{Type: CarrierRawBody}, Encoding: EncodingRaw},
			}
			req, err := (HTTPFrameCodec{Profile: profile}).EncodeRequest([]byte{1, 2}, time.Unix(0, 0))
			if err != nil {
				t.Fatal(err)
			}
			joined := req.Headers["X-Payload"] + " " + string(req.Body)
			for key, value := range req.Query {
				joined += " " + key + "=" + value
			}
			if !strings.Contains(joined, tt.want) {
				t.Fatalf("encoded carrier %q not found in request %+v", tt.want, req)
			}
			bad := profile
			bad.Request.Encoding = EncodingBase64
			if err := bad.Validate(); err == nil {
				t.Fatalf("carrier %q unexpectedly accepted standard base64", tt.carrier.Type)
			}
		})
	}
}

func TestTrafficProfileHash(t *testing.T) {
	profile, err := DefaultTrafficProfile().WithHash()
	if err != nil {
		t.Fatal(err)
	}
	if profile.Hash == "" {
		t.Fatal("profile hash is empty")
	}
	if err := profile.VerifyHash(); err != nil {
		t.Fatal(err)
	}
	profile.Response.StatusCode = http.StatusAccepted
	if err := profile.VerifyHash(); err == nil {
		t.Fatal("modified profile unexpectedly passed hash verification")
	}
}

func TestTrafficProfileBase64URLAcceptsPadding(t *testing.T) {
	profile := TrafficProfile{
		Request:  RequestSpec{Method: http.MethodPost, Carrier: CarrierSpec{Type: CarrierRawBody}, Encoding: EncodingRaw},
		Response: ResponseSpec{StatusCode: http.StatusOK, ContentType: "text/plain", Carrier: CarrierSpec{Type: CarrierHeader, FieldName: "X-Payload"}, Encoding: EncodingBase64URL},
	}
	decoded, err := (HTTPFrameCodec{Profile: profile}).DecodeResponse(FrameResponse{
		StatusCode: http.StatusOK,
		Headers:    http.Header{"Content-Type": []string{"text/plain"}, "X-Payload": []string{"AQI="}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(decoded) != string([]byte{1, 2}) {
		t.Fatalf("decoded %v", decoded)
	}
}

func TestTrafficProfileStorageAllowsPublicCookies(t *testing.T) {
	profile := DefaultTrafficProfile()
	profile.Hash = ""
	profile.Request.Cookies = map[string]string{"locale": "zh-CN"}
	if err := profile.ValidateForStorage(); err != nil {
		t.Fatal(err)
	}
	profile.Request.Cookies["session_id"] = "secret"
	if err := profile.ValidateForStorage(); err == nil {
		t.Fatal("sensitive cookie unexpectedly accepted")
	}
}

func TestEncodedNonBodyCarrierLimit(t *testing.T) {
	profile := TrafficProfile{
		Request: RequestSpec{
			Method:   http.MethodGet,
			Carrier:  CarrierSpec{Type: CarrierHeader, FieldName: "X-Payload"},
			Encoding: EncodingBase64URL,
		},
		Response: ResponseSpec{StatusCode: http.StatusOK, Carrier: CarrierSpec{Type: CarrierRawBody}, Encoding: EncodingRaw},
	}
	frame, err := (HTTPFrameCodec{Profile: profile}).EncodeRequest(make([]byte, MaxNonBodyCarrierBytes*2), time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := validateEncodedRequestSize(profile, frame); err == nil {
		t.Fatal("oversized non-body carrier unexpectedly accepted")
	} else if transportErr, ok := err.(*TransportError); !ok || transportErr.Code != TransportErrPayloadExceedsCarrierLimit {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestHTTPTransportUsesTrafficProfile(t *testing.T) {
	profile := TrafficProfile{
		Request: RequestSpec{
			Method:      http.MethodPost,
			ContentType: "application/json",
			Carrier:     CarrierSpec{Type: CarrierTemplate, Template: `{"data":"{{payload}}"}`},
			Encoding:    EncodingBase64,
		},
		Response: ResponseSpec{
			StatusCode:  http.StatusAccepted,
			ContentType: "application/json",
			Carrier:     CarrierSpec{Type: CarrierTemplate, LeftAnchor: `"data":"`, RightAnchor: `"`, Template: `{"data":"{{payload}}"}`},
			Encoding:    EncodingBase64,
		},
	}
	wire := make([]byte, MinFrameSize)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			t.Fatalf("unexpected request metadata: %s %s", r.Method, r.Header.Get("Content-Type"))
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"data":"` + base64.StdEncoding.EncodeToString(wire) + `"}`))
	}))
	defer server.Close()

	transport, err := NewHTTPTransport(context.Background(), HTTPTransportOptions{Endpoint: server.URL, TrafficProfile: &profile})
	if err != nil {
		t.Fatal(err)
	}
	defer transport.Close()
	got, err := transport.RoundTrip(wire)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(wire) {
		t.Fatalf("response wire %v", got)
	}
}

func TestTrafficProfileSingleSidedAnchorsAndPlaceholders(t *testing.T) {
	profile := TrafficProfile{
		Request: RequestSpec{
			Method:      http.MethodPost,
			ContentType: "application/json",
			Match:       []MatchRule{{Location: "header", Name: "X-Channel", Op: "exact", Value: "sync"}},
			Carrier:     CarrierSpec{Type: CarrierTemplate, Template: `{"ts":{{timestamp_ms}},"u1":"{{uuid}}","u2":"{{uuid}}","data":"{{payload}}"}`},
			Encoding:    EncodingBase64URL,
		},
		Response: ResponseSpec{
			StatusCode:  http.StatusOK,
			ContentType: "text/plain",
			Carrier:     CarrierSpec{Type: CarrierTemplate, Template: "prefix={{payload}}"},
			Encoding:    EncodingBase64URL,
		},
	}
	normalized := profile.Normalized()
	if normalized.Response.Carrier.LeftAnchor != "prefix=" || normalized.Response.Carrier.RightAnchor != "" {
		t.Fatalf("unexpected single-sided anchors: %+v", normalized.Response.Carrier)
	}
	if err := profile.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	frame, err := (HTTPFrameCodec{Profile: profile}).EncodeRequest([]byte("hello"), time.Unix(1700000000, 123000000))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(frame.Body), `"ts":1700000000123`) {
		t.Fatalf("timestamp_ms not expanded: %s", frame.Body)
	}
	if frame.Headers["X-Channel"] != "sync" {
		t.Fatalf("exact match header was not auto-populated: %+v", frame.Headers)
	}
	bodyStr := string(frame.Body)
	u1Start := strings.Index(bodyStr, `"u1":"`) + len(`"u1":"`)
	u1 := bodyStr[u1Start : u1Start+36]
	u2Start := strings.Index(bodyStr, `"u2":"`) + len(`"u2":"`)
	u2 := bodyStr[u2Start : u2Start+36]
	if u1 == u2 {
		t.Fatalf("multiple {{uuid}} placeholders expanded to identical value %q", u1)
	}
	decoded, err := (HTTPFrameCodec{Profile: profile}).DecodeResponse(FrameResponse{
		StatusCode: http.StatusOK,
		Headers:    http.Header{"Content-Type": []string{"text/plain"}},
		Body:       []byte("prefix=" + base64.RawURLEncoding.EncodeToString([]byte("world"))),
	})
	if err != nil || string(decoded) != "world" {
		t.Fatalf("single-sided response decode failed: got=%q err=%v", decoded, err)
	}
}

func TestTrafficProfileValidationGuards(t *testing.T) {
	// 1. All built-in profiles must pass Validate and ValidateForStorage.
	for _, p := range BuiltinTrafficProfiles() {
		if err := p.ValidateForStorage(); err != nil {
			t.Fatalf("builtin profile %s failed ValidateForStorage: %v", p.ID, err)
		}
	}

	// 2. Response dynamic placeholder must be rejected.
	respDyn := DefaultTrafficProfile()
	respDyn.Hash = ""
	respDyn.Response.Headers = map[string]string{"X-Req-Id": "{{uuid}}"}
	if err := respDyn.Validate(); err == nil {
		t.Fatal("dynamic placeholder in response headers unexpectedly accepted")
	}

	// 3. Unknown placeholder must be rejected.
	unknownPh := DefaultTrafficProfile()
	unknownPh.Hash = ""
	unknownPh.Request.Headers = map[string]string{"X-Meta": "{{unknown_var}}"}
	if err := unknownPh.Validate(); err == nil {
		t.Fatal("unknown placeholder unexpectedly accepted")
	}

	// 4. Reserved framing header must be rejected.
	reserved := DefaultTrafficProfile()
	reserved.Hash = ""
	reserved.Request.Headers = map[string]string{"Content-Length": "42"}
	if err := reserved.Validate(); err == nil {
		t.Fatal("reserved Content-Length header unexpectedly accepted")
	}

	// 5. Invalid response JSON template / fallback_body must be rejected.
	badRespJSON := DefaultTrafficProfile()
	badRespJSON.Hash = ""
	badRespJSON.Response.ContentType = "application/json"
	badRespJSON.Response.Carrier = CarrierSpec{Type: CarrierTemplate, Template: `{"data":{{payload}}`}
	badRespJSON.Response.Encoding = EncodingBase64URL
	if err := badRespJSON.Validate(); err == nil {
		t.Fatal("invalid JSON response template unexpectedly accepted")
	}

	// 6. ContractHash must be invariant to header key casing.
	p1 := DefaultTrafficProfile()
	p1.Hash = ""
	p1.Request.Headers = map[string]string{"x-custom-tag": "v1"}
	p2 := DefaultTrafficProfile()
	p2.Hash = ""
	p2.Request.Headers = map[string]string{"X-Custom-Tag": "v1"}
	h1, err1 := p1.ContractHash()
	h2, err2 := p2.ContractHash()
	if err1 != nil || err2 != nil || h1 != h2 {
		t.Fatalf("contract hash differed by header casing: h1=%q (%v) h2=%q (%v)", h1, err1, h2, err2)
	}
}

func TestHTTPTransportDecompressesGzipResponse(t *testing.T) {
	profile := TrafficProfile{
		Request: RequestSpec{
			Method:      http.MethodPost,
			ContentType: "application/json",
			Carrier:     CarrierSpec{Type: CarrierTemplate, Template: `{"data":"{{payload}}"}`},
			Encoding:    EncodingBase64URL,
		},
		Response: ResponseSpec{
			StatusCode:  http.StatusOK,
			ContentType: "application/json",
			Carrier:     CarrierSpec{Type: CarrierTemplate, Template: `{"data":"{{payload}}"}`},
			Encoding:    EncodingBase64URL,
		},
	}
	wire := make([]byte, MinFrameSize)
	for i := range wire {
		wire[i] = byte(i + 1)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var gzBuf bytes.Buffer
		gz := gzip.NewWriter(&gzBuf)
		_, _ = gz.Write([]byte(`{"data":"` + base64.RawURLEncoding.EncodeToString(wire) + `"}`))
		_ = gz.Close()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(gzBuf.Bytes())
	}))
	defer server.Close()

	transport, err := NewHTTPTransport(context.Background(), HTTPTransportOptions{Endpoint: server.URL, TrafficProfile: &profile})
	if err != nil {
		t.Fatal(err)
	}
	defer transport.Close()
	got, err := transport.RoundTrip(wire)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, wire) {
		t.Fatalf("gzip decoded wire mismatch")
	}
}

func TestHTTPTransportGzipBombRejected(t *testing.T) {
	profile := TrafficProfile{
		Request: RequestSpec{
			Method:      http.MethodPost,
			ContentType: "application/json",
			Carrier:     CarrierSpec{Type: CarrierTemplate, Template: `{"data":"{{payload}}"}`},
			Encoding:    EncodingBase64URL,
		},
		Response: ResponseSpec{
			StatusCode:  http.StatusOK,
			ContentType: "application/json",
			Carrier:     CarrierSpec{Type: CarrierTemplate, Template: `{"data":"{{payload}}"}`},
			Encoding:    EncodingBase64URL,
		},
	}
	oversized := bytes.Repeat([]byte("A"), profile.MaxEncodedResponseBodyBytes()+4096)
	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	_, _ = gz.Write(oversized)
	_ = gz.Close()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(gzBuf.Bytes())
	}))
	defer server.Close()

	transport, err := NewHTTPTransport(context.Background(), HTTPTransportOptions{Endpoint: server.URL, TrafficProfile: &profile})
	if err != nil {
		t.Fatal(err)
	}
	defer transport.Close()
	_, err = transport.RoundTrip(make([]byte, MinFrameSize))
	if err == nil || !strings.Contains(err.Error(), "decompressed response exceeds max frame size") {
		t.Fatalf("expected gzip bomb rejection, got err=%v", err)
	}
}

func TestHTTPTransportNonBodyResponseAllowsLargeBodyAndCapsCarrier(t *testing.T) {
	profile := TrafficProfile{
		Request: RequestSpec{
			Method:   http.MethodGet,
			Carrier:  CarrierSpec{Type: CarrierHeader, FieldName: "X-Trace-Data"},
			Encoding: EncodingBase64URL,
			Match:    []MatchRule{{Location: "header", Name: "X-Trace-Data", Op: "exists"}},
		},
		Response: ResponseSpec{
			StatusCode:  http.StatusOK,
			ContentType: "text/plain; charset=utf-8",
			Carrier:     CarrierSpec{Type: CarrierHeader, FieldName: "X-Trace-Ack"},
			Encoding:    EncodingBase64URL,
		},
	}
	wire := make([]byte, MinFrameSize)
	for i := range wire {
		wire[i] = byte(i + 7)
	}
	largeBody := bytes.Repeat([]byte("ok-body-"), 2048) // 16 KiB > 4 KiB
	oversizedCarrier := false

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if oversizedCarrier {
			w.Header().Set("X-Trace-Ack", strings.Repeat("A", MaxNonBodyCarrierBytes+10))
		} else {
			w.Header().Set("X-Trace-Ack", base64.RawURLEncoding.EncodeToString(wire))
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(largeBody)
	}))
	defer server.Close()

	transport, err := NewHTTPTransport(context.Background(), HTTPTransportOptions{Endpoint: server.URL, TrafficProfile: &profile})
	if err != nil {
		t.Fatal(err)
	}
	defer transport.Close()

	got, err := transport.RoundTrip(wire)
	if err != nil {
		t.Fatalf("non-body response with 16 KiB body failed: %v", err)
	}
	if !bytes.Equal(got, wire) {
		t.Fatalf("decoded wire mismatch")
	}

	oversizedCarrier = true
	if _, err := transport.RoundTrip(wire); err == nil {
		t.Fatal("oversized non-body response header unexpectedly accepted")
	}
}

func TestHTTPTransportNonBodyRequestLimitEndToEndAndCookieMerge(t *testing.T) {
	hits := 0
	var gotCookie string
	wire := make([]byte, MinFrameSize)
	for i := range wire {
		wire[i] = byte(i + 3)
	}

	profile := TrafficProfile{
		Request: RequestSpec{
			Method:   http.MethodGet,
			Carrier:  CarrierSpec{Type: CarrierHeader, FieldName: "x-trace-data"},
			Encoding: EncodingBase64URL,
			Cookies:  map[string]string{"route": "canary"},
			Match: []MatchRule{
				{Location: "header", Name: "X-Trace-Data", Op: "exists"},
				{Location: "cookie", Name: "route", Op: "exact", Value: "canary"},
			},
		},
		Response: ResponseSpec{
			StatusCode:  http.StatusOK,
			ContentType: "text/plain",
			Carrier:     CarrierSpec{Type: CarrierCookie, FieldName: "ack"},
			Encoding:    EncodingBase64URL,
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		gotCookie = r.Header.Get("Cookie")
		http.SetCookie(w, &http.Cookie{
			Name:     "ack",
			Value:    base64.RawURLEncoding.EncodeToString(wire),
			Path:     "/",
			HttpOnly: true,
		})
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	transport, err := NewHTTPTransport(context.Background(), HTTPTransportOptions{
		Endpoint:       server.URL,
		CustomHeaders:  map[string]string{"Cookie": "site_auth=opaque-token"},
		TrafficProfile: &profile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer transport.Close()

	// Oversized request must be rejected client-side before sending HTTP traffic.
	_, err = transport.RoundTrip(make([]byte, MaxNonBodyCarrierBytes))
	var te *TransportError
	if err == nil || !strings.Contains(err.Error(), string(TransportErrPayloadExceedsCarrierLimit)) {
		t.Fatalf("expected payload_exceeds_carrier_limit, got %v", err)
	}
	if hits != 0 {
		t.Fatalf("expected 0 upstream hits for oversized non-body request, got %d", hits)
	}
	_ = te

	// Normal probe merges custom Cookie header with profile Cookies.
	got, err := transport.RoundTrip(wire)
	if err != nil {
		t.Fatalf("RoundTrip failed: %v", err)
	}
	if !bytes.Equal(got, wire) {
		t.Fatalf("wire mismatch")
	}
	if !strings.Contains(gotCookie, "site_auth=opaque-token") || !strings.Contains(gotCookie, "route=canary") {
		t.Fatalf("merged Cookie header missing entries: %q", gotCookie)
	}
}

func TestTrafficProfileCarrierFieldAndPreviewValidation(t *testing.T) {
	badHeaderCarrier := DefaultTrafficProfile()
	badHeaderCarrier.Hash = ""
	badHeaderCarrier.Request.Carrier = CarrierSpec{Type: CarrierHeader, FieldName: "Content-Type"}
	badHeaderCarrier.Request.Encoding = EncodingBase64URL
	if err := badHeaderCarrier.Validate(); err == nil {
		t.Fatal("reserved Content-Type request carrier header unexpectedly accepted")
	}

	badRespCarrier := DefaultTrafficProfile()
	badRespCarrier.Hash = ""
	badRespCarrier.Response.Carrier = CarrierSpec{Type: CarrierHeader, FieldName: "Set-Cookie"}
	badRespCarrier.Response.Encoding = EncodingBase64URL
	if err := badRespCarrier.Validate(); err == nil {
		t.Fatal("reserved Set-Cookie response carrier header unexpectedly accepted")
	}

	// Non-JSON raw profile must report JSONValid=false and include Cache-Control: no-store.
	preview, err := PreviewHTTPExchange(DefaultTrafficProfile(), []byte("sample-wire-payload"), time.Unix(1700000000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if preview.JSONValid {
		t.Fatal("expected raw binary profile preview JSONValid=false")
	}
	if !strings.Contains(preview.ResponseText, "Cache-Control: no-store") {
		t.Fatalf("expected Cache-Control: no-store in preview response: %s", preview.ResponseText)
	}

	// JSON profile must report JSONValid=true.
	var jsonPreset TrafficProfile
	for _, p := range BuiltinTrafficProfiles() {
		if p.ID == "nnep-json-api-v1" {
			jsonPreset = p
			break
		}
	}
	jsonPreview, err := PreviewHTTPExchange(jsonPreset, []byte("sample-wire-payload"), time.Unix(1700000000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if !jsonPreview.JSONValid {
		t.Fatalf("expected JSON preset preview JSONValid=true: req=%s resp=%s", jsonPreview.RequestText, jsonPreview.ResponseText)
	}
}

func requestFromFrame(frame FrameRequest) *http.Request {
	req, _ := http.NewRequest(frame.Method, "http://example.invalid", strings.NewReader(string(frame.Body)))
	req.Header.Set("Content-Type", frame.ContentType)
	for key, value := range frame.Headers {
		req.Header.Set(key, value)
	}
	for key, value := range frame.Query {
		q := req.URL.Query()
		q.Set(key, value)
		req.URL.RawQuery = q.Encode()
	}
	for key, value := range frame.Cookies {
		req.AddCookie(&http.Cookie{Name: key, Value: value})
	}
	return req
}
