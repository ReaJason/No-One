package netdial

import (
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	maxStickyCookieBytes   = 4096
	maxStickyCookieEntries = 128
)

type cookieEntry struct {
	name      string
	value     string
	domain    string
	hostOnly  bool
	path      string
	secure    bool
	expiresAt time.Time
	hasExpiry bool
	createdAt time.Time
	seq       uint64
}

// StickyCookieStore maintains RFC 6265 in-memory sticky session cookies scoped to an EndpointStack.
type StickyCookieStore struct {
	mu      sync.RWMutex
	nowFunc func() time.Time
	entries map[string]cookieEntry // key: domain + "\x00" + path + "\x00" + name
	seq     uint64
}

func NewStickyCookieStore() *StickyCookieStore {
	return &StickyCookieStore{
		nowFunc: time.Now,
		entries: make(map[string]cookieEntry),
	}
}

func (s *StickyCookieStore) now() time.Time {
	if s != nil && s.nowFunc != nil {
		return s.nowFunc()
	}
	return time.Now()
}

func (s *StickyCookieStore) ObserveResponse(reqURL *url.URL, resp *http.Response) {
	if s == nil || reqURL == nil || resp == nil {
		return
	}
	cookies := resp.Cookies()
	if len(cookies) == 0 {
		return
	}
	s.SetCookies(reqURL, cookies)
}

func (s *StickyCookieStore) SetCookies(reqURL *url.URL, cookies []*http.Cookie) {
	if s == nil || reqURL == nil || len(cookies) == 0 {
		return
	}
	reqHost := strings.ToLower(strings.TrimSpace(reqURL.Hostname()))
	if reqHost == "" {
		return
	}
	defPath := defaultCookiePath(reqURL.Path)
	now := s.now()

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, c := range cookies {
		if c == nil || c.Name == "" || len(c.Name)+len(c.Value) > maxStickyCookieBytes {
			continue
		}
		domain := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(c.Domain), "."))
		hostOnly := false
		if domain == "" {
			domain = reqHost
			hostOnly = true
		} else if !domainMatches(reqHost, domain) {
			continue
		}

		path := c.Path
		if path == "" || !strings.HasPrefix(path, "/") {
			path = defPath
		}

		key := domain + "\x00" + path + "\x00" + c.Name
		var expiresAt time.Time
		hasExpiry := false
		expired := false

		switch {
		case c.MaxAge < 0:
			expired = true
		case c.MaxAge > 0:
			hasExpiry = true
			expiresAt = now.Add(time.Duration(c.MaxAge) * time.Second)
		case !c.Expires.IsZero():
			hasExpiry = true
			expiresAt = c.Expires
			if !expiresAt.After(now) {
				expired = true
			}
		}

		if expired {
			delete(s.entries, key)
			continue
		}

		if _, exists := s.entries[key]; !exists && len(s.entries) >= maxStickyCookieEntries {
			s.pruneExpiredLocked(now)
			for len(s.entries) >= maxStickyCookieEntries {
				s.evictOldestLocked()
			}
		}

		s.seq++
		s.entries[key] = cookieEntry{
			name:      c.Name,
			value:     c.Value,
			domain:    domain,
			hostOnly:  hostOnly,
			path:      path,
			secure:    c.Secure,
			expiresAt: expiresAt,
			hasExpiry: hasExpiry,
			createdAt: now,
			seq:       s.seq,
		}
	}
}

func (s *StickyCookieStore) pruneExpiredLocked(now time.Time) {
	for k, e := range s.entries {
		if e.hasExpiry && !e.expiresAt.After(now) {
			delete(s.entries, k)
		}
	}
}

func (s *StickyCookieStore) evictOldestLocked() {
	var oldestKey string
	var oldestEntry cookieEntry
	found := false
	for k, e := range s.entries {
		if !found || e.createdAt.Before(oldestEntry.createdAt) || (e.createdAt.Equal(oldestEntry.createdAt) && e.seq < oldestEntry.seq) {
			oldestKey = k
			oldestEntry = e
			found = true
		}
	}
	if found {
		delete(s.entries, oldestKey)
	}
}

func (s *StickyCookieStore) CookiesForRequest(reqURL *url.URL) map[string]string {
	if s == nil || reqURL == nil {
		return nil
	}
	reqHost := strings.ToLower(strings.TrimSpace(reqURL.Hostname()))
	if reqHost == "" {
		return nil
	}
	reqPath := reqURL.Path
	if reqPath == "" {
		reqPath = "/"
	}
	isSecure := strings.EqualFold(reqURL.Scheme, "https") || strings.EqualFold(reqURL.Scheme, "wss")
	now := s.now()

	s.mu.Lock()
	defer s.mu.Unlock()

	var matched []cookieEntry
	for k, e := range s.entries {
		if e.hasExpiry && !e.expiresAt.After(now) {
			delete(s.entries, k)
			continue
		}
		if e.secure && !isSecure {
			continue
		}
		if e.hostOnly {
			if reqHost != e.domain {
				continue
			}
		} else if !domainMatches(reqHost, e.domain) {
			continue
		}
		if !pathMatches(reqPath, e.path) {
			continue
		}
		matched = append(matched, e)
	}
	if len(matched) == 0 {
		return nil
	}
	sort.Slice(matched, func(i, j int) bool {
		if len(matched[i].path) != len(matched[j].path) {
			return len(matched[i].path) < len(matched[j].path)
		}
		return matched[i].createdAt.Before(matched[j].createdAt)
	})
	out := make(map[string]string, len(matched))
	for _, e := range matched {
		out[e.name] = e.value
	}
	return out
}

func (s *StickyCookieStore) Reset() {
	if s == nil {
		return
	}
	s.mu.Lock()
	clear(s.entries)
	s.mu.Unlock()
}

func (s *StickyCookieStore) Count() int {
	if s == nil {
		return 0
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, e := range s.entries {
		if e.hasExpiry && !e.expiresAt.After(now) {
			delete(s.entries, k)
		}
	}
	return len(s.entries)
}

func (s *StickyCookieStore) Names() []string {
	if s == nil {
		return nil
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := make(map[string]struct{}, len(s.entries))
	for k, e := range s.entries {
		if e.hasExpiry && !e.expiresAt.After(now) {
			delete(s.entries, k)
			continue
		}
		seen[e.name] = struct{}{}
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func domainMatches(host, domain string) bool {
	if host == domain {
		return true
	}
	if net.ParseIP(host) != nil {
		return false
	}
	return strings.HasSuffix(host, "."+domain)
}

func defaultCookiePath(reqPath string) string {
	if reqPath == "" || !strings.HasPrefix(reqPath, "/") {
		return "/"
	}
	if reqPath == "/" {
		return "/"
	}
	idx := strings.LastIndexByte(reqPath, '/')
	if idx <= 0 {
		return "/"
	}
	return reqPath[:idx]
}

func pathMatches(reqPath, cookiePath string) bool {
	if reqPath == cookiePath {
		return true
	}
	if !strings.HasPrefix(reqPath, cookiePath) {
		return false
	}
	if strings.HasSuffix(cookiePath, "/") {
		return true
	}
	return len(reqPath) > len(cookiePath) && reqPath[len(cookiePath)] == '/'
}
