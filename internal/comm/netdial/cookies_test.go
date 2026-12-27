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

func TestStickyCookieStoreBoundsAndEviction(t *testing.T) {
	store := NewStickyCookieStore()
	now := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	store.nowFunc = func() time.Time { return now }
	originURL, _ := url.Parse("https://app.example.com/")

	// Single cookie cap: len(Name)+len(Value) <= 4096 accepted, 4097 rejected.
	exactName := "EXACT"
	exactVal := make([]byte, maxStickyCookieBytes-len(exactName))
	for i := range exactVal {
		exactVal[i] = 'a'
	}
	overName := "OVER"
	overVal := make([]byte, maxStickyCookieBytes-len(overName)+1)
	for i := range overVal {
		overVal[i] = 'b'
	}
	store.SetCookies(originURL, []*http.Cookie{
		{Name: exactName, Value: string(exactVal), Path: "/"},
		{Name: overName, Value: string(overVal), Path: "/"},
	})
	got := store.CookiesForRequest(originURL)
	if got[exactName] != string(exactVal) {
		t.Fatalf("expected 4096-byte cookie to be stored")
	}
	if _, ok := got[overName]; ok {
		t.Fatalf("expected 4097-byte cookie to be rejected")
	}

	store.Reset()

	// Fill to 128 entries: 2 short-lived (MaxAge=10s) and 126 long-lived.
	for i := range 2 {
		now = now.Add(time.Millisecond)
		store.SetCookies(originURL, []*http.Cookie{{
			Name:   "exp_" + string(rune('0'+i)),
			Value:  "v",
			Path:   "/",
			MaxAge: 10,
		}})
	}
	for i := range maxStickyCookieEntries - 2 {
		now = now.Add(time.Millisecond)
		store.SetCookies(originURL, []*http.Cookie{{
			Name:  "live_" + string(rune('A'+i/26)) + string(rune('a'+i%26)),
			Value: "v",
			Path:  "/",
		}})
	}
	if store.Count() != maxStickyCookieEntries {
		t.Fatalf("Count() = %d, want %d", store.Count(), maxStickyCookieEntries)
	}

	// Expire the 2 short-lived cookies; adding 2 new ones must prune expired first and keep live_Aa.
	now = now.Add(30 * time.Second)
	store.SetCookies(originURL, []*http.Cookie{
		{Name: "new_1", Value: "1", Path: "/"},
		{Name: "new_2", Value: "2", Path: "/"},
	})
	if store.Count() != maxStickyCookieEntries {
		t.Fatalf("Count() after expired prune = %d, want %d", store.Count(), maxStickyCookieEntries)
	}
	got = store.CookiesForRequest(originURL)
	if _, ok := got["live_Aa"]; !ok {
		t.Fatalf("oldest live cookie was evicted even though expired entries could be pruned")
	}
	if got["new_1"] != "1" || got["new_2"] != "2" {
		t.Fatalf("new cookies missing after expired prune")
	}

	// Now all 128 entries are non-expired; inserting one more must evict oldest (live_Aa).
	now = now.Add(time.Second)
	store.SetCookies(originURL, []*http.Cookie{
		{Name: "new_3", Value: "3", Path: "/"},
	})
	if store.Count() != maxStickyCookieEntries {
		t.Fatalf("Count() after oldest eviction = %d, want %d", store.Count(), maxStickyCookieEntries)
	}
	got = store.CookiesForRequest(originURL)
	if _, ok := got["live_Aa"]; ok {
		t.Fatalf("expected oldest live cookie live_Aa to be evicted")
	}
	if got["new_3"] != "3" {
		t.Fatalf("expected new_3 to be stored")
	}
}
