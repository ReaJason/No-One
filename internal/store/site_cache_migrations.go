package store

import "fmt"

func (s *Store) migrateSiteCacheTables() error {
	groups := [][]string{
		siteCacheFSStatements(),
		siteCacheNetworkStatements(),
		siteCachePluginContainerStatements(),
		siteCacheExecInspectorStatements(),
	}
	for _, stmts := range groups {
		if err := s.execMigrationStatements("migrate site cache tables", stmts); err != nil {
			return err
		}
	}
	return s.ensurePortScanHistoryColumns()
}

func siteCacheFSStatements() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS site_fs_dir_cache (
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			path_key TEXT NOT NULL,
			resolved_path TEXT NOT NULL,
			cached_at TEXT NOT NULL,
			listing_json TEXT NOT NULL,
			PRIMARY KEY (site_id, path_key)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_fs_dir_cache_site_time
			ON site_fs_dir_cache(site_id, cached_at DESC, path_key ASC);`,
		`CREATE TABLE IF NOT EXISTS site_fs_file_cache (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			path_key TEXT NOT NULL,
			resolved_path TEXT NOT NULL,
			mode TEXT NOT NULL DEFAULT 'bytes',
			offset INTEGER NOT NULL DEFAULT 0,
			start_line INTEGER NOT NULL DEFAULT 1,
			chunk_limit INTEGER NOT NULL DEFAULT 0,
			file_size INTEGER NOT NULL DEFAULT 0,
			is_binary INTEGER NOT NULL DEFAULT 0,
			cached_at TEXT NOT NULL,
			response_json TEXT NOT NULL
		);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_site_fs_file_cache_key
			ON site_fs_file_cache(site_id, path_key, mode, offset, start_line, chunk_limit);`,
		`CREATE INDEX IF NOT EXISTS idx_site_fs_file_cache_site_time
			ON site_fs_file_cache(site_id, cached_at DESC, id DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_site_fs_file_cache_site_path
			ON site_fs_file_cache(site_id, path_key, cached_at DESC);`,
		`CREATE TABLE IF NOT EXISTS site_file_transfers (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			task_json TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_file_transfers_site_created
			ON site_file_transfers(site_id, created_at DESC, id DESC);`,
	}
}

func siteCacheNetworkStatements() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS site_port_scan_history (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			target_ip TEXT NOT NULL,
			target_cidr TEXT NOT NULL DEFAULT '',
			task_id TEXT NOT NULL DEFAULT '',
			ports_expr TEXT NOT NULL DEFAULT '',
			include_common INTEGER NOT NULL DEFAULT 1,
			timeout_ms INTEGER NOT NULL DEFAULT 0,
			concurrency INTEGER NOT NULL DEFAULT 0,
			open_count INTEGER NOT NULL DEFAULT 0,
			checked_count INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			enhanced INTEGER NOT NULL DEFAULT 0,
			banner_count INTEGER NOT NULL DEFAULT 0,
			fingerprint_count INTEGER NOT NULL DEFAULT 0,
			udp_probe_count INTEGER NOT NULL DEFAULT 0,
			udp_responded_count INTEGER NOT NULL DEFAULT 0,
			error_message TEXT NOT NULL DEFAULT '',
			response_json TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_port_scan_history_site_created
			ON site_port_scan_history(site_id, created_at DESC, id DESC);`,
		`CREATE TABLE IF NOT EXISTS site_port_scan_cidr_tasks (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			finished_at TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'queued',
			cidr TEXT NOT NULL,
			network TEXT NOT NULL DEFAULT '',
			host_count INTEGER NOT NULL DEFAULT 0,
			completed_hosts INTEGER NOT NULL DEFAULT 0,
			total_ports INTEGER NOT NULL DEFAULT 0,
			checked_port_count INTEGER NOT NULL DEFAULT 0,
			open_host_count INTEGER NOT NULL DEFAULT 0,
			open_port_count INTEGER NOT NULL DEFAULT 0,
			request_json TEXT NOT NULL DEFAULT '',
			results_json TEXT NOT NULL DEFAULT '',
			error_message TEXT NOT NULL DEFAULT '',
			history_entry_id TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_port_scan_cidr_tasks_site_created
			ON site_port_scan_cidr_tasks(site_id, created_at DESC, id DESC);`,
		`CREATE TABLE IF NOT EXISTS site_proc_net_history (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			mode TEXT NOT NULL DEFAULT 'all',
			os_name TEXT NOT NULL DEFAULT '',
			backend TEXT NOT NULL DEFAULT '',
			process_count INTEGER NOT NULL DEFAULT 0,
			port_count INTEGER NOT NULL DEFAULT 0,
			listening_count INTEGER NOT NULL DEFAULT 0,
			established_count INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			error_message TEXT NOT NULL DEFAULT '',
			response_json TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_proc_net_history_site_created
			ON site_proc_net_history(site_id, created_at DESC, id DESC);`,
	}
}

func siteCachePluginContainerStatements() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS site_plugin_snapshots (
			site_id TEXT PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,
			cached_at TEXT NOT NULL,
			snapshot_json TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS site_plugin_history (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			action TEXT NOT NULL,
			plugin_id TEXT NOT NULL DEFAULT '',
			plugin_ver TEXT NOT NULL DEFAULT '',
			duration_ms INTEGER NOT NULL DEFAULT 0,
			error_message TEXT NOT NULL DEFAULT '',
			request_json TEXT NOT NULL DEFAULT '',
			response_json TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_plugin_history_site_created
			ON site_plugin_history(site_id, created_at DESC, id DESC);`,
		`CREATE TABLE IF NOT EXISTS site_java_container_history (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			action TEXT NOT NULL DEFAULT 'list',
			target_summary TEXT NOT NULL DEFAULT '',
			container_type TEXT NOT NULL DEFAULT '',
			server_info TEXT NOT NULL DEFAULT '',
			total_count INTEGER NOT NULL DEFAULT 0,
			servlet_count INTEGER NOT NULL DEFAULT 0,
			filter_count INTEGER NOT NULL DEFAULT 0,
			listener_count INTEGER NOT NULL DEFAULT 0,
			valve_count INTEGER NOT NULL DEFAULT 0,
			suspicious_count INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			error_message TEXT NOT NULL DEFAULT '',
			response_json TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_java_container_history_site_created
			ON site_java_container_history(site_id, created_at DESC, id DESC);`,
		`CREATE TABLE IF NOT EXISTS site_dotnet_container_history (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			action TEXT NOT NULL DEFAULT 'list',
			target_summary TEXT NOT NULL DEFAULT '',
			container_type TEXT NOT NULL DEFAULT '',
			server_info TEXT NOT NULL DEFAULT '',
			total_count INTEGER NOT NULL DEFAULT 0,
			http_module_count INTEGER NOT NULL DEFAULT 0,
			http_handler_count INTEGER NOT NULL DEFAULT 0,
			http_handler_factory_count INTEGER NOT NULL DEFAULT 0,
			mvc_route_count INTEGER NOT NULL DEFAULT 0,
			mvc_controller_count INTEGER NOT NULL DEFAULT 0,
			mvc_action_count INTEGER NOT NULL DEFAULT 0,
			mvc_filter_count INTEGER NOT NULL DEFAULT 0,
			virtual_path_provider_count INTEGER NOT NULL DEFAULT 0,
			middleware_count INTEGER NOT NULL DEFAULT 0,
			endpoint_count INTEGER NOT NULL DEFAULT 0,
			startup_filter_count INTEGER NOT NULL DEFAULT 0,
			suspicious_count INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			error_message TEXT NOT NULL DEFAULT '',
			response_json TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_dotnet_container_history_site_created
			ON site_dotnet_container_history(site_id, created_at DESC, id DESC);`,
	}
}

func siteCacheExecInspectorStatements() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS site_java_exec_history (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			panel TEXT NOT NULL DEFAULT '',
			action TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT 'java_exec',
			plugin_id TEXT NOT NULL DEFAULT '',
			layer_id TEXT NOT NULL DEFAULT '',
			plugin_ver TEXT NOT NULL DEFAULT '',
			run_id TEXT NOT NULL DEFAULT '',
			host_id TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'ok',
			target_summary TEXT NOT NULL DEFAULT '',
			cache_hit INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			truncated INTEGER NOT NULL DEFAULT 0,
			error_code TEXT NOT NULL DEFAULT '',
			error_message TEXT NOT NULL DEFAULT '',
			request_json TEXT NOT NULL DEFAULT '',
			response_json TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_java_exec_history_site_created
			ON site_java_exec_history(site_id, created_at DESC, id DESC);`,
		`CREATE TABLE IF NOT EXISTS site_dotnet_exec_history (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			panel TEXT NOT NULL DEFAULT '',
			action TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT 'dotnet_exec',
			plugin_id TEXT NOT NULL DEFAULT '',
			layer_id TEXT NOT NULL DEFAULT '',
			plugin_ver TEXT NOT NULL DEFAULT '',
			run_id TEXT NOT NULL DEFAULT '',
			host_id TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'ok',
			target_summary TEXT NOT NULL DEFAULT '',
			cache_hit INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			truncated INTEGER NOT NULL DEFAULT 0,
			error_code TEXT NOT NULL DEFAULT '',
			error_message TEXT NOT NULL DEFAULT '',
			request_json TEXT NOT NULL DEFAULT '',
			response_json TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_dotnet_exec_history_site_created
			ON site_dotnet_exec_history(site_id, created_at DESC, id DESC);`,
		`CREATE TABLE IF NOT EXISTS site_java_inspector_history (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			panel TEXT NOT NULL DEFAULT '',
			action TEXT NOT NULL DEFAULT '',
			plugin_id TEXT NOT NULL DEFAULT '',
			layer_id TEXT NOT NULL DEFAULT '',
			plugin_ver TEXT NOT NULL DEFAULT '',
			run_id TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'ok',
			target_summary TEXT NOT NULL DEFAULT '',
			cache_hit INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			truncated INTEGER NOT NULL DEFAULT 0,
			truncated_reason TEXT NOT NULL DEFAULT '',
			error_code TEXT NOT NULL DEFAULT '',
			error_message TEXT NOT NULL DEFAULT '',
			request_json TEXT NOT NULL DEFAULT '',
			response_json TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_java_inspector_history_site_created
			ON site_java_inspector_history(site_id, created_at DESC, id DESC);`,
	}
}

func (s *Store) ensurePortScanHistoryColumns() error {
	portScanColumns := [][2]string{
		{"target_cidr", `TEXT NOT NULL DEFAULT ''`},
		{"task_id", `TEXT NOT NULL DEFAULT ''`},
		{"enhanced", `INTEGER NOT NULL DEFAULT 0`},
		{"banner_count", `INTEGER NOT NULL DEFAULT 0`},
		{"fingerprint_count", `INTEGER NOT NULL DEFAULT 0`},
		{"udp_probe_count", `INTEGER NOT NULL DEFAULT 0`},
		{"udp_responded_count", `INTEGER NOT NULL DEFAULT 0`},
	}
	for _, col := range portScanColumns {
		if err := s.ensureColumn("site_port_scan_history", col[0], col[1]); err != nil {
			return err
		}
	}
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_site_port_scan_history_task
		ON site_port_scan_history(site_id, task_id)`); err != nil {
		return fmt.Errorf("create idx_site_port_scan_history_task: %w", err)
	}
	return nil
}
