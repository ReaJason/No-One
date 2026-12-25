import type { I18nKey } from '@/lib/i18n';
import type {
  BuiltinPluginDescriptor,
  CachedPluginInfo,
  PluginActionHistoryEntry,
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

export const EXTENSION_PLUGIN_IDS = [
  'java.memory_dump',
  'java.shiro_key',
  'java.bytecode',
  'archive.pack',
  'desktop.screenshot',
  'net.http_download',
] as const;

export type ExtensionPluginId = (typeof EXTENSION_PLUGIN_IDS)[number];

export interface ExtensionPluginMeta {
  id: ExtensionPluginId;
  titleKey: I18nKey;
  descKey: I18nKey;
  defaultTimeoutMS: number;
}

export const EXTENSION_PLUGIN_META: Record<ExtensionPluginId, ExtensionPluginMeta> = {
  'java.memory_dump': {
    id: 'java.memory_dump',
    titleKey: 'plugins.ext_memdump_name',
    descKey: 'plugins.ext_memdump_desc',
    defaultTimeoutMS: 180000,
  },
  'java.shiro_key': {
    id: 'java.shiro_key',
    titleKey: 'plugins.ext_shiro_name',
    descKey: 'plugins.ext_shiro_desc',
    defaultTimeoutMS: 15000,
  },
  'java.bytecode': {
    id: 'java.bytecode',
    titleKey: 'plugins.ext_bytecode_name',
    descKey: 'plugins.ext_bytecode_desc',
    defaultTimeoutMS: 30000,
  },
  'archive.pack': {
    id: 'archive.pack',
    titleKey: 'plugins.ext_archive_name',
    descKey: 'plugins.ext_archive_desc',
    defaultTimeoutMS: 60000,
  },
  'desktop.screenshot': {
    id: 'desktop.screenshot',
    titleKey: 'plugins.ext_desktop_name',
    descKey: 'plugins.ext_desktop_desc',
    defaultTimeoutMS: 60000,
  },
  'net.http_download': {
    id: 'net.http_download',
    titleKey: 'plugins.ext_http_download_name',
    descKey: 'plugins.ext_http_download_desc',
    defaultTimeoutMS: 30000,
  },
};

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

export function isExtensionPluginId(pluginId: string): pluginId is ExtensionPluginId {
  return pluginId in EXTENSION_PLUGIN_META;
}

export function isExtensionDescriptor(desc: BuiltinPluginDescriptor): boolean {
  if (desc.category === 'extension') return true;
  if (desc.category === 'builtin') return false;
  return isExtensionPluginId(desc.plugin_id);
}

export function getExtensionPlugins(data: SitePluginsResponse | null): BuiltinPluginDescriptor[] {
  if (!data) return [];
  const order = new Map<string, number>(EXTENSION_PLUGIN_IDS.map((id, index) => [id, index]));
  return data.builtins
    .filter((item) => isExtensionDescriptor(item) && !isBuiltinSidebarPlugin(item.plugin_id))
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

  for (const loaded of data?.plugins ?? []) {
    if (isBuiltinSidebarPlugin(loaded.PluginID) || isExtensionPluginId(loaded.PluginID)) {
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
    if (!pid || pid === '*' || isBuiltinSidebarPlugin(pid) || isExtensionPluginId(pid)) {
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
