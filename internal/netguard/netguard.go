package netguard

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

var (
	ErrInvalidLoopbackAddr = errors.New("invalid or non-loopback address")
	ErrInvalidLoopbackURL  = errors.New("invalid or non-loopback URL")
)

func hasControlOrSpace(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x20 || s[i] == 0x7f {
			return true
		}
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return true
		}
	}
	return false
}

func parseStrictPort(portStr string, allowZero bool) (int, bool) {
	if portStr == "" || len(portStr) > 5 {
		return 0, false
	}
	if len(portStr) > 1 && portStr[0] == '0' {
		return 0, false
	}
	for i := 0; i < len(portStr); i++ {
		if portStr[i] < '0' || portStr[i] > '9' {
			return 0, false
		}
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port > 65535 {
		return 0, false
	}
	if !allowZero && port == 0 {
		return 0, false
	}
	return port, true
}

// IsLoopbackHost reports whether host is a strict loopback hostname ("localhost", case-insensitive)
// or loopback IP address (127.0.0.0/8 or ::1 without IPv6 zone IDs or IPv4-mapped IPv6 ambiguity).
func IsLoopbackHost(host string) bool {
	if host == "" || hasControlOrSpace(host) {
		return false
	}
	if strings.ContainsAny(host, "%@/\\?#") {
		return false
	}
	if strings.HasPrefix(host, "[") || strings.HasSuffix(host, "]") {
		if !strings.HasPrefix(host, "[") || !strings.HasSuffix(host, "]") {
			return false
		}
		inner := host[1 : len(host)-1]
		addr, err := netip.ParseAddr(inner)
		return err == nil && addr.Is6() && !addr.Is4In6() && addr.Zone() == "" && addr.IsLoopback()
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	if err != nil || addr.Zone() != "" || addr.Is4In6() {
		return false
	}
	return addr.IsLoopback()
}

// ValidateLoopbackBindAddr validates a TCP listen host:port string for loopback-only binding.
// Port 0 is permitted for ephemeral kernel port assignment.
func ValidateLoopbackBindAddr(addr string) error {
	if addr == "" || hasControlOrSpace(addr) {
		return fmt.Errorf("%w: %q", ErrInvalidLoopbackAddr, addr)
	}
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("%w %q: %w", ErrInvalidLoopbackAddr, addr, err)
	}
	isIPv6 := strings.Contains(host, ":")
	if isIPv6 && !strings.HasPrefix(addr, "["+host+"]:") {
		return fmt.Errorf("%w: malformed IPv6 bracket syntax in %q", ErrInvalidLoopbackAddr, addr)
	}
	if !isIPv6 && strings.HasPrefix(addr, "[") {
		return fmt.Errorf("%w: non-IPv6 host must not be bracketed in %q", ErrInvalidLoopbackAddr, addr)
	}
	if !IsLoopbackHost(host) {
		return fmt.Errorf("%w: non-loopback host %q", ErrInvalidLoopbackAddr, host)
	}
	if _, ok := parseStrictPort(portStr, true); !ok {
		return fmt.Errorf("%w: invalid port %q", ErrInvalidLoopbackAddr, portStr)
	}
	return nil
}

// IsLoopbackHostHeader validates an HTTP Host header (with or without explicit port 1..65535)
// against loopback host rules.
func IsLoopbackHostHeader(hostHdr string) bool {
	h := strings.TrimSpace(hostHdr)
	if h == "" || hasControlOrSpace(h) {
		return false
	}
	if strings.ContainsAny(h, "%@/\\?#") {
		return false
	}
	if host, portStr, err := net.SplitHostPort(h); err == nil {
		isIPv6 := strings.Contains(host, ":")
		if isIPv6 && !strings.HasPrefix(h, "["+host+"]:") {
			return false
		}
		if !isIPv6 && strings.HasPrefix(h, "[") {
			return false
		}
		if _, ok := parseStrictPort(portStr, false); !ok {
			return false
		}
		return IsLoopbackHost(host)
	}
	// No port: either bracketed IPv6 "[::1]" or unbracketed IPv4 / "localhost".
	if strings.HasPrefix(h, "[") || strings.HasSuffix(h, "]") {
		return IsLoopbackHost(h)
	}
	if strings.Contains(h, ":") {
		return false
	}
	return IsLoopbackHost(h)
}

// IsLoopbackOrigin reports whether origin is a strict RFC 6454 http/https loopback Origin
// ("http(s)://<loopback>[:port]") with no userinfo, path, query, fragment, zone ID, or control chars.
func IsLoopbackOrigin(origin string) bool {
	if origin == "" || hasControlOrSpace(origin) {
		return false
	}
	if strings.ContainsAny(origin, "@\\?#%") {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	// Reject uppercase or non-canonical scheme characters where url.Parse lowercases Scheme.
	colonIdx := strings.IndexByte(origin, ':')
	if colonIdx <= 0 {
		return false
	}
	rawScheme := origin[:colonIdx]
	if !strings.EqualFold(rawScheme, "http") && !strings.EqualFold(rawScheme, "https") {
		return false
	}
	if !strings.HasPrefix(origin[colonIdx:], "://") {
		return false
	}
	if u.User != nil || u.Opaque != "" || u.Path != "" || u.RawPath != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	hostPart := origin[colonIdx+3:]
	if hostPart == "" || hostPart != u.Host {
		return false
	}
	return IsLoopbackHostHeader(u.Host)
}

// ValidateLoopbackHTTPURL validates a development loopback http:// base URL (allowing optional trailing "/")
// and returns the normalized URL without trailing slashes.
func ValidateLoopbackHTTPURL(raw string) (string, error) {
	if raw == "" || hasControlOrSpace(raw) {
		return "", ErrInvalidLoopbackURL
	}
	trimmed := strings.TrimSuffix(raw, "/")
	if strings.HasSuffix(trimmed, "/") || strings.ContainsAny(trimmed, "@\\?#%") {
		return "", ErrInvalidLoopbackURL
	}
	if !IsLoopbackOrigin(trimmed) {
		return "", ErrInvalidLoopbackURL
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme != "http" {
		return "", ErrInvalidLoopbackURL
	}
	return u.Scheme + "://" + u.Host, nil
}

func effectiveHTTPPort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	return "80"
}

// MatchesLoopbackDevOrigin reports whether an incoming HTTP Origin header matches the configured
// loopback http:// devOrigin (allowing an empty Origin header when devOrigin is active and valid).
func MatchesLoopbackDevOrigin(origin, devOrigin string) bool {
	normDev, err := ValidateLoopbackHTTPURL(strings.TrimSpace(devOrigin))
	if err != nil {
		return false
	}
	trimmedOrigin := strings.TrimSpace(origin)
	if trimmedOrigin == "" {
		return true
	}
	if !IsLoopbackOrigin(trimmedOrigin) {
		return false
	}
	ou, err := url.Parse(trimmedOrigin)
	if err != nil || ou.Scheme != "http" {
		return false
	}
	du, err := url.Parse(normDev)
	if err != nil || du.Scheme != "http" {
		return false
	}
	return effectiveHTTPPort(ou) == effectiveHTTPPort(du)
}

// LoopbackAddrPort extracts a valid port 1..65535 from a loopback host:port string, or returns 0.
func LoopbackAddrPort(addr string) int {
	trimmed := strings.TrimSpace(addr)
	if err := ValidateLoopbackBindAddr(trimmed); err != nil {
		return 0
	}
	_, portStr, err := net.SplitHostPort(trimmed)
	if err != nil {
		return 0
	}
	port, ok := parseStrictPort(portStr, false)
	if !ok {
		return 0
	}
	return port
}

// LoopbackURLPort extracts a valid port 1..65535 from a loopback http/https URL, or returns 0.
func LoopbackURLPort(raw string) int {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if !IsLoopbackOrigin(trimmed) {
		return 0
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return 0
	}
	return LoopbackAddrPort(u.Host)
}
