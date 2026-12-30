package traffic

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestRelayPlaceholdersInRequestTemplatesAndEscaping(t *testing.T) {
	now := time.Unix(1700000000, 0)
	sampleWire := []byte("0123456789abcdef0123456789abcdef")

	t.Run("JSON template escaping and body_sha256", func(t *testing.T) {
		p := TrafficProfile{
			ID:   "relay-json-test",
			Name: "Relay JSON",
			Request: RequestSpec{
				Method:      http.MethodPost,
				ContentType: "application/json",
				Headers: map[string]string{
					"X-CSRF":   "{{relay.csrf_token}}",
					"X-Digest": "{{body_sha256}}",
				},
				QueryParams: map[string]string{"tok": "{{relay.query_tok}}"},
				Cookies:     map[string]string{"rt": "{{relay.cookie_tok}}"},
				Carrier: CarrierSpec{
					Type:     CarrierTemplate,
					Template: `{"csrf":"{{relay.csrf_token}}","data":"{{payload}}","note":"{{relay.note}}"}`,
				},
				Encoding: EncodingBase64URL,
			},
			Response: ResponseSpec{
				StatusCode:  http.StatusOK,
				ContentType: "application/json",
				Carrier:     CarrierSpec{Type: CarrierTemplate, Template: `{"data":"{{payload}}"}`},
				Encoding:    EncodingBase64URL,
			},
		}
		if err := p.Validate(); err != nil {
			t.Fatalf("Validate failed: %v", err)
		}

		// Anchor extraction must ignore {{relay.*}} placeholders and round-trip payload cleanly.
		norm := p.Normalized()
		if norm.Request.Carrier.LeftAnchor != `","data":"` || norm.Request.Carrier.RightAnchor != `","note":"` {
			t.Fatalf("unexpected template anchors: left=%q right=%q", norm.Request.Carrier.LeftAnchor, norm.Request.Carrier.RightAnchor)
		}

		codec := HTTPFrameCodec{Profile: p}
		// Default EncodeRequest uses "relay-sample" and stays valid JSON.
		defaultReq, err := codec.EncodeRequest(sampleWire, now)
		if err != nil {
			t.Fatalf("EncodeRequest: %v", err)
		}
		if !json.Valid(defaultReq.Body) || !strings.Contains(string(defaultReq.Body), `"csrf":"relay-sample"`) {
			t.Fatalf("default EncodeRequest body invalid: %s", defaultReq.Body)
		}

		// Dynamic placeholders with special JSON chars must be escaped cleanly.
		dyn := map[string]string{
			"csrf_token": `tok"with\quote`,
			"note":       "line1\nline2",
			"query_tok":  "q+v=1",
			"cookie_tok": "ck;bad\r\nok",
		}
		dynReq, err := codec.EncodeRequestWithDynamic(sampleWire, now, dyn)
		if err != nil {
			t.Fatalf("EncodeRequestWithDynamic: %v", err)
		}
		if !json.Valid(dynReq.Body) {
			t.Fatalf("dynamic JSON body is not valid JSON: %s", dynReq.Body)
		}
		var parsed map[string]string
		if err := json.Unmarshal(dynReq.Body, &parsed); err != nil {
			t.Fatalf("unmarshal body: %v", err)
		}
		if parsed["csrf"] != `tok"with\quote` || parsed["note"] != "line1\nline2" {
			t.Fatalf("unexpected parsed JSON fields: %+v", parsed)
		}
		if dynReq.Headers["X-Csrf"] != `tok"with\quote` {
			t.Fatalf("unexpected header X-Csrf: %q", dynReq.Headers["X-Csrf"])
		}
		if dynReq.Query["tok"] != "q+v=1" {
			t.Fatalf("unexpected query tok: %q", dynReq.Query["tok"])
		}
		if dynReq.Cookies["rt"] != "ckbadok" {
			t.Fatalf("unexpected sanitized cookie rt: %q", dynReq.Cookies["rt"])
		}
		// Verify body_sha256 reflects the final expanded body.
		sum := sha256.Sum256(dynReq.Body)
		if dynReq.Headers["X-Digest"] != hex.EncodeToString(sum[:]) {
			t.Fatalf("X-Digest mismatch: got %q, want %q", dynReq.Headers["X-Digest"], hex.EncodeToString(sum[:]))
		}

		// Server-side anchor extraction still recovers exact payload bytes.
		extracted, err := extractAnchored(dynReq.Body, norm.Request.Carrier.LeftAnchor, norm.Request.Carrier.RightAnchor)
		if err != nil {
			t.Fatalf("extractAnchored: %v", err)
		}
		decoded, err := DecodePayload(extracted, EncodingBase64URL)
		if err != nil || !bytes.Equal(decoded, sampleWire) {
			t.Fatalf("anchor decode mismatch: got %q err=%v", decoded, err)
		}
	})

	t.Run("Form field and form-urlencoded template escaping", func(t *testing.T) {
		pForm := TrafficProfile{
			ID:   "relay-form-test",
			Name: "Relay Form",
			Request: RequestSpec{
				Method:      http.MethodPost,
				ContentType: "application/x-www-form-urlencoded",
				Carrier: CarrierSpec{
					Type:        CarrierFormField,
					FieldName:   "payload",
					ExtraFields: map[string]string{"_csrf": "{{relay.csrf}}"},
				},
				Encoding: EncodingBase64URL,
			},
			Response: ResponseSpec{
				StatusCode:  http.StatusOK,
				ContentType: "application/octet-stream",
				Carrier:     CarrierSpec{Type: CarrierRawBody},
				Encoding:    EncodingRaw,
			},
		}
		req, err := (HTTPFrameCodec{Profile: pForm}).EncodeRequestWithDynamic(sampleWire, now, map[string]string{"csrf": "a+b&c=d"})
		if err != nil {
			t.Fatalf("EncodeRequestWithDynamic(form): %v", err)
		}
		vals, err := url.ParseQuery(string(req.Body))
		if err != nil {
			t.Fatalf("ParseQuery: %v", err)
		}
		if vals.Get("_csrf") != "a+b&c=d" {
			t.Fatalf("form _csrf = %q, want a+b&c=d", vals.Get("_csrf"))
		}

		pFormTmpl := TrafficProfile{
			ID:   "relay-form-tmpl",
			Name: "Relay Form Tmpl",
			Request: RequestSpec{
				Method:      http.MethodPost,
				ContentType: "application/x-www-form-urlencoded",
				Carrier: CarrierSpec{
					Type:     CarrierTemplate,
					Template: "csrf={{relay.csrf}}&data={{payload}}",
				},
				Encoding: EncodingBase64URL,
			},
			Response: ResponseSpec{
				StatusCode:  http.StatusOK,
				ContentType: "application/octet-stream",
				Carrier:     CarrierSpec{Type: CarrierRawBody},
				Encoding:    EncodingRaw,
			},
		}
		reqT, err := (HTTPFrameCodec{Profile: pFormTmpl}).EncodeRequestWithDynamic(sampleWire, now, map[string]string{"csrf": "a+b&c=d"})
		if err != nil {
			t.Fatalf("EncodeRequestWithDynamic(form template): %v", err)
		}
		valsT, err := url.ParseQuery(string(reqT.Body))
		if err != nil {
			t.Fatalf("ParseQuery(tmpl): %v", err)
		}
		if valsT.Get("csrf") != "a+b&c=d" {
			t.Fatalf("form template csrf = %q, want a+b&c=d", valsT.Get("csrf"))
		}
	})
}

func TestRelayPlaceholdersRejectedInResponseAndInvalidNames(t *testing.T) {
	base := DefaultTrafficProfile()
	base.Hash = ""

	cases := []struct {
		name   string
		mutate func(*TrafficProfile)
	}{
		{
			name: "response template body",
			mutate: func(p *TrafficProfile) {
				p.Response.Carrier = CarrierSpec{Type: CarrierTemplate, Template: `{"tok":"{{relay.csrf}}","d":"{{payload}}"}`}
				p.Response.Encoding = EncodingBase64URL
			},
		},
		{
			name: "response header",
			mutate: func(p *TrafficProfile) {
				p.Response.Headers = map[string]string{"X-Out": "{{relay.csrf}}"}
			},
		},
		{
			name: "response fallback body",
			mutate: func(p *TrafficProfile) {
				p.Response.FallbackBody = `{"tok":"{{relay.csrf}}"}`
			},
		},
		{
			name: "empty relay placeholder name",
			mutate: func(p *TrafficProfile) {
				p.Request.Headers = map[string]string{"X-CSRF": "{{relay.}}"}
			},
		},
		{
			name: "invalid relay placeholder name chars",
			mutate: func(p *TrafficProfile) {
				p.Request.Headers = map[string]string{"X-CSRF": "{{relay.bad key}}"}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := base
			tc.mutate(&p)
			if err := p.Validate(); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}

func TestContractHashUnchangedForExistingBuiltinProfiles(t *testing.T) {
	for _, p := range BuiltinTrafficProfiles() {
		expected := p.Hash
		p.Hash = ""
		got, err := p.ContractHash()
		if err != nil {
			t.Fatalf("profile %s ContractHash: %v", p.ID, err)
		}
		if got != expected {
			t.Fatalf("profile %s ContractHash changed: got %s, want %s", p.ID, got, expected)
		}
	}
}
