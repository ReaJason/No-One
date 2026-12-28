export interface SiteDatabasePreferences {
  active_connection_id?: string;
  selected_database?: string;
  selected_schema?: string;
  connection_contexts?: Record<string, { database?: string; schema?: string }>;
  sidebar_open?: boolean;
  sidebar_width?: number;
  inspector_open?: boolean;
  inspector_width?: number;
  query_split_ratio?: number;
  editor_font_size?: number;
  default_page_size?: number;
  export_format?: DatabaseExportFormat;
}

export type DatabaseEngine =
  | 'mysql'
  | 'mariadb'
  | 'postgresql'
  | 'oracle'
  | 'dm'
  | 'opengauss'
  | 'gaussdb'
  | 'gaussdb_mysql'
  | 'sqlite'
  | 'kingbase'
  | 'sqlserver'
  | 'generic';

export type DatabaseDialectFamily = 'mysql' | 'postgresql' | 'oracle' | 'sqlite' | 'sqlserver';

export interface DatabaseOracleOptions {
  address_mode?: 'service' | 'sid';
  login_mode?: 'normal' | 'sysdba' | 'sysoper';
}

export interface DatabasePoolLocator {
  source_type?: string;
  context_label?: string;
  bean_name?: string;
  pool_class?: string;
  jdbc_url?: string;
  driver_class?: string;
  identity_hash?: string;
}

export interface DatabaseJavaOptions {
  driver_class?: string;
  driver_libs?: string[];
  /** @deprecated Use `DatabaseOracleOptions.login_mode` (`oracle.login_mode`) instead. */
  oracle_login_mode?: 'normal' | 'sysdba' | 'sysoper';
  /** @deprecated Use `DatabaseOracleOptions.address_mode` (`oracle.address_mode`) instead. */
  oracle_address_mode?: 'service' | 'sid';
  borrow_from_pool?: boolean;
  pool_locator?: DatabasePoolLocator;
}

export interface DatabasePhpOptions {
  backend_order?: string[];
  odbc_dsn?: string;
  odbc_driver?: string;
}

export interface DatabaseDotNetOptions {
  provider?: string;
  provider_paths?: string[];
}

export interface DatabaseNodeOptions {
  backend?: string;
  cli_path?: string;
  cli_args?: string[];
  allow_public_key_retrieval?: boolean;
  tls_verify?: boolean;
}

export interface DatabaseAspOptions {
  provider?: string;
  connection_string_override?: string;
  command_timeout_sec?: number;
}

export interface DatabaseSQLSnippet {
  label: string;
  sql: string;
}

export interface DatabaseRuntimeEngineSupport {
  runtime: string;
  supported: boolean;
  backends?: string[];
  default_backend?: string;
  requires_cli_path?: boolean;
  supports_ssl: boolean;
  supports_ca_cert: boolean;
  supports_oracle_mode?: boolean;
  note?: string;
}

export interface DatabaseEnginePreset {
  id: DatabaseEngine;
  aliases?: string[];
  display_name: string;
  short_name?: string;
  family: DatabaseDialectFamily;
  file_based?: boolean;
  default_host?: string;
  default_port: number;
  default_database?: string;
  default_charset?: string;
  default_connect_timeout_ms: number;
  default_query_timeout_ms: number;
  ssl_modes?: string[];
  default_sql?: string;
  common_sql?: DatabaseSQLSnippet[];
  java_drivers?: string[];
  dotnet_providers?: string[];
  php_backends?: string[];
  node_backends?: string[];
  asp_providers?: string[];
  runtime_support?: DatabaseRuntimeEngineSupport;
}

export interface DatabaseConnectionConfig {
  name: string;
  engine: DatabaseEngine;
  dialect_family?: DatabaseDialectFamily;
  host?: string;
  port?: number;
  path?: string;
  database?: string;
  schema?: string;
  username?: string;
  password?: string;
  charset?: string;
  ssl_mode?: string;
  ssl_verify?: boolean;
  ca_cert_path?: string;
  connect_timeout_ms?: number;
  query_timeout_ms?: number;
  read_only?: boolean;
  url_override?: string;
  connection_string_override?: string;
  properties?: Record<string, string>;
  oracle?: DatabaseOracleOptions;
  java?: DatabaseJavaOptions;
  php?: DatabasePhpOptions;
  dotnet?: DatabaseDotNetOptions;
  nodejs?: DatabaseNodeOptions;
  asp?: DatabaseAspOptions;
  notes?: string;
}

export type DatabaseConnectionInput = DatabaseConnectionConfig;

export interface DatabaseConnection extends DatabaseConnectionConfig {
  id: string;
  site_id: string;
  created_at?: string;
  updated_at?: string;
}

export interface DatabaseCapabilities {
  transactions_interactive?: boolean;
  transactions_batch?: boolean;
  cursors?: boolean;
  cancel?: boolean;
  ddl_extract?: boolean;
  binary_cells?: boolean;
  read_only_session?: boolean;
  structured_mutate?: boolean;
  meta_fallback?: boolean;
}

export interface DatabaseServerInfo {
  product?: string;
  version?: string;
  driver?: string;
  driver_version?: string;
  backend?: string;
  flavor?: string;
}

export interface DatabaseBackendInfo {
  name: string;
  version?: string;
  available?: boolean;
  engines?: string[];
  detail?: string;
  reason?: string;
}

export interface DatabaseSession {
  session_id?: string;
  mode?: 'stateful' | 'stateless';
  transaction?: 'none' | 'active' | 'failed';
  read_only?: boolean;
  database?: string;
  schema?: string;
  endpoint_id?: string;
  boot_instance_id?: string;
  borrowed_from_pool?: boolean;
}

export interface DatabaseSessionResult {
  ok?: boolean;
  session_id?: string;
  mode?: 'stateful' | 'stateless';
  latency_ms?: number;
  elapsed_ms?: number;
  server?: DatabaseServerInfo;
  session?: DatabaseSession;
  capabilities?: DatabaseCapabilities;
  backends?: DatabaseBackendInfo[];
  warnings?: string[];
  error_code?: string;
  error_message?: string;
}

export type DatabaseColumnKind =
  | 'int'
  | 'float'
  | 'decimal'
  | 'bool'
  | 'text'
  | 'json'
  | 'date'
  | 'time'
  | 'timestamp'
  | 'timestamp_tz'
  | 'binary'
  | 'uuid'
  | 'geometry'
  | 'array'
  | 'unknown';

export interface DatabaseColumnMeta {
  name: string;
  label?: string;
  kind?: DatabaseColumnKind;
  native_type?: string;
  precision?: number;
  scale?: number;
  nullable?: boolean;
  auto_increment?: boolean;
  primary_key?: boolean;
  foreign_key?: boolean;
  default_value?: string | null;
  comment?: string;
  schema?: string;
  table?: string;
}

export interface DatabaseBinaryCell {
  $bin: string;
  size: number;
  truncated?: boolean;
}

export type DatabaseCellValue = string | number | boolean | null | DatabaseBinaryCell;

export interface DatabaseResult {
  kind?: 'rows' | 'update' | 'raw_text' | 'drivers' | 'empty' | 'error';
  sql?: string;
  server?: DatabaseServerInfo;
  session?: DatabaseSession;
  columns?: DatabaseColumnMeta[];
  rows?: DatabaseCellValue[][];
  row_count?: number;
  affected_rows?: number;
  raw_text?: string;
  has_more?: boolean;
  cursor_id?: string;
  truncated?: boolean;
  budget_exhausted?: boolean;
  elapsed_ms?: number;
  warnings?: string[];
  capabilities?: DatabaseCapabilities;
  results?: DatabaseResult[];
  error_code?: string;
  error_message?: string;
  sql_state?: string;
  vendor_code?: string | number;
}

export interface DatabaseCatalogItem {
  name: string;
  schema?: string;
  database?: string;
  type: string;
  comment?: string;
  row_count?: number;
  row_estimate?: number;
  has_primary_key?: boolean;
  primary_keys?: string[];
}

export interface DatabaseIndexMeta {
  name: string;
  columns: string[];
  unique?: boolean;
  primary?: boolean;
  type?: string;
  ddl?: string;
  definition?: string;
}

export interface DatabaseConstraintMeta {
  name: string;
  type: string;
  columns?: string[];
  ref_schema?: string;
  ref_table?: string;
  ref_columns?: string[];
  definition?: string;
}

export interface DatabaseTriggerMeta {
  name: string;
  event?: string;
  timing?: string;
  definition?: string;
}

export interface DatabaseCatalogResult {
  action?: string;
  database?: string;
  schema?: string;
  table?: string;
  flavor?: string;
  items?: DatabaseCatalogItem[];
  databases?: string[];
  schemas?: string[];
  objects?: DatabaseCatalogItem[];
  tables?: DatabaseCatalogItem[];
  views?: DatabaseCatalogItem[];
  routines?: DatabaseCatalogItem[];
  triggers?: DatabaseTriggerMeta[];
  columns?: DatabaseColumnMeta[];
  indexes?: DatabaseIndexMeta[];
  constraints?: DatabaseConstraintMeta[];
  foreign_keys?: DatabaseConstraintMeta[];
  ddl?: string;
  server?: DatabaseServerInfo;
  capabilities?: DatabaseCapabilities;
  source?: string;
  cached?: boolean;
  warnings?: string[];
}

export interface DatabaseMutationOp {
  op: 'insert' | 'update' | 'delete';
  schema?: string;
  table: string;
  keys?: Record<string, DatabaseCellValue>;
  values?: Record<string, DatabaseCellValue>;
  column_types?: Record<string, string>;
}

export interface DatabaseMutateResult {
  affected_rows: number;
  failed_index?: number;
  error_code?: string;
  error_message?: string;
  sql_state?: string;
  vendor_code?: string | number;
  elapsed_ms?: number;
}

export interface DatabaseDriverJarInfo {
  path: string;
  size?: number;
  manifest_version?: string;
  services?: string[];
  class_majors?: Record<string, number>;
  compatible?: boolean;
  errors?: string[];
}

export interface DatabaseDriverCandidate {
  driver: string;
  loaded?: boolean;
  source?: string;
  compatible?: boolean;
  version?: string;
  error?: string;
  notes?: string;
}

export interface DatabaseInspectionResult {
  runtime?: {
    language?: string;
    version?: string;
    class_major?: number;
    bits?: number;
    arch?: string;
  };
  jars?: DatabaseDriverJarInfo[];
  candidates?: DatabaseDriverCandidate[];
  backends?: DatabaseBackendInfo[];
  warnings?: string[];
}

export interface DiscoveredDriverInfo {
  driver_class?: string;
  jar_path?: string;
  engine_hint?: string;
  provider?: string;
  backend?: string;
}

export interface DiscoveredDatabaseCandidate {
  id: string;
  source_type:
    | 'memory_pool'
    | 'jndi'
    | 'framework_config'
    | 'env_var'
    | 'config_file'
    | 'local_db_file'
    | (string & {});
  source_detail: string;
  confidence: 'high' | 'medium' | 'low' | (string & {});
  engine: DatabaseEngine;
  name_hint: string;
  host?: string;
  port?: number;
  database?: string;
  schema?: string;
  path?: string;
  username?: string;
  password?: string;
  url?: string;
  connection_string?: string;
  driver_class?: string;
  driver_libs?: string[];
  pool_type?: string;
  properties?: Record<string, string>;
  borrowable?: boolean;
  pool_locator?: DatabasePoolLocator;
  decrypted_via?: string;
  raw_encrypted_value?: string;
  suggested_config: DatabaseConnectionInput;
  already_saved: boolean;
  matched_connection_id?: string;
}

export interface SiteDatabaseInspectionResult {
  site_id: string;
  runtime?: { language?: string; version?: string; os?: string };
  candidates: DiscoveredDatabaseCandidate[];
  available_drivers?: DiscoveredDriverInfo[];
  warnings?: string[];
  elapsed_ms?: number;
}

export interface DatabaseHistoryEntry {
  id: string;
  site_id: string;
  connection_id?: string | null;
  connection_name?: string;
  engine?: string;
  sql_text: string;
  kind?: string;
  status: string;
  error_code?: string;
  error_message?: string;
  sql_state?: string;
  vendor_code?: string | number;
  elapsed_ms?: number;
  row_count?: number;
  affected_rows?: number;
  truncated?: boolean;
  result_preview?: string | DatabaseResult;
  result_preview_json?: string | DatabaseResult;
  executed_at: string;
}

export interface DatabaseSavedQuery {
  id: string;
  site_id: string;
  connection_id?: string | null;
  name: string;
  sql_text: string;
  created_at: string;
  updated_at: string;
}

export type DatabaseExportFormat = 'csv' | 'json' | 'jsonl' | 'sql' | 'ddl';

export interface DatabaseExportOptions {
  include_header?: boolean;
  include_bom?: boolean;
  bom?: boolean;
  delimiter?: string;
  null_marker?: string;
  batch_size?: number;
  include_ddl?: boolean;
  order_by?: string[];
  max_rows?: number;
  session_id?: string;
}

export interface DatabaseExportJob {
  id: string;
  site_id: string;
  connection_id?: string | null;
  connection_name?: string;
  engine?: string;
  format: DatabaseExportFormat;
  source_sql?: string;
  table_ref?: {
    database?: string;
    schema?: string;
    table?: string;
    order_cols?: string[];
  };
  table_ref_json?: string;
  options?: DatabaseExportOptions;
  options_json?: string;
  status: 'queued' | 'running' | 'succeeded' | 'failed' | 'cancelled';
  rows_written: number;
  bytes_written: number;
  truncated_cells: number;
  artifact_path?: string;
  file_name?: string;
  error_code?: string;
  error_message?: string;
  created_at: string;
  updated_at: string;
  finished_at?: string;
}

export type DatabaseFilterOperator =
  | '='
  | '!='
  | '>'
  | '>='
  | '<'
  | '<='
  | 'LIKE'
  | 'NOT LIKE'
  | 'IN'
  | 'IS NULL'
  | 'IS NOT NULL';

export interface DatabaseFilterCondition {
  id: string;
  column: string;
  operator: DatabaseFilterOperator;
  value: string;
  enabled: boolean;
}

export interface DatabaseStagedMutation {
  id: string;
  op: 'insert' | 'update' | 'delete';
  rowKey?: string;
  rowIndex?: number;
  keys?: Record<string, DatabaseCellValue>;
  values: Record<string, DatabaseCellValue>;
  originalRow?: Record<string, DatabaseCellValue>;
}

export type DatabaseWorkspaceTab =
  | {
      id: string;
      kind: 'table';
      title: string;
      pinned: boolean;
      connectionId: string;
      database?: string;
      schema?: string;
      table: string;
      objectType: string;
      subView: 'data' | 'structure' | 'ddl';
    }
  | {
      id: string;
      kind: 'query';
      title: string;
      pinned: boolean;
      connectionId: string;
      database?: string;
      schema?: string;
      sql: string;
      savedQueryId?: string;
      initialHistoryEntry?: DatabaseHistoryEntry;
      isDefaultTitle?: boolean;
    };
