export interface CachedPluginInfo {
  PluginID: string;
  PluginVer: string;
  SizeBytes: number;
  Hits: number;
  SHA256Hex: string;
}

export interface BuiltinPluginDescriptor {
  plugin_id: string;
  plugin_ver: string;
  category?: 'builtin' | 'extension';
  variant?: string;
  description: string;
  supported: boolean;
  unsupported_reason?: string;
  size_bytes: number;
  loaded: boolean;
  args_schema?: PluginArgDefinition[];
}

export type PluginArgType = 'string' | 'textarea' | 'select' | 'number' | 'boolean';

export interface PluginArgOption {
  value: string;
  label?: string;
}

export interface PluginArgVisibility {
  key: string;
  equals?: string[];
  not_equals?: string[];
}

export interface PluginArgDefinition {
  key: string;
  type: PluginArgType;
  label: string;
  description?: string;
  placeholder?: string;
  required?: boolean;
  default?: string;
  options?: PluginArgOption[];
  minimum?: number;
  maximum?: number;
  step?: number;
  integer?: boolean;
  visible_when?: PluginArgVisibility[];
}

export interface SitePluginsResponse {
  runtime: string;
  cache_mode: string;
  cache_count: number;
  connector_cache_count?: number;
  cache_cap: number;
  cache_bytes: number;
  cache_max_bytes: number;
  max_payload_bytes: number;
  plugins: CachedPluginInfo[];
  builtins: BuiltinPluginDescriptor[];
}

export interface PluginLoadResponse {
  Runtime: string;
  PluginID: string;
  PluginVer: string;
  AlreadyLoaded: boolean;
  Evicted?: string[];
}

export interface PluginUnloadResponse {
  Runtime: string;
  Unloaded: number;
}

export interface PluginExecResponse {
  runtime: string;
  plugin_id: string;
  plugin_ver: string;
  cache_hit: boolean;
  duration_ms: number;
  result: Record<string, string>;
  run_id?: string;
  status?: 'success' | 'error';
  started_at?: string;
  finished_at?: string;
  logs?: PluginRunLogEntry[];
}

export interface PluginRunLogEntry {
  seq: number;
  at: string;
  phase: string;
  level: string;
  message: string;
  data?: Record<string, unknown>;
}

export interface PluginSnapshotCacheEntry {
  site_id: string;
  cached_at: string;
  snapshot: SitePluginsResponse;
}

export interface PluginActionHistoryEntry {
  id: string;
  site_id: string;
  created_at: string;
  action: string;
  plugin_id: string;
  plugin_ver?: string;
  duration_ms: number;
  error_message?: string;
  has_response?: boolean;
  result_ok?: string;
  result_status?: string;
  result_error_code?: string;
  result_error_message?: string;
  request?: Record<string, unknown>;
  response?: Record<string, unknown>;
}

export interface SitePluginsCacheResponse {
  snapshot: PluginSnapshotCacheEntry | null;
  history: PluginActionHistoryEntry[];
}
