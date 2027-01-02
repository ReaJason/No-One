package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode"

	"noone/internal/sqlitedb"
)

const (
	TunnelPolicyModeAllowAll  = "allow_all"
	TunnelPolicyModeAllowlist = "allowlist"
	TunnelPolicyModeDenylist  = "denylist"

	DefaultTunnelConnectTimeoutMS = 15000
	MinTunnelConnectTimeoutMS     = 1000
	MaxTunnelConnectTimeoutMS     = 120000

	DefaultTunnelIdleTimeoutMS = 300000
	MinTunnelIdleTimeoutMS     = 10000
	MaxTunnelIdleTimeoutMS     = 3600000

	DefaultTunnelMaxHopDepth = 4
	MinTunnelMaxHopDepth     = 1
	MaxTunnelMaxHopDepth     = 8

	DefaultTunnelGlobalMaxStreams = 512
	MinTunnelGlobalMaxStreams     = 16
	MaxTunnelGlobalMaxStreams     = 4096

	DefaultTunnelAutoUpgradeSiteProxy = true

	DefaultTunnelDrainTimeoutMS = 30000
	MinTunnelDrainTimeoutMS     = 1000
	MaxTunnelDrainTimeoutMS     = 120000

	DefaultSiteTunnelMaxConcurrentStreams = 64
	MinSiteTunnelMaxConcurrentStreams     = 1
	MaxSiteTunnelMaxConcurrentStreams     = 4096

	DefaultSiteTunnelMaxStreamsPerClient = 32
	MinSiteTunnelMaxStreamsPerClient     = 1

	MinTunnelProxyListenPort      = 0
	MaxTunnelProxyListenPort      = 65535
	MaxTunnelProxyCredentialBytes = 255
)

type SiteRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ProxyRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type SiteInUseAsProxyError struct {
	SiteID             string     `json:"site_id"`
	ReferencingSites   []SiteRef  `json:"referencing_sites"`
	ReferencingProxies []ProxyRef `json:"referencing_proxies"`
}

func (e *SiteInUseAsProxyError) Error() string {
	return fmt.Sprintf(
		"%s: site %s is referenced by %d site(s) and %d tunnel proxy(ies)",
		ErrSiteInUseAsProxy.Error(),
		e.SiteID,
		len(e.ReferencingSites),
		len(e.ReferencingProxies),
	)
}

func (e *SiteInUseAsProxyError) Unwrap() error {
	return ErrSiteInUseAsProxy
}

func (e *SiteInUseAsProxyError) ErrorCode() string {
	if e == nil {
		return ""
	}
	return "site_in_use_as_proxy"
}

type SiteTunnelPolicy struct {
	SiteID               string `json:"site_id"`
	PolicyMode           string `json:"policy_mode"`
	RulesJSON            string `json:"rules_json"`
	MaxConcurrentStreams int    `json:"max_concurrent_streams"`
	MaxStreamsPerClient  int    `json:"max_streams_per_client"`
	UpdatedAt            string `json:"updated_at"`
}

type TunnelSettings struct {
	DefaultConnectTimeoutMS int      `json:"default_connect_timeout_ms"`
	DefaultIdleTimeoutMS    int      `json:"default_idle_timeout_ms"`
	MaxHopDepth             int      `json:"max_hop_depth"`
	GlobalMaxStreams        int      `json:"global_max_streams"`
	AutoUpgradeSiteProxy    bool     `json:"auto_upgrade_site_proxy"`
	DrainTimeoutMS          int      `json:"drain_timeout_ms"`
	AllowedListenHosts      []string `json:"allowed_listen_hosts"`
	UpdatedAt               string   `json:"updated_at"`
}

type TunnelProxy struct {
	ID                   string `json:"id"`
	Name                 string `json:"name"`
	OutletSiteID         string `json:"outlet_site_id"`
	ListenHost           string `json:"listen_host"`
	ListenPort           int    `json:"listen_port"`
	AutoStart            bool   `json:"auto_start"`
	ConnectTimeoutMS     int    `json:"connect_timeout_ms"`
	IdleTimeoutMS        int    `json:"idle_timeout_ms"`
	MaxConcurrentStreams int    `json:"max_concurrent_streams"`
	ProxyUsername        string `json:"proxy_username,omitempty"`
	ProxyPassword        string `json:"proxy_password,omitempty"`
	OwnerTokenID         string `json:"owner_token_id,omitempty"`
	CreatedAt            string `json:"created_at"`
	UpdatedAt            string `json:"updated_at"`
}

type ReverseTunnel struct {
	ID              string `json:"id"`
	SiteID          string `json:"site_id"`
	Name            string `json:"name"`
	RemoteBindHost  string `json:"remote_bind_host"`
	RemoteBindPort  int    `json:"remote_bind_port"`
	LocalTargetHost string `json:"local_target_host"`
	LocalTargetPort int    `json:"local_target_port"`
	Enabled         bool   `json:"enabled"`
	CreatedAt       string `json:"created_at"`
}

func DefaultTunnelSettings() TunnelSettings {
	return TunnelSettings{
		DefaultConnectTimeoutMS: DefaultTunnelConnectTimeoutMS,
		DefaultIdleTimeoutMS:    DefaultTunnelIdleTimeoutMS,
		MaxHopDepth:             DefaultTunnelMaxHopDepth,
		GlobalMaxStreams:        DefaultTunnelGlobalMaxStreams,
		AutoUpgradeSiteProxy:    DefaultTunnelAutoUpgradeSiteProxy,
		DrainTimeoutMS:          DefaultTunnelDrainTimeoutMS,
		AllowedListenHosts:      []string{},
	}
}

func DefaultSiteTunnelPolicy(siteID string) SiteTunnelPolicy {
	return SiteTunnelPolicy{
		SiteID:               strings.TrimSpace(siteID),
		PolicyMode:           TunnelPolicyModeAllowAll,
		RulesJSON:            "[]",
		MaxConcurrentStreams: DefaultSiteTunnelMaxConcurrentStreams,
		MaxStreamsPerClient:  DefaultSiteTunnelMaxStreamsPerClient,
	}
}

func ValidateTunnelPolicyMode(mode string) error {
	switch mode {
	case TunnelPolicyModeAllowAll, TunnelPolicyModeAllowlist, TunnelPolicyModeDenylist:
		return nil
	default:
		return fmt.Errorf("store: invalid tunnel policy mode %q", mode)
	}
}

func IsLoopbackTunnelListenHost(host string) bool {
	return host == "127.0.0.1" || host == "::1"
}

func parseTunnelAllowedBridgeIP(raw string) (netip.Addr, error) {
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("store: invalid tunnel allowed listen host %q: must be a literal IP address", raw)
	}
	if addr.Zone() != "" {
		return netip.Addr{}, fmt.Errorf("store: invalid tunnel allowed listen host %q: IPv6 zone is not allowed", raw)
	}
	if addr.Is4In6() {
		return netip.Addr{}, fmt.Errorf("store: invalid tunnel allowed listen host %q: IPv4-mapped IPv6 literal is not allowed", raw)
	}
	if addr.IsUnspecified() {
		return netip.Addr{}, fmt.Errorf("store: invalid tunnel allowed listen host %q: wildcard/unspecified address is not allowed", raw)
	}
	if addr.IsMulticast() {
		return netip.Addr{}, fmt.Errorf("store: invalid tunnel allowed listen host %q: multicast address is not allowed", raw)
	}
	if addr.Is4() && addr == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return netip.Addr{}, fmt.Errorf("store: invalid tunnel allowed listen host %q: broadcast address is not allowed", raw)
	}
	return addr, nil
}

func NormalizeTunnelAllowedListenHosts(hosts []string) ([]string, error) {
	out := []string{}
	seen := make(map[string]struct{}, len(hosts))
	for _, raw := range hosts {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		addr, err := parseTunnelAllowedBridgeIP(trimmed)
		if err != nil {
			return nil, err
		}
		canonical := addr.String()
		if IsLoopbackTunnelListenHost(canonical) {
			continue
		}
		if _, exists := seen[canonical]; exists {
			continue
		}
		seen[canonical] = struct{}{}
		out = append(out, canonical)
	}
	return out, nil
}

func containsTunnelCredentialControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func ValidateTunnelProxyCredentials(username, password string, requireNonEmpty bool) error {
	if (username == "") != (password == "") {
		return errors.New("store: tunnel proxy proxy_username and proxy_password must both be set or both be empty")
	}
	if requireNonEmpty && (username == "" || password == "") {
		return errors.New("store: non-loopback tunnel proxy listen_host requires non-empty proxy_username and proxy_password")
	}
	if username == "" && password == "" {
		return nil
	}
	if len(username) > MaxTunnelProxyCredentialBytes {
		return fmt.Errorf("store: tunnel proxy proxy_username length %d exceeds %d bytes", len(username), MaxTunnelProxyCredentialBytes)
	}
	if len(password) > MaxTunnelProxyCredentialBytes {
		return fmt.Errorf("store: tunnel proxy proxy_password length %d exceeds %d bytes", len(password), MaxTunnelProxyCredentialBytes)
	}
	if strings.Contains(username, ":") {
		return errors.New("store: tunnel proxy proxy_username must not contain ':'")
	}
	if containsTunnelCredentialControlChar(username) {
		return errors.New("store: tunnel proxy proxy_username must not contain control characters")
	}
	if containsTunnelCredentialControlChar(password) {
		return errors.New("store: tunnel proxy proxy_password must not contain control characters")
	}
	return nil
}

func ValidateTunnelListenHost(host string) error {
	if !IsLoopbackTunnelListenHost(host) {
		return fmt.Errorf("store: tunnel proxy listen_host %q must be 127.0.0.1 or ::1", host)
	}
	return nil
}

func validateTunnelListenHostWithAllowed(host string, allowedHosts []string) error {
	if IsLoopbackTunnelListenHost(host) {
		return nil
	}
	if host == "" || host != strings.TrimSpace(host) {
		return fmt.Errorf("store: tunnel proxy listen_host %q must be 127.0.0.1, ::1, or an allowed literal IP", host)
	}
	addr, err := parseTunnelAllowedBridgeIP(host)
	if err != nil {
		return fmt.Errorf("store: tunnel proxy listen_host %q is invalid: %w", host, err)
	}
	normAllowed, err := NormalizeTunnelAllowedListenHosts(allowedHosts)
	if err != nil {
		return err
	}
	if !slices.Contains(normAllowed, addr.String()) {
		return fmt.Errorf("store: tunnel proxy listen_host %q is not in allowed_listen_hosts", host)
	}
	return nil
}

func ValidateTunnelSettings(settings TunnelSettings) error {
	if settings.DefaultConnectTimeoutMS < MinTunnelConnectTimeoutMS || settings.DefaultConnectTimeoutMS > MaxTunnelConnectTimeoutMS {
		return fmt.Errorf("store: default_connect_timeout_ms %d must be in [%d, %d]",
			settings.DefaultConnectTimeoutMS, MinTunnelConnectTimeoutMS, MaxTunnelConnectTimeoutMS)
	}
	if settings.DefaultIdleTimeoutMS < MinTunnelIdleTimeoutMS || settings.DefaultIdleTimeoutMS > MaxTunnelIdleTimeoutMS {
		return fmt.Errorf("store: default_idle_timeout_ms %d must be in [%d, %d]",
			settings.DefaultIdleTimeoutMS, MinTunnelIdleTimeoutMS, MaxTunnelIdleTimeoutMS)
	}
	if settings.MaxHopDepth < MinTunnelMaxHopDepth || settings.MaxHopDepth > MaxTunnelMaxHopDepth {
		return fmt.Errorf("store: max_hop_depth %d must be in [%d, %d]",
			settings.MaxHopDepth, MinTunnelMaxHopDepth, MaxTunnelMaxHopDepth)
	}
	if settings.GlobalMaxStreams < MinTunnelGlobalMaxStreams || settings.GlobalMaxStreams > MaxTunnelGlobalMaxStreams {
		return fmt.Errorf("store: global_max_streams %d must be in [%d, %d]",
			settings.GlobalMaxStreams, MinTunnelGlobalMaxStreams, MaxTunnelGlobalMaxStreams)
	}
	if settings.DrainTimeoutMS < MinTunnelDrainTimeoutMS || settings.DrainTimeoutMS > MaxTunnelDrainTimeoutMS {
		return fmt.Errorf("store: drain_timeout_ms %d must be in [%d, %d]",
			settings.DrainTimeoutMS, MinTunnelDrainTimeoutMS, MaxTunnelDrainTimeoutMS)
	}
	if _, err := NormalizeTunnelAllowedListenHosts(settings.AllowedListenHosts); err != nil {
		return err
	}
	return nil
}

func validateJSONArrayString(raw string) error {
	var items []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return err
	}
	if items == nil {
		return errors.New("expected JSON array")
	}
	return nil
}

func ValidateSiteTunnelPolicy(policy SiteTunnelPolicy) error {
	if strings.TrimSpace(policy.SiteID) == "" {
		return errors.New("store: site tunnel policy site_id is required")
	}
	if err := ValidateTunnelPolicyMode(policy.PolicyMode); err != nil {
		return err
	}
	rulesJSON := strings.TrimSpace(policy.RulesJSON)
	if rulesJSON == "" {
		rulesJSON = "[]"
	}
	if err := validateJSONArrayString(rulesJSON); err != nil {
		return fmt.Errorf("store: invalid site tunnel policy rules_json: %w", err)
	}
	if policy.MaxConcurrentStreams < MinSiteTunnelMaxConcurrentStreams || policy.MaxConcurrentStreams > MaxSiteTunnelMaxConcurrentStreams {
		return fmt.Errorf("store: max_concurrent_streams %d must be in [%d, %d]",
			policy.MaxConcurrentStreams, MinSiteTunnelMaxConcurrentStreams, MaxSiteTunnelMaxConcurrentStreams)
	}
	if policy.MaxStreamsPerClient < MinSiteTunnelMaxStreamsPerClient || policy.MaxStreamsPerClient > policy.MaxConcurrentStreams {
		return fmt.Errorf("store: max_streams_per_client %d must be in [%d, %d]",
			policy.MaxStreamsPerClient, MinSiteTunnelMaxStreamsPerClient, policy.MaxConcurrentStreams)
	}
	return nil
}

func ValidateTunnelProxy(proxy TunnelProxy) error {
	return ValidateTunnelProxyWithAllowedHosts(proxy, nil)
}

func ValidateTunnelProxyWithAllowedHosts(proxy TunnelProxy, allowedHosts []string) error {
	if strings.TrimSpace(proxy.ID) == "" {
		return errors.New("store: tunnel proxy id is required")
	}
	if strings.TrimSpace(proxy.Name) == "" {
		return errors.New("store: tunnel proxy name is required")
	}
	if strings.TrimSpace(proxy.OutletSiteID) == "" {
		return errors.New("store: tunnel proxy outlet_site_id is required")
	}
	if err := validateTunnelListenHostWithAllowed(proxy.ListenHost, allowedHosts); err != nil {
		return err
	}
	if err := ValidateTunnelProxyCredentials(proxy.ProxyUsername, proxy.ProxyPassword, !IsLoopbackTunnelListenHost(proxy.ListenHost)); err != nil {
		return err
	}
	if proxy.ListenPort < MinTunnelProxyListenPort || proxy.ListenPort > MaxTunnelProxyListenPort {
		return fmt.Errorf("store: tunnel proxy listen_port %d must be in [%d, %d]",
			proxy.ListenPort, MinTunnelProxyListenPort, MaxTunnelProxyListenPort)
	}
	if proxy.ConnectTimeoutMS < MinTunnelConnectTimeoutMS || proxy.ConnectTimeoutMS > MaxTunnelConnectTimeoutMS {
		return fmt.Errorf("store: tunnel proxy connect_timeout_ms %d must be in [%d, %d]",
			proxy.ConnectTimeoutMS, MinTunnelConnectTimeoutMS, MaxTunnelConnectTimeoutMS)
	}
	if proxy.IdleTimeoutMS < MinTunnelIdleTimeoutMS || proxy.IdleTimeoutMS > MaxTunnelIdleTimeoutMS {
		return fmt.Errorf("store: tunnel proxy idle_timeout_ms %d must be in [%d, %d]",
			proxy.IdleTimeoutMS, MinTunnelIdleTimeoutMS, MaxTunnelIdleTimeoutMS)
	}
	if proxy.MaxConcurrentStreams < MinSiteTunnelMaxConcurrentStreams || proxy.MaxConcurrentStreams > MaxSiteTunnelMaxConcurrentStreams {
		return fmt.Errorf("store: tunnel proxy max_concurrent_streams %d must be in [%d, %d]",
			proxy.MaxConcurrentStreams, MinSiteTunnelMaxConcurrentStreams, MaxSiteTunnelMaxConcurrentStreams)
	}
	return nil
}

func (s *Store) migrateTunnelTables() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS site_tunnel_policies (
			site_id TEXT PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,
			policy_mode TEXT NOT NULL DEFAULT 'allow_all' CHECK(policy_mode IN ('allow_all','allowlist','denylist')),
			rules_json TEXT NOT NULL DEFAULT '[]',
			max_concurrent_streams INTEGER NOT NULL DEFAULT 64,
			max_streams_per_client INTEGER NOT NULL DEFAULT 32,
			updated_at DATETIME NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS tunnel_settings (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			default_connect_timeout_ms INTEGER NOT NULL DEFAULT 15000,
			default_idle_timeout_ms INTEGER NOT NULL DEFAULT 300000,
			max_hop_depth INTEGER NOT NULL DEFAULT 4,
			global_max_streams INTEGER NOT NULL DEFAULT 512,
			auto_upgrade_site_proxy INTEGER NOT NULL DEFAULT 1,
			drain_timeout_ms INTEGER NOT NULL DEFAULT 30000,
			allowed_listen_hosts_json TEXT NOT NULL DEFAULT '[]',
			updated_at DATETIME NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS tunnel_proxies (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			outlet_site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE RESTRICT,
			listen_host TEXT NOT NULL,
			listen_port INTEGER NOT NULL,
			auto_start INTEGER NOT NULL DEFAULT 0,
			connect_timeout_ms INTEGER NOT NULL,
			idle_timeout_ms INTEGER NOT NULL,
			max_concurrent_streams INTEGER NOT NULL,
			proxy_username TEXT NOT NULL DEFAULT '',
			proxy_password TEXT NOT NULL DEFAULT '',
			owner_token_id TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_tunnel_proxies_outlet_site_id
			ON tunnel_proxies(outlet_site_id);`,
		`CREATE TABLE IF NOT EXISTS reverse_tunnels (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			remote_bind_host TEXT NOT NULL DEFAULT '0.0.0.0',
			remote_bind_port INTEGER NOT NULL,
			local_target_host TEXT NOT NULL,
			local_target_port INTEGER NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_reverse_tunnels_site_id
			ON reverse_tunnels(site_id);`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate tunnel table failed: %w", err)
		}
	}
	if err := s.ensureColumn("tunnel_proxies", "proxy_username", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := s.ensureColumn("tunnel_proxies", "proxy_password", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := s.ensureColumn("tunnel_proxies", "owner_token_id", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_tunnel_proxies_owner_token_id ON tunnel_proxies(owner_token_id);`); err != nil {
		return fmt.Errorf("create idx_tunnel_proxies_owner_token_id: %w", err)
	}
	if err := s.ensureColumn("tunnel_settings", "allowed_listen_hosts_json", "TEXT NOT NULL DEFAULT '[]'"); err != nil {
		return err
	}

	now := normalizeSQLiteTimestamp(time.Now().UTC().Format(time.RFC3339Nano))
	defaults := DefaultTunnelSettings()
	if _, err := s.db.Exec(
		`INSERT OR IGNORE INTO tunnel_settings
		 (id, default_connect_timeout_ms, default_idle_timeout_ms, max_hop_depth, global_max_streams, auto_upgrade_site_proxy, drain_timeout_ms, allowed_listen_hosts_json, updated_at)
		 VALUES (1, ?, ?, ?, ?, ?, ?, '[]', ?)`,
		defaults.DefaultConnectTimeoutMS,
		defaults.DefaultIdleTimeoutMS,
		defaults.MaxHopDepth,
		defaults.GlobalMaxStreams,
		boolToInt(defaults.AutoUpgradeSiteProxy),
		defaults.DrainTimeoutMS,
		now,
	); err != nil {
		return fmt.Errorf("seed default tunnel_settings: %w", err)
	}
	return nil
}

// ==================== Tunnel Settings ====================

func (s *Store) GetTunnelSettings(ctx context.Context) (*TunnelSettings, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT default_connect_timeout_ms, default_idle_timeout_ms, max_hop_depth, global_max_streams, auto_upgrade_site_proxy, drain_timeout_ms, allowed_listen_hosts_json, updated_at
		 FROM tunnel_settings WHERE id = 1`,
	)
	var cfg TunnelSettings
	var autoUpgrade int
	var allowedHostsJSON string
	err := row.Scan(
		&cfg.DefaultConnectTimeoutMS,
		&cfg.DefaultIdleTimeoutMS,
		&cfg.MaxHopDepth,
		&cfg.GlobalMaxStreams,
		&autoUpgrade,
		&cfg.DrainTimeoutMS,
		&allowedHostsJSON,
		&cfg.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		defaults := DefaultTunnelSettings()
		return &defaults, nil
	}
	if err != nil {
		return nil, err
	}
	trimmedJSON := strings.TrimSpace(allowedHostsJSON)
	if trimmedJSON == "" || trimmedJSON == "null" {
		cfg.AllowedListenHosts = []string{}
	} else {
		var rawHosts []string
		if err := json.Unmarshal([]byte(trimmedJSON), &rawHosts); err != nil {
			return nil, fmt.Errorf("invalid tunnel_settings allowed_listen_hosts_json: %w", err)
		}
		normHosts, err := NormalizeTunnelAllowedListenHosts(rawHosts)
		if err != nil {
			return nil, fmt.Errorf("invalid tunnel_settings allowed_listen_hosts_json: %w", err)
		}
		cfg.AllowedListenHosts = normHosts
	}
	cfg.AutoUpgradeSiteProxy = autoUpgrade != 0
	cfg.UpdatedAt = normalizeSQLiteTimestamp(cfg.UpdatedAt)
	return &cfg, nil
}

func (s *Store) UpsertTunnelSettings(ctx context.Context, settings TunnelSettings) (*TunnelSettings, error) {
	if err := ValidateTunnelSettings(settings); err != nil {
		return nil, err
	}
	normHosts, err := NormalizeTunnelAllowedListenHosts(settings.AllowedListenHosts)
	if err != nil {
		return nil, err
	}
	settings.AllowedListenHosts = normHosts
	allowedHostsBytes, err := json.Marshal(normHosts)
	if err != nil {
		return nil, err
	}
	settings.UpdatedAt = normalizeSQLiteTimestamp(time.Now().UTC().Format(time.RFC3339Nano))
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO tunnel_settings
		 (id, default_connect_timeout_ms, default_idle_timeout_ms, max_hop_depth, global_max_streams, auto_upgrade_site_proxy, drain_timeout_ms, allowed_listen_hosts_json, updated_at)
		 VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		   default_connect_timeout_ms = excluded.default_connect_timeout_ms,
		   default_idle_timeout_ms = excluded.default_idle_timeout_ms,
		   max_hop_depth = excluded.max_hop_depth,
		   global_max_streams = excluded.global_max_streams,
		   auto_upgrade_site_proxy = excluded.auto_upgrade_site_proxy,
		   drain_timeout_ms = excluded.drain_timeout_ms,
		   allowed_listen_hosts_json = excluded.allowed_listen_hosts_json,
		   updated_at = excluded.updated_at`,
		settings.DefaultConnectTimeoutMS,
		settings.DefaultIdleTimeoutMS,
		settings.MaxHopDepth,
		settings.GlobalMaxStreams,
		boolToInt(settings.AutoUpgradeSiteProxy),
		settings.DrainTimeoutMS,
		string(allowedHostsBytes),
		settings.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &settings, nil
}

// ==================== Site Tunnel Policies ====================

func scanSiteTunnelPolicy(sc rowScanner) (*SiteTunnelPolicy, error) {
	var p SiteTunnelPolicy
	err := sc.Scan(
		&p.SiteID,
		&p.PolicyMode,
		&p.RulesJSON,
		&p.MaxConcurrentStreams,
		&p.MaxStreamsPerClient,
		&p.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := validateJSONArrayString(p.RulesJSON); err != nil {
		return nil, fmt.Errorf("invalid site_tunnel_policies rules_json for site %s: %w", p.SiteID, err)
	}
	p.UpdatedAt = normalizeSQLiteTimestamp(p.UpdatedAt)
	return &p, nil
}

func (s *Store) GetSiteTunnelPolicy(ctx context.Context, siteID string) (*SiteTunnelPolicy, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT site_id, policy_mode, rules_json, max_concurrent_streams, max_streams_per_client, updated_at
		 FROM site_tunnel_policies WHERE site_id = ?`,
		strings.TrimSpace(siteID),
	)
	return scanSiteTunnelPolicy(row)
}

func (s *Store) ListSiteTunnelPolicies(ctx context.Context) ([]SiteTunnelPolicy, error) {
	rows, err := s.reader().QueryContext(ctx,
		`SELECT site_id, policy_mode, rules_json, max_concurrent_streams, max_streams_per_client, updated_at
		 FROM site_tunnel_policies ORDER BY site_id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SiteTunnelPolicy{}
	for rows.Next() {
		p, err := scanSiteTunnelPolicy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *Store) UpsertSiteTunnelPolicy(ctx context.Context, policy SiteTunnelPolicy) (*SiteTunnelPolicy, error) {
	policy.SiteID = strings.TrimSpace(policy.SiteID)
	policy.PolicyMode = strings.TrimSpace(policy.PolicyMode)
	policy.RulesJSON = strings.TrimSpace(policy.RulesJSON)
	if policy.RulesJSON == "" {
		policy.RulesJSON = "[]"
	}
	if err := ValidateSiteTunnelPolicy(policy); err != nil {
		return nil, err
	}
	if strings.TrimSpace(policy.UpdatedAt) == "" {
		policy.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	policy.UpdatedAt = normalizeSQLiteTimestamp(policy.UpdatedAt)
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO site_tunnel_policies
		 (site_id, policy_mode, rules_json, max_concurrent_streams, max_streams_per_client, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(site_id) DO UPDATE SET
		   policy_mode = excluded.policy_mode,
		   rules_json = excluded.rules_json,
		   max_concurrent_streams = excluded.max_concurrent_streams,
		   max_streams_per_client = excluded.max_streams_per_client,
		   updated_at = excluded.updated_at`,
		policy.SiteID,
		policy.PolicyMode,
		policy.RulesJSON,
		policy.MaxConcurrentStreams,
		policy.MaxStreamsPerClient,
		policy.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &policy, nil
}

func (s *Store) DeleteSiteTunnelPolicy(ctx context.Context, siteID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM site_tunnel_policies WHERE site_id = ?`, strings.TrimSpace(siteID))
	return err
}

// ==================== Tunnel Proxies ====================

const tunnelProxyColumnsSQL = `id, name, outlet_site_id, listen_host, listen_port, auto_start, connect_timeout_ms, idle_timeout_ms, max_concurrent_streams, proxy_username, proxy_password, owner_token_id, created_at, updated_at`

func scanTunnelProxy(sc rowScanner) (*TunnelProxy, error) {
	var p TunnelProxy
	var autoStart int
	err := sc.Scan(
		&p.ID,
		&p.Name,
		&p.OutletSiteID,
		&p.ListenHost,
		&p.ListenPort,
		&autoStart,
		&p.ConnectTimeoutMS,
		&p.IdleTimeoutMS,
		&p.MaxConcurrentStreams,
		&p.ProxyUsername,
		&p.ProxyPassword,
		&p.OwnerTokenID,
		&p.CreatedAt,
		&p.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.AutoStart = autoStart != 0
	p.CreatedAt = normalizeSQLiteTimestamp(p.CreatedAt)
	p.UpdatedAt = normalizeSQLiteTimestamp(p.UpdatedAt)
	return &p, nil
}

func (s *Store) ListTunnelProxies(ctx context.Context) ([]TunnelProxy, error) {
	rows, err := s.reader().QueryContext(ctx,
		`SELECT `+tunnelProxyColumnsSQL+`
		 FROM tunnel_proxies ORDER BY created_at ASC, id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TunnelProxy{}
	for rows.Next() {
		p, err := scanTunnelProxy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *Store) ListTunnelProxiesByOwnerToken(ctx context.Context, ownerTokenID string) ([]TunnelProxy, error) {
	trimmed := strings.TrimSpace(ownerTokenID)
	if trimmed == "" {
		return []TunnelProxy{}, nil
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT `+tunnelProxyColumnsSQL+`
		 FROM tunnel_proxies WHERE owner_token_id = ? ORDER BY created_at ASC, id ASC`,
		trimmed,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TunnelProxy{}
	for rows.Next() {
		p, err := scanTunnelProxy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *Store) GetTunnelProxy(ctx context.Context, id string) (*TunnelProxy, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT `+tunnelProxyColumnsSQL+`
		 FROM tunnel_proxies WHERE id = ?`,
		strings.TrimSpace(id),
	)
	return scanTunnelProxy(row)
}

func (s *Store) validateAndNormalizeStoreTunnelProxy(ctx context.Context, proxy TunnelProxy) (TunnelProxy, error) {
	proxy.ID = strings.TrimSpace(proxy.ID)
	proxy.Name = strings.TrimSpace(proxy.Name)
	proxy.OutletSiteID = strings.TrimSpace(proxy.OutletSiteID)
	proxy.ListenHost = strings.TrimSpace(proxy.ListenHost)
	proxy.OwnerTokenID = strings.TrimSpace(proxy.OwnerTokenID)

	var allowedHosts []string
	if proxy.ListenHost != "" && !IsLoopbackTunnelListenHost(proxy.ListenHost) {
		settings, err := s.GetTunnelSettings(ctx)
		if err != nil {
			return TunnelProxy{}, err
		}
		allowedHosts = settings.AllowedListenHosts
	}
	if err := ValidateTunnelProxyWithAllowedHosts(proxy, allowedHosts); err != nil {
		return TunnelProxy{}, err
	}
	if !IsLoopbackTunnelListenHost(proxy.ListenHost) {
		if addr, err := netip.ParseAddr(proxy.ListenHost); err == nil {
			proxy.ListenHost = addr.String()
		}
	}
	return proxy, nil
}

func (s *Store) CreateTunnelProxy(ctx context.Context, proxy TunnelProxy) (*TunnelProxy, error) {
	normalized, err := s.validateAndNormalizeStoreTunnelProxy(ctx, proxy)
	if err != nil {
		return nil, err
	}
	proxy = normalized
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if strings.TrimSpace(proxy.CreatedAt) == "" {
		proxy.CreatedAt = now
	}
	if strings.TrimSpace(proxy.UpdatedAt) == "" {
		proxy.UpdatedAt = proxy.CreatedAt
	}
	proxy.CreatedAt = normalizeSQLiteTimestamp(proxy.CreatedAt)
	proxy.UpdatedAt = normalizeSQLiteTimestamp(proxy.UpdatedAt)

	_, err = s.db.ExecContext(ctx,
		`INSERT INTO tunnel_proxies
		 (id, name, outlet_site_id, listen_host, listen_port, auto_start, connect_timeout_ms, idle_timeout_ms, max_concurrent_streams, proxy_username, proxy_password, owner_token_id, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		proxy.ID,
		proxy.Name,
		proxy.OutletSiteID,
		proxy.ListenHost,
		proxy.ListenPort,
		boolToInt(proxy.AutoStart),
		proxy.ConnectTimeoutMS,
		proxy.IdleTimeoutMS,
		proxy.MaxConcurrentStreams,
		proxy.ProxyUsername,
		proxy.ProxyPassword,
		proxy.OwnerTokenID,
		proxy.CreatedAt,
		proxy.UpdatedAt,
	)
	if err != nil {
		if sqlitedb.IsUniqueConstraint(err) {
			return nil, fmt.Errorf("%w: %w", ErrConflict, err)
		}
		return nil, err
	}
	return &proxy, nil
}

func (s *Store) UpdateTunnelProxy(ctx context.Context, proxy TunnelProxy) (*TunnelProxy, error) {
	normalized, err := s.validateAndNormalizeStoreTunnelProxy(ctx, proxy)
	if err != nil {
		return nil, err
	}
	proxy = normalized
	if strings.TrimSpace(proxy.UpdatedAt) == "" {
		proxy.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	proxy.UpdatedAt = normalizeSQLiteTimestamp(proxy.UpdatedAt)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var createdAt string
	if err := tx.QueryRowContext(ctx, `SELECT created_at FROM tunnel_proxies WHERE id = ?`, proxy.ID).Scan(&createdAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	res, err := tx.ExecContext(ctx,
		`UPDATE tunnel_proxies
		 SET name = ?, outlet_site_id = ?, listen_host = ?, listen_port = ?, auto_start = ?, connect_timeout_ms = ?, idle_timeout_ms = ?, max_concurrent_streams = ?, proxy_username = ?, proxy_password = ?, owner_token_id = ?, updated_at = ?
		 WHERE id = ?`,
		proxy.Name,
		proxy.OutletSiteID,
		proxy.ListenHost,
		proxy.ListenPort,
		boolToInt(proxy.AutoStart),
		proxy.ConnectTimeoutMS,
		proxy.IdleTimeoutMS,
		proxy.MaxConcurrentStreams,
		proxy.ProxyUsername,
		proxy.ProxyPassword,
		proxy.OwnerTokenID,
		proxy.UpdatedAt,
		proxy.ID,
	)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	proxy.CreatedAt = normalizeSQLiteTimestamp(createdAt)
	return &proxy, nil
}

func (s *Store) DeleteTunnelProxy(ctx context.Context, id string) error {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return ErrNotFound
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM tunnel_proxies WHERE id = ?`, trimmed)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ==================== Reverse Tunnels ====================

func ValidateReverseTunnel(rt ReverseTunnel) error {
	if strings.TrimSpace(rt.ID) == "" {
		return errors.New("store: reverse tunnel id is required")
	}
	if strings.TrimSpace(rt.SiteID) == "" {
		return errors.New("store: reverse tunnel site_id is required")
	}
	if strings.TrimSpace(rt.Name) == "" {
		return errors.New("store: reverse tunnel name is required")
	}
	if strings.TrimSpace(rt.RemoteBindHost) == "" {
		return errors.New("store: reverse tunnel remote_bind_host is required")
	}
	if rt.RemoteBindPort < 0 || rt.RemoteBindPort > 65535 {
		return fmt.Errorf("store: reverse tunnel remote_bind_port %d must be in [0, 65535]", rt.RemoteBindPort)
	}
	if strings.TrimSpace(rt.LocalTargetHost) == "" {
		return errors.New("store: reverse tunnel local_target_host is required")
	}
	if rt.LocalTargetPort < 1 || rt.LocalTargetPort > 65535 {
		return fmt.Errorf("store: reverse tunnel local_target_port %d must be in [1, 65535]", rt.LocalTargetPort)
	}
	return nil
}

func scanReverseTunnel(s interface {
	Scan(dest ...any) error
}) (*ReverseTunnel, error) {
	var rt ReverseTunnel
	var enabled int
	err := s.Scan(
		&rt.ID,
		&rt.SiteID,
		&rt.Name,
		&rt.RemoteBindHost,
		&rt.RemoteBindPort,
		&rt.LocalTargetHost,
		&rt.LocalTargetPort,
		&enabled,
		&rt.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rt.Enabled = enabled != 0
	rt.CreatedAt = normalizeSQLiteTimestamp(rt.CreatedAt)
	return &rt, nil
}

func (s *Store) ListReverseTunnels(ctx context.Context) ([]ReverseTunnel, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, site_id, name, remote_bind_host, remote_bind_port, local_target_host, local_target_port, enabled, created_at
		 FROM reverse_tunnels ORDER BY created_at ASC, id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReverseTunnel{}
	for rows.Next() {
		rt, err := scanReverseTunnel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *rt)
	}
	return out, rows.Err()
}

func (s *Store) ListReverseTunnelsBySite(ctx context.Context, siteID string) ([]ReverseTunnel, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, site_id, name, remote_bind_host, remote_bind_port, local_target_host, local_target_port, enabled, created_at
		 FROM reverse_tunnels WHERE site_id = ? ORDER BY created_at ASC, id ASC`,
		strings.TrimSpace(siteID),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReverseTunnel{}
	for rows.Next() {
		rt, err := scanReverseTunnel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *rt)
	}
	return out, rows.Err()
}

func (s *Store) GetReverseTunnel(ctx context.Context, id string) (*ReverseTunnel, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, site_id, name, remote_bind_host, remote_bind_port, local_target_host, local_target_port, enabled, created_at
		 FROM reverse_tunnels WHERE id = ?`,
		strings.TrimSpace(id),
	)
	return scanReverseTunnel(row)
}

func (s *Store) CreateReverseTunnel(ctx context.Context, rt ReverseTunnel) (*ReverseTunnel, error) {
	rt.ID = strings.TrimSpace(rt.ID)
	rt.SiteID = strings.TrimSpace(rt.SiteID)
	rt.Name = strings.TrimSpace(rt.Name)
	rt.RemoteBindHost = strings.TrimSpace(rt.RemoteBindHost)
	if rt.RemoteBindHost == "" {
		rt.RemoteBindHost = "0.0.0.0"
	}
	rt.LocalTargetHost = strings.TrimSpace(rt.LocalTargetHost)
	if err := ValidateReverseTunnel(rt); err != nil {
		return nil, err
	}
	if strings.TrimSpace(rt.CreatedAt) == "" {
		rt.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	rt.CreatedAt = normalizeSQLiteTimestamp(rt.CreatedAt)
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO reverse_tunnels
		 (id, site_id, name, remote_bind_host, remote_bind_port, local_target_host, local_target_port, enabled, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rt.ID, rt.SiteID, rt.Name, rt.RemoteBindHost, rt.RemoteBindPort,
		rt.LocalTargetHost, rt.LocalTargetPort, boolToInt(rt.Enabled), rt.CreatedAt,
	)
	if err != nil {
		if sqlitedb.IsUniqueConstraint(err) {
			return nil, fmt.Errorf("%w: %w", ErrConflict, err)
		}
		return nil, err
	}
	return &rt, nil
}

func (s *Store) UpdateReverseTunnel(ctx context.Context, rt ReverseTunnel) (*ReverseTunnel, error) {
	rt.ID = strings.TrimSpace(rt.ID)
	rt.SiteID = strings.TrimSpace(rt.SiteID)
	rt.Name = strings.TrimSpace(rt.Name)
	rt.RemoteBindHost = strings.TrimSpace(rt.RemoteBindHost)
	if rt.RemoteBindHost == "" {
		rt.RemoteBindHost = "0.0.0.0"
	}
	rt.LocalTargetHost = strings.TrimSpace(rt.LocalTargetHost)
	if err := ValidateReverseTunnel(rt); err != nil {
		return nil, err
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE reverse_tunnels
		 SET site_id = ?, name = ?, remote_bind_host = ?, remote_bind_port = ?, local_target_host = ?, local_target_port = ?, enabled = ?
		 WHERE id = ?`,
		rt.SiteID, rt.Name, rt.RemoteBindHost, rt.RemoteBindPort,
		rt.LocalTargetHost, rt.LocalTargetPort, boolToInt(rt.Enabled), rt.ID,
	)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return s.GetReverseTunnel(ctx, rt.ID)
}

func (s *Store) DeleteReverseTunnel(ctx context.Context, id string) error {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return ErrNotFound
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM reverse_tunnels WHERE id = ?`, trimmed)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
