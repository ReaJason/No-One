package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"noone/internal/comm/handshake"
	"noone/internal/comm/traffic"
	"noone/internal/sqlitedb"
)

const (
	SchemaVersion    = 19
	DefaultGroupID   = "default"
	DefaultGroupName = "Default"

	SiteStatusArchived          = "archived"
	SiteStatusCredentialUnbound = "credential_unbound"
	SiteStatusOffline           = "offline"
	SiteStatusConnected         = "connected"
	SiteStatusPendingDeploy     = "pending_deploy"

	SiteProxyModeDirect        = "direct"
	SiteProxyModeExternalProxy = "external_proxy"
	SiteProxyModeSiteProxy     = "site_proxy"
)

var (
	ErrNotFound                 = errors.New("record not found")
	ErrConflict                 = errors.New("record already exists")
	ErrProxyConflict            = errors.New("proxy_url and proxy_site_id cannot both be set")
	ErrSiteInUseAsProxy         = errors.New("site is referenced as a proxy or tunnel outlet")
	ErrTrafficProfileInUse      = errors.New("traffic profile is referenced by existing sites")
	ErrAlreadyRunning           = errors.New("collection already running for site")
	ErrIdempotencyClash         = errors.New("idempotency key conflict")
	ErrUnsupportedSchemaVersion = errors.New("database schema version is newer than supported")
)

type SiteGroup struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	ParentID  *string `json:"parent_id,omitempty"`
	SortOrder int     `json:"sort_order"`
	IsDefault bool    `json:"is_default"`
	CreatedAt string  `json:"created_at"`
}

type Site struct {
	ID                    string                          `json:"id"`
	GroupID               string                          `json:"group_id"`
	Name                  string                          `json:"name"`
	Runtime               string                          `json:"runtime"` // java | php | dotnet | nodejs | asp
	Endpoint              string                          `json:"endpoint"`
	ProxyURL              string                          `json:"proxy_url,omitempty"`
	ProxyHasAuth          bool                            `json:"proxy_has_auth"`
	ProxySiteID           string                          `json:"proxy_site_id,omitempty"`
	TLSVerify             bool                            `json:"tls_verify"`
	CACertPEM             string                          `json:"ca_cert_pem,omitempty"`
	TLSFingerprint        string                          `json:"tls_fingerprint,omitempty"`
	TLSJA3                string                          `json:"tls_ja3,omitempty"`
	CustomHeaders         map[string]string               `json:"custom_headers,omitempty"`
	CustomHeaderNames     []string                        `json:"custom_header_names,omitempty"`
	CustomQueryParams     map[string]string               `json:"custom_query_params,omitempty"`
	CustomQueryParamNames []string                        `json:"custom_query_param_names,omitempty"`
	PSKHex                string                          `json:"psk_hex,omitempty"`
	CredentialRef         string                          `json:"credential_ref"`
	CredentialBound       bool                            `json:"credential_bound"`
	SiteBaseIDHex         string                          `json:"site_base_id_hex,omitempty"`
	MountType             string                          `json:"mount_type,omitempty"`
	Capabilities          *handshake.EndpointCapabilities `json:"capabilities,omitempty"`
	PreferredStreamMode   string                          `json:"preferred_stream_mode,omitempty"`
	EnvTags               []string                        `json:"env_tags,omitempty"`
	LifecycleStatus       string                          `json:"lifecycle_status,omitempty"`
	LastConnectedAt       *string                         `json:"last_connected_at,omitempty"`
	LastError             string                          `json:"last_error,omitempty"`
	CreatedAt             string                          `json:"created_at"`
	ArchivedAt            *string                         `json:"archived_at,omitempty"`
	TrafficProfileID      string                          `json:"traffic_profile_id,omitempty"`
	TrafficProfile        *traffic.TrafficProfile         `json:"traffic_profile,omitempty"`
	TrafficProfileHash    string                          `json:"traffic_profile_hash,omitempty"`
	PendingTrafficHash    string                          `json:"pending_hash,omitempty"`
	DeployedTrafficHash   string                          `json:"deployed_traffic_hash,omitempty"`
}

func (s Site) DerivedStatus() string {
	switch {
	case s.ArchivedAt != nil:
		return SiteStatusArchived
	case !s.CredentialBound:
		return SiteStatusCredentialUnbound
	case s.LastError != "":
		return SiteStatusOffline
	case s.LastConnectedAt != nil:
		return SiteStatusConnected
	default:
		return SiteStatusPendingDeploy
	}
}

func (s Site) HasPendingScript() bool {
	return strings.TrimSpace(s.PendingTrafficHash) != ""
}

func (s Site) ProxyMode() string {
	if strings.TrimSpace(s.ProxySiteID) != "" {
		return SiteProxyModeSiteProxy
	}
	if strings.TrimSpace(s.ProxyURL) != "" {
		return SiteProxyModeExternalProxy
	}
	return SiteProxyModeDirect
}

func (s Site) IsDeploymentConfirmed() bool {
	return strings.TrimSpace(s.DeployedTrafficHash) != ""
}

// HasTrafficContractDrift aligns with frontend hasTrafficProfileDrift/hasSiteTrafficDrift:
// unconfirmed initial deployments (empty deployed_traffic_hash) do not report online drift.
func (s Site) HasTrafficContractDrift() bool {
	active := strings.TrimSpace(s.TrafficProfileHash)
	deployed := strings.TrimSpace(s.DeployedTrafficHash)
	return active != "" && deployed != "" && !strings.EqualFold(active, deployed)
}

type TrafficProfileRecord struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	Builtin      bool   `json:"builtin"`
	Password     string `json:"password,omitempty"`
	PSKHex       string `json:"psk_hex,omitempty"`
	SpecJSON     string `json:"spec_json"`
	ContractHash string `json:"contract_hash"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

type SiteHostOS struct {
	OSFamily         string `json:"os_family,omitempty"`
	OSName           string `json:"os_name,omitempty"`
	OSVersion        string `json:"os_version,omitempty"`
	KernelVersion    string `json:"kernel_version,omitempty"`
	Arch             string `json:"arch,omitempty"`
	IsContainer      bool   `json:"is_container,omitempty"`
	ContainerRuntime string `json:"container_runtime,omitempty"`
	K8sDetected      bool   `json:"k8s_detected,omitempty"`
}

type SiteRuntimeInfo struct {
	Version    string `json:"version,omitempty"`
	Container  string `json:"container,omitempty"`
	SAPIOrHost string `json:"sapi_or_host,omitempty"`
}

type SiteSnapshotStat struct {
	Count       int
	LatestAt    string
	HostOS      *SiteHostOS
	RuntimeInfo *SiteRuntimeInfo
}

type CollectionRun struct {
	ID             string  `json:"id"`
	SiteID         string  `json:"site_id"`
	ClientID       string  `json:"client_id"`
	IdempotencyKey string  `json:"idempotency_key,omitempty"`
	ParamsHash     string  `json:"params_hash,omitempty"`
	Status         string  `json:"status"` // running | succeeded | failed | interrupted
	StartedAt      string  `json:"started_at"`
	FinishedAt     *string `json:"finished_at,omitempty"`
	ErrorCode      string  `json:"error_code,omitempty"`
	ErrorDetail    string  `json:"error_detail,omitempty"`
}

type Snapshot struct {
	RunID            string `json:"run_id"`
	SiteID           string `json:"site_id"`
	ObservedAt       string `json:"observed_at"`
	ReceivedAt       string `json:"received_at"`
	SchemaVersion    string `json:"schema_version"`
	CollectorVersion string `json:"collector_version"`
	Runtime          string `json:"runtime"`
	SummaryText      string `json:"summary_text"`
	BodyJSON         string `json:"body_json,omitempty"`
}

type MCPConfig struct {
	Configured bool    `json:"configured"`
	Token      string  `json:"token,omitempty"`
	TokenHash  string  `json:"-"`
	Status     string  `json:"status"` // active | disabled
	CreatedAt  string  `json:"created_at,omitempty"`
	RotatedAt  *string `json:"rotated_at,omitempty"`
	LastUsedAt *string `json:"last_used_at,omitempty"`
}

type MCPSitePermission struct {
	SiteID       string   `json:"site_id"`
	Scopes       []string `json:"scopes"`
	AllowedRoots []string `json:"allowed_roots"`
	ExpiresAt    *string  `json:"expires_at,omitempty"`
	UpdatedAt    string   `json:"updated_at"`
}

type ActivityAuthScope struct {
	RequiredScope string   `json:"required_scope,omitempty"`
	Scopes        []string `json:"scopes,omitempty"`
	AllowedRoots  []string `json:"allowed_roots,omitempty"`
	ExpiresAt     string   `json:"expires_at,omitempty"`
	Expired       bool     `json:"expired,omitempty"`
}

type ActivityDetails struct {
	Summary    string             `json:"summary,omitempty"`
	Params     map[string]any     `json:"params,omitempty"`
	TargetPath string             `json:"target_path,omitempty"`
	AuthScope  *ActivityAuthScope `json:"auth_scope,omitempty"`
	Result     map[string]any     `json:"result,omitempty"`
	HighRisk   bool               `json:"high_risk,omitempty"`
}

type ActivityEntry struct {
	ID           string           `json:"id"`
	CreatedAt    string           `json:"created_at"`
	ActorType    string           `json:"actor_type"` // admin | mcp
	ClientID     string           `json:"client_id,omitempty"`
	RequestID    string           `json:"request_id"`
	Action       string           `json:"action"`
	TargetSiteID string           `json:"target_site_id,omitempty"`
	TargetPath   string           `json:"target_path,omitempty"`
	Decision     string           `json:"decision"` // allow | deny
	ResultCode   string           `json:"result_code"`
	Details      *ActivityDetails `json:"details,omitempty"`
}

type Store struct {
	db     *sql.DB
	readDB *sql.DB
	dbPath string
}

func (s *Store) reader() *sql.DB {
	if s.readDB != nil {
		return s.readDB
	}
	return s.db
}

func isMemoryDBPath(dbPath string) bool {
	trimmed := strings.TrimSpace(dbPath)
	return trimmed == ":memory:" || strings.HasPrefix(trimmed, "file::memory:")
}

func sqliteFileURI(dbPath, rawQuery string) string {
	u := url.URL{
		Scheme:   "file",
		OmitHost: true,
		Path:     filepath.ToSlash(dbPath),
		RawQuery: rawQuery,
	}
	return u.String()
}

func Open(dbPath string) (*Store, error) {
	inMemory := isMemoryDBPath(dbPath)
	if !inMemory {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
		if err := rejectNewerSchemaVersion(dbPath); err != nil {
			return nil, err
		}
	}
	dsn := sqliteFileURI(dbPath, "_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if inMemory {
		dsn = "file::memory:?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)

	s := &Store{db: db, dbPath: dbPath}
	var backupPath string
	if !inMemory {
		var backupErr error
		backupPath, backupErr = s.prepareMigrationBackup()
		if backupErr != nil {
			_ = db.Close()
			return nil, backupErr
		}
	}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		if backupPath != "" {
			if restoreErr := restoreDatabaseBackup(dbPath, backupPath); restoreErr != nil {
				return nil, errors.Join(err, fmt.Errorf("restore migration backup %s: %w", backupPath, restoreErr))
			}
		}
		return nil, err
	}
	if backupPath != "" {
		// Retain only the newest verified migration backup so repeated upgrades do not accumulate database copies.
		_, _ = s.PruneMigrationBackups(1)
	}
	if inMemory {
		s.readDB = db
	} else {
		roDSN := sqliteFileURI(dbPath, "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)")
		readDB, err := sql.Open("sqlite", roDSN)
		if err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("open sqlite reader pool: %w", err)
		}
		maxReadConns := max(4, runtime.NumCPU())
		readDB.SetMaxOpenConns(maxReadConns)
		readDB.SetMaxIdleConns(maxReadConns)
		if err := readDB.Ping(); err != nil {
			_ = readDB.Close()
			_ = db.Close()
			return nil, fmt.Errorf("ping sqlite reader pool: %w", err)
		}
		s.readDB = readDB
	}
	return s, nil
}

func rejectNewerSchemaVersion(dbPath string) error {
	info, err := os.Stat(dbPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if info.Size() == 0 {
		return nil
	}
	roDSN := sqliteFileURI(dbPath, "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)")
	db, err := sql.Open("sqlite", roDSN)
	if err != nil {
		return fmt.Errorf("inspect database schema version: %w", err)
	}
	defer db.Close()
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return fmt.Errorf("read database schema version: %w", err)
	}
	if version > SchemaVersion {
		return fmt.Errorf("%w: database version %d exceeds supported version %d", ErrUnsupportedSchemaVersion, version, SchemaVersion)
	}
	return nil
}

func verifySQLiteIntegrityReadOnly(dbPath string) error {
	roDSN := sqliteFileURI(dbPath, "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)")
	db, err := sql.Open("sqlite", roDSN)
	if err != nil {
		return err
	}
	defer db.Close()
	var integrity string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil {
		return err
	}
	if !strings.EqualFold(integrity, "ok") {
		return fmt.Errorf("integrity_check=%s", integrity)
	}
	return nil
}

func (s *Store) prepareMigrationBackup() (string, error) {
	if _, err := os.Stat(s.dbPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	var version int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return "", err
	}
	if version > SchemaVersion {
		return "", fmt.Errorf("%w: database version %d exceeds supported version %d", ErrUnsupportedSchemaVersion, version, SchemaVersion)
	}
	if version == 0 || version == SchemaVersion {
		return "", nil
	}
	if _, err := s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return "", fmt.Errorf("checkpoint database before migration backup: %w", err)
	}
	backupPath := fmt.Sprintf("%s.schema%d.%d.bak", s.dbPath, SchemaVersion, time.Now().UnixNano())
	if _, err := s.db.Exec(`VACUUM INTO ?`, backupPath); err != nil {
		return "", fmt.Errorf("create migration backup: %w", err)
	}
	if err := os.Chmod(backupPath, 0o600); err != nil {
		_ = os.Remove(backupPath)
		return "", fmt.Errorf("restrict migration backup permissions: %w", err)
	}
	if err := verifySQLiteIntegrityReadOnly(backupPath); err != nil {
		return "", fmt.Errorf("validate migration backup: %w", err)
	}
	return backupPath, nil
}

// PruneMigrationBackups deletes older schema migration backup files for this database, keeping the newest keepLatest files.
func (s *Store) PruneMigrationBackups(keepLatest int) (int, error) {
	if isMemoryDBPath(s.dbPath) {
		return 0, nil
	}
	if keepLatest < 0 {
		keepLatest = 0
	}
	matches, err := filepath.Glob(s.dbPath + ".schema*.bak")
	if err != nil {
		return 0, err
	}
	if len(matches) <= keepLatest {
		return 0, nil
	}
	type backupItem struct {
		path    string
		modTime time.Time
	}
	items := make([]backupItem, 0, len(matches))
	for _, p := range matches {
		var mt time.Time
		if info, serr := os.Stat(p); serr == nil {
			mt = info.ModTime()
		}
		items = append(items, backupItem{path: p, modTime: mt})
	}
	slices.SortFunc(items, func(a, b backupItem) int {
		return cmp.Or(b.modTime.Compare(a.modTime), cmp.Compare(b.path, a.path))
	})
	removed := 0
	for _, item := range items[keepLatest:] {
		if err := os.Remove(item.path); err == nil || errors.Is(err, os.ErrNotExist) {
			removed++
		}
	}
	return removed, nil
}

func restoreDatabaseBackup(dbPath, backupPath string) error {
	if err := verifySQLiteIntegrityReadOnly(backupPath); err != nil {
		return fmt.Errorf("verify backup before restore: %w", err)
	}
	src, err := os.Open(backupPath)
	if err != nil {
		return fmt.Errorf("open backup: %w", err)
	}
	defer src.Close()

	tmp, err := os.CreateTemp(filepath.Dir(dbPath), ".noone-restore-*.tmp")
	if err != nil {
		return fmt.Errorf("create restore temp file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod restore temp file: %w", err)
	}
	if _, err := io.Copy(tmp, src); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("copy backup to temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync restore temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close restore temp file: %w", err)
	}
	if err := verifySQLiteIntegrityReadOnly(tmpPath); err != nil {
		return fmt.Errorf("verify restored temp copy: %w", err)
	}
	if err := os.Rename(tmpPath, dbPath); err != nil {
		return fmt.Errorf("replace database with backup: %w", err)
	}
	cleanup = false
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Remove(dbPath + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove stale sidecar %s: %w", suffix, err)
		}
	}
	return nil
}

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	var errs []error
	if s.readDB != nil && s.readDB != s.db {
		if err := s.readDB.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if s.db != nil {
		if err := s.db.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Store) DBPath() string { return s.dbPath }

func (s *Store) UserVersion() (int, error) {
	var v int
	if err := s.reader().QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return 0, err
	}
	return v, nil
}

func (s *Store) migrate() error {
	// Disable foreign keys outside any SQL transaction so SQLite honors the PRAGMA
	// during table alterations and legacy table rebuilds; re-enable unconditionally on exit.
	if _, err := s.db.Exec(`PRAGMA foreign_keys = OFF;`); err != nil {
		return fmt.Errorf("disable foreign keys before migration: %w", err)
	}
	defer func() {
		_, _ = s.db.Exec(`PRAGMA foreign_keys = ON;`)
	}()

	stmts := []string{
		`PRAGMA journal_mode = WAL;`,
		`PRAGMA busy_timeout = 5000;`,
		`CREATE TABLE IF NOT EXISTS site_groups (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			parent_id TEXT REFERENCES site_groups(id) ON DELETE CASCADE,
			sort_order INTEGER NOT NULL DEFAULT 0,
			is_default INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_groups_parent
			ON site_groups(parent_id, sort_order ASC, created_at ASC, id ASC);`,
		`CREATE TABLE IF NOT EXISTS sites (
			id TEXT PRIMARY KEY,
			group_id TEXT NOT NULL DEFAULT 'default',
			name TEXT NOT NULL,
			runtime TEXT NOT NULL CHECK(runtime IN ('java','php','dotnet','nodejs','asp')),
			endpoint TEXT NOT NULL DEFAULT '',
			proxy_url TEXT NOT NULL DEFAULT '',
			proxy_has_auth INTEGER NOT NULL DEFAULT 0,
			tls_verify INTEGER NOT NULL DEFAULT 0,
			ca_cert_pem TEXT NOT NULL DEFAULT '',
			tls_fingerprint TEXT NOT NULL DEFAULT '',
			tls_ja3 TEXT NOT NULL DEFAULT '',
			custom_header_names TEXT NOT NULL DEFAULT '[]',
			custom_query_param_names TEXT,
			custom_headers_json TEXT NOT NULL DEFAULT '{}',
			custom_query_params_json TEXT NOT NULL DEFAULT '{}',
			psk_hex TEXT NOT NULL DEFAULT '',
			credential_ref TEXT NOT NULL,
			credential_bound INTEGER NOT NULL DEFAULT 1,
			last_connected_at TEXT,
			last_error TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			archived_at TEXT,
			traffic_profile_id TEXT NOT NULL DEFAULT 'nnep-http-raw-v1',
			traffic_profile_json TEXT NOT NULL DEFAULT '',
			traffic_profile_hash TEXT NOT NULL DEFAULT '',
			pending_hash TEXT NOT NULL DEFAULT '',
			deployed_traffic_hash TEXT NOT NULL DEFAULT '',
			site_base_id_hex TEXT NOT NULL DEFAULT '',
			mount_type TEXT NOT NULL DEFAULT '',
			capabilities_json TEXT NOT NULL DEFAULT '{}',
			preferred_stream_mode TEXT NOT NULL DEFAULT '',
			env_tags_json TEXT NOT NULL DEFAULT '[]',
			status TEXT NOT NULL DEFAULT 'active' CHECK(status IN ('active','revoked','maintenance','archived')),
			proxy_site_id TEXT DEFAULT NULL REFERENCES sites(id) ON DELETE RESTRICT
		);`,
		`CREATE TABLE IF NOT EXISTS traffic_profiles (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL UNIQUE,
			description TEXT NOT NULL DEFAULT '',
			builtin INTEGER NOT NULL DEFAULT 0,
			password TEXT NOT NULL DEFAULT '',
			psk_hex TEXT NOT NULL DEFAULT '',
			spec_json TEXT NOT NULL,
			contract_hash TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS collection_runs (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			client_id TEXT NOT NULL DEFAULT '',
			idempotency_key TEXT NOT NULL DEFAULT '',
			params_hash TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL CHECK(status IN ('running','succeeded','failed','interrupted')),
			started_at TEXT NOT NULL,
			finished_at TEXT,
			error_code TEXT NOT NULL DEFAULT '',
			error_detail TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_runs_single_running
			ON collection_runs(site_id) WHERE status = 'running';`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_runs_idempotency
			ON collection_runs(client_id, idempotency_key) WHERE idempotency_key <> '';`,
		`CREATE INDEX IF NOT EXISTS idx_runs_site_started
			ON collection_runs(site_id, started_at DESC, id DESC);`,
		`CREATE TABLE IF NOT EXISTS snapshots (
			run_id TEXT PRIMARY KEY REFERENCES collection_runs(id) ON DELETE CASCADE,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			observed_at TEXT NOT NULL,
			received_at TEXT NOT NULL,
			schema_version TEXT NOT NULL,
			collector_version TEXT NOT NULL,
			runtime TEXT NOT NULL,
			summary_text TEXT NOT NULL,
			body_json TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_snapshots_site_received
			ON snapshots(site_id, received_at DESC, run_id DESC);`,
		`DROP TABLE IF EXISTS client_site_grants;`,
		`DROP TABLE IF EXISTS mcp_clients;`,
		`CREATE TABLE IF NOT EXISTS mcp_config (
			id INTEGER PRIMARY KEY CHECK(id = 1),
			token TEXT NOT NULL DEFAULT '',
			token_hash TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'active' CHECK(status IN ('active','disabled')),
			created_at TEXT NOT NULL DEFAULT '',
			rotated_at TEXT,
			last_used_at TEXT
		);`,
		`CREATE TABLE IF NOT EXISTS mcp_site_permissions (
			site_id TEXT PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,
			scopes_json TEXT NOT NULL DEFAULT '[]',
			allowed_roots_json TEXT NOT NULL DEFAULT '[]',
			expires_at TEXT,
			updated_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS activity_log (
			id TEXT PRIMARY KEY,
			created_at TEXT NOT NULL,
			actor_type TEXT NOT NULL CHECK(actor_type IN ('admin','mcp')),
			client_id TEXT NOT NULL DEFAULT '',
			request_id TEXT NOT NULL,
			action TEXT NOT NULL,
			target_site_id TEXT NOT NULL DEFAULT '',
			target_path TEXT NOT NULL DEFAULT '',
			decision TEXT NOT NULL CHECK(decision IN ('allow','deny')),
			result_code TEXT NOT NULL,
			details_json TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_activity_created
			ON activity_log(created_at DESC, id DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_activity_site_created
			ON activity_log(target_site_id, created_at DESC, id DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_activity_action
			ON activity_log(action, created_at DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_activity_request_id
			ON activity_log(request_id);`,
		`CREATE TABLE IF NOT EXISTS http_repeater_history (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			method TEXT NOT NULL,
			url TEXT NOT NULL,
			status_code INTEGER,
			status_text TEXT NOT NULL DEFAULT '',
			duration_ms INTEGER,
			body_size INTEGER,
			error_code TEXT NOT NULL DEFAULT '',
			error_message TEXT NOT NULL DEFAULT '',
			draft_json TEXT NOT NULL,
			response_json TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_http_repeater_history_site_created
			ON http_repeater_history(site_id, created_at DESC, id DESC);`,
		`CREATE TABLE IF NOT EXISTS cmd_exec_history (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			cmd TEXT NOT NULL,
			cwd_before TEXT NOT NULL DEFAULT '',
			cwd_after TEXT NOT NULL DEFAULT '',
			shell TEXT NOT NULL DEFAULT 'auto',
			encoding TEXT NOT NULL DEFAULT '',
			exit_code INTEGER,
			stdout TEXT NOT NULL DEFAULT '',
			stderr TEXT NOT NULL DEFAULT '',
			backend TEXT NOT NULL DEFAULT '',
			duration_ms INTEGER,
			truncated INTEGER NOT NULL DEFAULT 0,
			timed_out INTEGER NOT NULL DEFAULT 0,
			error_message TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_cmd_exec_history_site_created
			ON cmd_exec_history(site_id, created_at DESC, id DESC);`,
		`CREATE TABLE IF NOT EXISTS site_privileges (
			site_id TEXT PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,
			status TEXT NOT NULL,
			identity TEXT NOT NULL DEFAULT '',
			scope TEXT NOT NULL DEFAULT '',
			technique TEXT NOT NULL DEFAULT '',
			chain_id TEXT NOT NULL DEFAULT '',
			executor_kind TEXT NOT NULL DEFAULT '',
			boot_instance_id TEXT NOT NULL DEFAULT '',
			capability_id TEXT NOT NULL DEFAULT '',
			idle_expires_at INTEGER NOT NULL DEFAULT 0,
			last_error_code TEXT NOT NULL DEFAULT '',
			last_error_message TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS site_privilege_preferences (
			site_id TEXT PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,
			command_identity TEXT NOT NULL DEFAULT 'original',
			selected_chains_json TEXT NOT NULL DEFAULT '[]',
			allow_file_drop INTEGER NOT NULL DEFAULT 0,
			updated_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS site_workspace_preferences (
			site_id TEXT PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,
			preferences_json TEXT NOT NULL DEFAULT '{}',
			updated_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS app_settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate failed on %q: %w", stmt[:min(48, len(stmt))], err)
		}
	}
	if err := s.ensureColumn("sites", "proxy_url", `TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := s.ensureColumn("sites", "tls_fingerprint", `TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := s.ensureColumn("sites", "tls_ja3", `TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := s.ensureColumn("sites", "proxy_has_auth", `INTEGER NOT NULL DEFAULT 0`); err != nil {
		return err
	}
	if err := s.ensureColumn("sites", "group_id", `TEXT NOT NULL DEFAULT 'default'`); err != nil {
		return err
	}
	if err := s.ensureColumn("sites", "custom_header_names", `TEXT NOT NULL DEFAULT '[]'`); err != nil {
		return err
	}
	if err := s.ensureColumn("sites", "custom_headers_json", `TEXT NOT NULL DEFAULT '{}'`); err != nil {
		return err
	}
	if err := s.ensureColumn("sites", "custom_query_params_json", `TEXT NOT NULL DEFAULT '{}'`); err != nil {
		return err
	}
	if err := s.ensureColumn("sites", "psk_hex", `TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := s.ensureColumn("mcp_config", "token", `TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := s.ensureColumn("sites", "custom_query_param_names", `TEXT`); err != nil {
		return err
	}
	if _, updateErr := s.db.Exec(`UPDATE sites SET custom_query_param_names = '[]' WHERE custom_query_param_names IS NULL`); updateErr != nil {
		return updateErr
	}
	if err := s.ensureColumn("sites", "traffic_profile_id", `TEXT NOT NULL DEFAULT 'nnep-http-raw-v1'`); err != nil {
		return err
	}
	if err := s.ensureColumn("sites", "traffic_profile_json", `TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := s.ensureColumn("sites", "traffic_profile_hash", `TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := s.ensureColumn("sites", "deployed_traffic_hash", `TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := s.ensureColumn("sites", "pending_hash", `TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := s.ensureColumn("activity_log", "details_json", `TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := s.ensureColumn("http_repeater_history", "error_message", `TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := s.ensureColumn("http_repeater_history", "response_json", `TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := s.ensureColumn("cmd_exec_history", "privilege_json", `TEXT NOT NULL DEFAULT '{}'`); err != nil {
		return err
	}
	if err := s.ensureColumn("site_privileges", "chain_id", `TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := s.ensureColumn("sites", "proxy_site_id", `TEXT DEFAULT NULL REFERENCES sites(id) ON DELETE RESTRICT`); err != nil {
		return err
	}
	if _, err := s.db.Exec(`UPDATE sites SET proxy_site_id = NULL WHERE TRIM(COALESCE(proxy_site_id, '')) = ''`); err != nil {
		return fmt.Errorf("normalize sites.proxy_site_id: %w", err)
	}
	if err := s.ensureColumn("traffic_profiles", "password", `TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := s.ensureColumn("traffic_profiles", "psk_hex", `TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := s.backfillTrafficProfileCredentials(); err != nil {
		return err
	}
	if err := s.migrateSiteCacheTables(); err != nil {
		return err
	}
	if err := s.migrateGeneratorHistoryTable(); err != nil {
		return err
	}
	if err := s.migrateCapabilityAndAuditTables(); err != nil {
		return err
	}
	if err := s.migrateDatabaseTables(); err != nil {
		return err
	}
	if err := s.migrateTunnelTables(); err != nil {
		return err
	}
	if err := s.migrateHTTPDownloadTables(); err != nil {
		return err
	}
	if err := s.migrateJavaScriptedPlugins(); err != nil {
		return err
	}
	if err := s.migrateLinuxAuditHistoryTables(); err != nil {
		return err
	}
	if _, err := s.db.Exec(
		`UPDATE activity_log SET created_at = strftime('%Y-%m-%dT%H:%M:%f000000Z', created_at)
		 WHERE created_at <> '' AND length(created_at) <> 30`,
	); err != nil {
		return fmt.Errorf("normalize activity timestamps: %w", err)
	}
	if err := s.ensureSitesRuntimeSupportsASP(); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := s.db.Exec(
		`INSERT OR IGNORE INTO site_groups (id, name, parent_id, sort_order, is_default, created_at)
		 VALUES (?, ?, NULL, 0, 1, ?)`,
		DefaultGroupID, DefaultGroupName, now,
	); err != nil {
		return fmt.Errorf("seed default site group: %w", err)
	}
	if _, err := s.db.Exec(
		`UPDATE sites SET group_id = ?
		 WHERE TRIM(group_id) = '' OR group_id NOT IN (SELECT id FROM site_groups)`,
		DefaultGroupID,
	); err != nil {
		return fmt.Errorf("normalize site group_id: %w", err)
	}
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_sites_group ON sites(group_id, created_at ASC, id ASC)`); err != nil {
		return fmt.Errorf("create idx_sites_group: %w", err)
	}
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_sites_proxy_site_id ON sites(proxy_site_id)`); err != nil {
		return fmt.Errorf("create idx_sites_proxy_site_id: %w", err)
	}
	if err := s.migrateSiteSnapshotSummaries(); err != nil {
		return err
	}
	if err := s.checkForeignKeys(); err != nil {
		return err
	}
	if _, err := s.db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, SchemaVersion)); err != nil {
		return fmt.Errorf("advance schema version to %d: %w", SchemaVersion, err)
	}
	if _, err := s.db.Exec(`PRAGMA foreign_keys = ON;`); err != nil {
		return fmt.Errorf("re-enable foreign keys after migration: %w", err)
	}
	return nil
}

func (s *Store) checkForeignKeys() error {
	rows, err := s.db.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		return fmt.Errorf("foreign_key_check failed: %w", err)
	}
	defer rows.Close()
	var violations []string
	for rows.Next() {
		var tbl, parent string
		var rowid, fkid sql.NullInt64
		if err := rows.Scan(&tbl, &rowid, &parent, &fkid); err != nil {
			return fmt.Errorf("scan foreign_key_check: %w", err)
		}
		violations = append(violations, fmt.Sprintf("%s(rowid=%d)->%s(fk=%d)", tbl, rowid.Int64, parent, fkid.Int64))
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(violations) > 0 {
		return fmt.Errorf("foreign key check failed: %s", strings.Join(violations, "; "))
	}
	return nil
}

func (s *Store) ensureColumn(table, column, colDef string) error {
	rows, err := s.db.Query(fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return fmt.Errorf("inspect table %s: %w", table, err)
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if strings.EqualFold(name, column) {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if _, err := s.db.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, table, column, colDef)); err != nil {
		return fmt.Errorf("add column %s.%s: %w", table, column, err)
	}
	return nil
}

// ensureSitesRuntimeSupportsASP upgrades legacy sites tables whose CHECK constraint omitted 'asp'.
// Runs outside any outer transaction with PRAGMA foreign_keys = OFF so dropping sites never cascades child rows.
func (s *Store) ensureSitesRuntimeSupportsASP() error {
	var createSQL string
	if err := s.db.QueryRow(`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'sites'`).Scan(&createSQL); err != nil {
		return nil
	}
	if strings.Contains(createSQL, `'asp'`) {
		return nil
	}
	var fkWasOn int
	if err := s.db.QueryRow(`PRAGMA foreign_keys`).Scan(&fkWasOn); err != nil {
		return err
	}
	if fkWasOn != 0 {
		if _, err := s.db.Exec(`PRAGMA foreign_keys = OFF;`); err != nil {
			return err
		}
		defer func() { _, _ = s.db.Exec(`PRAGMA foreign_keys = ON;`) }()
	}

	stmts := []string{
		`DROP TABLE IF EXISTS sites_new;`,
		`CREATE TABLE sites_new (
			id TEXT PRIMARY KEY,
			group_id TEXT NOT NULL DEFAULT 'default',
			name TEXT NOT NULL,
			runtime TEXT NOT NULL CHECK(runtime IN ('java','php','dotnet','nodejs','asp')),
			endpoint TEXT NOT NULL DEFAULT '',
			proxy_url TEXT NOT NULL DEFAULT '',
			proxy_has_auth INTEGER NOT NULL DEFAULT 0,
			tls_verify INTEGER NOT NULL DEFAULT 0,
			ca_cert_pem TEXT NOT NULL DEFAULT '',
			tls_fingerprint TEXT NOT NULL DEFAULT '',
			tls_ja3 TEXT NOT NULL DEFAULT '',
			custom_header_names TEXT NOT NULL DEFAULT '[]',
			custom_query_param_names TEXT,
			custom_headers_json TEXT NOT NULL DEFAULT '{}',
			custom_query_params_json TEXT NOT NULL DEFAULT '{}',
			psk_hex TEXT NOT NULL DEFAULT '',
			credential_ref TEXT NOT NULL,
			credential_bound INTEGER NOT NULL DEFAULT 1,
			last_connected_at TEXT,
			last_error TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			archived_at TEXT,
			traffic_profile_id TEXT NOT NULL DEFAULT 'nnep-http-raw-v1',
			traffic_profile_json TEXT NOT NULL DEFAULT '',
			traffic_profile_hash TEXT NOT NULL DEFAULT '',
			pending_hash TEXT NOT NULL DEFAULT '',
			deployed_traffic_hash TEXT NOT NULL DEFAULT '',
			site_base_id_hex TEXT NOT NULL DEFAULT '',
			mount_type TEXT NOT NULL DEFAULT '',
			capabilities_json TEXT NOT NULL DEFAULT '{}',
			preferred_stream_mode TEXT NOT NULL DEFAULT '',
			env_tags_json TEXT NOT NULL DEFAULT '[]',
			status TEXT NOT NULL DEFAULT 'active' CHECK(status IN ('active','revoked','maintenance','archived')),
			proxy_site_id TEXT DEFAULT NULL REFERENCES sites(id) ON DELETE RESTRICT
		);`,
		`INSERT INTO sites_new (
			id, group_id, name, runtime, endpoint, proxy_url, proxy_has_auth, tls_verify,
			ca_cert_pem, tls_fingerprint, tls_ja3, custom_header_names, custom_query_param_names,
			custom_headers_json, custom_query_params_json, psk_hex, credential_ref, credential_bound,
			last_connected_at, last_error, created_at, archived_at, traffic_profile_id,
			traffic_profile_json, traffic_profile_hash, pending_hash, deployed_traffic_hash,
			site_base_id_hex, mount_type, capabilities_json, preferred_stream_mode,
			env_tags_json, status, proxy_site_id
		)
		SELECT
			id, group_id, name, runtime, endpoint, proxy_url, proxy_has_auth, tls_verify,
			ca_cert_pem, tls_fingerprint, tls_ja3, custom_header_names, custom_query_param_names,
			custom_headers_json, custom_query_params_json, psk_hex, credential_ref, credential_bound,
			last_connected_at, last_error, created_at, archived_at, traffic_profile_id,
			traffic_profile_json, traffic_profile_hash, pending_hash, deployed_traffic_hash,
			site_base_id_hex, mount_type, capabilities_json, preferred_stream_mode,
			env_tags_json, status,
			CASE WHEN TRIM(COALESCE(proxy_site_id, '')) = '' THEN NULL ELSE TRIM(proxy_site_id) END
		FROM sites;`,
		`DROP TABLE sites;`,
		`ALTER TABLE sites_new RENAME TO sites;`,
		`CREATE INDEX IF NOT EXISTS idx_sites_group ON sites(group_id, created_at ASC, id ASC);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_sites_site_base_id_hex ON sites(site_base_id_hex) WHERE site_base_id_hex <> '';`,
		`CREATE INDEX IF NOT EXISTS idx_sites_proxy_site_id ON sites(proxy_site_id);`,
		`CREATE TRIGGER IF NOT EXISTS trg_sites_status_insert
			BEFORE INSERT ON sites
			WHEN NEW.status NOT IN ('active','revoked','maintenance','archived')
			BEGIN
				SELECT RAISE(ABORT, 'invalid sites.status');
			END;`,
		`CREATE TRIGGER IF NOT EXISTS trg_sites_status_update
			BEFORE UPDATE OF status ON sites
			WHEN NEW.status NOT IN ('active','revoked','maintenance','archived')
			BEGIN
				SELECT RAISE(ABORT, 'invalid sites.status');
			END;`,
	}
	for _, st := range stmts {
		if _, err := s.db.Exec(st); err != nil {
			return fmt.Errorf("upgrade sites runtime check: %w", err)
		}
	}
	return nil
}

// RecoverInterruptedRuns marks any leftover running collection runs as interrupted on startup.
func (s *Store) RecoverInterruptedRuns(ctx context.Context) (int64, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := s.db.ExecContext(ctx,
		`UPDATE collection_runs SET status = 'interrupted', finished_at = ?, error_code = 'interrupted', error_detail = 'process restarted before completion' WHERE status = 'running'`,
		now,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// VacuumInto exports a consistent snapshot of the database using SQLite VACUUM INTO
// via a private sibling temp file so an existing destination is never destroyed on failure.
func (s *Store) VacuumInto(ctx context.Context, destPath string) error {
	absDest, err := filepath.Abs(destPath)
	if err != nil {
		return err
	}
	absDB, _ := filepath.Abs(s.dbPath)
	dbDir := filepath.Dir(absDB)
	// Reject aliasing live DB, WAL/SHM journals, lock file, or keyring directory
	protected := []string{
		absDB,
		absDB + "-wal",
		absDB + "-shm",
		filepath.Join(dbDir, "noone.lock"),
	}
	for _, p := range protected {
		if absDest == p {
			return fmt.Errorf("refusing to export onto protected workspace file %s", filepath.Base(p))
		}
	}
	keyringDir := filepath.Join(dbDir, "keyring")
	if absDest == keyringDir || strings.HasPrefix(absDest, keyringDir+string(filepath.Separator)) {
		return errors.New("refusing to export inside workspace keyring directory")
	}

	if err := os.MkdirAll(filepath.Dir(absDest), 0o700); err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(filepath.Dir(absDest), "."+filepath.Base(absDest)+".export-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	_ = os.Remove(tmpPath)
	var vacuumErr error
	if isMemoryDBPath(s.dbPath) {
		_, vacuumErr = s.db.ExecContext(ctx, `VACUUM INTO ?`, tmpPath)
	} else {
		// Open a dedicated read-only connection without query_only(1) so VACUUM INTO can write
		// to the destination temp file while reading the source WAL database without blocking Store.db writers.
		exportDSN := sqliteFileURI(s.dbPath, "mode=ro&_pragma=busy_timeout(5000)")
		exportDB, openErr := sql.Open("sqlite", exportDSN)
		if openErr != nil {
			_ = os.Remove(tmpPath)
			return fmt.Errorf("open sqlite export connection: %w", openErr)
		}
		exportDB.SetMaxOpenConns(1)
		_, vacuumErr = exportDB.ExecContext(ctx, `VACUUM INTO ?`, tmpPath)
		_ = exportDB.Close()
	}
	if vacuumErr != nil {
		_ = os.Remove(tmpPath)
		return vacuumErr
	}
	_ = os.Chmod(tmpPath, 0o600)
	if err := os.Rename(tmpPath, absDest); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// ==================== Site Groups ====================

type sqlQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func listSiteGroups(ctx context.Context, q sqlQuerier) ([]SiteGroup, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT id, name, parent_id, sort_order, is_default, created_at
		 FROM site_groups
		 ORDER BY is_default DESC, sort_order ASC, LOWER(name) ASC, created_at ASC, id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SiteGroup{}
	for rows.Next() {
		g, err := scanSiteGroup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *g)
	}
	return out, rows.Err()
}

func getSiteGroup(ctx context.Context, q sqlQuerier, id string) (*SiteGroup, error) {
	row := q.QueryRowContext(ctx,
		`SELECT id, name, parent_id, sort_order, is_default, created_at
		 FROM site_groups WHERE id = ?`, id,
	)
	return scanSiteGroup(row)
}

func (s *Store) ListSiteGroups(ctx context.Context) ([]SiteGroup, error) {
	return listSiteGroups(ctx, s.reader())
}

func (s *Store) GetSiteGroup(ctx context.Context, id string) (*SiteGroup, error) {
	return getSiteGroup(ctx, s.reader(), id)
}

type SiteGroupTx struct {
	tx *sql.Tx
}

func (t *SiteGroupTx) List(ctx context.Context) ([]SiteGroup, error) {
	return listSiteGroups(ctx, t.tx)
}

func (t *SiteGroupTx) Get(ctx context.Context, id string) (*SiteGroup, error) {
	return getSiteGroup(ctx, t.tx, id)
}

func (t *SiteGroupTx) Create(ctx context.Context, g SiteGroup) error {
	_, err := t.tx.ExecContext(ctx,
		`INSERT INTO site_groups (id, name, parent_id, sort_order, is_default, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		g.ID, g.Name, g.ParentID, g.SortOrder, boolToInt(g.IsDefault), g.CreatedAt,
	)
	return err
}

func (t *SiteGroupTx) Update(ctx context.Context, g SiteGroup) error {
	res, err := t.tx.ExecContext(ctx,
		`UPDATE site_groups SET name = ?, parent_id = ?, sort_order = ?
		 WHERE id = ? AND is_default = 0`,
		g.Name, g.ParentID, g.SortOrder, g.ID,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) WithSiteGroupTx(ctx context.Context, fn func(tx *SiteGroupTx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(&SiteGroupTx{tx: tx}); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteSiteGroupCascade atomically deletes a non-default group and all descendant subgroups,
// moving all sites in that subtree back to the Default group so no sites are lost.
func (s *Store) DeleteSiteGroupCascade(ctx context.Context, id string) ([]string, int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var isDef int
	err = tx.QueryRowContext(ctx, `SELECT is_default FROM site_groups WHERE id = ?`, id).Scan(&isDef)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	if isDef != 0 || id == DefaultGroupID {
		return nil, 0, errors.New("cannot delete default group")
	}

	rows, err := tx.QueryContext(ctx, `
		WITH RECURSIVE subtree(id) AS (
			SELECT id FROM site_groups WHERE id = ?
			UNION ALL
			SELECT g.id FROM site_groups g JOIN subtree s ON g.parent_id = s.id
		)
		SELECT id FROM subtree
	`, id)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	deletedIDs := []string{}
	for rows.Next() {
		var gid string
		if err := rows.Scan(&gid); err != nil {
			return nil, 0, err
		}
		deletedIDs = append(deletedIDs, gid)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if err := rows.Close(); err != nil {
		return nil, 0, err
	}

	moveRes, err := tx.ExecContext(ctx, `
		WITH RECURSIVE subtree(id) AS (
			SELECT id FROM site_groups WHERE id = ?
			UNION ALL
			SELECT g.id FROM site_groups g JOIN subtree s ON g.parent_id = s.id
		)
		UPDATE sites SET group_id = ? WHERE group_id IN (SELECT id FROM subtree)
	`, id, DefaultGroupID)
	if err != nil {
		return nil, 0, err
	}
	movedSites, _ := moveRes.RowsAffected()

	if _, err := tx.ExecContext(ctx, `DELETE FROM site_groups WHERE id = ?`, id); err != nil {
		return nil, 0, err
	}
	if err := tx.Commit(); err != nil {
		return nil, 0, err
	}
	return deletedIDs, movedSites, nil
}

func (s *Store) GetAllGroupSiteCounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.reader().QueryContext(ctx, `SELECT group_id, COUNT(*) FROM sites GROUP BY group_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]int)
	for rows.Next() {
		var gid string
		var cnt int
		if err := rows.Scan(&gid, &cnt); err != nil {
			return nil, err
		}
		out[gid] = cnt
	}
	return out, rows.Err()
}

func scanSiteGroup(sc rowScanner) (*SiteGroup, error) {
	var g SiteGroup
	var parent sql.NullString
	var isDef int
	err := sc.Scan(&g.ID, &g.Name, &parent, &g.SortOrder, &isDef, &g.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if parent.Valid && strings.TrimSpace(parent.String) != "" {
		v := parent.String
		g.ParentID = &v
	}
	g.IsDefault = isDef != 0
	return &g, nil
}

// ==================== Sites ====================

func encodeStringSliceJSON(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	b, err := json.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func decodeStringSliceJSON(raw string) []string {
	if strings.TrimSpace(raw) == "" || strings.TrimSpace(raw) == "[]" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil || len(out) == 0 {
		return nil
	}
	return out
}

func encodeStringMapJSON(m map[string]string) string {
	if len(m) == 0 {
		return "{}"
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func decodeStringMapJSON(raw string) map[string]string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" || trimmed == "null" {
		return nil
	}
	var out map[string]string
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil || len(out) == 0 {
		return nil
	}
	return out
}

func validateSiteProxyConfig(siteID, proxyURL, proxySiteID string) error {
	trimmedURL := strings.TrimSpace(proxyURL)
	trimmedSiteID := strings.TrimSpace(proxySiteID)
	if trimmedURL != "" && trimmedSiteID != "" {
		return ErrProxyConflict
	}
	if trimmedSiteID != "" && trimmedSiteID == strings.TrimSpace(siteID) {
		return fmt.Errorf("%w: site %s cannot proxy through itself", ErrProxyConflict, strings.TrimSpace(siteID))
	}
	return nil
}

func (s *Store) CreateSite(ctx context.Context, site Site) error {
	if err := validateSiteProxyConfig(site.ID, site.ProxyURL, site.ProxySiteID); err != nil {
		return err
	}
	if site.TrafficProfile != nil {
		if err := site.TrafficProfile.Validate(); err != nil {
			return err
		}
	}
	groupID := strings.TrimSpace(site.GroupID)
	if groupID == "" {
		groupID = DefaultGroupID
	}
	profileJSON := ""
	if site.TrafficProfile != nil {
		if raw, marshalErr := json.Marshal(site.TrafficProfile); marshalErr == nil {
			profileJSON = string(raw)
		}
	}
	if site.TrafficProfileID == "" {
		site.TrafficProfileID = "nnep-http-raw-v1"
	}
	lifecycleStatus := strings.TrimSpace(site.LifecycleStatus)
	if lifecycleStatus == "" {
		if site.ArchivedAt != nil {
			lifecycleStatus = "archived"
		} else {
			lifecycleStatus = "active"
		}
	}
	if err := ValidateSiteLifecycleStatus(lifecycleStatus); err != nil {
		return err
	}
	siteBaseIDHex := strings.ToLower(strings.TrimSpace(site.SiteBaseIDHex))
	preferredStreamMode := strings.TrimSpace(site.PreferredStreamMode)
	if err := ValidatePreferredStreamMode(preferredStreamMode); err != nil {
		return err
	}
	capsJSON := "{}"
	if site.Capabilities != nil {
		if raw, marshalErr := json.Marshal(site.Capabilities); marshalErr == nil {
			capsJSON = string(raw)
		}
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO sites (id, group_id, name, runtime, endpoint, proxy_url, proxy_has_auth, tls_verify, ca_cert_pem, tls_fingerprint, tls_ja3, custom_header_names, custom_query_param_names, custom_headers_json, custom_query_params_json, psk_hex, credential_ref, credential_bound, last_connected_at, last_error, created_at, archived_at, traffic_profile_id, traffic_profile_json, traffic_profile_hash, pending_hash, deployed_traffic_hash, site_base_id_hex, mount_type, capabilities_json, preferred_stream_mode, env_tags_json, status, proxy_site_id)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		site.ID, groupID, site.Name, site.Runtime, site.Endpoint, site.ProxyURL, boolToInt(site.ProxyHasAuth), boolToInt(site.TLSVerify), site.CACertPEM, site.TLSFingerprint, site.TLSJA3,
		encodeStringSliceJSON(site.CustomHeaderNames), encodeStringSliceJSON(site.CustomQueryParamNames),
		encodeStringMapJSON(site.CustomHeaders), encodeStringMapJSON(site.CustomQueryParams), strings.ToLower(strings.TrimSpace(site.PSKHex)),
		site.CredentialRef, boolToInt(site.CredentialBound), site.LastConnectedAt, site.LastError, site.CreatedAt, site.ArchivedAt, site.TrafficProfileID, profileJSON, site.TrafficProfileHash, site.PendingTrafficHash, site.DeployedTrafficHash,
		siteBaseIDHex, site.MountType, capsJSON, preferredStreamMode, encodeStringSliceJSON(site.EnvTags), lifecycleStatus, nullableForeignID(site.ProxySiteID),
	)
	return err
}

// UpdateSiteConfig atomically updates only configuration columns without overwriting
// concurrent runtime status updates (last_connected_at, last_error, archived_at).
func (s *Store) UpdateSiteConfig(ctx context.Context, site Site) error {
	if err := validateSiteProxyConfig(site.ID, site.ProxyURL, site.ProxySiteID); err != nil {
		return err
	}
	if site.TrafficProfile != nil {
		if err := site.TrafficProfile.Validate(); err != nil {
			return err
		}
	}
	groupID := strings.TrimSpace(site.GroupID)
	if groupID == "" {
		groupID = DefaultGroupID
	}
	if site.TrafficProfileID == "" {
		site.TrafficProfileID = "nnep-http-raw-v1"
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE sites SET group_id = ?, name = ?, runtime = ?, endpoint = ?, proxy_url = ?, proxy_has_auth = ?, proxy_site_id = ?, tls_verify = ?, ca_cert_pem = ?, tls_fingerprint = ?, tls_ja3 = ?, custom_header_names = ?, custom_query_param_names = ?, custom_headers_json = ?, custom_query_params_json = ?, credential_bound = ?, traffic_profile_id = ?, traffic_profile_json = ?, traffic_profile_hash = ?, pending_hash = ?, deployed_traffic_hash = ?
		 WHERE id = ?`,
		groupID, site.Name, site.Runtime, site.Endpoint, site.ProxyURL, boolToInt(site.ProxyHasAuth), nullableForeignID(site.ProxySiteID),
		boolToInt(site.TLSVerify), site.CACertPEM, site.TLSFingerprint, site.TLSJA3, encodeStringSliceJSON(site.CustomHeaderNames), encodeStringSliceJSON(site.CustomQueryParamNames), encodeStringMapJSON(site.CustomHeaders), encodeStringMapJSON(site.CustomQueryParams), boolToInt(site.CredentialBound), site.TrafficProfileID, trafficProfileJSON(site.TrafficProfile), site.TrafficProfileHash, site.PendingTrafficHash, site.DeployedTrafficHash, site.ID,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UpdateSiteFromImport(ctx context.Context, site Site, clearArchived bool) error {
	if err := validateSiteProxyConfig(site.ID, site.ProxyURL, site.ProxySiteID); err != nil {
		return err
	}
	if site.TrafficProfile != nil {
		if err := site.TrafficProfile.Validate(); err != nil {
			return err
		}
	}
	groupID := strings.TrimSpace(site.GroupID)
	if groupID == "" {
		groupID = DefaultGroupID
	}
	if site.TrafficProfileID == "" {
		site.TrafficProfileID = "nnep-http-raw-v1"
	}
	preferredStreamMode := strings.TrimSpace(site.PreferredStreamMode)
	if err := ValidatePreferredStreamMode(preferredStreamMode); err != nil {
		return err
	}
	siteBaseIDHex := strings.ToLower(strings.TrimSpace(site.SiteBaseIDHex))
	query := `UPDATE sites SET group_id = ?, name = ?, runtime = ?, endpoint = ?, proxy_url = ?, proxy_has_auth = ?, proxy_site_id = ?, tls_verify = ?, ca_cert_pem = ?, tls_fingerprint = ?, tls_ja3 = ?, custom_header_names = ?, custom_query_param_names = ?, custom_headers_json = ?, custom_query_params_json = ?, psk_hex = ?, credential_bound = 1, traffic_profile_id = ?, traffic_profile_json = ?, traffic_profile_hash = ?, pending_hash = '', deployed_traffic_hash = ?, site_base_id_hex = ?, preferred_stream_mode = ?, env_tags_json = ?`
	if clearArchived {
		query += `, archived_at = NULL, status = 'active'`
	}
	query += ` WHERE id = ?`
	res, err := s.db.ExecContext(ctx,
		query,
		groupID, site.Name, site.Runtime, site.Endpoint, site.ProxyURL, boolToInt(site.ProxyHasAuth), nullableForeignID(site.ProxySiteID),
		boolToInt(site.TLSVerify), site.CACertPEM, site.TLSFingerprint, site.TLSJA3,
		encodeStringSliceJSON(site.CustomHeaderNames), encodeStringSliceJSON(site.CustomQueryParamNames),
		encodeStringMapJSON(site.CustomHeaders), encodeStringMapJSON(site.CustomQueryParams),
		strings.ToLower(strings.TrimSpace(site.PSKHex)),
		site.TrafficProfileID, trafficProfileJSON(site.TrafficProfile), site.TrafficProfileHash, site.DeployedTrafficHash,
		siteBaseIDHex, preferredStreamMode, encodeStringSliceJSON(site.EnvTags), site.ID,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UpdateSitePSKHex(ctx context.Context, siteID, pskHex string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE sites SET psk_hex = ? WHERE id = ?`,
		strings.ToLower(strings.TrimSpace(pskHex)), siteID,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetSiteCredentialBound atomically updates only the credential_bound flag.
func (s *Store) SetSiteCredentialBound(ctx context.Context, siteID string, bound bool) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE sites SET credential_bound = ? WHERE id = ?`,
		boolToInt(bound), siteID,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UpdateSiteRuntime(ctx context.Context, siteID, siteRuntime string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE sites SET runtime = ? WHERE id = ?`, siteRuntime, siteID,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetSiteArchivedAt atomically updates only the archived_at column.
func (s *Store) SetSiteArchivedAt(ctx context.Context, siteID string, archivedAt *string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE sites SET archived_at = ? WHERE id = ?`,
		archivedAt, siteID,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteSite(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	refSites, err := querySiteRefsTx(ctx, tx, id)
	if err != nil {
		return err
	}
	refProxies, err := queryProxyRefsTx(ctx, tx, id)
	if err != nil {
		return err
	}

	if len(refSites) > 0 || len(refProxies) > 0 {
		return &SiteInUseAsProxyError{
			SiteID:             id,
			ReferencingSites:   refSites,
			ReferencingProxies: refProxies,
		}
	}

	res, err := tx.ExecContext(ctx, `DELETE FROM sites WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// RecordSiteConnectionResult atomically updates only connection status fields without
// overwriting concurrent archive/endpoint/credential edits.
func (s *Store) RecordSiteConnectionResult(ctx context.Context, siteID, expectedEndpoint string, connectedAt *string, lastErr string) error {
	if connectedAt != nil {
		_, err := s.db.ExecContext(ctx,
			`UPDATE sites SET last_connected_at = ?, last_error = ''
			 WHERE id = ? AND endpoint = ? AND archived_at IS NULL`,
			*connectedAt, siteID, expectedEndpoint,
		)
		return err
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE sites SET last_error = ?
		 WHERE id = ? AND endpoint = ? AND archived_at IS NULL`,
		lastErr, siteID, expectedEndpoint,
	)
	return err
}

func extractSnapshotSummaryFromBody(bodyJSON string) (*SiteHostOS, *SiteRuntimeInfo, error) {
	if strings.TrimSpace(bodyJSON) == "" {
		return nil, nil, nil
	}
	var payload struct {
		Host struct {
			OSFamily      string `json:"os_family"`
			OSName        string `json:"os_name"`
			OSVersion     string `json:"os_version"`
			KernelVersion string `json:"kernel_version"`
			Arch          string `json:"arch"`
		} `json:"host"`
		Container *struct {
			IsContainer bool   `json:"is_container"`
			Runtime     string `json:"runtime"`
			K8sDetected bool   `json:"k8s_detected"`
		} `json:"container"`
		Runtime struct {
			LanguageVersion string `json:"language_version"`
			Container       string `json:"container"`
			SAPIOrHost      string `json:"sapi_or_host"`
		} `json:"runtime"`
	}
	if err := json.Unmarshal([]byte(bodyJSON), &payload); err != nil {
		return nil, nil, fmt.Errorf("decode snapshot summary: %w", err)
	}

	var hostOS *SiteHostOS
	osInfo := SiteHostOS{
		OSFamily:      strings.TrimSpace(payload.Host.OSFamily),
		OSName:        strings.TrimSpace(payload.Host.OSName),
		OSVersion:     strings.TrimSpace(payload.Host.OSVersion),
		KernelVersion: strings.TrimSpace(payload.Host.KernelVersion),
		Arch:          strings.TrimSpace(payload.Host.Arch),
	}
	if payload.Container != nil && (payload.Container.IsContainer || payload.Container.K8sDetected) {
		osInfo.IsContainer = true
		osInfo.K8sDetected = payload.Container.K8sDetected
		cRuntime := strings.TrimSpace(payload.Container.Runtime)
		if cRuntime != "" && !strings.EqualFold(cRuntime, "none") && !strings.EqualFold(cRuntime, "unknown") {
			osInfo.ContainerRuntime = cRuntime
		}
	}
	if (osInfo.OSFamily != "" && !strings.EqualFold(osInfo.OSFamily, "unknown")) ||
		osInfo.OSName != "" ||
		osInfo.OSVersion != "" ||
		osInfo.KernelVersion != "" ||
		osInfo.IsContainer {
		hostOS = &osInfo
	}

	var runtimeInfo *SiteRuntimeInfo
	rt := SiteRuntimeInfo{
		Version:    strings.TrimSpace(payload.Runtime.LanguageVersion),
		Container:  strings.TrimSpace(payload.Runtime.Container),
		SAPIOrHost: strings.TrimSpace(payload.Runtime.SAPIOrHost),
	}
	if rt.Version != "" || rt.Container != "" || rt.SAPIOrHost != "" {
		runtimeInfo = &rt
	}

	return hostOS, runtimeInfo, nil
}

func (s *Store) GetSiteSnapshotStat(ctx context.Context, siteID string) (SiteSnapshotStat, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT snapshot_count, latest_received_at,
		        has_host_os, os_family, os_name, os_version, kernel_version, arch,
		        is_container, container_runtime, k8s_detected,
		        has_runtime_info, runtime_version, runtime_container, runtime_sapi_or_host
		 FROM site_snapshot_summaries
		 WHERE site_id = ?`, siteID,
	)
	stat, err := scanSiteSnapshotSummaryStat(row)
	if errors.Is(err, sql.ErrNoRows) {
		return SiteSnapshotStat{}, nil
	}
	if err != nil {
		return SiteSnapshotStat{}, err
	}
	return stat, nil
}

func (s *Store) GetAllSiteSnapshotStats(ctx context.Context, filter ...SiteListFilter) (map[string]SiteSnapshotStat, error) {
	f := resolveSiteListFilter(filter)
	var (
		q    string
		args []any
	)
	if f.GroupID == "" && f.IncludeArchived {
		q = `SELECT site_id, snapshot_count, latest_received_at,
		            has_host_os, os_family, os_name, os_version, kernel_version, arch,
		            is_container, container_runtime, k8s_detected,
		            has_runtime_info, runtime_version, runtime_container, runtime_sapi_or_host
		     FROM site_snapshot_summaries`
	} else {
		where, wArgs := buildSiteWhereClause("s", f)
		q = `SELECT ss.site_id, ss.snapshot_count, ss.latest_received_at,
		            ss.has_host_os, ss.os_family, ss.os_name, ss.os_version, ss.kernel_version, ss.arch,
		            ss.is_container, ss.container_runtime, ss.k8s_detected,
		            ss.has_runtime_info, ss.runtime_version, ss.runtime_container, ss.runtime_sapi_or_host
		     FROM sites s
		     JOIN site_snapshot_summaries ss ON ss.site_id = s.id` + where
		args = wArgs
	}
	rows, err := s.reader().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]SiteSnapshotStat)
	for rows.Next() {
		siteID, stat, err := scanSiteSnapshotSummaryWithSiteID(rows)
		if err != nil {
			return nil, err
		}
		out[siteID] = stat
	}
	return out, rows.Err()
}

func (s *Store) GetAllSiteLatestRuns(ctx context.Context, filter ...SiteListFilter) (map[string]CollectionRun, error) {
	f := resolveSiteListFilter(filter)
	where, args := buildSiteWhereClause("s", f)
	q := `SELECT r.id, r.site_id, r.client_id, r.idempotency_key, r.params_hash,
	             r.status, r.started_at, r.finished_at, r.error_code, r.error_detail
	      FROM sites s
	      JOIN collection_runs r
	        ON r.id = (
	          SELECT cr.id
	          FROM collection_runs cr
	          WHERE cr.site_id = s.id
	          ORDER BY cr.started_at DESC, cr.id DESC
	          LIMIT 1
	        )` + where
	rows, err := s.reader().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]CollectionRun)
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out[r.SiteID] = *r
	}
	return out, rows.Err()
}

func (s *Store) GetSite(ctx context.Context, id string) (*Site, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT id, group_id, name, runtime, endpoint, proxy_url, proxy_has_auth, proxy_site_id, tls_verify, ca_cert_pem, tls_fingerprint, tls_ja3, custom_header_names, custom_query_param_names, custom_headers_json, custom_query_params_json, psk_hex, credential_ref, credential_bound, last_connected_at, last_error, created_at, archived_at, traffic_profile_id, traffic_profile_json, traffic_profile_hash, pending_hash, deployed_traffic_hash, site_base_id_hex, mount_type, capabilities_json, preferred_stream_mode, env_tags_json, status
		 FROM sites WHERE id = ?`, id)
	return scanSite(row)
}

func (s *Store) ListSites(ctx context.Context, includeArchived bool) ([]Site, error) {
	return s.ListSitesFiltered(ctx, SiteListFilter{IncludeArchived: includeArchived})
}

func (s *Store) ListSitesFiltered(ctx context.Context, filter SiteListFilter) ([]Site, error) {
	f := resolveSiteListFilter([]SiteListFilter{filter})
	where, args := buildSiteWhereClause("", f)
	q := `SELECT id, group_id, name, runtime, endpoint, proxy_url, proxy_has_auth, proxy_site_id, tls_verify, ca_cert_pem, tls_fingerprint, tls_ja3, custom_header_names, custom_query_param_names, custom_headers_json, custom_query_params_json, psk_hex, credential_ref, credential_bound, last_connected_at, last_error, created_at, archived_at, traffic_profile_id, traffic_profile_json, traffic_profile_hash, pending_hash, deployed_traffic_hash, site_base_id_hex, mount_type, capabilities_json, preferred_stream_mode, env_tags_json, status FROM sites` + where + ` ORDER BY created_at ASC, id ASC`
	rows, err := s.reader().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Site{}
	for rows.Next() {
		st, err := scanSite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *st)
	}
	return out, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanSite(sc rowScanner) (*Site, error) {
	var st Site
	var proxyAuth, tlsV, credB int
	var customHeaderNamesJSON, customQueryParamNamesJSON string
	var customHeadersMapJSON, customQueryParamsMapJSON string
	var trafficProfileJSONRaw string
	var capabilitiesJSONRaw, envTagsJSONRaw string
	var proxySiteID, lastConn, archived sql.NullString
	err := sc.Scan(
		&st.ID, &st.GroupID, &st.Name, &st.Runtime, &st.Endpoint, &st.ProxyURL, &proxyAuth, &proxySiteID, &tlsV, &st.CACertPEM, &st.TLSFingerprint, &st.TLSJA3,
		&customHeaderNamesJSON, &customQueryParamNamesJSON, &customHeadersMapJSON, &customQueryParamsMapJSON, &st.PSKHex, &st.CredentialRef, &credB, &lastConn, &st.LastError, &st.CreatedAt, &archived, &st.TrafficProfileID, &trafficProfileJSONRaw, &st.TrafficProfileHash, &st.PendingTrafficHash, &st.DeployedTrafficHash,
		&st.SiteBaseIDHex, &st.MountType, &capabilitiesJSONRaw, &st.PreferredStreamMode, &envTagsJSONRaw, &st.LifecycleStatus,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(st.GroupID) == "" {
		st.GroupID = DefaultGroupID
	}
	if proxySiteID.Valid {
		st.ProxySiteID = strings.TrimSpace(proxySiteID.String)
	}
	st.CustomHeaderNames = decodeStringSliceJSON(customHeaderNamesJSON)
	st.CustomQueryParamNames = decodeStringSliceJSON(customQueryParamNamesJSON)
	st.CustomHeaders = decodeStringMapJSON(customHeadersMapJSON)
	st.CustomQueryParams = decodeStringMapJSON(customQueryParamsMapJSON)
	st.EnvTags = decodeStringSliceJSON(envTagsJSONRaw)
	st.ProxyHasAuth = proxyAuth != 0
	st.TLSVerify = tlsV != 0
	st.CredentialBound = credB != 0
	if strings.TrimSpace(trafficProfileJSONRaw) != "" {
		var profile traffic.TrafficProfile
		if json.Unmarshal([]byte(trafficProfileJSONRaw), &profile) == nil {
			st.TrafficProfile = &profile
		}
	}
	if trimmed := strings.TrimSpace(capabilitiesJSONRaw); trimmed != "" && trimmed != "{}" {
		var caps handshake.EndpointCapabilities
		if json.Unmarshal([]byte(trimmed), &caps) == nil && caps.Status != "" {
			st.Capabilities = &caps
		}
	}
	if lastConn.Valid {
		v := lastConn.String
		st.LastConnectedAt = &v
	}
	if archived.Valid {
		v := archived.String
		st.ArchivedAt = &v
	}
	return &st, nil
}

func trafficProfileJSON(profile *traffic.TrafficProfile) string {
	if profile == nil {
		return ""
	}
	raw, err := json.Marshal(profile)
	if err != nil {
		return ""
	}
	return string(raw)
}

func (s *Store) querySingleDistinctSitePSKForProfile(profileID string) string {
	rows, err := s.db.Query(
		`SELECT DISTINCT LOWER(TRIM(psk_hex)) FROM sites WHERE traffic_profile_id = ? AND LENGTH(TRIM(psk_hex)) = 64`,
		profileID,
	)
	if err != nil {
		return ""
	}
	defer rows.Close()

	var candidates []string
	for rows.Next() {
		var psk string
		if err := rows.Scan(&psk); err != nil {
			return ""
		}
		if _, _, derErr := traffic.DerivePSKFromPassword(psk); derErr == nil {
			candidates = append(candidates, psk)
		}
	}
	if rows.Err() != nil || len(candidates) != 1 {
		return ""
	}
	return candidates[0]
}

func (s *Store) backfillTrafficProfileCredentials() error {
	type pendingRow struct {
		id       string
		builtin  int
		password string
		pskHex   string
		specJSON string
	}
	pending, err := func() ([]pendingRow, error) {
		rows, qerr := s.db.Query(
			`SELECT id, builtin, password, psk_hex, spec_json FROM traffic_profiles WHERE TRIM(psk_hex) = '' OR TRIM(password) = ''`,
		)
		if qerr != nil {
			return nil, fmt.Errorf("query traffic profiles missing credentials: %w", qerr)
		}
		defer rows.Close()

		var out []pendingRow
		for rows.Next() {
			var r pendingRow
			if scanErr := rows.Scan(&r.id, &r.builtin, &r.password, &r.pskHex, &r.specJSON); scanErr != nil {
				return nil, scanErr
			}
			out = append(out, r)
		}
		if rerr := rows.Err(); rerr != nil {
			return nil, rerr
		}
		return out, nil
	}()
	if err != nil {
		return err
	}
	for _, r := range pending {
		var spec traffic.TrafficProfile
		parsed := json.Unmarshal([]byte(r.specJSON), &spec) == nil && strings.TrimSpace(r.specJSON) != ""
		if strings.TrimSpace(r.password) != "" {
			spec.Password = strings.TrimSpace(r.password)
		}
		if strings.TrimSpace(r.pskHex) != "" {
			spec.PSKHex = strings.TrimSpace(r.pskHex)
		}
		if r.builtin == 0 && strings.TrimSpace(spec.Password) == "" && strings.TrimSpace(spec.PSKHex) == "" {
			if legacySitePSK := s.querySingleDistinctSitePSKForProfile(r.id); legacySitePSK != "" {
				spec.Password = legacySitePSK
				spec.PSKHex = legacySitePSK
			}
		}
		var pw, pskHex string
		if withCreds, credErr := spec.WithCredentials(""); credErr == nil {
			pw = withCreds.Password
			pskHex = withCreds.PSKHex
			spec.Password = pw
			spec.PSKHex = pskHex
		} else {
			genPW, genErr := traffic.GenerateProfilePassword()
			if genErr != nil {
				return genErr
			}
			_, genHex, derErr := traffic.DerivePSKFromPassword(genPW)
			if derErr != nil {
				return derErr
			}
			pw = genPW
			pskHex = genHex
			spec.Password = pw
			spec.PSKHex = pskHex
		}
		nextSpec := r.specJSON
		if parsed {
			if rawMap := map[string]any{}; json.Unmarshal([]byte(r.specJSON), &rawMap) == nil && len(rawMap) > 0 {
				rawMap["password"] = pw
				rawMap["psk_hex"] = pskHex
				if updated, merr := json.Marshal(rawMap); merr == nil {
					nextSpec = string(updated)
				}
			}
		}
		if _, err := s.db.Exec(
			`UPDATE traffic_profiles SET password = ?, psk_hex = ?, spec_json = ? WHERE id = ?`,
			pw, pskHex, nextSpec, r.id,
		); err != nil {
			return fmt.Errorf("backfill credentials for traffic profile %s: %w", r.id, err)
		}
	}
	return nil
}

func (s *Store) ListTrafficProfiles(ctx context.Context) ([]TrafficProfileRecord, error) {
	rows, err := s.reader().QueryContext(ctx, `SELECT id, name, description, builtin, password, psk_hex, spec_json, contract_hash, created_at, updated_at FROM traffic_profiles ORDER BY builtin DESC, LOWER(name), id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	profiles := []TrafficProfileRecord{}
	for rows.Next() {
		var profile TrafficProfileRecord
		var builtin int
		if err := rows.Scan(&profile.ID, &profile.Name, &profile.Description, &builtin, &profile.Password, &profile.PSKHex, &profile.SpecJSON, &profile.ContractHash, &profile.CreatedAt, &profile.UpdatedAt); err != nil {
			return nil, err
		}
		profile.Builtin = builtin != 0
		profiles = append(profiles, profile)
	}
	return profiles, rows.Err()
}

func (s *Store) GetTrafficProfile(ctx context.Context, id string) (*TrafficProfileRecord, error) {
	var profile TrafficProfileRecord
	var builtin int
	err := s.reader().QueryRowContext(ctx, `SELECT id, name, description, builtin, password, psk_hex, spec_json, contract_hash, created_at, updated_at FROM traffic_profiles WHERE id = ?`, id).Scan(&profile.ID, &profile.Name, &profile.Description, &builtin, &profile.Password, &profile.PSKHex, &profile.SpecJSON, &profile.ContractHash, &profile.CreatedAt, &profile.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	profile.Builtin = builtin != 0
	return &profile, nil
}

func (s *Store) CreateTrafficProfile(ctx context.Context, profile TrafficProfileRecord) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO traffic_profiles (id, name, description, builtin, password, psk_hex, spec_json, contract_hash, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, profile.ID, profile.Name, profile.Description, boolToInt(profile.Builtin), profile.Password, strings.ToLower(strings.TrimSpace(profile.PSKHex)), profile.SpecJSON, profile.ContractHash, profile.CreatedAt, profile.UpdatedAt)
	if err != nil && sqlitedb.IsUniqueConstraint(err) {
		return fmt.Errorf("%w: %w", ErrConflict, err)
	}
	return err
}

func (s *Store) UpsertBuiltinTrafficProfile(ctx context.Context, profile TrafficProfileRecord) error {
	var existingPassword, existingPSK string
	err := s.db.QueryRowContext(ctx, `SELECT password, psk_hex FROM traffic_profiles WHERE id = ? AND builtin = 1`, profile.ID).Scan(&existingPassword, &existingPSK)
	if err == nil {
		pw := profile.Password
		pskHex := strings.ToLower(strings.TrimSpace(profile.PSKHex))
		specJSON := profile.SpecJSON
		if strings.TrimSpace(existingPSK) != "" {
			pw = existingPassword
			pskHex = strings.ToLower(strings.TrimSpace(existingPSK))
			var parsed traffic.TrafficProfile
			if json.Unmarshal([]byte(specJSON), &parsed) == nil {
				parsed.Password = pw
				parsed.PSKHex = pskHex
				if raw, merr := json.Marshal(parsed); merr == nil {
					specJSON = string(raw)
				}
			}
		}
		_, updErr := s.db.ExecContext(ctx,
			`UPDATE traffic_profiles SET name = ?, description = ?, password = ?, psk_hex = ?, spec_json = ?, contract_hash = ?, updated_at = ? WHERE id = ? AND builtin = 1`,
			profile.Name, profile.Description, pw, pskHex, specJSON, profile.ContractHash, profile.UpdatedAt, profile.ID)
		return updErr
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO traffic_profiles (id, name, description, builtin, password, psk_hex, spec_json, contract_hash, created_at, updated_at) VALUES (?, ?, ?, 1, ?, ?, ?, ?, ?, ?)`,
		profile.ID, profile.Name, profile.Description, profile.Password, strings.ToLower(strings.TrimSpace(profile.PSKHex)), profile.SpecJSON, profile.ContractHash, profile.CreatedAt, profile.UpdatedAt)
	return err
}

func (s *Store) CountSitesByTrafficProfile(ctx context.Context, profileID string) (int, error) {
	var count int
	err := s.reader().QueryRowContext(ctx, `SELECT COUNT(1) FROM sites WHERE traffic_profile_id = ?`, profileID).Scan(&count)
	return count, err
}

func (s *Store) UpdateTrafficProfile(ctx context.Context, profile TrafficProfileRecord) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var builtin int
	if err := tx.QueryRowContext(ctx, `SELECT builtin FROM traffic_profiles WHERE id = ?`, profile.ID).Scan(&builtin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if builtin != 0 {
		return ErrNotFound
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM sites WHERE traffic_profile_id = ?`, profile.ID).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return fmt.Errorf("%w: %s is referenced by %d site(s)", ErrTrafficProfileInUse, profile.ID, count)
	}
	res, err := tx.ExecContext(ctx, `UPDATE traffic_profiles SET name = ?, description = ?, password = ?, psk_hex = ?, spec_json = ?, contract_hash = ?, updated_at = ? WHERE id = ? AND builtin = 0`, profile.Name, profile.Description, profile.Password, strings.ToLower(strings.TrimSpace(profile.PSKHex)), profile.SpecJSON, profile.ContractHash, profile.UpdatedAt, profile.ID)
	if err != nil {
		if sqlitedb.IsUniqueConstraint(err) {
			return fmt.Errorf("%w: %w", ErrConflict, err)
		}
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

func (s *Store) UpdateTrafficProfileCredentials(ctx context.Context, id, password, pskHex, specJSON, updatedAt string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM traffic_profiles WHERE id = ?`, id).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM sites WHERE traffic_profile_id = ?`, id).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return fmt.Errorf("%w: %s is referenced by %d site(s)", ErrTrafficProfileInUse, id, count)
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE traffic_profiles SET password = ?, psk_hex = ?, spec_json = ?, updated_at = ? WHERE id = ?`,
		password, strings.ToLower(strings.TrimSpace(pskHex)), specJSON, updatedAt, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

func (s *Store) SyncSitesForTrafficProfile(ctx context.Context, profileID, prevPSKHex, pskHex, profileJSON, contractHash string, forcePSK bool) ([]string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	type boundSiteRow struct {
		id     string
		pskHex string
	}
	boundSites, err := func() ([]boundSiteRow, error) {
		rows, qerr := tx.QueryContext(ctx, `SELECT id, psk_hex FROM sites WHERE traffic_profile_id = ?`, profileID)
		if qerr != nil {
			return nil, qerr
		}
		defer rows.Close()

		var out []boundSiteRow
		for rows.Next() {
			var r boundSiteRow
			if scanErr := rows.Scan(&r.id, &r.pskHex); scanErr != nil {
				return nil, scanErr
			}
			out = append(out, r)
		}
		if rerr := rows.Err(); rerr != nil {
			return nil, rerr
		}
		return out, nil
	}()
	if err != nil {
		return nil, err
	}

	normPrev := strings.ToLower(strings.TrimSpace(prevPSKHex))
	normNext := strings.ToLower(strings.TrimSpace(pskHex))
	siteIDs := make([]string, 0, len(boundSites))
	for _, st := range boundSites {
		siteIDs = append(siteIDs, st.id)
		curPSK := strings.ToLower(strings.TrimSpace(st.pskHex))
		if forcePSK || curPSK == "" || (normPrev != "" && curPSK == normPrev) {
			if _, err := tx.ExecContext(ctx,
				`UPDATE sites SET psk_hex = ?, traffic_profile_json = ?, traffic_profile_hash = ? WHERE id = ?`,
				normNext, profileJSON, contractHash, st.id,
			); err != nil {
				return nil, err
			}
			continue
		}
		// Preserve site-specific / legacy pre-migration PSK when syncing non-password contract edits.
		siteProfileJSON := profileJSON
		var parsed traffic.TrafficProfile
		if json.Unmarshal([]byte(profileJSON), &parsed) == nil {
			parsed.Password = curPSK
			parsed.PSKHex = curPSK
			if raw, merr := json.Marshal(parsed); merr == nil {
				siteProfileJSON = string(raw)
			}
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE sites SET traffic_profile_json = ?, traffic_profile_hash = ? WHERE id = ?`,
			siteProfileJSON, contractHash, st.id,
		); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return siteIDs, nil
}

func (s *Store) DeleteTrafficProfile(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var builtin int
	if err := tx.QueryRowContext(ctx, `SELECT builtin FROM traffic_profiles WHERE id = ?`, id).Scan(&builtin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if builtin != 0 {
		return ErrNotFound
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM sites WHERE traffic_profile_id = ?`, id).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return fmt.Errorf("%w: %s is referenced by %d site(s)", ErrTrafficProfileInUse, id, count)
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM traffic_profiles WHERE id = ? AND builtin = 0`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

func (s *Store) UpdateSitePendingTrafficHash(ctx context.Context, siteID, hash string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE sites SET pending_hash = ? WHERE id = ?`, hash, siteID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ConfirmSiteDeployment(ctx context.Context, siteID, hash string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE sites SET deployed_traffic_hash = ?, pending_hash = '' WHERE id = ? AND (pending_hash = ? OR traffic_profile_hash = ?)`, hash, siteID, hash, hash)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var exists int
		if err := s.db.QueryRowContext(ctx, `SELECT 1 FROM sites WHERE id = ?`, siteID).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return ErrConflict
	}
	return nil
}

// ==================== Collection Runs & Snapshots ====================

func (s *Store) StartCollectionRun(ctx context.Context, run CollectionRun) (*CollectionRun, bool, error) {
	// Check idempotency key first if provided
	if run.IdempotencyKey != "" {
		existing, err := s.GetRunByIdempotencyKey(ctx, run.ClientID, run.IdempotencyKey)
		if err == nil {
			if existing.SiteID != run.SiteID || (run.ParamsHash != "" && existing.ParamsHash != "" && existing.ParamsHash != run.ParamsHash) {
				return nil, false, ErrIdempotencyClash
			}
			return existing, true, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return nil, false, err
		}
	}

	_, err := s.db.ExecContext(ctx,
		`INSERT INTO collection_runs (id, site_id, client_id, idempotency_key, params_hash, status, started_at, error_code, error_detail)
		 VALUES (?, ?, ?, ?, ?, 'running', ?, '', '')`,
		run.ID, run.SiteID, run.ClientID, run.IdempotencyKey, run.ParamsHash, run.StartedAt,
	)
	if err != nil {
		if sqlitedb.IsUniqueConstraint(err) {
			if run.IdempotencyKey != "" {
				if existing, gerr := s.GetRunByIdempotencyKey(ctx, run.ClientID, run.IdempotencyKey); gerr == nil {
					if existing.SiteID != run.SiteID || (run.ParamsHash != "" && existing.ParamsHash != "" && existing.ParamsHash != run.ParamsHash) {
						return nil, false, ErrIdempotencyClash
					}
					return existing, true, nil
				}
			}
			if _, gerr := s.GetRunningRunForSite(ctx, run.SiteID); gerr == nil {
				return nil, false, ErrAlreadyRunning
			}
		}
		return nil, false, err
	}
	run.Status = "running"
	return &run, false, nil
}

func (s *Store) GetRunByIdempotencyKey(ctx context.Context, clientID, key string) (*CollectionRun, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT id, site_id, client_id, idempotency_key, params_hash, status, started_at, finished_at, error_code, error_detail
		 FROM collection_runs WHERE client_id = ? AND idempotency_key = ?`, clientID, key)
	return scanRun(row)
}

func (s *Store) GetRunningRunForSite(ctx context.Context, siteID string) (*CollectionRun, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT id, site_id, client_id, idempotency_key, params_hash, status, started_at, finished_at, error_code, error_detail
		 FROM collection_runs WHERE site_id = ? AND status = 'running'`, siteID)
	return scanRun(row)
}

func (s *Store) GetRun(ctx context.Context, id string) (*CollectionRun, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT id, site_id, client_id, idempotency_key, params_hash, status, started_at, finished_at, error_code, error_detail
		 FROM collection_runs WHERE id = ?`, id)
	return scanRun(row)
}

func (s *Store) ListRuns(ctx context.Context, siteID string, limit int) ([]CollectionRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, client_id, idempotency_key, params_hash, status, started_at, finished_at, error_code, error_detail
		 FROM collection_runs WHERE site_id = ? ORDER BY started_at DESC, id DESC LIMIT ?`, siteID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CollectionRun{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func scanRun(sc rowScanner) (*CollectionRun, error) {
	var r CollectionRun
	var finished sql.NullString
	err := sc.Scan(&r.ID, &r.SiteID, &r.ClientID, &r.IdempotencyKey, &r.ParamsHash, &r.Status, &r.StartedAt, &finished, &r.ErrorCode, &r.ErrorDetail)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if finished.Valid {
		v := finished.String
		r.FinishedAt = &v
	}
	return &r, nil
}

// CompleteCollectionRun atomically marks a run succeeded, inserts the snapshot, updates the site's
// materialized snapshot summary, updates site last_connected_at, and writes activity_log.
func (s *Store) CompleteCollectionRun(ctx context.Context, snap Snapshot, act ActivityEntry) error {
	hostOS, runtimeInfo, err := extractSnapshotSummaryFromBody(snap.BodyJSON)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`UPDATE collection_runs SET status = 'succeeded', finished_at = ?, error_code = '', error_detail = '' WHERE id = ?`,
		snap.ReceivedAt, snap.RunID,
	); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO snapshots (run_id, site_id, observed_at, received_at, schema_version, collector_version, runtime, summary_text, body_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		snap.RunID, snap.SiteID, snap.ObservedAt, snap.ReceivedAt, snap.SchemaVersion, snap.CollectorVersion, snap.Runtime, snap.SummaryText, snap.BodyJSON,
	); err != nil {
		return err
	}
	if err := upsertSiteSnapshotSummaryTx(ctx, tx, snap, hostOS, runtimeInfo); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE sites SET last_connected_at = ?, last_error = '' WHERE id = ?`,
		snap.ReceivedAt, snap.SiteID,
	); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO activity_log (id, created_at, actor_type, client_id, request_id, action, target_site_id, target_path, decision, result_code, details_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		act.ID, act.CreatedAt, act.ActorType, act.ClientID, act.RequestID, act.Action, act.TargetSiteID, act.TargetPath, act.Decision, act.ResultCode, marshalActivityDetails(act.Details),
	); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) FailCollectionRun(ctx context.Context, runID, siteID, errCode, errDetail string, act ActivityEntry) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx,
		`UPDATE collection_runs SET status = 'failed', finished_at = ?, error_code = ?, error_detail = ? WHERE id = ?`,
		now, errCode, errDetail, runID,
	); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE sites SET last_error = ? WHERE id = ?`,
		errCode, siteID,
	); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO activity_log (id, created_at, actor_type, client_id, request_id, action, target_site_id, target_path, decision, result_code, details_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		act.ID, act.CreatedAt, act.ActorType, act.ClientID, act.RequestID, act.Action, act.TargetSiteID, act.TargetPath, act.Decision, act.ResultCode, marshalActivityDetails(act.Details),
	); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetSnapshot(ctx context.Context, runID string) (*Snapshot, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT run_id, site_id, observed_at, received_at, schema_version, collector_version, runtime, summary_text, body_json
		 FROM snapshots WHERE run_id = ?`, runID)
	return scanSnapshot(row)
}

func (s *Store) GetLatestSnapshot(ctx context.Context, siteID string) (*Snapshot, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT run_id, site_id, observed_at, received_at, schema_version, collector_version, runtime, summary_text, body_json
		 FROM snapshots WHERE site_id = ? ORDER BY received_at DESC, run_id DESC LIMIT 1`, siteID)
	return scanSnapshot(row)
}

// ListSnapshotMetas returns snapshot metadata and summary_text without loading body_json.
func (s *Store) ListSnapshotMetas(ctx context.Context, siteID string, limit int) ([]Snapshot, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT run_id, site_id, observed_at, received_at, schema_version, collector_version, runtime, summary_text
		 FROM snapshots WHERE site_id = ? ORDER BY received_at DESC, run_id DESC LIMIT ?`, siteID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Snapshot{}
	for rows.Next() {
		var sn Snapshot
		if err := rows.Scan(&sn.RunID, &sn.SiteID, &sn.ObservedAt, &sn.ReceivedAt, &sn.SchemaVersion, &sn.CollectorVersion, &sn.Runtime, &sn.SummaryText); err != nil {
			return nil, err
		}
		out = append(out, sn)
	}
	return out, rows.Err()
}

func (s *Store) ListSnapshots(ctx context.Context, siteID string, limit int) ([]Snapshot, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT run_id, site_id, observed_at, received_at, schema_version, collector_version, runtime, summary_text, body_json
		 FROM snapshots WHERE site_id = ? ORDER BY received_at DESC, run_id DESC LIMIT ?`, siteID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Snapshot{}
	for rows.Next() {
		sn, err := scanSnapshot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *sn)
	}
	return out, rows.Err()
}

func scanSnapshot(sc rowScanner) (*Snapshot, error) {
	var sn Snapshot
	err := sc.Scan(&sn.RunID, &sn.SiteID, &sn.ObservedAt, &sn.ReceivedAt, &sn.SchemaVersion, &sn.CollectorVersion, &sn.Runtime, &sn.SummaryText, &sn.BodyJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &sn, nil
}

// ==================== Platform MCP Config & Site Permissions ====================

func (s *Store) GetMCPConfig(ctx context.Context) (*MCPConfig, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT token, token_hash, status, created_at, rotated_at, last_used_at FROM mcp_config WHERE id = 1`)
	var cfg MCPConfig
	var rotated, lastUsed sql.NullString
	err := row.Scan(&cfg.Token, &cfg.TokenHash, &cfg.Status, &cfg.CreatedAt, &rotated, &lastUsed)
	if errors.Is(err, sql.ErrNoRows) {
		return &MCPConfig{
			Configured: false,
			Status:     "disabled",
		}, nil
	}
	if err != nil {
		return nil, err
	}
	cfg.Configured = strings.TrimSpace(cfg.Token) != "" || strings.TrimSpace(cfg.TokenHash) != ""
	if rotated.Valid {
		v := rotated.String
		cfg.RotatedAt = &v
	}
	if lastUsed.Valid {
		v := lastUsed.String
		cfg.LastUsedAt = &v
	}
	return &cfg, nil
}

func (s *Store) UpsertMCPConfig(ctx context.Context, cfg MCPConfig) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO mcp_config (id, token, token_hash, status, created_at, rotated_at, last_used_at)
		 VALUES (1, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		   token = excluded.token,
		   token_hash = excluded.token_hash,
		   status = excluded.status,
		   rotated_at = excluded.rotated_at`,
		cfg.Token, cfg.TokenHash, cfg.Status, cfg.CreatedAt, cfg.RotatedAt, cfg.LastUsedAt,
	)
	return err
}

func (s *Store) SetMCPConfigStatus(ctx context.Context, status string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE mcp_config SET status = ? WHERE id = 1 AND (token <> '' OR token_hash <> '')`, status)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) TouchMCPConfigLastUsed(ctx context.Context) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx, `UPDATE mcp_config SET last_used_at = ? WHERE id = 1`, now)
	return err
}

func (s *Store) GetMCPSitePermission(ctx context.Context, siteID string) (*MCPSitePermission, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT site_id, scopes_json, allowed_roots_json, expires_at, updated_at
		 FROM mcp_site_permissions WHERE site_id = ?`, siteID)
	return scanMCPSitePermission(row)
}

func (s *Store) ListMCPSitePermissions(ctx context.Context) ([]MCPSitePermission, error) {
	rows, err := s.reader().QueryContext(ctx,
		`SELECT site_id, scopes_json, allowed_roots_json, expires_at, updated_at
		 FROM mcp_site_permissions ORDER BY site_id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MCPSitePermission{}
	for rows.Next() {
		p, err := scanMCPSitePermission(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *Store) UpsertMCPSitePermission(ctx context.Context, perm MCPSitePermission) error {
	scopesJSON, _ := json.Marshal(nonNilStrings(perm.Scopes))
	rootsJSON, _ := json.Marshal(nonNilStrings(perm.AllowedRoots))
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO mcp_site_permissions (site_id, scopes_json, allowed_roots_json, expires_at, updated_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(site_id) DO UPDATE SET
		   scopes_json = excluded.scopes_json,
		   allowed_roots_json = excluded.allowed_roots_json,
		   expires_at = excluded.expires_at,
		   updated_at = excluded.updated_at`,
		perm.SiteID, string(scopesJSON), string(rootsJSON), perm.ExpiresAt, perm.UpdatedAt,
	)
	return err
}

func (s *Store) DeleteMCPSitePermission(ctx context.Context, siteID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM mcp_site_permissions WHERE site_id = ?`, siteID)
	return err
}

func scanMCPSitePermission(sc rowScanner) (*MCPSitePermission, error) {
	var p MCPSitePermission
	var scopesJSON, rootsJSON string
	var exp sql.NullString
	err := sc.Scan(&p.SiteID, &scopesJSON, &rootsJSON, &exp, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(scopesJSON), &p.Scopes); err != nil {
		return nil, fmt.Errorf("invalid mcp_site_permissions scopes_json for site %s: %w", p.SiteID, err)
	}
	if p.Scopes == nil {
		return nil, fmt.Errorf("invalid mcp_site_permissions scopes_json for site %s: expected JSON array", p.SiteID)
	}
	if err := json.Unmarshal([]byte(rootsJSON), &p.AllowedRoots); err != nil {
		return nil, fmt.Errorf("invalid mcp_site_permissions allowed_roots_json for site %s: %w", p.SiteID, err)
	}
	if p.AllowedRoots == nil {
		return nil, fmt.Errorf("invalid mcp_site_permissions allowed_roots_json for site %s: expected JSON array", p.SiteID)
	}
	if exp.Valid {
		v := exp.String
		p.ExpiresAt = &v
	}
	return &p, nil
}

// ==================== Activity Log ====================

func marshalActivityDetails(d *ActivityDetails) string {
	if d == nil {
		return ""
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return ""
	}
	return string(raw)
}

func unmarshalActivityDetails(raw string) *ActivityDetails {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var d ActivityDetails
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return nil
	}
	return &d
}

func escapeLikePattern(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

func normalizeSQLiteTimestamp(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UTC().Format("2006-01-02T15:04:05.000000000Z")
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC().Format("2006-01-02T15:04:05.000000000Z")
	}
	return raw
}

func appendActivityTx(ctx context.Context, tx *sql.Tx, act ActivityEntry) error {
	createdAt := normalizeSQLiteTimestamp(act.CreatedAt)
	detailsJSON := marshalActivityDetails(act.Details)
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO activity_log (id, created_at, actor_type, client_id, request_id, action, target_site_id, target_path, decision, result_code, details_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		act.ID, createdAt, act.ActorType, act.ClientID, act.RequestID, act.Action, act.TargetSiteID, act.TargetPath, act.Decision, act.ResultCode, detailsJSON,
	); err != nil {
		return err
	}
	if _, err := appendCausalAuditTx(ctx, tx, CausalAuditEntry{
		ID:           act.ID,
		TraceID:      traceIDFromRequestID(act.RequestID, act.ID),
		CreatedAt:    createdAt,
		Stage:        "endpoint_exec",
		ActorType:    act.ActorType,
		ClientID:     act.ClientID,
		Action:       act.Action,
		TargetSiteID: act.TargetSiteID,
		TargetPath:   act.TargetPath,
		Decision:     act.Decision,
		ResultCode:   act.ResultCode,
		DetailsJSON:  detailsJSON,
	}); err != nil {
		return err
	}
	return nil
}

func (s *Store) AppendActivity(ctx context.Context, act ActivityEntry) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err := appendActivityTx(ctx, tx, act); err != nil {
		return err
	}
	return tx.Commit()
}

type ActivityFilter struct {
	Limit        int
	Offset       int
	Actor        string
	SiteID       string
	Decision     string
	Action       string
	RequestID    string
	Query        string
	HighRiskOnly bool
	From         string
	To           string
}

func buildActivityWhere(f ActivityFilter) (string, []any) {
	where := []string{"1=1"}
	args := []any{}
	if f.Actor != "" {
		where = append(where, "actor_type = ?")
		args = append(args, f.Actor)
	}
	if f.SiteID != "" {
		where = append(where, "target_site_id = ?")
		args = append(args, f.SiteID)
	}
	if f.Decision != "" {
		where = append(where, "decision = ?")
		args = append(args, f.Decision)
	}
	if f.Action != "" {
		if strings.HasSuffix(f.Action, ".*") {
			prefix := strings.TrimSuffix(f.Action, "*")
			where = append(where, `action LIKE ? ESCAPE '\'`)
			args = append(args, escapeLikePattern(prefix)+"%")
		} else {
			where = append(where, "action = ?")
			args = append(args, f.Action)
		}
	}
	if f.RequestID != "" {
		where = append(where, `LOWER(request_id) LIKE ? ESCAPE '\'`)
		args = append(args, "%"+escapeLikePattern(strings.ToLower(f.RequestID))+"%")
	}
	if f.Query != "" {
		pat := "%" + escapeLikePattern(strings.ToLower(f.Query)) + "%"
		where = append(where, `(LOWER(request_id) LIKE ? ESCAPE '\' OR LOWER(target_path) LIKE ? ESCAPE '\' OR LOWER(action) LIKE ? ESCAPE '\' OR LOWER(details_json) LIKE ? ESCAPE '\')`)
		args = append(args, pat, pat, pat, pat)
	}
	if f.HighRiskOnly {
		where = append(where, `details_json LIKE '%"high_risk":true%'`)
	}
	if f.From != "" {
		where = append(where, "created_at >= ?")
		args = append(args, normalizeSQLiteTimestamp(f.From))
	}
	if f.To != "" {
		where = append(where, "created_at <= ?")
		args = append(args, normalizeSQLiteTimestamp(f.To))
	}
	return strings.Join(where, " AND "), args
}

func (s *Store) CountActivityFiltered(ctx context.Context, f ActivityFilter) (int, error) {
	whereClause, args := buildActivityWhere(f)
	var total int
	q := `SELECT COUNT(*) FROM activity_log WHERE ` + whereClause
	if err := s.reader().QueryRowContext(ctx, q, args...).Scan(&total); err != nil {
		return 0, err
	}
	return total, nil
}

func scanActivityRows(rows *sql.Rows) ([]ActivityEntry, error) {
	out := []ActivityEntry{}
	for rows.Next() {
		var a ActivityEntry
		var detailsJSON string
		if err := rows.Scan(&a.ID, &a.CreatedAt, &a.ActorType, &a.ClientID, &a.RequestID, &a.Action, &a.TargetSiteID, &a.TargetPath, &a.Decision, &a.ResultCode, &detailsJSON); err != nil {
			return nil, err
		}
		a.Details = unmarshalActivityDetails(detailsJSON)
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) queryActivityFiltered(ctx context.Context, f ActivityFilter, limit, offset int) ([]ActivityEntry, error) {
	whereClause, args := buildActivityWhere(f)
	args = append(args, limit, offset)
	q := `SELECT id, created_at, actor_type, client_id, request_id, action, target_site_id, target_path, decision, result_code, details_json
		 FROM activity_log WHERE ` + whereClause + ` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`
	rows, err := s.reader().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanActivityRows(rows)
}

func (s *Store) ListActivityFiltered(ctx context.Context, f ActivityFilter) ([]ActivityEntry, error) {
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	return s.queryActivityFiltered(ctx, f, limit, max(f.Offset, 0))
}

func (s *Store) ListActivityExport(ctx context.Context, f ActivityFilter, maxRows int) ([]ActivityEntry, bool, error) {
	if maxRows <= 0 {
		maxRows = 10000
	}
	items, err := s.queryActivityFiltered(ctx, f, maxRows+1, 0)
	if err != nil {
		return nil, false, err
	}
	if len(items) > maxRows {
		return items[:maxRows], true, nil
	}
	return items, false, nil
}

func (s *Store) ListActivityActions(ctx context.Context) ([]string, error) {
	rows, err := s.reader().QueryContext(ctx, `SELECT DISTINCT action FROM activity_log ORDER BY action ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var action string
		if err := rows.Scan(&action); err != nil {
			return nil, err
		}
		if action != "" {
			out = append(out, action)
		}
	}
	return out, rows.Err()
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func querySiteRefsTx(ctx context.Context, tx *sql.Tx, siteID string) ([]SiteRef, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT id, name FROM sites WHERE proxy_site_id = ? ORDER BY created_at ASC, id ASC`, siteID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	refs := []SiteRef{}
	for rows.Next() {
		var ref SiteRef
		if err := rows.Scan(&ref.ID, &ref.Name); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}

func queryProxyRefsTx(ctx context.Context, tx *sql.Tx, siteID string) ([]ProxyRef, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT id, name FROM tunnel_proxies WHERE outlet_site_id = ? ORDER BY created_at ASC, id ASC`, siteID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	refs := []ProxyRef{}
	for rows.Next() {
		var ref ProxyRef
		if err := rows.Scan(&ref.ID, &ref.Name); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}
