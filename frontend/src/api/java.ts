import type { JavaScriptedPlugin } from '../lib/java/javaRecipes.ts';
import type { SaveFileResult } from '../lib/saveFile.ts';
import type { ApiTransport, JavaRecipesModule } from './transport.ts';
import type {
  JavaBytecodeRunData,
  JavaBytecodeRunRequest,
  JavaContainerHistoryEntry,
  JavaContainerSnapshotResponse,
  JavaExecEnvelope,
  JavaExecHistoryEntry,
  JavaExecProbeData,
  JavaInspectorClassBytecodeData,
  JavaInspectorClassDecompileData,
  JavaInspectorClassDecompileRequest,
  JavaInspectorClassInfoData,
  JavaInspectorClassItem,
  JavaInspectorClassTamperCheckData,
  JavaInspectorClassloadersTreeData,
  JavaInspectorDeadlockData,
  JavaInspectorEnvelope,
  JavaInspectorHeapDumpData,
  JavaInspectorHeapHistogramData,
  JavaInspectorHeapInfoData,
  JavaInspectorHistoryEntry,
  JavaInspectorObjectFieldItem,
  JavaInspectorObjectPathSegment,
  JavaInspectorObjectRootItem,
  JavaInspectorObjectSearchHit,
  JavaInspectorProbeData,
  JavaInspectorThreadInterruptData,
  JavaInspectorThreadStackData,
  JavaInspectorThreadsListData,
  JavaInstrumentActionData,
  JavaInstrumentActionRequest,
  JavaInstrumentStatusData,
  JavaInstrumentStatusRequest,
  JavaJARInspectRequest,
  JavaJNANativeRequest,
  JavaRedisExecData,
  JavaRedisExecRequest,
  JavaScriptedPluginImportResponse,
  JavaScriptedPluginInput,
  JavaScriptedPluginRecord,
  JavaScriptedPluginRunRequest,
  JavaSecretsScanData,
  JavaSecretsScanRequest,
  JavaSnippetCompileData,
  JavaSnippetCompileRequest,
  JavaSnippetRunData,
  JavaSnippetRunRequest,
  RemoveJavaComponentInput,
} from '../types.ts';

const SCRIPTED_PLUGINS_STORAGE_KEY = 'noone:java_scripted_plugins:v1';
const LEGACY_TYPO_SCRIPTED_PLUGINS_STORAGE_KEY = 'noone:scripted_plugins:v1';
const SCRIPTED_PLUGINS_SKIPPED_BACKUP_KEY = 'noone:java_scripted_plugins:skipped_backup_v1';

let pendingLegacyScriptedPluginsSync: Promise<JavaScriptedPluginImportResponse | null> | null =
  null;

function throwIfAborted(signal?: AbortSignal): void {
  if (signal?.aborted) {
    throw new DOMException('Aborted', 'AbortError');
  }
}

async function normalizeJavaScriptedPluginRecord(
  t: ApiTransport,
  rec: JavaScriptedPluginRecord
): Promise<JavaScriptedPluginRecord> {
  const { normalizeScriptedPluginArgsSchema } = await t.loadJavaRecipesModule();
  return {
    ...rec,
    args_schema: normalizeScriptedPluginArgsSchema(rec.args_schema),
  };
}

async function normalizeJavaScriptedPluginRecords(
  t: ApiTransport,
  records: readonly JavaScriptedPluginRecord[] | undefined
): Promise<JavaScriptedPluginRecord[]> {
  if (!records || records.length === 0) {
    return [];
  }
  const { normalizeScriptedPluginArgsSchema } = await t.loadJavaRecipesModule();
  return records.map((rec) => ({
    ...rec,
    args_schema: normalizeScriptedPluginArgsSchema(rec.args_schema),
  }));
}

function readRawLegacyScriptedPluginsStorage(): {
  rawPrimary: string | null;
  rawTypo: string | null;
} {
  let rawPrimary: string | null = null;
  let rawTypo: string | null = null;
  if (typeof globalThis !== 'undefined' && 'localStorage' in globalThis) {
    try {
      rawPrimary = globalThis.localStorage.getItem(SCRIPTED_PLUGINS_STORAGE_KEY);
      rawTypo = globalThis.localStorage.getItem(LEGACY_TYPO_SCRIPTED_PLUGINS_STORAGE_KEY);
    } catch {
      // ignore storage read errors
    }
  }
  return { rawPrimary, rawTypo };
}

function hasNonEmptyRawLegacyStorage(rawPrimary: string | null, rawTypo: string | null): boolean {
  return (
    Boolean(rawPrimary && rawPrimary.trim() !== '[]') || Boolean(rawTypo && rawTypo.trim() !== '[]')
  );
}

function readLegacyScriptedPluginsFromStorage(
  javaRecipes: JavaRecipesModule,
  rawTypo: string | null
): JavaScriptedPlugin[] {
  const primary = javaRecipes.loadScriptedPlugins();
  const parsedTypo = rawTypo ? javaRecipes.parseScriptedPluginsImportJson(rawTypo) : null;
  const typoPlugins = parsedTypo && !parsedTypo.error ? parsedTypo.plugins : [];
  const byId = new Map<string, JavaScriptedPlugin>();
  for (const item of primary) {
    byId.set(item.id, item);
  }
  for (const item of typoPlugins) {
    if (!byId.has(item.id)) {
      byId.set(item.id, item);
    }
  }
  return Array.from(byId.values());
}

function saveSkippedLegacyScriptedPluginsBackup(
  rawPrimary: string | null,
  rawTypo: string | null,
  skippedCount: number
): void {
  if (typeof globalThis === 'undefined' || !('localStorage' in globalThis)) return;
  try {
    globalThis.localStorage.setItem(
      SCRIPTED_PLUGINS_SKIPPED_BACKUP_KEY,
      JSON.stringify({
        backed_up_at: new Date().toISOString(),
        skipped: skippedCount,
        primary: rawPrimary,
        legacy_typo: rawTypo,
      })
    );
  } catch {
    // ignore storage quota errors
  }
}

function toLegacyImportPayload(legacy: readonly JavaScriptedPlugin[]) {
  return {
    plugins: legacy.map((item) => ({
      id: item.id,
      name: item.name,
      description: item.description,
      source: item.source,
      method: item.method,
      parent_spec: item.parent_spec ?? { kind: 'tccl' },
      target_release: item.target_release ?? 0,
      args_schema: item.args_schema,
      created_at: item.created_at,
    })),
    overwrite: false,
  };
}

async function listJavaScriptedPluginsImpl(
  t: ApiTransport,
  query?: string,
  signal?: AbortSignal
): Promise<{ plugins: JavaScriptedPluginRecord[] }> {
  const qs = query && query.trim() ? `?q=${encodeURIComponent(query.trim())}` : '';
  const res = await t.req<{ plugins: JavaScriptedPluginRecord[] }>(
    `/api/java-script-plugins${qs}`,
    signal ? { signal } : undefined
  );
  return {
    plugins: await normalizeJavaScriptedPluginRecords(t, res.plugins),
  };
}

async function runLegacyJavaScriptedPluginsImport(
  t: ApiTransport,
  rawPrimary: string | null,
  rawTypo: string | null,
  signal?: AbortSignal
): Promise<JavaScriptedPluginImportResponse | null> {
  const javaRecipes = await t.loadJavaRecipesModule();
  throwIfAborted(signal);
  const legacy = readLegacyScriptedPluginsFromStorage(javaRecipes, rawTypo);
  if (legacy.length === 0) {
    if (hasNonEmptyRawLegacyStorage(rawPrimary, rawTypo)) {
      saveSkippedLegacyScriptedPluginsBackup(rawPrimary, rawTypo, 0);
    }
    javaRecipes.clearLegacyScriptedPluginsStorage();
    return null;
  }
  const imported = await t.req<JavaScriptedPluginImportResponse>(
    '/api/java-script-plugins/import',
    {
      method: 'POST',
      body: JSON.stringify(toLegacyImportPayload(legacy)),
    }
  );
  if ((imported.skipped ?? 0) > 0) {
    saveSkippedLegacyScriptedPluginsBackup(rawPrimary, rawTypo, imported.skipped);
  }
  javaRecipes.clearLegacyScriptedPluginsStorage();
  return {
    ...imported,
    plugins: (imported.plugins ?? []).map((rec) => ({
      ...rec,
      args_schema: javaRecipes.normalizeScriptedPluginArgsSchema(rec.args_schema),
    })),
  };
}

async function syncLegacyJavaScriptedPluginsImpl(
  t: ApiTransport,
  signal?: AbortSignal
): Promise<JavaScriptedPluginImportResponse | null> {
  throwIfAborted(signal);
  if (pendingLegacyScriptedPluginsSync) {
    return pendingLegacyScriptedPluginsSync;
  }
  const { rawPrimary, rawTypo } = readRawLegacyScriptedPluginsStorage();
  if (rawPrimary === null && rawTypo === null) {
    return null;
  }
  const task = runLegacyJavaScriptedPluginsImport(t, rawPrimary, rawTypo, signal);
  pendingLegacyScriptedPluginsSync = task;
  try {
    return await task;
  } finally {
    if (pendingLegacyScriptedPluginsSync === task) {
      pendingLegacyScriptedPluginsSync = null;
    }
  }
}

export function createJavaApi(t: ApiTransport) {
  return {
    inspectJavaContainer: (siteId: string, contextPath?: string, signal?: AbortSignal) =>
      t.req<JavaContainerSnapshotResponse>(t.sitePath(siteId, '/java-container'), {
        method: 'POST',
        body: JSON.stringify(contextPath ? { context_path: contextPath } : {}),
        signal,
      }),
    removeJavaComponent: (siteId: string, body: RemoveJavaComponentInput) =>
      t.req<JavaContainerSnapshotResponse>(t.sitePath(siteId, '/java-container/remove'), {
        method: 'POST',
        body: JSON.stringify(body),
      }),
    listJavaContainerHistory: (
      siteId: string,
      options?:
        | number
        | {
            limit?: number;
            entryId?: string;
            includeResponse?: 'all' | 'latest' | 'none';
          },
      signal?: AbortSignal
    ) => {
      const params = new URLSearchParams();
      if (typeof options === 'number') {
        if (options > 0) params.set('limit', String(options));
      } else if (options) {
        if (options.limit && options.limit > 0) params.set('limit', String(options.limit));
        if (options.entryId) params.set('entry_id', options.entryId);
        if (options.includeResponse) params.set('include_response', options.includeResponse);
      }
      const qs = params.toString();
      return t.req<{ entries: JavaContainerHistoryEntry[] }>(
        t.sitePath(siteId, `/java-container/history${qs ? `?${qs}` : ''}`),
        signal ? { signal } : undefined
      );
    },
    probeJavaExec: (siteId: string, stagingPath?: string, signal?: AbortSignal) =>
      t.req<JavaExecEnvelope<JavaExecProbeData>>(t.sitePath(siteId, '/java-exec/probe'), {
        method: 'POST',
        body: JSON.stringify(stagingPath ? { staging_path: stagingPath } : {}),
        signal,
      }),
    runJavaBytecode: (siteId: string, body: JavaBytecodeRunRequest, signal?: AbortSignal) =>
      t.req<JavaExecEnvelope<JavaBytecodeRunData>>(t.sitePath(siteId, '/java-exec/bytecode'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    compileJavaSnippet: (siteId: string, body: JavaSnippetCompileRequest, signal?: AbortSignal) =>
      t.req<JavaExecEnvelope<JavaSnippetCompileData>>(
        t.sitePath(siteId, '/java-exec/snippet/compile'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    runJavaSnippet: (siteId: string, body: JavaSnippetRunRequest, signal?: AbortSignal) =>
      t.req<JavaExecEnvelope<JavaSnippetRunData>>(t.sitePath(siteId, '/java-exec/snippet/run'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    listJavaScriptedPlugins: (query?: string, signal?: AbortSignal) =>
      listJavaScriptedPluginsImpl(t, query, signal),
    createJavaScriptedPlugin: async (body: JavaScriptedPluginInput) => {
      const res = await t.req<{ plugin: JavaScriptedPluginRecord }>('/api/java-script-plugins', {
        method: 'POST',
        body: JSON.stringify(body),
      });
      return { plugin: await normalizeJavaScriptedPluginRecord(t, res.plugin) };
    },
    updateJavaScriptedPlugin: async (pluginId: string, body: JavaScriptedPluginInput) => {
      const res = await t.req<{ plugin: JavaScriptedPluginRecord }>(
        `/api/java-script-plugins/${encodeURIComponent(pluginId)}`,
        {
          method: 'PUT',
          body: JSON.stringify(body),
        }
      );
      return { plugin: await normalizeJavaScriptedPluginRecord(t, res.plugin) };
    },
    importJavaScriptedPlugins: async (plugins: JavaScriptedPluginInput[], overwrite = false) => {
      const res = await t.req<JavaScriptedPluginImportResponse>('/api/java-script-plugins/import', {
        method: 'POST',
        body: JSON.stringify({ plugins, overwrite }),
      });
      return {
        ...res,
        plugins: await normalizeJavaScriptedPluginRecords(t, res.plugins),
      };
    },
    deleteJavaScriptedPlugin: (pluginId: string) =>
      t.req<{ status: string }>(`/api/java-script-plugins/${encodeURIComponent(pluginId)}`, {
        method: 'DELETE',
      }),
    runJavaScriptedPlugin: (
      siteId: string,
      pluginId: string,
      body: JavaScriptedPluginRunRequest = {},
      signal?: AbortSignal
    ) =>
      t.req<JavaExecEnvelope<JavaSnippetRunData>>(
        t.sitePath(siteId, `/java-exec/script-plugins/${encodeURIComponent(pluginId)}/run`),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    syncLegacyJavaScriptedPlugins: (signal?: AbortSignal) =>
      syncLegacyJavaScriptedPluginsImpl(t, signal),
    syncAndListJavaScriptedPlugins: async (
      query?: string,
      signal?: AbortSignal
    ): Promise<JavaScriptedPluginRecord[]> => {
      const imported = await syncLegacyJavaScriptedPluginsImpl(t, signal);
      if (imported && (!query || !query.trim())) {
        return imported.plugins ?? [];
      }
      const res = await listJavaScriptedPluginsImpl(t, query, signal);
      return res.plugins ?? [];
    },
    invokeJavaNative: (siteId: string, body: JavaJNANativeRequest, signal?: AbortSignal) =>
      t.req<JavaExecEnvelope<Record<string, unknown>>>(
        t.sitePath(siteId, '/java-exec/jna/native'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    inspectJavaJAR: (siteId: string, body: JavaJARInspectRequest, signal?: AbortSignal) =>
      t.req<JavaExecEnvelope<Record<string, unknown>>>(
        t.sitePath(siteId, '/java-exec/jar/inspect'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    inspectJavaExecInstrumentStatus: (
      siteId: string,
      body?: JavaInstrumentStatusRequest,
      signal?: AbortSignal
    ) =>
      t.req<JavaExecEnvelope<JavaInstrumentStatusData>>(
        t.sitePath(siteId, '/java-exec/instrument/status'),
        {
          method: 'POST',
          body: JSON.stringify(body ?? {}),
          signal,
        }
      ),
    manageJavaExecInstrument: (
      siteId: string,
      body: JavaInstrumentActionRequest,
      signal?: AbortSignal
    ) =>
      t.req<JavaExecEnvelope<JavaInstrumentActionData>>(
        t.sitePath(siteId, '/java-exec/instrument'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    harvestJavaExecSecrets: (siteId: string, body?: JavaSecretsScanRequest, signal?: AbortSignal) =>
      t.req<JavaExecEnvelope<JavaSecretsScanData>>(t.sitePath(siteId, '/java-exec/secrets'), {
        method: 'POST',
        body: JSON.stringify(body ?? {}),
        signal,
      }),
    inspectJavaExecRedis: (siteId: string, body: JavaRedisExecRequest, signal?: AbortSignal) =>
      t.req<JavaExecEnvelope<JavaRedisExecData>>(t.sitePath(siteId, '/java-exec/redis/read'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    execJavaExecRedis: (siteId: string, body: JavaRedisExecRequest, signal?: AbortSignal) =>
      t.req<JavaExecEnvelope<JavaRedisExecData>>(t.sitePath(siteId, '/java-exec/redis/exec'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    listJavaExecHistory: (
      siteId: string,
      options?: {
        limit?: number;
        panel?: string;
        includeResponse?: 'all' | 'latest' | 'none';
      },
      signal?: AbortSignal
    ) => {
      const params = new URLSearchParams();
      if (options?.limit && options.limit > 0) params.set('limit', String(options.limit));
      if (options?.panel && options.panel !== 'all') params.set('panel', options.panel);
      if (options?.includeResponse) params.set('include_response', options.includeResponse);
      const qs = params.toString();
      return t.req<{ entries: JavaExecHistoryEntry[] }>(
        t.sitePath(siteId, `/java-exec/history${qs ? `?${qs}` : ''}`),
        signal ? { signal } : undefined
      );
    },
    downloadJavaExecArtifact: async (
      siteId: string,
      artifactId: string,
      fallbackFilename: string,
      className?: string
    ): Promise<SaveFileResult> => {
      const qs = className ? `?class=${encodeURIComponent(className)}` : '';
      const { blob, headers } = await t.reqBlobResponse(
        t.sitePath(siteId, `/java-exec/artifacts/${encodeURIComponent(artifactId)}${qs}`)
      );
      const disposition = headers.get('content-disposition') || '';
      const match = disposition.match(/filename="?([^";]+)"?/i);
      const filename = match?.[1] || fallbackFilename;
      return t.saveBlobWithPicker(filename, blob, headers.get('content-type') || undefined);
    },
    probeJavaInspector: (siteId: string, signal?: AbortSignal) =>
      t.req<JavaInspectorEnvelope<JavaInspectorProbeData>>(
        t.sitePath(siteId, '/java-inspector/probe'),
        {
          method: 'POST',
          body: JSON.stringify({}),
          signal,
        }
      ),
    inspectJavaThreads: (siteId: string, body: Record<string, unknown>, signal?: AbortSignal) =>
      t.req<
        JavaInspectorEnvelope<
          JavaInspectorThreadsListData | JavaInspectorThreadStackData | JavaInspectorDeadlockData
        >
      >(t.sitePath(siteId, '/java-inspector/threads'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    interruptJavaThread: (
      siteId: string,
      body: { thread_id: number; reason?: string },
      signal?: AbortSignal
    ) =>
      t.req<JavaInspectorEnvelope<JavaInspectorThreadInterruptData>>(
        t.sitePath(siteId, '/java-inspector/threads/interrupt'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    inspectJavaObjects: (siteId: string, body: Record<string, unknown>, signal?: AbortSignal) =>
      t.req<
        JavaInspectorEnvelope<{
          roots?: JavaInspectorObjectRootItem[];
          hits?: JavaInspectorObjectSearchHit[];
          results?: JavaInspectorObjectSearchHit[];
          fields?: JavaInspectorObjectFieldItem[];
          class_name?: string;
          value?: string;
          preview?: string;
          path?: JavaInspectorObjectPathSegment[];
          inaccessible?: boolean;
          [key: string]: unknown;
        }>
      >(t.sitePath(siteId, '/java-inspector/objects'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    inspectJavaClasses: (siteId: string, body: Record<string, unknown>, signal?: AbortSignal) =>
      t.req<
        JavaInspectorEnvelope<
          | { items?: JavaInspectorClassItem[]; total?: number; [key: string]: unknown }
          | JavaInspectorClassInfoData
          | JavaInspectorClassBytecodeData
          | JavaInspectorClassDecompileData
          | JavaInspectorClassTamperCheckData
        >
      >(t.sitePath(siteId, '/java-inspector/classes'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    tamperCheckJavaClass: (
      siteId: string,
      body: { class_name: string; loader_id?: string; max_bytes?: number },
      signal?: AbortSignal
    ) =>
      t.req<JavaInspectorEnvelope<JavaInspectorClassTamperCheckData>>(
        t.sitePath(siteId, '/java-inspector/classes'),
        {
          method: 'POST',
          body: JSON.stringify({ action: 'tamper_check', ...body }),
          signal,
        }
      ),
    decompileJavaClass: (
      siteId: string,
      body: JavaInspectorClassDecompileRequest,
      signal?: AbortSignal
    ) =>
      t.req<JavaInspectorEnvelope<JavaInspectorClassDecompileData>>(
        t.sitePath(siteId, '/java-inspector/classes'),
        {
          method: 'POST',
          body: JSON.stringify({ action: 'decompile', ...body }),
          signal,
        }
      ),
    inspectJavaClassloaders: (
      siteId: string,
      body?: {
        focus_loader_id?: string;
        include_urls?: boolean;
        include_thread_refs?: boolean;
        include_context_refs?: boolean;
        max_depth?: number;
        max_nodes?: number;
        max_urls_per_loader?: number;
      },
      signal?: AbortSignal
    ) =>
      t.req<JavaInspectorEnvelope<JavaInspectorClassloadersTreeData>>(
        t.sitePath(siteId, '/java-inspector/classloaders'),
        {
          method: 'POST',
          body: JSON.stringify(body ?? {}),
          signal,
        }
      ),
    inspectJavaHeapInfo: (siteId: string, signal?: AbortSignal) =>
      t.req<JavaInspectorEnvelope<JavaInspectorHeapInfoData>>(
        t.sitePath(siteId, '/java-inspector/heap/info'),
        {
          method: 'POST',
          body: JSON.stringify({}),
          signal,
        }
      ),
    histogramJavaHeap: (
      siteId: string,
      body?: { top?: number; all_objects?: boolean; class_filter?: string },
      signal?: AbortSignal
    ) =>
      t.req<JavaInspectorEnvelope<JavaInspectorHeapHistogramData>>(
        t.sitePath(siteId, '/java-inspector/heap/histogram'),
        {
          method: 'POST',
          body: JSON.stringify(body ?? {}),
          signal,
        }
      ),
    dumpJavaHeap: (
      siteId: string,
      body?: { path?: string; live?: boolean; overwrite?: boolean; timeout_ms?: number },
      signal?: AbortSignal
    ) =>
      t.req<JavaInspectorEnvelope<JavaInspectorHeapDumpData>>(
        t.sitePath(siteId, '/java-inspector/heap/dump'),
        {
          method: 'POST',
          body: JSON.stringify(body ?? {}),
          signal,
        }
      ),
    listJavaInspectorHistory: (
      siteId: string,
      options?: {
        limit?: number;
        panel?: string;
        action?: string;
        entryId?: string;
        includeResponse?: 'all' | 'latest' | 'none';
      },
      signal?: AbortSignal
    ) => {
      const params = new URLSearchParams();
      if (options?.limit && options.limit > 0) params.set('limit', String(options.limit));
      if (options?.panel && options.panel !== 'all') params.set('panel', options.panel);
      if (options?.action) params.set('action', options.action);
      if (options?.entryId) params.set('entry_id', options.entryId);
      if (options?.includeResponse) params.set('include_response', options.includeResponse);
      const qs = params.toString();
      return t.req<{ entries: JavaInspectorHistoryEntry[] }>(
        t.sitePath(siteId, `/java-inspector/history${qs ? `?${qs}` : ''}`),
        signal ? { signal } : undefined
      );
    },
  };
}
