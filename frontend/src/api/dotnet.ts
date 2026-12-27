import type { SaveFileResult } from '../lib/saveFile.ts';
import type { ApiTransport } from './transport.ts';
import type {
  DotNetAssemblyData,
  DotNetAssemblyInspectRequest,
  DotNetAssemblyInvokeRequest,
  DotNetBundleInspectRequest,
  DotNetBundleInvokeRequest,
  DotNetBundleLoadRequest,
  DotNetBundleUnloadRequest,
  DotNetCompilerManageRequest,
  DotNetCompilerStatusData,
  DotNetContainerHistoryEntry,
  DotNetContainerSnapshotResponse,
  DotNetExecEnvelope,
  DotNetExecHistoryEntry,
  DotNetExecStatusData,
  DotNetInteropInspectRequest,
  DotNetInteropNativeRequest,
  DotNetInteropRuntimeRequest,
  DotNetNativePERequest,
  DotNetNativeProbeRequest,
  DotNetNativeShellcodeRequest,
  DotNetSnippetCompileData,
  DotNetSnippetCompileRequest,
  DotNetSnippetRunData,
  DotNetSnippetRunRequest,
  InspectDotNetContainerInput,
  RemoveDotNetComponentInput,
} from '../types.ts';

export function createDotNetApi(t: ApiTransport) {
  return {
    inspectDotNetContainer: (
      siteId: string,
      body: InspectDotNetContainerInput = {},
      signal?: AbortSignal
    ) =>
      t.req<DotNetContainerSnapshotResponse>(t.sitePath(siteId, '/dotnet-container'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    removeDotNetComponent: (siteId: string, body: RemoveDotNetComponentInput) =>
      t.req<DotNetContainerSnapshotResponse>(t.sitePath(siteId, '/dotnet-container/remove'), {
        method: 'POST',
        body: JSON.stringify(body),
      }),
    listDotNetContainerHistory: (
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
      return t.req<{ entries: DotNetContainerHistoryEntry[] }>(
        t.sitePath(siteId, `/dotnet-container/history${qs ? `?${qs}` : ''}`),
        signal ? { signal } : undefined
      );
    },
    getDotNetExecStatus: (siteId: string, signal?: AbortSignal) =>
      t.req<DotNetExecStatusData>(t.sitePath(siteId, '/dotnet-exec/status'), { signal }),
    inspectDotNetAssembly: (
      siteId: string,
      body: DotNetAssemblyInspectRequest,
      signal?: AbortSignal
    ) =>
      t.req<DotNetExecEnvelope<DotNetAssemblyData>>(
        t.sitePath(siteId, '/dotnet-exec/assembly/inspect'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    invokeDotNetAssembly: (
      siteId: string,
      body: DotNetAssemblyInvokeRequest,
      signal?: AbortSignal
    ) =>
      t.req<DotNetExecEnvelope<DotNetAssemblyData>>(
        t.sitePath(siteId, '/dotnet-exec/assembly/invoke'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    compileDotNetSnippet: (
      siteId: string,
      body: DotNetSnippetCompileRequest,
      signal?: AbortSignal
    ) =>
      t.req<DotNetExecEnvelope<DotNetSnippetCompileData>>(
        t.sitePath(siteId, '/dotnet-exec/snippet/compile'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    runDotNetSnippet: (siteId: string, body: DotNetSnippetRunRequest, signal?: AbortSignal) =>
      t.req<DotNetExecEnvelope<DotNetSnippetRunData>>(
        t.sitePath(siteId, '/dotnet-exec/snippet/run'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    getDotNetCompilerStatus: (siteId: string, signal?: AbortSignal) =>
      t.req<DotNetExecEnvelope<DotNetCompilerStatusData>>(
        t.sitePath(siteId, '/dotnet-exec/compiler/status'),
        {
          method: 'POST',
          body: JSON.stringify({ action: 'status' }),
          signal,
        }
      ),
    manageDotNetCompiler: (
      siteId: string,
      body: DotNetCompilerManageRequest,
      signal?: AbortSignal
    ) =>
      t.req<DotNetExecEnvelope<DotNetCompilerStatusData>>(
        t.sitePath(siteId, '/dotnet-exec/compiler/install'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    inspectDotNetInterop: (
      siteId: string,
      body: DotNetInteropInspectRequest,
      signal?: AbortSignal
    ) =>
      t.req<DotNetExecEnvelope<Record<string, unknown>>>(
        t.sitePath(siteId, '/dotnet-exec/interop/inspect'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    manageDotNetInteropRuntime: (
      siteId: string,
      body: DotNetInteropRuntimeRequest,
      signal?: AbortSignal
    ) =>
      t.req<DotNetExecEnvelope<Record<string, unknown>>>(
        t.sitePath(siteId, '/dotnet-exec/interop/runtime'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    invokeDotNetInteropNative: (
      siteId: string,
      body: DotNetInteropNativeRequest,
      signal?: AbortSignal
    ) =>
      t.req<DotNetExecEnvelope<Record<string, unknown>>>(
        t.sitePath(siteId, '/dotnet-exec/interop/native'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    loadDotNetBundle: (siteId: string, body: DotNetBundleLoadRequest, signal?: AbortSignal) =>
      t.req<DotNetExecEnvelope<Record<string, unknown>>>(
        t.sitePath(siteId, '/dotnet-exec/bundle/load'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    inspectDotNetBundle: (siteId: string, body: DotNetBundleInspectRequest, signal?: AbortSignal) =>
      t.req<DotNetExecEnvelope<Record<string, unknown>>>(
        t.sitePath(siteId, '/dotnet-exec/bundle/inspect'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    invokeDotNetBundle: (siteId: string, body: DotNetBundleInvokeRequest, signal?: AbortSignal) =>
      t.req<DotNetExecEnvelope<Record<string, unknown>>>(
        t.sitePath(siteId, '/dotnet-exec/bundle/invoke'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    unloadDotNetBundle: (siteId: string, body: DotNetBundleUnloadRequest, signal?: AbortSignal) =>
      t.req<DotNetExecEnvelope<Record<string, unknown>>>(
        t.sitePath(siteId, '/dotnet-exec/bundle/unload'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    listDotNetExecHistory: (
      siteId: string,
      options?: {
        limit?: number;
        panel?: string;
        status?: string;
        entryId?: string;
        entry_id?: string;
        includeResponse?: 'all' | 'latest' | 'none';
      },
      signal?: AbortSignal
    ) => {
      const params = new URLSearchParams();
      if (options?.limit && options.limit > 0) params.set('limit', String(options.limit));
      if (options?.panel && options.panel !== 'all') params.set('panel', options.panel);
      if (options?.status && options.status !== 'all') params.set('status', options.status);
      const entryId = options?.entryId ?? options?.entry_id;
      if (entryId) params.set('entry_id', entryId);
      if (options?.includeResponse) params.set('include_response', options.includeResponse);
      const qs = params.toString();
      return t.req<{ entries: DotNetExecHistoryEntry[] }>(
        t.sitePath(siteId, `/dotnet-exec/history${qs ? `?${qs}` : ''}`),
        signal ? { signal } : undefined
      );
    },
    downloadDotNetExecArtifact: async (
      siteId: string,
      artifactId: string,
      fallbackFilename: string
    ): Promise<SaveFileResult> => {
      const { blob, headers } = await t.reqBlobResponse(
        t.sitePath(siteId, `/dotnet-exec/artifacts/${encodeURIComponent(artifactId)}`)
      );
      const disposition = headers.get('content-disposition') || '';
      const match = disposition.match(/filename="?([^";]+)"?/i);
      const filename = match?.[1] || fallbackFilename;
      return t.saveBlobWithPicker(filename, blob, headers.get('content-type') || undefined);
    },
    probeDotNetNative: (siteId: string, body?: DotNetNativeProbeRequest, signal?: AbortSignal) =>
      t.req<DotNetExecEnvelope<Record<string, unknown>>>(
        t.sitePath(siteId, '/dotnet-native/probe'),
        {
          method: 'POST',
          body: JSON.stringify(body ?? {}),
          signal,
        }
      ),
    executeDotNetNativeShellcode: (
      siteId: string,
      body: DotNetNativeShellcodeRequest,
      signal?: AbortSignal
    ) =>
      t.req<DotNetExecEnvelope<Record<string, unknown>>>(
        t.sitePath(siteId, '/dotnet-native/shellcode'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    executeDotNetNativePE: (siteId: string, body: DotNetNativePERequest, signal?: AbortSignal) =>
      t.req<DotNetExecEnvelope<Record<string, unknown>>>(t.sitePath(siteId, '/dotnet-native/pe'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
  };
}
