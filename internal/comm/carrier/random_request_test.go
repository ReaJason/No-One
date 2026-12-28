package carrier

import (
	"context"
	"net/url"
	"testing"
	"time"

	"noone/internal/comm/traffic"
)

func TestProfileHTTPRequestAddsFreshRandomNoise(t *testing.T) {
	profile := traffic.DefaultTrafficProfile()
	profile.Request.Random = &traffic.RandomTrafficSpec{
		Enabled: true, QueryParams: 1, Headers: 1, Cookies: 1,
		NameLength: 10, ValueLength: 14, Alphabet: "abcdef0123456789",
	}
	profile, err := profile.WithHash()
	if err != nil {
		t.Fatalf("WithHash: %v", err)
	}
	first, err := newProfileHTTPRequestWithCookies(context.Background(), "https://example.test/noone.jsp", profile,
		map[string]string{"X-Site-Header": "keep"}, map[string]string{"site_param": "keep"},
		nil, []byte("wire"), time.Unix(1700000000, 0))
	if err != nil {
		t.Fatalf("first request: %v", err)
	}
	second, err := newProfileHTTPRequestWithCookies(context.Background(), "https://example.test/noone.jsp", profile,
		map[string]string{"X-Site-Header": "keep"}, map[string]string{"site_param": "keep"},
		nil, []byte("wire"), time.Unix(1700000000, 0))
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
	if first.Header.Get("Cookie") == second.Header.Get("Cookie") {
		t.Fatal("random cookies must differ per request")
	}
}
