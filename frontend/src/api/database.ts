import type { ApiTransport } from './transport.ts';
import type {
  DatabaseCatalogResult,
  DatabaseConnection,
  DatabaseConnectionInput,
  DatabaseEngine,
  DatabaseEnginePreset,
  DatabaseExportFormat,
  DatabaseExportJob,
  DatabaseExportOptions,
  DatabaseHistoryEntry,
  DatabaseInspectionResult,
  DatabaseMutateResult,
  DatabaseMutationOp,
  DatabaseResult,
  DatabaseSavedQuery,
  DatabaseSession,
  DatabaseSessionResult,
  SiteDatabaseInspectionResult,
} from '../types.ts';

export function createDatabaseApi(t: ApiTransport) {
  return {
    listDatabaseEngines: (runtime?: string, signal?: AbortSignal) => {
      const qs = runtime ? `?runtime=${encodeURIComponent(runtime)}` : '';
      return t.req<{ engines: DatabaseEnginePreset[] }>(`/api/database/engines${qs}`, { signal });
    },
    listSiteDatabaseEngines: (siteId: string, signal?: AbortSignal) =>
      t.req<{ engines: DatabaseEnginePreset[] }>(t.sitePath(siteId, '/database/engines'), {
        signal,
      }),
    listDatabaseConnections: (siteId: string, signal?: AbortSignal) =>
      t.req<{ connections: DatabaseConnection[] }>(t.sitePath(siteId, '/database/connections'), {
        signal,
      }),
    createDatabaseConnection: (siteId: string, body: DatabaseConnectionInput) =>
      t.req<{ connection: DatabaseConnection }>(t.sitePath(siteId, '/database/connections'), {
        method: 'POST',
        body: JSON.stringify(body),
      }),
    getDatabaseConnection: (siteId: string, connId: string, signal?: AbortSignal) =>
      t.req<{ connection: DatabaseConnection }>(
        t.sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}`),
        { signal }
      ),
    updateDatabaseConnection: (siteId: string, connId: string, body: DatabaseConnectionInput) =>
      t.req<{ connection: DatabaseConnection }>(
        t.sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}`),
        {
          method: 'PUT',
          body: JSON.stringify(body),
        }
      ),
    deleteDatabaseConnection: (siteId: string, connId: string) =>
      t.req<{ ok: boolean }>(
        t.sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}`),
        {
          method: 'DELETE',
        }
      ),
    testDatabaseConnection: (siteId: string, connId: string, signal?: AbortSignal) =>
      t.req<{ result: DatabaseSessionResult }>(
        t.sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}/test`),
        {
          method: 'POST',
          body: JSON.stringify({}),
          signal,
        }
      ),
    openDatabaseSession: (
      siteId: string,
      connId: string,
      body?: { database?: string; schema?: string; read_only?: boolean },
      signal?: AbortSignal
    ) =>
      t.req<{ result: DatabaseSessionResult }>(
        t.sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}/open`),
        {
          method: 'POST',
          body: JSON.stringify(body ?? {}),
          signal,
        }
      ),
    closeDatabaseSession: (siteId: string, connId: string, body?: { session_id?: string }) =>
      t.req<{ ok: boolean }>(
        t.sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}/close`),
        {
          method: 'POST',
          body: JSON.stringify(body ?? {}),
        }
      ),
    loadDatabaseCatalog: (
      siteId: string,
      connId: string,
      body: {
        action:
          | 'databases'
          | 'schemas'
          | 'objects'
          | 'columns'
          | 'indexes'
          | 'constraints'
          | 'foreign_keys'
          | 'triggers'
          | 'routines'
          | 'ddl';
        session_id?: string;
        database?: string;
        schema?: string;
        table?: string;
        name_pattern?: string;
        limit?: number;
        refresh?: boolean;
        params?: Record<string, unknown>;
      },
      signal?: AbortSignal
    ) =>
      t.req<{ catalog: DatabaseCatalogResult }>(
        t.sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}/catalog`),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    queryDatabase: (
      siteId: string,
      connId: string,
      body: {
        sql: string;
        session_id?: string;
        database?: string;
        schema?: string;
        max_rows?: number;
        max_bytes?: number;
        preview_bytes?: number;
        timeout_ms?: number;
        read_only?: boolean;
      },
      signal?: AbortSignal
    ) =>
      t.req<{ result: DatabaseResult }>(
        t.sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}/query`),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    executeDatabase: (
      siteId: string,
      connId: string,
      body: {
        sql?: string;
        statements?: string[];
        atomic?: boolean;
        session_id?: string;
        database?: string;
        schema?: string;
        max_rows?: number;
        max_bytes?: number;
        preview_bytes?: number;
        timeout_ms?: number;
      },
      signal?: AbortSignal
    ) =>
      t.req<{ result: DatabaseResult }>(
        t.sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}/execute`),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    fetchDatabaseCursor: (
      siteId: string,
      connId: string,
      body: {
        session_id?: string;
        cursor_id: string;
        max_rows?: number;
        max_bytes?: number;
        preview_bytes?: number;
      },
      signal?: AbortSignal
    ) =>
      t.req<{ result: DatabaseResult }>(
        t.sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}/fetch`),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    closeDatabaseCursor: (
      siteId: string,
      connId: string,
      body: { session_id?: string; cursor_id: string }
    ) =>
      t.req<{ ok: boolean }>(
        t.sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}/cursor/close`),
        {
          method: 'POST',
          body: JSON.stringify(body),
        }
      ),
    cancelDatabaseQuery: (siteId: string, connId: string, body?: { session_id?: string }) =>
      t.req<{ ok?: boolean; cancelled?: boolean; message?: string }>(
        t.sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}/cancel`),
        {
          method: 'POST',
          body: JSON.stringify(body ?? {}),
        }
      ),
    mutateDatabaseRows: (
      siteId: string,
      connId: string,
      body: {
        session_id?: string;
        database?: string;
        schema?: string;
        table?: string;
        operations: DatabaseMutationOp[];
      },
      signal?: AbortSignal
    ) =>
      t.req<{ result: DatabaseMutateResult }>(
        t.sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}/mutate`),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    databaseTransaction: (
      siteId: string,
      connId: string,
      body: {
        op: 'begin' | 'commit' | 'rollback';
        session_id?: string;
        read_only?: boolean;
      }
    ) =>
      t.req<{
        ok?: boolean;
        committed?: boolean;
        outcome?: string;
        error_code?: string;
        error_message?: string;
        session: DatabaseSession;
      }>(t.sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}/transaction`), {
        method: 'POST',
        body: JSON.stringify(body),
      }),
    inspectDatabaseDrivers: (
      siteId: string,
      body: {
        engine?: DatabaseEngine;
        connection_id?: string;
        libs?: string[];
      },
      signal?: AbortSignal
    ) =>
      t.req<{ inspection: DatabaseInspectionResult }>(
        t.sitePath(siteId, '/database/drivers/inspect'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    inspectSiteDatabases: (
      siteId: string,
      body?: { roots?: string[] },
      signal?: AbortSignal
    ): Promise<{ result: SiteDatabaseInspectionResult }> =>
      t.req<{ result: SiteDatabaseInspectionResult }>(
        t.sitePath(siteId, '/database/inspect-site'),
        {
          method: 'POST',
          body: JSON.stringify(body ?? {}),
          signal,
        }
      ),
    listDatabaseHistory: (
      siteId: string,
      params?: { connection_id?: string; status?: string; limit?: number; offset?: number },
      signal?: AbortSignal
    ) => {
      const q = new URLSearchParams();
      if (params?.connection_id) q.set('connection_id', params.connection_id);
      if (params?.status) q.set('status', params.status);
      if (params?.limit !== undefined) q.set('limit', String(params.limit));
      if (params?.offset !== undefined) q.set('offset', String(params.offset));
      const suffix = q.toString() ? `/database/history?${q.toString()}` : '/database/history';
      return t.req<{ entries: DatabaseHistoryEntry[] }>(t.sitePath(siteId, suffix), { signal });
    },
    deleteDatabaseHistoryEntry: (siteId: string, entryId: string) =>
      t.req<{ ok: boolean }>(
        t.sitePath(siteId, `/database/history/${encodeURIComponent(entryId)}`),
        {
          method: 'DELETE',
        }
      ),
    clearDatabaseHistory: (siteId: string, confirm = true) =>
      t.req<{ ok: boolean; removed_count?: number }>(t.sitePath(siteId, '/database/history'), {
        method: 'DELETE',
        body: JSON.stringify({ confirm }),
      }),
    listDatabaseSavedQueries: (
      siteId: string,
      params?: { connection_id?: string },
      signal?: AbortSignal
    ) => {
      const q = new URLSearchParams();
      if (params?.connection_id) q.set('connection_id', params.connection_id);
      const suffix = q.toString()
        ? `/database/saved-queries?${q.toString()}`
        : '/database/saved-queries';
      return t.req<{ queries: DatabaseSavedQuery[] }>(t.sitePath(siteId, suffix), { signal });
    },
    createDatabaseSavedQuery: (
      siteId: string,
      body: { connection_id?: string | null; name: string; sql_text: string }
    ) =>
      t.req<{ query: DatabaseSavedQuery }>(t.sitePath(siteId, '/database/saved-queries'), {
        method: 'POST',
        body: JSON.stringify(body),
      }),
    updateDatabaseSavedQuery: (
      siteId: string,
      queryId: string,
      body: { connection_id?: string | null; name: string; sql_text: string }
    ) =>
      t.req<{ query: DatabaseSavedQuery }>(
        t.sitePath(siteId, `/database/saved-queries/${encodeURIComponent(queryId)}`),
        {
          method: 'PUT',
          body: JSON.stringify(body),
        }
      ),
    deleteDatabaseSavedQuery: (siteId: string, queryId: string) =>
      t.req<{ ok: boolean }>(
        t.sitePath(siteId, `/database/saved-queries/${encodeURIComponent(queryId)}`),
        {
          method: 'DELETE',
        }
      ),
    listDatabaseExports: (siteId: string, signal?: AbortSignal) =>
      t.req<{ jobs: DatabaseExportJob[] }>(t.sitePath(siteId, '/database/exports'), { signal }),
    getDatabaseExport: (siteId: string, jobId: string, signal?: AbortSignal) =>
      t.req<{ job: DatabaseExportJob }>(
        t.sitePath(siteId, `/database/exports/${encodeURIComponent(jobId)}`),
        { signal }
      ),
    startDatabaseExport: (
      siteId: string,
      body: {
        connection_id: string;
        format: DatabaseExportFormat;
        source_sql?: string;
        database?: string;
        schema?: string;
        table?: string;
        options?: DatabaseExportOptions;
      }
    ) => {
      const tableRef =
        body.table || body.database || body.schema || body.options?.order_by?.length
          ? {
              database: body.database,
              schema: body.schema,
              table: body.table,
              order_cols: body.options?.order_by,
            }
          : undefined;
      const options = body.options
        ? {
            ...body.options,
            include_bom: body.options.include_bom ?? body.options.bom,
          }
        : undefined;
      return t.req<{ job: DatabaseExportJob }>(t.sitePath(siteId, '/database/exports'), {
        method: 'POST',
        body: JSON.stringify({
          connection_id: body.connection_id,
          format: body.format,
          source_sql: body.source_sql,
          database: body.database,
          schema: body.schema,
          table: body.table,
          table_ref: tableRef,
          options,
        }),
      });
    },
    cancelDatabaseExport: (siteId: string, jobId: string) =>
      t.req<{ job: DatabaseExportJob }>(
        t.sitePath(siteId, `/database/exports/${encodeURIComponent(jobId)}/cancel`),
        { method: 'POST' }
      ),
    deleteDatabaseExport: (siteId: string, jobId: string) =>
      t.req<{ ok: boolean }>(t.sitePath(siteId, `/database/exports/${encodeURIComponent(jobId)}`), {
        method: 'DELETE',
      }),
    downloadDatabaseExportArtifact: async (
      siteId: string,
      jobId: string,
      fallbackFilename: string
    ): Promise<{ status: 'saved' | 'canceled'; path?: string }> => {
      if (t.isDesktopRuntime()) {
        const res = await t.req<{ saved: boolean; canceled: boolean; path?: string }>(
          t.sitePath(siteId, `/database/exports/${encodeURIComponent(jobId)}/save-desktop`),
          { method: 'POST' }
        );
        if (res.canceled || !res.saved) {
          return { status: 'canceled' };
        }
        return { status: 'saved', path: res.path };
      }
      const { blob, headers } = await t.reqBlobResponse(
        t.sitePath(siteId, `/database/exports/${encodeURIComponent(jobId)}/artifact`)
      );
      const disposition = headers.get('content-disposition') || '';
      const match = disposition.match(/filename="?([^";]+)"?/i);
      const filename = match?.[1] || fallbackFilename;
      return t.saveBlobWithPicker(filename, blob, headers.get('content-type') || undefined);
    },
  };
}
