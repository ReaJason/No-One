package netdial

import (
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestStickyCookieStoreRFC6265ParsingAndMatching(t *testing.T) {
	store := NewStickyCookieStore()
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	store.nowFunc = func() time.Time { return now }

	originURL, _ := url.Parse("https://app.example.com/api/v1/upload")
	resp := &http.Response{
		Header: http.Header{
			"Set-Cookie": {
				"STICKY=node-a; Path=/api; HttpOnly",
				"SHARED=sub; Domain=example.com; Path=/; Secure",
				"OTHER_DOM=bad; Domain=evil.org; Path=/",
				"SHORT_LIVED=ttl; Max-Age=60; Path=/",
				"EXPIRED_AGE=gone; Max-Age=-1; Path=/",
				"EXPIRED_DATE=old; Expires=Thu, 01 Jan 1970 00:00:00 GMT; Path=/",
			},
		},
	}
	store.ObserveResponse(originURL, resp)

	// Host + HTTPS + matching path (/api/v1/next)
	req1, _ := url.Parse("https://app.example.com/api/v1/next")
	got1 := store.CookiesForRequest(req1)
	if got1["STICKY"] != "node-a" || got1["SHARED"] != "sub" || got1["SHORT_LIVED"] != "ttl" {
		t.Fatalf("unexpected cookies for https /api/v1/next: %#v", got1)
	}
	if _, ok := got1["OTHER_DOM"]; ok {
		t.Fatalf("domain mismatch cookie leaked: %#v", got1)
	}
	if _, ok := got1["EXPIRED_AGE"]; ok {
		t.Fatalf("Max-Age=-1 cookie should be removed: %#v", got1)
	}
	if _, ok := got1["EXPIRED_DATE"]; ok {
		t.Fatalf("expired date cookie should be removed: %#v", got1)
	}

	// Host-only STICKY must NOT match sibling subdomain; Secure SHARED must match HTTPS sibling.
	siblingHTTPS, _ := url.Parse("https://cdn.example.com/static")
	got2 := store.CookiesForRequest(siblingHTTPS)
	if _, ok := got2["STICKY"]; ok {
		t.Fatalf("host-only cookie leaked to sibling subdomain: %#v", got2)
	}
	if got2["SHARED"] != "sub" {
		t.Fatalf("expected domain cookie on sibling HTTPS: %#v", got2)
	}

	// Secure cookie must NOT be sent over plain HTTP.
	siblingHTTP, _ := url.Parse("http://cdn.example.com/static")
	got3 := store.CookiesForRequest(siblingHTTP)
	if _, ok := got3["SHARED"]; ok {
		t.Fatalf("Secure cookie sent over plain HTTP: %#v", got3)
	}

	// Path prefix boundary (/apiv2 must not match Path=/api).
	wrongPath, _ := url.Parse("https://app.example.com/apiv2/ping")
	got4 := store.CookiesForRequest(wrongPath)
	if _, ok := got4["STICKY"]; ok {
		t.Fatalf("Path=/api matched /apiv2: %#v", got4)
	}

	// Advance clock past Max-Age=60; SHORT_LIVED should expire.
	now = now.Add(61 * time.Second)
	got5 := store.CookiesForRequest(req1)
	if _, ok := got5["SHORT_LIVED"]; ok {
		t.Fatalf("expired Max-Age cookie still returned: %#v", got5)
	}

	// Reset clears remaining cookies.
	store.Reset()
	if store.Count() != 0 {
		t.Fatalf("expected Count() == 0 after Reset, got %d", store.Count())
	}
	if gotAfterReset := store.CookiesForRequest(req1); len(gotAfterReset) != 0 {
		t.Fatalf("expected empty cookies after Reset, got %#v", gotAfterReset)
	}
}

func TestEndpointStackSharesStickyCookies(t *testing.T) {
	stack, err := NewEndpointStack(StackConfig{})
	if err != nil {
		t.Fatalf("NewEndpointStack: %v", err)
	}
	defer stack.CloseIdleConnections()

	s1 := stack.StickyCookies()
	s2 := stack.StickyCookies()
	if s1 == nil || s1 != s2 {
		t.Fatalf("expected shared non-nil StickyCookieStore on EndpointStack")
	}
}
