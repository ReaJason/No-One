package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"noone/internal/comm/handshake"
)

const GenesisAuditHash = "0000000000000000000000000000000000000000000000000000000000000000"

type CapabilityRegistryEntry struct {
	PluginID             string   `json:"plugin_id"`
	Version              string   `json:"version"`
	RiskLevel            string   `json:"risk_level"`     // read_only | mutating | critical
	ExecutionMode        string   `json:"execution_mode"` // declarative_api | in_process_payload
	RequiredCapabilities []string `json:"required_capabilities"`
	SupportedRuntimes    []string `json:"supported_runtimes"`
	AIToolSchemaJSON     string   `json:"ai_tool_schema_json"`
}

type CausalAuditEntry struct {
	SeqID          int64  `json:"seq_id"`
	ID             string `json:"id"`
	TraceID        string `json:"trace_id"`
	CreatedAt      string `json:"created_at"`
	Stage          string `json:"stage"`      // intent | tool_plan | approval | endpoint_exec
	ActorType      string `json:"actor_type"` // admin | mcp | system
	ClientID       string `json:"client_id,omitempty"`
	Action         string `json:"action"`
	TargetSiteID   string `json:"target_site_id,omitempty"`
	TargetPath     string `json:"target_path,omitempty"`
	Decision       string `json:"decision"` // allow | deny
	ResultCode     string `json:"result_code"`
	EnvelopeSHA256 string `json:"envelope_sha256,omitempty"`
	DetailsJSON    string `json:"details_json,omitempty"`
	PrevHash       string `json:"prev_hash"`
	CurrHash       string `json:"curr_hash"`
}

func (s *Store) migrateCapabilityAndAuditTables() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS capability_registry (
			plugin_id TEXT NOT NULL,
			version TEXT NOT NULL,
			risk_level TEXT NOT NULL CHECK(risk_level IN ('read_only','mutating','critical')),
			execution_mode TEXT NOT NULL CHECK(execution_mode IN ('declarative_api','in_process_payload')),
			required_capabilities TEXT NOT NULL DEFAULT '[]',
			supported_runtimes TEXT NOT NULL DEFAULT '[]',
			ai_tool_schema_json TEXT NOT NULL,
			PRIMARY KEY (plugin_id, version)
		);`,
		`CREATE TABLE IF NOT EXISTS causal_audit_logs (
			seq_id INTEGER PRIMARY KEY AUTOINCREMENT,
			id TEXT NOT NULL UNIQUE,
			trace_id TEXT NOT NULL,
			created_at TEXT NOT NULL,
			stage TEXT NOT NULL CHECK(stage IN ('intent','tool_plan','approval','endpoint_exec')),
			actor_type TEXT NOT NULL CHECK(actor_type IN ('admin','mcp','system')),
			client_id TEXT NOT NULL DEFAULT '',
			action TEXT NOT NULL,
			target_site_id TEXT NOT NULL DEFAULT '',
			target_path TEXT NOT NULL DEFAULT '',
			decision TEXT NOT NULL CHECK(decision IN ('allow','deny')),
			result_code TEXT NOT NULL,
			envelope_sha256 TEXT NOT NULL DEFAULT '',
			details_json TEXT NOT NULL DEFAULT '',
			prev_hash TEXT NOT NULL,
			curr_hash TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_causal_audit_trace ON causal_audit_logs(trace_id, seq_id ASC);`,
		`CREATE INDEX IF NOT EXISTS idx_causal_audit_site ON causal_audit_logs(target_site_id, seq_id DESC);`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate capability/audit table failed: %w", err)
		}
	}

	siteCols := [][2]string{
		{"site_base_id_hex", `TEXT NOT NULL DEFAULT ''`},
		{"mount_type", `TEXT NOT NULL DEFAULT ''`},
		{"capabilities_json", `TEXT NOT NULL DEFAULT '{}'`},
		{"preferred_stream_mode", `TEXT NOT NULL DEFAULT ''`},
		{"env_tags_json", `TEXT NOT NULL DEFAULT '[]'`},
		{"status", `TEXT NOT NULL DEFAULT 'active'`},
	}
	for _, col := range siteCols {
		if err := s.ensureColumn("sites", col[0], col[1]); err != nil {
			return err
		}
	}

	constraintStmts := []string{
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_sites_site_base_id_hex
			ON sites(site_base_id_hex) WHERE site_base_id_hex <> '';`,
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
	for _, stmt := range constraintStmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate capability/audit site constraint failed: %w", err)
		}
	}
	if err := s.migratePortScanPresets(); err != nil {
		return err
	}
	return s.seedBuiltinCapabilities()
}

func (s *Store) seedBuiltinCapabilities() error {
	builtins := []CapabilityRegistryEntry{
		{
			PluginID: "sys.env_probe", Version: "2.0.0",
			RiskLevel: "read_only", ExecutionMode: "declarative_api",
			SupportedRuntimes: []string{"java", "php", "dotnet", "nodejs", "asp"},
			AIToolSchemaJSON:  `{"type":"object","properties":{}}`,
		},
		{
			PluginID: "fs.stat_read", Version: "2.0.0",
			RiskLevel: "read_only", ExecutionMode: "declarative_api",
			SupportedRuntimes: []string{"java", "php", "dotnet", "nodejs"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"action":{"type":"string"},"path":{"type":"string"}}}`,
		},
		{
			PluginID: "log.tail", Version: "2.0.0",
			RiskLevel: "read_only", ExecutionMode: "declarative_api",
			SupportedRuntimes: []string{"java", "php", "dotnet", "nodejs"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"path":{"type":"string"},"offset":{"type":"integer"},"limit":{"type":"integer"}}}`,
		},
		{
			PluginID: "diag.sys_info", Version: "1.0.0",
			RiskLevel: "read_only", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"java", "php", "dotnet", "nodejs", "asp"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"scope":{"type":"string"}}}`,
		},
		{
			PluginID: "fs.manager", Version: "1.4.0",
			RiskLevel: "mutating", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"java", "php", "dotnet", "nodejs"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"action":{"type":"string","enum":["list","read","write","upload","download","hash","delete","mkdir","rename","copy","setattr"]},"path":{"type":"string"},"new_path":{"type":"string"},"overwrite":{"type":"string"},"recursive":{"type":"string"},"create_parents":{"type":"string"}}}`,
		},
		{
			PluginID: "cmd.exec", Version: "1.0.0",
			RiskLevel: "critical", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"java", "php", "dotnet", "nodejs"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"cmd":{"type":"string"},"cwd":{"type":"string"},"shell":{"type":"string"},"encoding":{"type":"string"},"timeout_ms":{"type":"integer"}}}`,
		},
		{
			PluginID: "priv.core", Version: "1.0.0",
			RiskLevel: "critical", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"dotnet", "java"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"action":{"type":"string"},"capability_id":{"type":"string"},"cmd":{"type":"string"}}}`,
		},
		{
			PluginID: "linux.priv_audit", Version: "1.0.0",
			RiskLevel: "read_only", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"java"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"action":{"type":"string","enum":["all","capabilities","mounts","suid_sudo","k8s_rbac","cloud_imds"]},"checks":{"type":"array","items":{"type":"string"}},"timeout_ms":{"type":"integer","minimum":1000,"maximum":25000},"probe_k8s_api":{"type":"boolean"},"probe_imds":{"type":"boolean"}}}`,
		},
		{
			PluginID: "net.port_scan", Version: "1.0.0",
			RiskLevel: "read_only", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"java", "php", "dotnet", "nodejs", "asp"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"ip":{"type":"string"},"ports":{"type":"array","items":{"type":"integer"}},"timeout_ms":{"type":"integer"}}}`,
		},
		{
			PluginID: "net.recon", Version: "1.0.0",
			RiskLevel: "read_only", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"java", "php", "dotnet", "nodejs", "asp"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"action":{"type":"string","enum":["tcp_probe","icmp_probe","dns_bulk","dns_query","udp_probe","smb_probe","netbios_probe","oxid_probe","ms17_probe"]},"host":{"type":"string"},"port":{"type":"integer"},"payload_hex":{"type":"string"},"payload_text":{"type":"string"},"read_response":{"type":"boolean"},"expect_response":{"type":"boolean"},"max_bytes":{"type":"integer"},"names":{"type":"array","items":{"type":"string"}},"record_type":{"type":"string"},"resolver_mode":{"type":"string","enum":["dns","system"]},"server":{"type":"string"},"server_port":{"type":"integer"},"timeout_ms":{"type":"integer"}}}`,
		},
		{
			PluginID: "sys.proc_net", Version: "1.0.0",
			RiskLevel: "read_only", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"java", "php", "dotnet", "nodejs", "asp"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"mode":{"type":"string","enum":["all","proc","net"]},"timeout_ms":{"type":"integer"}}}`,
		},
		{
			PluginID: "net.http_repeater", Version: "1.0.0",
			RiskLevel: "mutating", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"java", "php", "dotnet", "nodejs", "asp"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"method":{"type":"string"},"url":{"type":"string"},"timeout_ms":{"type":"integer"}}}`,
		},
		{
			PluginID: "net.http_download", Version: "1.0.0",
			RiskLevel: "mutating", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"java", "php", "dotnet", "nodejs"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"action":{"type":"string","enum":["start","probe","status","cancel","list"]},"task_id":{"type":"string"},"url":{"type":"string"},"dest_path":{"type":"string"},"overwrite":{"type":"string"},"create_parents":{"type":"string"},"headers":{"type":"string"},"follow_redirects":{"type":"string"},"max_redirects":{"type":"integer"},"connect_timeout_ms":{"type":"integer"},"read_timeout_ms":{"type":"integer"},"verify_tls":{"type":"string"},"proxy_url":{"type":"string"},"proxy_username":{"type":"string"},"proxy_password":{"type":"string"},"max_bytes":{"type":"integer"},"expected_sha256":{"type":"string"},"resume":{"type":"string"},"restart":{"type":"string"},"resume_etag":{"type":"string"},"resume_last_modified":{"type":"string"},"expected_total_bytes":{"type":"integer"},"slice_bytes":{"type":"integer"},"slice_ms":{"type":"integer"},"allowed_roots":{"type":"string"}}}`,
		},
		{
			PluginID: "java.container", Version: "1.1.0",
			RiskLevel: "critical", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"java"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"action":{"type":"string","enum":["list","remove"]},"context_path":{"type":"string"},"type":{"type":"string","enum":["servlet","filter","listener","valve","customizer","websocket","upgrade","handler","interceptor","controller","webflux_filter","webflux_handler_method","webflux_handler_function","scg_global_filter","netty_handler","dubbo_filter","dubbo_exporter","dubbo_service","triple_service","grpc_interceptor","grpc_service","xxljob_job_handler","quartz_job","agent","transformer"]},"scope":{"type":"string"},"name":{"type":"string"},"class_name":{"type":"string"},"force":{"type":"boolean"}}}`,
		},
		{
			PluginID: "dotnet.container.probe", Version: "1.0.0",
			RiskLevel: "read_only", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"dotnet"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"action":{"type":"string","enum":["probe","list"]}}}`,
		},
		{
			PluginID: "dotnet.container.aspnet_framework", Version: "1.0.0",
			RiskLevel: "critical", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"dotnet"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"action":{"type":"string","enum":["list","remove"]},"application_path":{"type":"string"},"type":{"type":"string"},"scope":{"type":"string"},"name":{"type":"string"},"class_name":{"type":"string"},"url_pattern":{"type":"string"},"route_pattern":{"type":"string"},"force":{"type":"boolean"}}}`,
		},
		{
			PluginID: "dotnet.container.mvc", Version: "1.0.0",
			RiskLevel: "critical", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"dotnet"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"action":{"type":"string","enum":["list","remove"]},"application_path":{"type":"string"},"type":{"type":"string"},"scope":{"type":"string"},"name":{"type":"string"},"class_name":{"type":"string"},"url_pattern":{"type":"string"},"route_pattern":{"type":"string"},"force":{"type":"boolean"}}}`,
		},
		{
			PluginID: "dotnet.container.aspnet_core", Version: "1.0.0",
			RiskLevel: "critical", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"dotnet"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"action":{"type":"string","enum":["list","remove"]},"application_path":{"type":"string"},"type":{"type":"string"},"scope":{"type":"string"},"name":{"type":"string"},"class_name":{"type":"string"},"url_pattern":{"type":"string"},"route_pattern":{"type":"string"},"force":{"type":"boolean"}}}`,
		},
		{
			PluginID: "dotnet.config_audit", Version: "1.0.0",
			RiskLevel: "read_only", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"dotnet"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"action":{"type":"string","enum":["audit","aspnetcore_config","protected_config","machine_key","data_protection","iis_config","cloud_k8s"]},"app_path":{"type":"string"},"config_path":{"type":"string"},"include_cloud":{"type":"boolean"},"timeout_ms":{"type":"integer","minimum":1000,"maximum":30000},"allowed_roots":{"type":"string"}}}`,
		},
		{
			PluginID: "dotnet.assembly", Version: "1.0.0",
			RiskLevel: "critical", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"dotnet"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"action":{"type":"string","enum":["inspect","invoke","run_main","list_handles","unload"]},"asm_id":{"type":"string"},"payload":{"type":"string"},"blob_id":{"type":"string"},"type_name":{"type":"string"},"method":{"type":"string"},"args":{"type":"array","items":{"type":"string"}},"timeout_ms":{"type":"integer"}}}`,
		},
		{
			PluginID: "dotnet.snippet", Version: "1.0.0",
			RiskLevel: "critical", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"dotnet"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"action":{"type":"string","enum":["compiler_status","compiler_install","compiler_uninstall","compile","run"]},"mode":{"type":"string","enum":["body","class"]},"source":{"type":"string"},"imports":{"type":"array","items":{"type":"string"}},"references":{"type":"array","items":{"type":"string"}},"entry_class":{"type":"string"},"method":{"type":"string"},"args":{"type":"array","items":{"type":"string"}},"params":{"type":"object"},"timeout_ms":{"type":"integer"},"allowed_roots":{"type":"string"}}}`,
		},
		{
			PluginID: "dotnet.interop", Version: "1.0.0",
			RiskLevel: "critical", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"dotnet"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"action":{"type":"string","enum":["status","bridge_status","bridge_release","list_handles","list_leases","load_library","get_export","release_library","cleanup","call","alloc","free","alloc_string","read_memory","write_memory","read_string","read_cstring","write_string","write_cstring","get_last_error"]},"library":{"type":"string"},"lib_id":{"type":"string"},"symbol":{"type":"string"},"fn_ptr":{"type":"string"},"calling_conv":{"type":"string","enum":["cdecl","stdcall"]},"return_type":{"type":"string"},"allowed_roots":{"type":"string"}}}`,
		},
		{
			PluginID: "dotnet.bundle", Version: "1.0.0",
			RiskLevel: "critical", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"dotnet"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"action":{"type":"string","enum":["load","list_bundles","inspect","list_assemblies","list_types","list_resources","describe","invoke","run_main","unload"]},"mode":{"type":"string","enum":["disk","memory"]},"path":{"type":"string"},"bundle_id":{"type":"string"},"assembly_name":{"type":"string"},"type_name":{"type":"string"},"method":{"type":"string"},"args":{"type":"array","items":{"type":"string"}},"timeout_ms":{"type":"integer"},"allowed_roots":{"type":"string"}}}`,
		},
		{
			PluginID: "archive.pack", Version: "1.1.0",
			RiskLevel: "mutating", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"java", "php", "dotnet", "nodejs"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"action":{"type":"string","enum":["compress","list","extract"]},"archive":{"type":"string"},"paths":{"type":"string","description":"Newline-separated input paths"},"output":{"type":"string"},"format":{"type":"string","enum":["zip"]},"level":{"type":"integer","minimum":0,"maximum":9},"overwrite":{"type":"string"},"include_root":{"type":"string"},"page":{"type":"integer","minimum":1},"page_size":{"type":"integer","minimum":1,"maximum":1000},"filter":{"type":"string"},"max_files":{"type":"integer","minimum":0},"max_total_bytes":{"type":"integer","minimum":0},"allowed_roots":{"type":"string"}}}`,
		},
		{
			PluginID: "desktop.screenshot", Version: "1.0.0",
			RiskLevel: "mutating", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"java", "dotnet"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"action":{"type":"string","enum":["probe","capture"],"default":"probe"},"target":{"type":"string","enum":["primary","all","display"],"default":"primary"},"display_index":{"type":"integer","minimum":0,"maximum":32,"default":0},"output_path":{"type":"string"},"overwrite":{"type":"boolean","default":false},"inline":{"type":"boolean","default":false},"max_inline_bytes":{"type":"integer","minimum":1024,"maximum":524288,"default":262144},"allowed_roots":{"type":"string"}},"required":["action"]}`,
		},
		{
			PluginID: "java.inspector", Version: "1.0.0",
			RiskLevel: "mutating", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"java"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"action":{"type":"string","enum":["probe"]}}}`,
		},
		{
			PluginID: "java.memory_dump", Version: "1.1.0",
			RiskLevel: "mutating", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"java"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"action":{"type":"string","enum":["info","histogram","dump"]},"top":{"type":"integer","minimum":1,"maximum":1000},"all_objects":{"type":"string"},"class_filter":{"type":"string"},"path":{"type":"string"},"live":{"type":"string"},"overwrite":{"type":"string"},"allowed_roots":{"type":"string"}}}`,
		},
		{
			PluginID: "java.bytecode", Version: "1.1.0",
			RiskLevel: "critical", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"java"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"class_bytes_b64":{"type":"string"},"class_bytes_hex":{"type":"string"},"class_name":{"type":"string"},"method":{"type":"string"},"args":{"type":"string","description":"Newline-separated string arguments"},"parent":{"type":"string","description":"Optional parent loader JSON: {\"kind\":\"tccl|jdk_only|jar\",\"jar_id\":\"...\"}"}}}`,
		},
		{
			PluginID: "java.shiro_key", Version: "1.0.0",
			RiskLevel: "critical", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"java"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"action":{"type":"string","enum":["show","set"]},"key":{"type":"string","description":"New AES key as hex or base64 (16/24/32 bytes)"},"new_key":{"type":"string"}}}`,
		},
		{
			PluginID: "db.manager", Version: "1.0.0",
			RiskLevel: "mutating", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"java", "php", "dotnet", "nodejs", "asp"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"a":{"type":"string","enum":["hello","open","test","close","ping","query","exec","meta_fallback","tx","fetch","close_cursor","cancel","drivers"]},"sid":{"type":"string"},"q":{"type":"string"},"mx":{"type":"integer"},"bb":{"type":"integer"},"to":{"type":"integer"},"ro":{"type":"boolean"}}}`,
		},
		{
			PluginID: "db.inspector", Version: "1.0.0",
			RiskLevel: "read_only", ExecutionMode: "in_process_payload",
			SupportedRuntimes: []string{"java", "php", "dotnet", "nodejs", "asp"},
			AIToolSchemaJSON:  `{"type":"object","properties":{"a":{"type":"string"},"roots":{"type":"array","items":{"type":"string"}},"max_files":{"type":"integer"}}}`,
		},
	}
	for _, entry := range builtins {
		if _, err := s.db.Exec(
			`DELETE FROM capability_registry WHERE plugin_id = ? AND version <> ?`,
			entry.PluginID, entry.Version,
		); err != nil {
			return err
		}
		if _, err := s.db.Exec(
			`INSERT INTO capability_registry
			 (plugin_id, version, risk_level, execution_mode, required_capabilities, supported_runtimes, ai_tool_schema_json)
			 VALUES (?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT(plugin_id, version) DO UPDATE SET
			   risk_level = excluded.risk_level,
			   execution_mode = excluded.execution_mode,
			   required_capabilities = excluded.required_capabilities,
			   supported_runtimes = excluded.supported_runtimes,
			   ai_tool_schema_json = excluded.ai_tool_schema_json`,
			entry.PluginID, entry.Version, entry.RiskLevel, entry.ExecutionMode,
			encodeStringSliceJSON(entry.RequiredCapabilities),
			encodeStringSliceJSON(entry.SupportedRuntimes),
			entry.AIToolSchemaJSON,
		); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ListCapabilities(ctx context.Context) ([]CapabilityRegistryEntry, error) {
	rows, err := s.reader().QueryContext(ctx,
		`SELECT plugin_id, version, risk_level, execution_mode, required_capabilities, supported_runtimes, ai_tool_schema_json
		 FROM capability_registry ORDER BY execution_mode ASC, plugin_id ASC, version ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CapabilityRegistryEntry{}
	for rows.Next() {
		var e CapabilityRegistryEntry
		var reqJSON, rtJSON string
		if err := rows.Scan(&e.PluginID, &e.Version, &e.RiskLevel, &e.ExecutionMode, &reqJSON, &rtJSON, &e.AIToolSchemaJSON); err != nil {
			return nil, err
		}
		e.RequiredCapabilities = decodeStringSliceJSON(reqJSON)
		e.SupportedRuntimes = decodeStringSliceJSON(rtJSON)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) UpsertCapability(ctx context.Context, entry CapabilityRegistryEntry) error {
	if strings.TrimSpace(entry.PluginID) == "" || strings.TrimSpace(entry.Version) == "" {
		return errors.New("store: plugin_id and version are required")
	}
	if strings.TrimSpace(entry.AIToolSchemaJSON) == "" {
		entry.AIToolSchemaJSON = "{}"
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO capability_registry
		 (plugin_id, version, risk_level, execution_mode, required_capabilities, supported_runtimes, ai_tool_schema_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(plugin_id, version) DO UPDATE SET
		   risk_level = excluded.risk_level,
		   execution_mode = excluded.execution_mode,
		   required_capabilities = excluded.required_capabilities,
		   supported_runtimes = excluded.supported_runtimes,
		   ai_tool_schema_json = excluded.ai_tool_schema_json`,
		entry.PluginID, entry.Version, entry.RiskLevel, entry.ExecutionMode,
		encodeStringSliceJSON(entry.RequiredCapabilities),
		encodeStringSliceJSON(entry.SupportedRuntimes),
		entry.AIToolSchemaJSON,
	)
	return err
}

func (s *Store) UpdateSiteCapabilities(ctx context.Context, siteID string, caps *handshake.EndpointCapabilities) error {
	raw := "{}"
	if caps != nil {
		b, err := json.Marshal(caps)
		if err != nil {
			return err
		}
		raw = string(b)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE sites SET capabilities_json = ? WHERE id = ?`, raw, siteID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func ValidatePreferredStreamMode(mode string) error {
	switch mode {
	case "", "auto", string(handshake.TransportWebSocket), string(handshake.TransportGRPC), string(handshake.TransportHTTPDuplex):
		return nil
	default:
		return fmt.Errorf("store: invalid preferred stream mode %q", mode)
	}
}

func (s *Store) SetSitePreferredStreamMode(ctx context.Context, siteID, mode string) error {
	mode = strings.TrimSpace(mode)
	if err := ValidatePreferredStreamMode(mode); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE sites SET preferred_stream_mode = ? WHERE id = ?`, mode, siteID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func ValidateSiteLifecycleStatus(status string) error {
	switch status {
	case "active", "revoked", "maintenance", "archived":
		return nil
	default:
		return fmt.Errorf("store: invalid site lifecycle status %q", status)
	}
}

func (s *Store) SetSiteLifecycleStatus(ctx context.Context, siteID, status string) error {
	if err := ValidateSiteLifecycleStatus(status); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE sites SET status = ? WHERE id = ?`, status, siteID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ComputeCausalAuditHash implements the Section 5.2 deterministic SHA-256 hash chain formula.
func ComputeCausalAuditHash(prevHash, traceID, createdAt, actorType, clientID, action, envelopeSHA256, detailsJSON string) string {
	payload := prevHash + "|" + traceID + "|" + createdAt + "|" + actorType + ":" + clientID + "|" + action + "|" + envelopeSHA256 + "|" + detailsJSON
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

func appendCausalAuditTx(ctx context.Context, tx *sql.Tx, entry CausalAuditEntry) (*CausalAuditEntry, error) {
	if entry.Stage == "" {
		entry.Stage = "endpoint_exec"
	}
	if entry.ActorType == "" {
		entry.ActorType = "system"
	}
	if entry.TraceID == "" {
		sum := sha256.Sum256([]byte(entry.ID + "|" + entry.CreatedAt))
		entry.TraceID = hex.EncodeToString(sum[:16])
	}
	entry.CreatedAt = normalizeSQLiteTimestamp(entry.CreatedAt)

	prevHash := GenesisAuditHash
	var lastHash string
	err := tx.QueryRowContext(ctx, `SELECT curr_hash FROM causal_audit_logs ORDER BY seq_id DESC LIMIT 1`).Scan(&lastHash)
	if err == nil && lastHash != "" {
		prevHash = lastHash
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	entry.PrevHash = prevHash
	entry.CurrHash = ComputeCausalAuditHash(
		entry.PrevHash, entry.TraceID, entry.CreatedAt,
		entry.ActorType, entry.ClientID, entry.Action,
		entry.EnvelopeSHA256, entry.DetailsJSON,
	)

	res, err := tx.ExecContext(ctx,
		`INSERT INTO causal_audit_logs
		 (id, trace_id, created_at, stage, actor_type, client_id, action, target_site_id, target_path, decision, result_code, envelope_sha256, details_json, prev_hash, curr_hash)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.TraceID, entry.CreatedAt, entry.Stage, entry.ActorType, entry.ClientID,
		entry.Action, entry.TargetSiteID, entry.TargetPath, entry.Decision, entry.ResultCode,
		entry.EnvelopeSHA256, entry.DetailsJSON, entry.PrevHash, entry.CurrHash,
	)
	if err != nil {
		return nil, err
	}
	entry.SeqID, _ = res.LastInsertId()
	return &entry, nil
}

func (s *Store) AppendCausalAudit(ctx context.Context, entry CausalAuditEntry) (*CausalAuditEntry, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	out, err := appendCausalAuditTx(ctx, tx, entry)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) ListCausalAuditLogs(ctx context.Context, limit int) ([]CausalAuditEntry, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT seq_id, id, trace_id, created_at, stage, actor_type, client_id, action, target_site_id, target_path, decision, result_code, envelope_sha256, details_json, prev_hash, curr_hash
		 FROM causal_audit_logs ORDER BY seq_id ASC LIMIT ?`, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CausalAuditEntry{}
	for rows.Next() {
		var e CausalAuditEntry
		if err := rows.Scan(
			&e.SeqID, &e.ID, &e.TraceID, &e.CreatedAt, &e.Stage, &e.ActorType, &e.ClientID,
			&e.Action, &e.TargetSiteID, &e.TargetPath, &e.Decision, &e.ResultCode,
			&e.EnvelopeSHA256, &e.DetailsJSON, &e.PrevHash, &e.CurrHash,
		); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// VerifyCausalAuditChain verifies every prev_hash link and curr_hash digest in seq_id order.
func (s *Store) VerifyCausalAuditChain(ctx context.Context) (int, error) {
	rows, err := s.reader().QueryContext(ctx,
		`SELECT seq_id, id, trace_id, created_at, stage, actor_type, client_id, action, target_site_id, target_path, decision, result_code, envelope_sha256, details_json, prev_hash, curr_hash
		 FROM causal_audit_logs ORDER BY seq_id ASC`,
	)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	expectedPrev := GenesisAuditHash
	count := 0
	for rows.Next() {
		var e CausalAuditEntry
		if err := rows.Scan(
			&e.SeqID, &e.ID, &e.TraceID, &e.CreatedAt, &e.Stage, &e.ActorType, &e.ClientID,
			&e.Action, &e.TargetSiteID, &e.TargetPath, &e.Decision, &e.ResultCode,
			&e.EnvelopeSHA256, &e.DetailsJSON, &e.PrevHash, &e.CurrHash,
		); err != nil {
			return count, err
		}
		if e.PrevHash != expectedPrev {
			return count, fmt.Errorf("causal audit chain broken at seq_id=%d: prev_hash mismatch", e.SeqID)
		}
		wantCurr := ComputeCausalAuditHash(
			e.PrevHash, e.TraceID, e.CreatedAt,
			e.ActorType, e.ClientID, e.Action,
			e.EnvelopeSHA256, e.DetailsJSON,
		)
		if e.CurrHash != wantCurr {
			return count, fmt.Errorf("causal audit record tampered at seq_id=%d: curr_hash mismatch", e.SeqID)
		}
		expectedPrev = e.CurrHash
		count++
	}
	return count, rows.Err()
}

func traceIDFromRequestID(reqID, fallbackID string) string {
	raw := strings.TrimSpace(reqID)
	if len(raw) == 32 {
		if _, err := hex.DecodeString(raw); err == nil {
			return strings.ToLower(raw)
		}
	}
	sum := sha256.Sum256([]byte(raw + "|" + fallbackID))
	return hex.EncodeToString(sum[:16])
}
