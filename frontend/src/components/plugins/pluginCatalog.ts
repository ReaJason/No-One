import type { I18nKey, TranslateFn } from '@/lib/i18n';
import type { JavaScriptedPlugin } from '@/lib/java/javaRecipes';
import type {
  BuiltinPluginDescriptor,
  CachedPluginInfo,
  PluginActionHistoryEntry,
  PluginArgDefinition,
  SitePluginsResponse,
} from '@/types';

export const BUILTIN_SIDEBAR_PLUGIN_IDS = new Set<string>([
  'diag.sys_info',
  'fs.manager',
  'cmd.exec',
  'db.manager',
  'db.inspector',
  'net.port_scan',
  'sys.proc_net',
  'net.http_repeater',
  'java.container',
  'java.inspector',
  'net.recon',
]);

// Plugins that remain in backend builtins[] for API/MCP compatibility but have dedicated
// workbench tabs, so they are deduplicated out of the PluginsView extension/custom catalog.
export const WORKBENCH_PLUGIN_OWNERS = {
  'java.bytecode': 'java_exec',
  'java.memory_dump': 'java_inspector',
  'archive.pack': 'files',
  'dotnet.assembly': 'dotnet_exec',
  'dotnet.snippet': 'dotnet_exec',
  'dotnet.interop': 'dotnet_exec',
  'dotnet.bundle': 'dotnet_exec',
} as const;

export type WorkbenchOwnedPluginId = keyof typeof WORKBENCH_PLUGIN_OWNERS;
export type WorkbenchPluginOwner = (typeof WORKBENCH_PLUGIN_OWNERS)[WorkbenchOwnedPluginId];

export const EXTENSION_PLUGIN_IDS = [
  'java.shiro_key',
  'desktop.screenshot',
  'dotnet.config_audit',
  'net.http_download',
  'linux.priv_audit',
] as const;

export type ExtensionPluginId = (typeof EXTENSION_PLUGIN_IDS)[number];

export interface ExtensionPluginMeta {
  id: ExtensionPluginId;
  titleKey: I18nKey;
  descKey: I18nKey;
  defaultTimeoutMS: number;
}

export const EXTENSION_PLUGIN_META: Record<ExtensionPluginId, ExtensionPluginMeta> = {
  'java.shiro_key': {
    id: 'java.shiro_key',
    titleKey: 'plugins.ext_shiro_name',
    descKey: 'plugins.ext_shiro_desc',
    defaultTimeoutMS: 15000,
  },
  'desktop.screenshot': {
    id: 'desktop.screenshot',
    titleKey: 'plugins.ext_desktop_name',
    descKey: 'plugins.ext_desktop_desc',
    defaultTimeoutMS: 60000,
  },
  'dotnet.config_audit': {
    id: 'dotnet.config_audit',
    titleKey: 'plugins.ext_dotnet_config_audit_name',
    descKey: 'plugins.ext_dotnet_config_audit_desc',
    defaultTimeoutMS: 30000,
  },
  'net.http_download': {
    id: 'net.http_download',
    titleKey: 'plugins.ext_http_download_name',
    descKey: 'plugins.ext_http_download_desc',
    defaultTimeoutMS: 30000,
  },
  'linux.priv_audit': {
    id: 'linux.priv_audit',
    titleKey: 'plugins.ext_linux_priv_audit_name',
    descKey: 'plugins.ext_linux_priv_audit_desc',
    defaultTimeoutMS: 30000,
  },
};

export const BUILTIN_SCRIPTED_PLUGIN_I18N: Readonly<
  Record<string, { nameKey: I18nKey; descKey: I18nKey }>
> = {
  recipe_code_source_locator: {
    nameKey: 'je.recipe_code_source_name',
    descKey: 'je.recipe_code_source_desc',
  },
  recipe_agent_detector: {
    nameKey: 'je.recipe_agent_detector_name',
    descKey: 'je.recipe_agent_detector_desc',
  },
  recipe_jdbc_datasource_enum: {
    nameKey: 'je.recipe_jdbc_datasource_name',
    descKey: 'je.recipe_jdbc_datasource_desc',
  },
  recipe_spring_env_reader: {
    nameKey: 'je.recipe_spring_env_name',
    descKey: 'je.recipe_spring_env_desc',
  },
  recipe_classloader_webcontext_enum: {
    nameKey: 'je.recipe_classloader_webcontext_name',
    descKey: 'je.recipe_classloader_webcontext_desc',
  },
  recipe_top_cpu_blocked_threads: {
    nameKey: 'je.recipe_top_threads_name',
    descKey: 'je.recipe_top_threads_desc',
  },
  recipe_memory_secrets_quick: {
    nameKey: 'plugins.scripted_recipe_memory_secrets_name',
    descKey: 'plugins.scripted_recipe_memory_secrets_desc',
  },
  recipe_redis_probe: {
    nameKey: 'plugins.scripted_recipe_redis_probe_name',
    descKey: 'plugins.scripted_recipe_redis_probe_desc',
  },
};

export function resolveScriptedPluginDisplay(
  plugin: Pick<JavaScriptedPlugin, 'id' | 'name' | 'description'>,
  t: TranslateFn
): { name: string; description: string } {
  const mapped = BUILTIN_SCRIPTED_PLUGIN_I18N[plugin.id];
  if (!mapped) {
    return {
      name: plugin.name,
      description: plugin.description,
    };
  }
  return {
    name: t(mapped.nameKey),
    description: t(mapped.descKey),
  };
}

// Lightweight fallback for offline/cached snapshots saved before backend args_schema rollout.
export const SHIRO_KEY_FALLBACK_SCHEMA: PluginArgDefinition[] = [
  {
    key: 'action',
    type: 'select',
    label: 'plugins.schema.shiro_action',
    description: 'plugins.schema.shiro_action_desc',
    required: true,
    default: 'show',
    options: [
      { value: 'show', label: 'plugins.schema.shiro_action_show' },
      { value: 'set', label: 'plugins.schema.shiro_action_set' },
    ],
  },
  {
    key: 'key',
    type: 'string',
    label: 'plugins.schema.shiro_key',
    description: 'plugins.schema.shiro_key_desc',
    placeholder: 'kPH+bIxk5D2deZiIxcaaaA==',
    required: true,
    visible_when: [{ key: 'action', equals: ['set'] }],
  },
];

export function generateRandomAes128Base64(): string {
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  let bin = '';
  for (let i = 0; i < bytes.length; i++) {
    bin += String.fromCharCode(bytes[i]);
  }
  return btoa(bin);
}

export interface ConnectorCacheWatermark {
  used: number;
  cap: number;
  percent: number;
  warning: boolean;
  bytes: number;
  maxBytes: number;
}

export function computeConnectorCacheWatermark(
  data: Pick<
    SitePluginsResponse,
    | 'cache_mode'
    | 'cache_count'
    | 'connector_cache_count'
    | 'cache_cap'
    | 'cache_bytes'
    | 'cache_max_bytes'
  > | null
): ConnectorCacheWatermark | null {
  if (!data || data.cache_mode === 'ephemeral' || data.cache_cap <= 0) {
    return null;
  }
  const used = Math.max(0, data.connector_cache_count ?? data.cache_count);
  const cap = data.cache_cap;
  const percent = Math.min(100, Math.max(0, Math.round((used / cap) * 100)));
  const warning = used * 4 >= cap * 3;
  return {
    used,
    cap,
    percent,
    warning,
    bytes: Math.max(0, data.cache_bytes),
    maxBytes: Math.max(0, data.cache_max_bytes),
  };
}

export function unsupportedReasonKey(reason?: string): I18nKey {
  switch (reason) {
    case 'unsupported_runtime':
      return 'plugins.unsupported_reason_runtime';
    case 'unsupported_platform':
      return 'plugins.unsupported_reason_platform';
    case 'target_os_unknown':
      return 'plugins.unsupported_reason_os_unknown';
    default:
      return 'plugins.unsupported_reason_unknown';
  }
}

export function isBuiltinSidebarPlugin(pluginId: string): boolean {
  return BUILTIN_SIDEBAR_PLUGIN_IDS.has(pluginId);
}

export function isWorkbenchOwnedPlugin(pluginId: string): pluginId is WorkbenchOwnedPluginId {
  return Object.prototype.hasOwnProperty.call(WORKBENCH_PLUGIN_OWNERS, pluginId);
}

export function getWorkbenchPluginOwner(pluginId: string): WorkbenchPluginOwner | undefined {
  return isWorkbenchOwnedPlugin(pluginId) ? WORKBENCH_PLUGIN_OWNERS[pluginId] : undefined;
}

export function isExtensionPluginId(pluginId: string): pluginId is ExtensionPluginId {
  return Object.prototype.hasOwnProperty.call(EXTENSION_PLUGIN_META, pluginId);
}

export function isExtensionDescriptor(desc: BuiltinPluginDescriptor): boolean {
  if (isBuiltinSidebarPlugin(desc.plugin_id) || isWorkbenchOwnedPlugin(desc.plugin_id)) {
    return false;
  }
  if (desc.category === 'extension') return true;
  if (desc.category === 'builtin') return false;
  return isExtensionPluginId(desc.plugin_id);
}

export function getExtensionPlugins(data: SitePluginsResponse | null): BuiltinPluginDescriptor[] {
  if (!data) return [];
  const order = new Map<string, number>(EXTENSION_PLUGIN_IDS.map((id, index) => [id, index]));
  return data.builtins
    .filter(
      (item) =>
        item.supported &&
        isExtensionDescriptor(item) &&
        !isBuiltinSidebarPlugin(item.plugin_id) &&
        !isWorkbenchOwnedPlugin(item.plugin_id)
    )
    .sort((a, b) => {
      const ai = order.get(a.plugin_id);
      const bi = order.get(b.plugin_id);
      if (ai !== undefined && bi !== undefined) return ai - bi;
      if (ai !== undefined) return -1;
      if (bi !== undefined) return 1;
      return a.plugin_id.localeCompare(b.plugin_id);
    });
}

export interface ManagedCustomPlugin {
  pluginId: string;
  pluginVer: string;
  loaded: boolean;
  cachedInfo?: CachedPluginInfo;
}

export function getCustomPlugins(
  data: SitePluginsResponse | null,
  history: PluginActionHistoryEntry[]
): ManagedCustomPlugin[] {
  const byId = new Map<string, ManagedCustomPlugin>();
  const builtinIds = new Set<string>((data?.builtins ?? []).map((item) => item.plugin_id));

  for (const loaded of data?.plugins ?? []) {
    if (
      loaded.PluginID.startsWith('script:') ||
      builtinIds.has(loaded.PluginID) ||
      isBuiltinSidebarPlugin(loaded.PluginID) ||
      isExtensionPluginId(loaded.PluginID) ||
      isWorkbenchOwnedPlugin(loaded.PluginID)
    ) {
      continue;
    }
    byId.set(loaded.PluginID, {
      pluginId: loaded.PluginID,
      pluginVer: loaded.PluginVer,
      loaded: true,
      cachedInfo: loaded,
    });
  }

  for (const item of history) {
    const pid = item.plugin_id;
    if (
      !pid ||
      pid === '*' ||
      pid.startsWith('script:') ||
      builtinIds.has(pid) ||
      isBuiltinSidebarPlugin(pid) ||
      isExtensionPluginId(pid) ||
      isWorkbenchOwnedPlugin(pid)
    ) {
      continue;
    }
    if (!byId.has(pid)) {
      byId.set(pid, {
        pluginId: pid,
        pluginVer: item.plugin_ver || '1.0.0',
        loaded: false,
      });
    }
  }

  return Array.from(byId.values()).sort((a, b) => {
    if (a.loaded !== b.loaded) return a.loaded ? -1 : 1;
    return a.pluginId.localeCompare(b.pluginId);
  });
}

export function filterManagedHistory(
  history: PluginActionHistoryEntry[],
  selectedPluginId: string | null,
  scope: 'selected' | 'all'
): PluginActionHistoryEntry[] {
  const visible = history.filter((item) => {
    if (!item.plugin_id || item.plugin_id === '*') return false;
    return !isBuiltinSidebarPlugin(item.plugin_id);
  });
  if (scope === 'selected' && selectedPluginId) {
    return visible.filter((item) => item.plugin_id === selectedPluginId);
  }
  return visible;
}

export function extractParentDirectory(remotePath: string): string {
  const cleaned = remotePath.trim();
  if (!cleaned) return '/';
  if (cleaned.startsWith('\\\\')) {
    const normalized = cleaned.replace(/[\\/]+$/, '').replace(/\//g, '\\');
    const parts = normalized.slice(2).split('\\').filter(Boolean);
    if (parts.length <= 2) return '\\\\' + parts.join('\\');
    return '\\\\' + parts.slice(0, -1).join('\\');
  }
  if (/^[A-Za-z]:/.test(cleaned)) {
    const normalized = cleaned.replace(/[\\/]+$/, '').replace(/\//g, '\\');
    const drive = normalized.slice(0, 2);
    const parts = normalized.slice(2).split('\\').filter(Boolean);
    if (parts.length <= 1) return `${drive}\\`;
    return `${drive}\\${parts.slice(0, -1).join('\\')}`;
  }
  const normalized = cleaned.replace(/\/+/g, '/').replace(/\/+$/, '');
  const idx = normalized.lastIndexOf('/');
  if (idx <= 0) return '/';
  return normalized.slice(0, idx);
}

export function extractPluginResultOk(result?: Record<string, string> | null): {
  ok: boolean;
  errorCode?: string;
  errorMessage?: string;
} {
  if (!result) return { ok: true };
  if (result.ok === '0') {
    return {
      ok: false,
      errorCode: result.error_code || undefined,
      errorMessage: result.error_message || result.error_code || undefined,
    };
  }
  return { ok: true };
}
