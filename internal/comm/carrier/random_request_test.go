package carrier

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"noone/internal/comm/traffic"
)

func TestProfileHTTPRequestAddsFreshRandomNoise(t *testing.T) {
	profile := traffic.DefaultTrafficProfile()
	profile.Hash = ""
	profile.Request.Headers = nil
	profile.Request.Random = &traffic.RandomTrafficSpec{
		Enabled: true, QueryParams: 1, Headers: 1, Cookies: 1,
		NameLength: 10, ValueLength: 14, Alphabet: "abcdef0123456789",
	}
	profile, err := profile.WithHash()
	if err != nil {
		t.Fatalf("WithHash: %v", err)
	}
	first, err := newProfileHTTPRequest(context.Background(), "https://example.test/noone.jsp", profile,
		map[string]string{"X-Site-Header": "keep"}, map[string]string{"site_param": "keep"},
		[]byte("wire"), time.Unix(1700000000, 0))
	if err != nil {
		t.Fatalf("first request: %v", err)
	}
	second, err := newProfileHTTPRequest(context.Background(), "https://example.test/noone.jsp", profile,
		map[string]string{"X-Site-Header": "keep"}, map[string]string{"site_param": "keep"},
		[]byte("wire"), time.Unix(1700000000, 0))
	if err != nil {
		t.Fatalf("second request: %v", err)
	}
	if first.URL.Query().Get("site_param") != "keep" || first.Header.Get("X-Site-Header") != "keep" {
		t.Fatal("random noise must not overwrite configured query/header values")
	}
	extraQuery := func(u *url.URL) string {
		for key := range u.Query() {
			if key != "site_param" {
				return key
			}
		}
		return ""
	}
	q1, q2 := extraQuery(first.URL), extraQuery(second.URL)
	if q1 == "" || q2 == "" || q1 == q2 {
		t.Fatalf("expected two distinct random query params, got %q and %q", q1, q2)
	}
	if len(q1) != 10 || len(q2) != 10 {
		t.Fatalf("unexpected random name length: %q %q", q1, q2)
	}
	headerName := func(h map[string][]string) string {
		for key := range h {
			if key != "X-Site-Header" && key != "Content-Type" && key != "Accept-Encoding" && key != "Cookie" {
				return key
			}
		}
		return ""
	}
	h1, h2 := headerName(first.Header), headerName(second.Header)
	if h1 == "" || h2 == "" || h1 == h2 {
		t.Fatalf("expected two distinct random headers, got %q and %q", h1, h2)
	}
	if first.Header.Get("Cookie") == second.Header.Get("Cookie") || first.Header.Get("Cookie") == "" {
		t.Fatalf("expected fresh random cookie in both requests: %q / %q", first.Header.Get("Cookie"), second.Header.Get("Cookie"))
	}
}

func TestApplyProfileGateHeadersAndQueryExpandsDynamicPlaceholders(t *testing.T) {
	wsProfile := builtinTrafficProfileForTest(t, "nnep-ws-channel-v1")
	hdrs1, q1 := http.Header{}, url.Values{}
	hdrs2, q2 := http.Header{}, url.Values{}
	cfg := EndpointConfig{TrafficProfile: &wsProfile}

	applyProfileGateHeadersAndQuery(hdrs1, q1, cfg)
	applyProfileGateHeadersAndQuery(hdrs2, q2, cfg)

	if hdrs1.Get("X-Ws-Channel") != "live" || hdrs2.Get("X-Ws-Channel") != "live" {
		t.Fatalf("missing WS gate header: %v / %v", hdrs1, hdrs2)
	}
	reqID1, reqID2 := hdrs1.Get("X-Request-Id"), hdrs2.Get("X-Request-Id")
	if reqID1 == "" || strings.Contains(reqID1, "{{") || reqID1 == reqID2 {
		t.Fatalf("expected distinct expanded X-Request-Id values, got %q and %q", reqID1, reqID2)
	}
	nonce1, nonce2 := q1.Get("nonce"), q2.Get("nonce")
	if len(nonce1) < 12 || len(nonce1) > 24 || strings.Contains(nonce1, "{{") || nonce1 == nonce2 {
		t.Fatalf("expected distinct expanded nonce query values in [12,24], got %q and %q", nonce1, nonce2)
	}
}
