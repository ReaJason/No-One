import { useCallback, useEffect, useRef, useState } from 'react';

import { api, classifyError, type AppError } from '@/api';
import { isSingleNamespaceDatabaseEngine, pickDefaultSchema } from '@/components/database/dbUtils';
import { useI18n } from '@/lib/i18n';
import type { DatabaseCatalogItem, DatabaseConnection, SiteDatabasePreferences } from '@/types';

interface UseDatabaseCatalogOptions {
  siteId: string;
  offlineCachedMode: boolean;
  preferences?: SiteDatabasePreferences;
  onUpdatePreferences?: (patch: SiteDatabasePreferences) => void;
  onAuthOrDriverError: (err: unknown) => void;
  onChildConnectionError: (err: unknown) => void;
}

export function useDatabaseCatalog({
  siteId,
  offlineCachedMode,
  preferences,
  onUpdatePreferences,
  onAuthOrDriverError,
  onChildConnectionError,
}: UseDatabaseCatalogOptions) {
  const { locale } = useI18n();

  const [databases, setDatabases] = useState<string[]>([]);
  const [schemas, setSchemas] = useState<string[]>([]);
  const [activeDatabase, setActiveDatabase] = useState(() => {
    const connId = preferences?.active_connection_id;
    if (connId && preferences?.connection_contexts?.[connId]) {
      return preferences.connection_contexts[connId].database ?? '';
    }
    return '';
  });
  const [activeSchema, setActiveSchema] = useState(() => {
    const connId = preferences?.active_connection_id;
    if (connId && preferences?.connection_contexts?.[connId]) {
      return preferences.connection_contexts[connId].schema ?? '';
    }
    return '';
  });
  const [objects, setObjects] = useState<DatabaseCatalogItem[]>([]);
  const [loadingCatalog, setLoadingCatalog] = useState(false);
  const [catalogError, setCatalogError] = useState<AppError | null>(null);

  const catalogAbortRef = useRef<AbortController | null>(null);
  const catalogSeqRef = useRef(0);
  const localConnectionContextsRef = useRef<Record<string, { database?: string; schema?: string }>>(
    preferences?.connection_contexts ? { ...preferences.connection_contexts } : {}
  );
  const localeRef = useRef(locale);
  localeRef.current = locale;
  const preferredConnIdRef = useRef(preferences?.active_connection_id);
  preferredConnIdRef.current = preferences?.active_connection_id;
  const preferredDbRef = useRef(preferences?.selected_database);
  preferredDbRef.current = preferences?.selected_database;
  const preferredSchemaRef = useRef(preferences?.selected_schema);
  preferredSchemaRef.current = preferences?.selected_schema;

  useEffect(() => {
    if (!preferences?.connection_contexts) return;
    localConnectionContextsRef.current = {
      ...preferences.connection_contexts,
      ...localConnectionContextsRef.current,
    };
  }, [preferences?.connection_contexts]);

  const getSavedConnectionContext = useCallback(
    (connId: string): { database?: string; schema?: string } | undefined => {
      const fromLocal = localConnectionContextsRef.current[connId];
      if (fromLocal) return fromLocal;
      if (connId === preferredConnIdRef.current) {
        if (preferredDbRef.current || preferredSchemaRef.current) {
          return {
            database: preferredDbRef.current || undefined,
            schema: preferredSchemaRef.current || undefined,
          };
        }
      }
      return undefined;
    },
    []
  );

  const persistConnectionContext = useCallback(
    (connId: string, ctx: { database?: string; schema?: string }) => {
      const normalized = {
        database: ctx.database ?? '',
        schema: ctx.schema ?? '',
      };
      const nextMap = {
        ...localConnectionContextsRef.current,
        [connId]: normalized,
      };
      localConnectionContextsRef.current = nextMap;
      onUpdatePreferences?.({
        active_connection_id: connId,
        selected_database: normalized.database,
        selected_schema: normalized.schema,
        connection_contexts: nextMap,
      });
    },
    [onUpdatePreferences]
  );

  const resetCatalogState = useCallback((opts?: { preserveDatabases?: boolean; db?: string }) => {
    setCatalogError(null);
    if (!opts?.preserveDatabases) {
      setDatabases([]);
    }
    setSchemas([]);
    setObjects([]);
    setActiveDatabase(opts?.db ?? '');
    setActiveSchema('');
  }, []);

  const abortCatalogRequest = useCallback(() => {
    catalogAbortRef.current?.abort();
    catalogSeqRef.current += 1;
    setLoadingCatalog(false);
  }, []);

  const loadObjectsForContext = useCallback(
    async (
      conn: DatabaseConnection,
      sessId: string | undefined,
      dbName: string,
      schemaName: string,
      opts?: { refresh?: boolean; isStateful?: boolean; flavor?: string; persistContext?: boolean }
    ) => {
      if (offlineCachedMode) return;
      catalogAbortRef.current?.abort();
      const ctrl = new AbortController();
      catalogAbortRef.current = ctrl;
      const seq = ++catalogSeqRef.current;
      const refresh = opts?.refresh || undefined;
      setLoadingCatalog(true);
      setCatalogError(null);
      try {
        const singleNamespace = isSingleNamespaceDatabaseEngine(conn.engine);
        const effectiveDb = dbName || conn.database || '';
        const schemaRes = singleNamespace
          ? null
          : await api
              .loadDatabaseCatalog(
                siteId,
                conn.id,
                {
                  action: 'schemas',
                  session_id: sessId,
                  database: effectiveDb || undefined,
                  refresh,
                },
                ctrl.signal
              )
              .catch((err) => {
                if (ctrl.signal.aborted) throw err;
                return null;
              });
        if (ctrl.signal.aborted || seq !== catalogSeqRef.current) return;

        const nextSchemas = singleNamespace ? [] : (schemaRes?.catalog.schemas ?? []);
        setSchemas(nextSchemas);

        const resolvedSchema = singleNamespace
          ? ''
          : nextSchemas.length > 0
            ? pickDefaultSchema({
                engine: conn.engine,
                schemas: nextSchemas,
                preferredSchema: schemaName,
                configuredSchema: conn.schema,
                configuredDatabase: effectiveDb,
                username: conn.username,
                flavor: opts?.flavor ?? schemaRes?.catalog.flavor,
                urlHint: conn.url_override || conn.connection_string_override,
              })
            : schemaName;

        setActiveSchema(resolvedSchema);
        if (opts?.persistContext || resolvedSchema !== schemaName) {
          persistConnectionContext(conn.id, { database: effectiveDb, schema: resolvedSchema });
        }

        const objRes = await api.loadDatabaseCatalog(
          siteId,
          conn.id,
          {
            action: 'objects',
            session_id: sessId,
            database: effectiveDb || undefined,
            schema: resolvedSchema || undefined,
            refresh,
          },
          ctrl.signal
        );
        if (ctrl.signal.aborted || seq !== catalogSeqRef.current) return;

        const mergedObjects: DatabaseCatalogItem[] = [
          ...(objRes.catalog.objects ?? []),
          ...(objRes.catalog.tables ?? []),
          ...(objRes.catalog.views ?? []),
          ...(objRes.catalog.routines ?? []),
        ];
        const dedup = new Map<string, DatabaseCatalogItem>();
        for (const item of mergedObjects) {
          dedup.set(`${item.schema || ''}:${item.type}:${item.name}`, item);
        }
        setObjects(Array.from(dedup.values()));
        setCatalogError(null);
      } catch (err) {
        if (ctrl.signal.aborted || seq !== catalogSeqRef.current) return;
        setCatalogError(classifyError(err, localeRef.current));
        onAuthOrDriverError(err);
        onChildConnectionError(err);
      } finally {
        if (seq === catalogSeqRef.current) {
          setLoadingCatalog(false);
        }
      }
    },
    [
      offlineCachedMode,
      onAuthOrDriverError,
      onChildConnectionError,
      persistConnectionContext,
      siteId,
    ]
  );

  return {
    databases,
    setDatabases,
    schemas,
    activeDatabase,
    setActiveDatabase,
    activeSchema,
    setActiveSchema,
    objects,
    loadingCatalog,
    catalogError,
    getSavedConnectionContext,
    persistConnectionContext,
    resetCatalogState,
    abortCatalogRequest,
    loadObjectsForContext,
  };
}
