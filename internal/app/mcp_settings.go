package app

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"noone/internal/store"
)

func (s *Service) GetMCPNetworkSettings(ctx context.Context) (store.MCPNetworkSettings, error) {
	return s.store.GetMCPNetworkSettings(ctx)
}

func (s *Service) LookupMCPNetworkSettings(ctx context.Context) (store.MCPNetworkSettings, bool, error) {
	return s.store.LookupMCPNetworkSettings(ctx)
}

func (s *Service) HasActiveMCPToken(ctx context.Context) (bool, error) {
	now := time.Now().UTC()
	tokens, err := s.store.ListMCPTokens(ctx)
	if err != nil {
		return false, err
	}
	if len(tokens) > 0 {
		byID := make(map[string]store.MCPToken, len(tokens))
		for _, tok := range tokens {
			byID[tok.ID] = tok
		}
		for _, tok := range tokens {
			if isStoredMCPTokenActive(tok, byID, now) {
				return true, nil
			}
		}
	}
	cfg, err := s.GetMCPConfig(ctx)
	if err != nil || cfg == nil {
		return false, err
	}
	return cfg.Configured && cfg.Status == "active", nil
}

func (s *Service) UpdateMCPNetworkSettings(ctx context.Context, in store.MCPNetworkSettings) (store.MCPNetworkSettings, error) {
	norm, err := validateAndNormalizeMCPNetworkSettings(in)
	if err != nil {
		return store.MCPNetworkSettings{}, err
	}
	if err := s.store.SetMCPNetworkSettings(ctx, norm); err != nil {
		return store.MCPNetworkSettings{}, err
	}
	s.logActivityWithDetails(ctx, AdminActor(), "settings.mcp_network.update", "", "", "allow", "ok", &store.ActivityDetails{
		Summary: "Updated MCP network settings",
		Params: map[string]any{
			"listen_addr":             norm.ListenAddr,
			"auto_start":              norm.AutoStart,
			"allow_container_hosts":   norm.AllowContainerHosts,
			"allowed_hosts":           norm.AllowedHosts,
			"allowed_origins":         norm.AllowedOrigins,
			"allow_non_loopback_bind": norm.AllowNonLoopbackBind,
		},
		Result: map[string]any{
			"updated": true,
		},
		HighRisk: norm.AllowNonLoopbackBind,
	})
	return norm, nil
}

func isPersistableMCPListenAddr(trimmed string) bool {
	if trimmed == "" {
		return false
	}
	_, portStr, err := net.SplitHostPort(trimmed)
	if err != nil {
		return false
	}
	port, err := parseStrictPort(portStr, true)
	return err == nil && port != 0
}

func tryNormalizeMCPNetworkSettings(in store.MCPNetworkSettings) (store.MCPNetworkSettings, bool) {
	norm, err := validateAndNormalizeMCPNetworkSettings(in)
	return norm, err == nil
}

func (s *Service) PersistMCPListenAddr(ctx context.Context, addr string) error {
	trimmed := strings.TrimSpace(addr)
	if !isPersistableMCPListenAddr(trimmed) {
		return nil
	}
	cur, err := s.GetMCPNetworkSettings(ctx)
	if err != nil {
		return err
	}
	cur.ListenAddr = trimmed
	norm, ok := tryNormalizeMCPNetworkSettings(cur)
	if !ok {
		return nil
	}
	return s.store.SetMCPNetworkSettings(ctx, norm)
}

func validateAndNormalizeMCPNetworkSettings(in store.MCPNetworkSettings) (store.MCPNetworkSettings, error) {
	if hasDisallowedControlChars(in.ListenAddr) {
		return store.MCPNetworkSettings{}, fmt.Errorf("%w: invalid listen_addr %q", ErrInvalidInput, in.ListenAddr)
	}
	rawAddr := strings.TrimSpace(in.ListenAddr)
	host, portStr, err := net.SplitHostPort(rawAddr)
	if err != nil {
		return store.MCPNetworkSettings{}, fmt.Errorf("%w: invalid listen_addr %q: %w", ErrInvalidInput, in.ListenAddr, err)
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return store.MCPNetworkSettings{}, fmt.Errorf("%w: listen_addr host is required", ErrInvalidInput)
	}
	for _, r := range host {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return store.MCPNetworkSettings{}, fmt.Errorf("%w: invalid listen_addr host %q", ErrInvalidInput, host)
		}
	}
	if strings.ContainsAny(host, "/*?#@\\[]") {
		return store.MCPNetworkSettings{}, fmt.Errorf("%w: invalid listen_addr host %q", ErrInvalidInput, host)
	}
	port, err := parseStrictPort(portStr, true)
	if err != nil {
		return store.MCPNetworkSettings{}, fmt.Errorf("%w: invalid listen_addr port in %q", ErrInvalidInput, in.ListenAddr)
	}

	normHosts, err := normalizeMCPAllowedHosts(in.AllowedHosts)
	if err != nil {
		return store.MCPNetworkSettings{}, err
	}
	normOrigins, err := normalizeMCPAllowedOrigins(in.AllowedOrigins)
	if err != nil {
		return store.MCPNetworkSettings{}, err
	}

	if !in.AllowNonLoopbackBind && !isLoopbackMCPHost(host) {
		return store.MCPNetworkSettings{}, fmt.Errorf("%w: non-loopback listen address %q requires allow_non_loopback_bind", ErrInvalidInput, in.ListenAddr)
	}
	if in.AllowNonLoopbackBind && isUnspecifiedMCPHost(host) && !in.AllowContainerHosts && len(normHosts) == 0 {
		return store.MCPNetworkSettings{}, fmt.Errorf("%w: wildcard non-loopback listen address requires explicit allowed_hosts or allow_container_hosts", ErrInvalidInput)
	}

	normHost := strings.ToLower(host)
	if addr, parseErr := netip.ParseAddr(host); parseErr == nil && addr.Is6() && addr.Zone() == "" {
		normHost = addr.String()
	}
	normAddr := net.JoinHostPort(normHost, strconv.Itoa(port))

	return store.MCPNetworkSettings{
		ListenAddr:           normAddr,
		AutoStart:            in.AutoStart,
		AllowContainerHosts:  in.AllowContainerHosts,
		AllowedHosts:         normHosts,
		AllowedOrigins:       normOrigins,
		AllowNonLoopbackBind: in.AllowNonLoopbackBind,
	}, nil
}

func isLoopbackMCPHost(host string) bool {
	h := strings.TrimSpace(host)
	if h == "127.0.0.1" || strings.EqualFold(h, "localhost") || h == "::1" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func isUnspecifiedMCPHost(host string) bool {
	h := strings.TrimSpace(host)
	if h == "0.0.0.0" || h == "::" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsUnspecified()
}

func parseStrictPort(portStr string, allowZero bool) (int, error) {
	if portStr == "" || strings.HasPrefix(portStr, "+") || strings.HasPrefix(portStr, "-") {
		return 0, fmt.Errorf("invalid port %q", portStr)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return 0, err
	}
	minPort := 1
	if allowZero {
		minPort = 0
	}
	if port < minPort || port > 65535 {
		return 0, fmt.Errorf("port %d out of range", port)
	}
	return port, nil
}

func hasDisallowedControlChars(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) && r != '\t' {
			return true
		}
	}
	return false
}

func normalizeMCPAllowedHosts(hosts []string) ([]string, error) {
	out := make([]string, 0, len(hosts))
	seen := make(map[string]bool, len(hosts))
	for _, raw := range hosts {
		if hasDisallowedControlChars(raw) {
			return nil, fmt.Errorf("%w: allowed_hosts entry contains control characters", ErrInvalidInput)
		}
		h := strings.TrimSpace(raw)
		if h == "" {
			continue
		}
		for _, r := range h {
			if unicode.IsSpace(r) || unicode.IsControl(r) {
				return nil, fmt.Errorf("%w: allowed_hosts entry %q contains whitespace or control characters", ErrInvalidInput, raw)
			}
		}
		h = strings.ToLower(h)
		if strings.Contains(h, "://") || strings.ContainsAny(h, "/*?#@\\") {
			return nil, fmt.Errorf("%w: allowed_hosts entry %q must be a bare host without scheme, wildcard, or path", ErrInvalidInput, raw)
		}
		if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
			inner := h[1 : len(h)-1]
			addr, err := netip.ParseAddr(inner)
			if err != nil || !addr.Is6() || addr.Zone() != "" {
				return nil, fmt.Errorf("%w: invalid IPv6 literal %q in allowed_hosts", ErrInvalidInput, raw)
			}
			h = addr.String()
		}
		if strings.ContainsAny(h, "[]") {
			return nil, fmt.Errorf("%w: invalid brackets in allowed_hosts entry %q", ErrInvalidInput, raw)
		}
		if strings.Contains(h, ":") {
			addr, err := netip.ParseAddr(h)
			if err != nil || !addr.Is6() || addr.Zone() != "" {
				return nil, fmt.Errorf("%w: allowed_hosts entry %q must not include scheme or port", ErrInvalidInput, raw)
			}
			h = addr.String()
		}
		if !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	return out, nil
}

func normalizeMCPAllowedOrigins(origins []string) ([]string, error) {
	out := make([]string, 0, len(origins))
	seen := make(map[string]bool, len(origins))
	for _, raw := range origins {
		if hasDisallowedControlChars(raw) {
			return nil, fmt.Errorf("%w: allowed_origins entry contains control characters", ErrInvalidInput)
		}
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		for _, r := range trimmed {
			if unicode.IsSpace(r) || unicode.IsControl(r) {
				return nil, fmt.Errorf("%w: allowed_origins entry %q contains whitespace or control characters", ErrInvalidInput, raw)
			}
		}
		if strings.ContainsAny(trimmed, "?#*\\") {
			return nil, fmt.Errorf("%w: allowed_origins entry %q must not contain query, fragment, or wildcard", ErrInvalidInput, raw)
		}
		u, err := url.Parse(trimmed)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid origin %q: %w", ErrInvalidInput, raw, err)
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme != "http" && scheme != "https" {
			return nil, fmt.Errorf("%w: allowed_origins entry %q must use http or https scheme", ErrInvalidInput, raw)
		}
		if u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			return nil, fmt.Errorf("%w: allowed_origins entry %q must not include credentials, query, or fragment", ErrInvalidInput, raw)
		}
		if u.Path != "" && u.Path != "/" {
			return nil, fmt.Errorf("%w: allowed_origins entry %q must not include a path", ErrInvalidInput, raw)
		}
		if u.Host == "" || u.Hostname() == "" {
			return nil, fmt.Errorf("%w: allowed_origins entry %q must include a host", ErrInvalidInput, raw)
		}

		var normHostPort string
		switch {
		case strings.HasPrefix(u.Host, "["):
			if strings.HasSuffix(u.Host, "]") {
				inner := u.Host[1 : len(u.Host)-1]
				addr, parseErr := netip.ParseAddr(inner)
				if parseErr != nil || !addr.Is6() || addr.Zone() != "" {
					return nil, fmt.Errorf("%w: invalid IPv6 host in origin %q", ErrInvalidInput, raw)
				}
				normHostPort = "[" + addr.String() + "]"
			} else {
				sh, sp, splitErr := net.SplitHostPort(u.Host)
				if splitErr != nil {
					return nil, fmt.Errorf("%w: invalid host:port in origin %q", ErrInvalidInput, raw)
				}
				addr, parseErr := netip.ParseAddr(sh)
				if parseErr != nil || !addr.Is6() || addr.Zone() != "" {
					return nil, fmt.Errorf("%w: invalid IPv6 host in origin %q", ErrInvalidInput, raw)
				}
				port, portErr := parseStrictPort(sp, false)
				if portErr != nil {
					return nil, fmt.Errorf("%w: invalid port in origin %q", ErrInvalidInput, raw)
				}
				normHostPort = net.JoinHostPort(addr.String(), strconv.Itoa(port))
			}
		case strings.Contains(u.Host, ":"):
			sh, sp, splitErr := net.SplitHostPort(u.Host)
			if splitErr != nil || sh == "" || strings.ContainsAny(sh, "[]") {
				return nil, fmt.Errorf("%w: invalid host:port in origin %q", ErrInvalidInput, raw)
			}
			port, portErr := parseStrictPort(sp, false)
			if portErr != nil {
				return nil, fmt.Errorf("%w: invalid port in origin %q", ErrInvalidInput, raw)
			}
			normHostPort = net.JoinHostPort(strings.ToLower(sh), strconv.Itoa(port))
		default:
			if strings.ContainsAny(u.Host, "[]") {
				return nil, fmt.Errorf("%w: invalid brackets in origin %q", ErrInvalidInput, raw)
			}
			normHostPort = strings.ToLower(u.Host)
		}

		normOrigin := scheme + "://" + normHostPort
		if !seen[normOrigin] {
			seen[normOrigin] = true
			out = append(out, normOrigin)
		}
	}
	return out, nil
}
