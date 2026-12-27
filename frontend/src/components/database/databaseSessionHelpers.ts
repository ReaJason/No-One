import { api } from '@/api';
import { pickDefaultDatabase } from '@/components/database/dbUtils';
import type {
  DatabaseCapabilities,
  DatabaseConnection,
  DatabaseServerInfo,
  DatabaseSession,
} from '@/types';

export interface OpenedDatabaseSessionResult {
  session: DatabaseSession;
  server: DatabaseServerInfo | null;
  capabilities: DatabaseCapabilities | null;
  databases: string[];
  targetDb: string;
}

export function closeSessionSilently(
  siteId: string,
  connId: string,
  sessionId?: string,
  mode?: string
): void {
  if (sessionId && mode === 'stateful') {
    void api.closeDatabaseSession(siteId, connId, { session_id: sessionId }).catch(() => {});
  }
}

export async function openDatabaseSessionWithCatalog(params: {
  siteId: string;
  conn: DatabaseConnection;
  overrideDb?: string;
  savedCtx?: { database?: string; schema?: string };
  refreshCatalog?: boolean;
  signal: AbortSignal;
  isStale: () => boolean;
  onSessionOpened: (
    session: DatabaseSession,
    server: DatabaseServerInfo | null,
    capabilities: DatabaseCapabilities | null
  ) => void;
}): Promise<OpenedDatabaseSessionResult | null> {
  const { siteId, conn, overrideDb, savedCtx, refreshCatalog, signal, isStale, onSessionOpened } =
    params;

  const requestedDb =
    overrideDb !== undefined ? overrideDb : savedCtx?.database || conn.database || undefined;
  const requestedSchema =
    overrideDb !== undefined
      ? undefined
      : conn.engine === 'sqlite'
        ? undefined
        : savedCtx?.schema || conn.schema || undefined;

  const res = await api.openDatabaseSession(
    siteId,
    conn.id,
    {
      database: requestedDb || undefined,
      schema: requestedSchema || undefined,
      read_only: conn.read_only,
    },
    signal
  );

  let activeSess: DatabaseSession = res.result.session ?? {
    session_id: res.result.session_id,
    mode: res.result.mode ?? 'stateless',
    transaction: 'none',
    read_only: conn.read_only,
    database: requestedDb || conn.database,
    schema: requestedSchema,
  };
  let activeServer = res.result.server ?? null;
  let activeCaps = res.result.capabilities ?? null;

  if (isStale()) {
    closeSessionSilently(siteId, conn.id, activeSess.session_id, activeSess.mode);
    return null;
  }

  onSessionOpened(activeSess, activeServer, activeCaps);

  const dbRes = await api
    .loadDatabaseCatalog(
      siteId,
      conn.id,
      {
        action: 'databases',
        session_id: activeSess.session_id,
        refresh: refreshCatalog || undefined,
      },
      signal
    )
    .catch(() => null);
  if (isStale()) return null;

  const dbList = dbRes?.catalog.databases ?? [];
  const targetDb =
    overrideDb !== undefined
      ? overrideDb
      : pickDefaultDatabase(
          conn.engine,
          activeSess.database || conn.database,
          dbList,
          savedCtx?.database
        );

  if (
    overrideDb === undefined &&
    conn.engine !== 'sqlite' &&
    activeSess.mode === 'stateful' &&
    targetDb &&
    targetDb !== (activeSess.database || '')
  ) {
    closeSessionSilently(siteId, conn.id, activeSess.session_id, activeSess.mode);
    const reopened = await api.openDatabaseSession(
      siteId,
      conn.id,
      { database: targetDb, schema: requestedSchema || undefined, read_only: conn.read_only },
      signal
    );
    const nextSess: DatabaseSession = reopened.result.session ?? {
      session_id: reopened.result.session_id,
      mode: reopened.result.mode ?? 'stateful',
      transaction: 'none',
      read_only: conn.read_only,
      database: targetDb,
      schema: requestedSchema,
    };
    if (isStale()) {
      closeSessionSilently(siteId, conn.id, nextSess.session_id, nextSess.mode);
      return null;
    }
    activeSess = nextSess;
    activeServer = reopened.result.server ?? activeServer;
    activeCaps = reopened.result.capabilities ?? activeCaps;
    onSessionOpened(activeSess, activeServer, activeCaps);
  }

  return {
    session: activeSess,
    server: activeServer,
    capabilities: activeCaps,
    databases: dbList,
    targetDb,
  };
}
