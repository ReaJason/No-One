package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

func (s *Store) migrate() error {
	// Disable foreign keys outside any SQL transaction so SQLite honors the PRAGMA
	// during table alterations and legacy table rebuilds; re-enable unconditionally on exit.
	if _, err := s.db.Exec(`PRAGMA foreign_keys = OFF;`); err != nil {
		return fmt.Errorf("disable foreign keys before migration: %w", err)
	}
	defer func() {
		_, _ = s.db.Exec(`PRAGMA foreign_keys = ON;`)
	}()

	if err := s.execMigrationStatements("migrate", coreSchemaStatements()); err != nil {
		return err
	}
	if err := s.ensureCoreColumns(); err != nil {
		return err
	}
	if err := s.runSubMigrations(); err != nil {
		return err
	}
	return s.finalizeCoreMigration()
}

func (s *Store) execMigrationStatements(prefix string, stmts []string) error {
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("%s failed on %q: %w", prefix, stmt[:min(48, len(stmt))], err)
		}
	}
	return nil
}

func coreSchemaStatements() []string {
	return []string{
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
		`CREATE TABLE IF NOT EXISTS relay_pipelines (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			version INTEGER NOT NULL DEFAULT 1,
			is_builtin INTEGER NOT NULL DEFAULT 0,
			spec_hash TEXT NOT NULL,
			spec_json TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);`,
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
			proxy_site_id TEXT DEFAULT NULL REFERENCES sites(id) ON DELETE RESTRICT,
			relay_pipeline_id TEXT DEFAULT NULL REFERENCES relay_pipelines(id) ON DELETE RESTRICT,
			relay_vars_json TEXT NOT NULL DEFAULT '{}'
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
}

func (s *Store) ensureCoreColumns() error {
	preQueryParamCols := [][3]string{
		{"sites", "proxy_url", `TEXT NOT NULL DEFAULT ''`},
		{"sites", "tls_fingerprint", `TEXT NOT NULL DEFAULT ''`},
		{"sites", "tls_ja3", `TEXT NOT NULL DEFAULT ''`},
		{"sites", "proxy_has_auth", `INTEGER NOT NULL DEFAULT 0`},
		{"sites", "group_id", `TEXT NOT NULL DEFAULT 'default'`},
		{"sites", "custom_header_names", `TEXT NOT NULL DEFAULT '[]'`},
		{"sites", "custom_headers_json", `TEXT NOT NULL DEFAULT '{}'`},
		{"sites", "custom_query_params_json", `TEXT NOT NULL DEFAULT '{}'`},
		{"sites", "psk_hex", `TEXT NOT NULL DEFAULT ''`},
		{"mcp_config", "token", `TEXT NOT NULL DEFAULT ''`},
		{"sites", "custom_query_param_names", `TEXT`},
	}
	for _, col := range preQueryParamCols {
		if err := s.ensureColumn(col[0], col[1], col[2]); err != nil {
			return err
		}
	}
	if _, err := s.db.Exec(`UPDATE sites SET custom_query_param_names = '[]' WHERE custom_query_param_names IS NULL`); err != nil {
		return err
	}

	postQueryParamCols := [][3]string{
		{"sites", "traffic_profile_id", `TEXT NOT NULL DEFAULT 'nnep-http-raw-v1'`},
		{"sites", "traffic_profile_json", `TEXT NOT NULL DEFAULT ''`},
		{"sites", "traffic_profile_hash", `TEXT NOT NULL DEFAULT ''`},
		{"sites", "deployed_traffic_hash", `TEXT NOT NULL DEFAULT ''`},
		{"sites", "pending_hash", `TEXT NOT NULL DEFAULT ''`},
		{"activity_log", "details_json", `TEXT NOT NULL DEFAULT ''`},
		{"http_repeater_history", "error_message", `TEXT NOT NULL DEFAULT ''`},
		{"http_repeater_history", "response_json", `TEXT NOT NULL DEFAULT ''`},
		{"cmd_exec_history", "privilege_json", `TEXT NOT NULL DEFAULT '{}'`},
		{"site_privileges", "chain_id", `TEXT NOT NULL DEFAULT ''`},
		{"sites", "proxy_site_id", `TEXT DEFAULT NULL REFERENCES sites(id) ON DELETE RESTRICT`},
		{"sites", "relay_pipeline_id", `TEXT DEFAULT NULL REFERENCES relay_pipelines(id) ON DELETE RESTRICT`},
		{"sites", "relay_vars_json", `TEXT NOT NULL DEFAULT '{}'`},
	}
	for _, col := range postQueryParamCols {
		if err := s.ensureColumn(col[0], col[1], col[2]); err != nil {
			return err
		}
	}
	if _, err := s.db.Exec(`UPDATE sites SET proxy_site_id = NULL WHERE TRIM(COALESCE(proxy_site_id, '')) = ''`); err != nil {
		return fmt.Errorf("normalize sites.proxy_site_id: %w", err)
	}
	if _, err := s.db.Exec(`UPDATE sites SET relay_pipeline_id = NULL WHERE TRIM(COALESCE(relay_pipeline_id, '')) = ''`); err != nil {
		return fmt.Errorf("normalize sites.relay_pipeline_id: %w", err)
	}
	if err := s.ensureColumn("traffic_profiles", "password", `TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	return s.ensureColumn("traffic_profiles", "psk_hex", `TEXT NOT NULL DEFAULT ''`)
}

func (s *Store) runSubMigrations() error {
	steps := []func() error{
		s.backfillTrafficProfileCredentials,
		s.migrateSiteCacheTables,
		s.migrateGeneratorHistoryTable,
		s.migrateCapabilityAndAuditTables,
		s.migrateDatabaseTables,
		s.migrateTunnelTables,
		s.migrateHTTPDownloadTables,
		s.migrateJavaScriptedPlugins,
		s.migrateLinuxAuditHistoryTables,
		s.migrateMCPTokensTable,
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) finalizeCoreMigration() error {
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
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_sites_relay_pipeline_id ON sites(relay_pipeline_id)`); err != nil {
		return fmt.Errorf("create idx_sites_relay_pipeline_id: %w", err)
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
			proxy_site_id TEXT DEFAULT NULL REFERENCES sites(id) ON DELETE RESTRICT,
			relay_pipeline_id TEXT DEFAULT NULL REFERENCES relay_pipelines(id) ON DELETE RESTRICT,
			relay_vars_json TEXT NOT NULL DEFAULT '{}'
		);`,
		`INSERT INTO sites_new (
			id, group_id, name, runtime, endpoint, proxy_url, proxy_has_auth, tls_verify,
			ca_cert_pem, tls_fingerprint, tls_ja3, custom_header_names, custom_query_param_names,
			custom_headers_json, custom_query_params_json, psk_hex, credential_ref, credential_bound,
			last_connected_at, last_error, created_at, archived_at, traffic_profile_id,
			traffic_profile_json, traffic_profile_hash, pending_hash, deployed_traffic_hash,
			site_base_id_hex, mount_type, capabilities_json, preferred_stream_mode,
			env_tags_json, status, proxy_site_id, relay_pipeline_id, relay_vars_json
		)
		SELECT
			id, group_id, name, runtime, endpoint, proxy_url, proxy_has_auth, tls_verify,
			ca_cert_pem, tls_fingerprint, tls_ja3, custom_header_names, custom_query_param_names,
			custom_headers_json, custom_query_params_json, psk_hex, credential_ref, credential_bound,
			last_connected_at, last_error, created_at, archived_at, traffic_profile_id,
			traffic_profile_json, traffic_profile_hash, pending_hash, deployed_traffic_hash,
			site_base_id_hex, mount_type, capabilities_json, preferred_stream_mode,
			env_tags_json, status,
			CASE WHEN TRIM(COALESCE(proxy_site_id, '')) = '' THEN NULL ELSE TRIM(proxy_site_id) END,
			CASE WHEN TRIM(COALESCE(relay_pipeline_id, '')) = '' THEN NULL ELSE TRIM(relay_pipeline_id) END,
			COALESCE(relay_vars_json, '{}')
		FROM sites;`,
		`DROP TABLE sites;`,
		`ALTER TABLE sites_new RENAME TO sites;`,
		`CREATE INDEX IF NOT EXISTS idx_sites_group ON sites(group_id, created_at ASC, id ASC);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_sites_site_base_id_hex ON sites(site_base_id_hex) WHERE site_base_id_hex <> '';`,
		`CREATE INDEX IF NOT EXISTS idx_sites_proxy_site_id ON sites(proxy_site_id);`,
		`CREATE INDEX IF NOT EXISTS idx_sites_relay_pipeline_id ON sites(relay_pipeline_id);`,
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
