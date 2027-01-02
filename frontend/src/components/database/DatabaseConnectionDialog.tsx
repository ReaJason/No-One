import React, { useEffect, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowDown01Icon,
  ArrowRight01Icon,
  CheckmarkCircle02Icon,
  Delete02Icon,
  FlashIcon,
  Layers01Icon,
  Link01Icon,
  Plug01Icon,
  Radar01Icon,
  Tick02Icon,
  Wrench01Icon,
} from '@hugeicons/core-free-icons';

import { api, classifyError, formatErrorHint, type AppError } from '@/api';
import {
  DatabaseDiagnosticsContent,
  normalizeDiagnosticLists,
} from '@/components/database/DatabaseInspectorPane';
import {
  DATABASE_ENGINES,
  DEFAULT_DB_CONNECT_TIMEOUT_MS,
  DEFAULT_DB_QUERY_TIMEOUT_MS,
  engineMetaFromPreset,
  getEngineDriverJarPlaceholder,
  getEngineMeta,
  getEngineNodeCliPlaceholder,
  parseConnectionString,
  type DatabaseEngineMeta,
  type DiscoveredDbEndpoint,
} from '@/components/database/dbUtils';
import { ErrorDetailsDisclosure } from '@/components/ErrorDetailsDisclosure';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Sheet, SheetContent, SheetHeader, SheetTitle } from '@/components/ui/sheet';
import { Spinner } from '@/components/ui/spinner';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { pushToast } from '@/components/ui/toast';
import type { SiteTransfersController } from '@/hooks/useSiteTransfers';
import { useI18n } from '@/lib/i18n';
import type {
  DatabaseConnection,
  DatabaseConnectionInput,
  DatabaseDialectFamily,
  DatabaseEngine,
  DatabaseInspectionResult,
  DatabasePoolLocator,
  DatabaseSessionResult,
  JavaJARHandle,
  Site,
} from '@/types';

interface Props {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  site: Site;
  editing: DatabaseConnection | null;
  initialDraft?: Partial<DatabaseConnectionInput> | null;
  discoveredEndpoints: DiscoveredDbEndpoint[];
  driverInspection?: DatabaseInspectionResult | null;
  offlineCachedMode: boolean;
  transfers?: SiteTransfersController;
  onSaved: (conn: DatabaseConnection) => void;
  onDeleted?: (connId: string) => void;
  onOpenSiteInspector?: () => void;
}

export function resolveDefaultCharsetForRuntime(
  runtime: string,
  engine: DatabaseEngine,
  fallbackCharset: string
): string {
  if (
    runtime === 'java' &&
    (engine === 'mysql' || engine === 'mariadb' || engine === 'gaussdb_mysql')
  ) {
    return 'UTF-8';
  }
  return fallbackCharset;
}

export function buildEngineReadinessMap(
  inspection: DatabaseInspectionResult | null,
  presets: readonly DatabaseEngineMeta[],
  runtime: string
): Map<DatabaseEngine, boolean> {
  const map = new Map<DatabaseEngine, boolean>();
  if (!inspection) return map;
  const { backends, candidates } = normalizeDiagnosticLists(inspection);
  const loadedTokens = new Set<string>();
  const availableEngines = new Set<string>();

  for (const rawBe of inspection.backends ?? []) {
    if (rawBe.available !== false) {
      for (const eng of rawBe.engines ?? []) {
        if (eng) availableEngines.add(eng.toLowerCase());
      }
    }
  }
  for (const be of backends) {
    if (be.available) {
      loadedTokens.add(be.label.toLowerCase());
    }
  }
  for (const cand of candidates) {
    if (cand.loaded) {
      loadedTokens.add(cand.label.toLowerCase());
    }
  }

  for (const preset of presets) {
    if (preset.engine === 'generic') continue;
    if (availableEngines.has(preset.engine)) {
      map.set(preset.engine, true);
      continue;
    }
    const runtimeDrivers =
      runtime === 'java'
        ? preset.javaDrivers
        : runtime === 'dotnet'
          ? preset.dotnetProviders
          : runtime === 'php'
            ? preset.phpBackends
            : runtime === 'nodejs'
              ? preset.nodeBackends
              : runtime === 'asp'
                ? preset.aspProviders
                : [];
    const matched = (runtimeDrivers ?? []).some((drv) => {
      const lower = drv.toLowerCase();
      if (loadedTokens.has(lower)) return true;
      for (const tok of loadedTokens) {
        if (tok.includes(lower) || lower.includes(tok)) return true;
      }
      return false;
    });
    if (matched) {
      map.set(preset.engine, true);
    } else if (backends.length > 0 || candidates.length > 0) {
      map.set(preset.engine, false);
    }
  }
  return map;
}

const DRIVER_DIAGNOSTICS_ERROR_CODES: ReadonlySet<string> = new Set([
  'driver_missing',
  'driver_load_failed',
  'driver_jvm_incompatible',
  'driver_native_load_failed',
  'driver_native_already_loaded',
  'provider_missing',
  'cli_missing',
]);

export const DatabaseConnectionDialog: React.FC<Props> = ({
  open,
  onOpenChange,
  site,
  editing,
  initialDraft,
  discoveredEndpoints,
  driverInspection = null,
  offlineCachedMode,
  transfers,
  onSaved,
  onDeleted,
  onOpenSiteInspector,
}) => {
  const { t, locale } = useI18n();

  const [enginePresets, setEnginePresets] =
    useState<readonly DatabaseEngineMeta[]>(DATABASE_ENGINES);
  const enginePresetsRef = useRef<readonly DatabaseEngineMeta[]>(DATABASE_ENGINES);
  enginePresetsRef.current = enginePresets;
  const [pasteRaw, setPasteRaw] = useState('');
  const [name, setName] = useState('');
  const [engine, setEngine] = useState<DatabaseEngine>('mysql');
  const [dialectFamily, setDialectFamily] = useState<DatabaseDialectFamily | ''>('');
  const [host, setHost] = useState('127.0.0.1');
  const [port, setPort] = useState('3306');
  const [dbPath, setDbPath] = useState('');
  const [database, setDatabase] = useState('');
  const [schema, setSchema] = useState('');
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [charset, setCharset] = useState('utf8mb4');
  const [sslMode, setSslMode] = useState('');
  const [sslVerify, setSslVerify] = useState(false);
  const [caCertPath, setCaCertPath] = useState('');
  const [readOnly, setReadOnly] = useState(false);
  const [connectTimeoutMs, setConnectTimeoutMs] = useState(String(DEFAULT_DB_CONNECT_TIMEOUT_MS));
  const [queryTimeoutMs, setQueryTimeoutMs] = useState(String(DEFAULT_DB_QUERY_TIMEOUT_MS));
  const [urlOverride, setUrlOverride] = useState('');
  const [propertiesText, setPropertiesText] = useState('');
  const [notes, setNotes] = useState('');

  // Runtime advanced fields
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [javaDriverClass, setJavaDriverClass] = useState('');
  const [javaDriverLibs, setJavaDriverLibs] = useState('');
  const [javaBorrowFromPool, setJavaBorrowFromPool] = useState(false);
  const [poolSourceType, setPoolSourceType] = useState('');
  const [poolContextLabel, setPoolContextLabel] = useState('');
  const [poolBeanName, setPoolBeanName] = useState('');
  const [poolClass, setPoolClass] = useState('');
  const [poolJdbcUrl, setPoolJdbcUrl] = useState('');
  const [poolDriverClass, setPoolDriverClass] = useState('');
  const [poolIdentityHash, setPoolIdentityHash] = useState('');
  const [mountedJars, setMountedJars] = useState<JavaJARHandle[]>([]);
  const [oracleAddressMode, setOracleAddressMode] = useState<'service' | 'sid'>('service');
  const [oracleLoginMode, setOracleLoginMode] = useState<'normal' | 'sysdba' | 'sysoper'>('normal');
  const [phpOdbcDsn, setPhpOdbcDsn] = useState('');
  const [phpOdbcDriver, setPhpOdbcDriver] = useState('');
  const [phpBackendOrder, setPhpBackendOrder] = useState('');
  const [dotnetProvider, setDotnetProvider] = useState('');
  const [dotnetPaths, setDotnetPaths] = useState('');
  const [nodeBackend, setNodeBackend] = useState('');
  const [nodeCliPath, setNodeCliPath] = useState('');
  const [nodeCliArgs, setNodeCliArgs] = useState('');
  const [nodeAllowPubKey, setNodeAllowPubKey] = useState(false);
  const [nodeTlsVerify, setNodeTlsVerify] = useState<'auto' | 'true' | 'false'>('auto');
  const [aspProvider, setAspProvider] = useState('');
  const [aspConnStr, setAspConnStr] = useState('');
  const [aspCommandTimeoutSec, setAspCommandTimeoutSec] = useState('');

  const [saving, setSaving] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [deleteConfirmOpen, setDeleteConfirmOpen] = useState(false);
  const [testing, setTesting] = useState(false);
  const [persistedConn, setPersistedConn] = useState<DatabaseConnection | null>(null);
  const [testResult, setTestResult] = useState<DatabaseSessionResult | null>(null);
  const [testError, setTestError] = useState<AppError | null>(null);
  const [formError, setFormError] = useState('');
  const [diagnosticsOpen, setDiagnosticsOpen] = useState(false);
  const [dialogInspection, setDialogInspection] = useState<DatabaseInspectionResult | null>(null);
  const [dialogInspectingDrivers, setDialogInspectingDrivers] = useState(false);
  const diagInspectSeqRef = useRef(0);
  const userSelectedEngineRef = useRef(false);

  const formatPropsText = (props?: Record<string, string>) => {
    if (!props) return '';
    return Object.entries(props)
      .filter(([k]) => k.trim().length > 0)
      .map(([k, v]) => `${k}=${v}`)
      .join('\n');
  };

  const parsePropsText = (raw: string): Record<string, string> | undefined => {
    const out: Record<string, string> = {};
    for (const line of raw.split(/\r?\n/)) {
      const trimmed = line.trim();
      if (!trimmed || trimmed.startsWith('#')) continue;
      const eq = trimmed.indexOf('=');
      if (eq <= 0) continue;
      const key = trimmed.slice(0, eq).trim();
      const val = trimmed.slice(eq + 1).trim();
      if (key) out[key] = val;
    }
    return Object.keys(out).length > 0 ? out : undefined;
  };

  // Monotonic dialog-session counter invalidating stale async responses across open/close cycles
  const dialogSeqRef = useRef(0);
  const mountedRef = useRef(true);
  const siteIdRef = useRef(site.id);
  siteIdRef.current = site.id;
  const overrideFieldRef = useRef<'url_override' | 'connection_string_override'>('url_override');
  const tempCreatedConnRef = useRef<{ siteId: string; id: string } | null>(null);
  const mutatedExistingRef = useRef<{
    siteId: string;
    id: string;
    originalPayload: DatabaseConnectionInput;
  } | null>(null);

  const buildEditingSnapshot = (conn: DatabaseConnection): DatabaseConnectionInput => ({
    name: conn.name,
    engine: conn.engine,
    dialect_family: conn.dialect_family,
    host: conn.host,
    port: conn.port,
    path: conn.path,
    database: conn.database,
    schema: conn.schema,
    username: conn.username,
    password: conn.password,
    charset: conn.charset,
    ssl_mode: conn.ssl_mode,
    ssl_verify: conn.ssl_verify,
    ca_cert_path: conn.ca_cert_path,
    read_only: conn.read_only,
    connect_timeout_ms: conn.connect_timeout_ms,
    query_timeout_ms: conn.query_timeout_ms,
    url_override: conn.url_override,
    connection_string_override: conn.connection_string_override,
    properties: conn.properties,
    notes: conn.notes,
    oracle: conn.oracle,
    java: conn.java,
    php: conn.php,
    dotnet: conn.dotnet,
    nodejs: conn.nodejs,
    asp: conn.asp,
  });

  const rollbackUnsavedTestChanges = () => {
    const tempConn = tempCreatedConnRef.current;
    if (tempConn) {
      tempCreatedConnRef.current = null;
      void api.deleteDatabaseConnection(tempConn.siteId, tempConn.id).catch(() => {});
    }
    const mutatedExisting = mutatedExistingRef.current;
    if (mutatedExisting) {
      mutatedExistingRef.current = null;
      void api
        .updateDatabaseConnection(
          mutatedExisting.siteId,
          mutatedExisting.id,
          mutatedExisting.originalPayload
        )
        .catch(() => {});
    }
  };

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      rollbackUnsavedTestChanges();
    };
  }, []);

  useEffect(() => {
    if (!open || !site.id) return;
    const ctrl = new AbortController();
    api
      .listSiteDatabaseEngines(site.id, ctrl.signal)
      .then((res) => {
        if (!mountedRef.current || ctrl.signal.aborted) return;
        if (Array.isArray(res.engines) && res.engines.length > 0) {
          setEnginePresets(res.engines.map(engineMetaFromPreset));
        }
      })
      .catch(() => {
        // Fallback silently to bundled DATABASE_ENGINES metadata when offline or in unit tests
      });
    return () => ctrl.abort();
  }, [open, site.id]);

  useEffect(() => {
    if (!open || site.runtime !== 'java' || offlineCachedMode || !site.id) {
      setMountedJars([]);
      return;
    }
    const ctrl = new AbortController();
    api
      .inspectJavaJAR(site.id, { action: 'list_jars' }, ctrl.signal)
      .then((env) => {
        if (!mountedRef.current || ctrl.signal.aborted) return;
        if (env.status === 'ok' && Array.isArray(env.data?.jars)) {
          setMountedJars(env.data.jars as JavaJARHandle[]);
        } else {
          setMountedJars([]);
        }
      })
      .catch(() => {
        if (!mountedRef.current || ctrl.signal.aborted) return;
        setMountedJars([]);
      });
    return () => ctrl.abort();
  }, [offlineCachedMode, open, site.id, site.runtime]);

  useEffect(() => {
    dialogSeqRef.current++;
    diagInspectSeqRef.current++;
    userSelectedEngineRef.current = false;
    setDeleteConfirmOpen(false);
    setDiagnosticsOpen(false);
    setDialogInspection(driverInspection ?? null);
    setDialogInspectingDrivers(false);
    if (!open) {
      rollbackUnsavedTestChanges();
      setPersistedConn(null);
      setSaving(false);
      setDeleting(false);
      setTesting(false);
      return;
    }
    tempCreatedConnRef.current = null;
    mutatedExistingRef.current = null;
    setPersistedConn(editing ?? null);
    setSaving(false);
    setDeleting(false);
    setTesting(false);
    setPasteRaw('');
    setTestResult(null);
    setTestError(null);
    setFormError('');
    const src = editing ?? initialDraft ?? null;
    const eng: DatabaseEngine = src?.engine ?? 'mysql';
    const meta = getEngineMeta(eng, enginePresetsRef.current);
    const hasAdvancedValues = Boolean(
      src?.dialect_family ||
      src?.ssl_verify ||
      src?.ca_cert_path ||
      src?.url_override ||
      src?.connection_string_override ||
      (src?.properties && Object.keys(src.properties).length > 0) ||
      src?.oracle?.address_mode ||
      src?.oracle?.login_mode ||
      src?.java?.driver_class ||
      (src?.java?.driver_libs && src?.java?.driver_libs.length > 0) ||
      src?.java?.borrow_from_pool ||
      src?.java?.pool_locator ||
      src?.java?.oracle_address_mode ||
      src?.java?.oracle_login_mode ||
      src?.php?.odbc_dsn ||
      src?.php?.odbc_driver ||
      (src?.php?.backend_order && src.php.backend_order.length > 0) ||
      src?.dotnet?.provider ||
      (src?.dotnet?.provider_paths && src.dotnet.provider_paths.length > 0) ||
      src?.nodejs?.backend ||
      src?.nodejs?.cli_path ||
      (src?.nodejs?.cli_args && src.nodejs.cli_args.length > 0) ||
      src?.nodejs?.allow_public_key_retrieval ||
      src?.nodejs?.tls_verify !== undefined ||
      src?.asp?.provider ||
      src?.asp?.connection_string_override ||
      src?.asp?.command_timeout_sec
    );
    setAdvancedOpen(hasAdvancedValues);

    overrideFieldRef.current =
      src?.connection_string_override && !src?.url_override
        ? 'connection_string_override'
        : 'url_override';

    setName(src?.name ?? '');
    setEngine(eng);
    setDialectFamily(src?.dialect_family ?? '');
    setHost(src?.host ?? meta.defaultHost ?? '127.0.0.1');
    setPort(
      src?.port !== undefined
        ? String(src.port)
        : meta.defaultPort > 0
          ? String(meta.defaultPort)
          : ''
    );
    setDbPath(src?.path ?? '');
    setDatabase(src?.database ?? meta.defaultDatabase ?? '');
    setSchema(src?.schema ?? '');
    setUsername(src?.username ?? '');
    setPassword(src?.password ?? '');
    setCharset(
      src?.charset ?? resolveDefaultCharsetForRuntime(site.runtime, eng, meta.defaultCharset)
    );
    setSslMode(src?.ssl_mode ?? meta.sslModes[0] ?? '');
    setSslVerify(Boolean(src?.ssl_verify));
    setCaCertPath(src?.ca_cert_path ?? '');
    setReadOnly(Boolean(src?.read_only));
    setConnectTimeoutMs(String(src?.connect_timeout_ms ?? meta.defaultConnectTimeoutMs));
    setQueryTimeoutMs(String(src?.query_timeout_ms ?? meta.defaultQueryTimeoutMs));
    setUrlOverride(src?.url_override ?? src?.connection_string_override ?? '');
    setPropertiesText(formatPropsText(src?.properties));
    setNotes(src?.notes ?? '');

    setJavaDriverClass(src?.java?.driver_class ?? '');
    setJavaDriverLibs((src?.java?.driver_libs ?? []).join('\n'));
    setJavaBorrowFromPool(Boolean(src?.java?.borrow_from_pool));
    setPoolSourceType(src?.java?.pool_locator?.source_type ?? '');
    setPoolContextLabel(src?.java?.pool_locator?.context_label ?? '');
    setPoolBeanName(src?.java?.pool_locator?.bean_name ?? '');
    setPoolClass(src?.java?.pool_locator?.pool_class ?? '');
    setPoolJdbcUrl(src?.java?.pool_locator?.jdbc_url ?? '');
    setPoolDriverClass(src?.java?.pool_locator?.driver_class ?? '');
    setPoolIdentityHash(src?.java?.pool_locator?.identity_hash ?? '');
    setOracleAddressMode(src?.oracle?.address_mode ?? src?.java?.oracle_address_mode ?? 'service');
    setOracleLoginMode(src?.oracle?.login_mode ?? src?.java?.oracle_login_mode ?? 'normal');
    setPhpOdbcDsn(src?.php?.odbc_dsn ?? '');
    setPhpOdbcDriver(src?.php?.odbc_driver ?? '');
    setPhpBackendOrder((src?.php?.backend_order ?? []).join(', '));
    setDotnetProvider(src?.dotnet?.provider ?? '');
    setDotnetPaths((src?.dotnet?.provider_paths ?? []).join('\n'));
    setNodeBackend(src?.nodejs?.backend ?? '');
    setNodeCliPath(src?.nodejs?.cli_path ?? '');
    setNodeCliArgs((src?.nodejs?.cli_args ?? []).join(' '));
    setNodeAllowPubKey(Boolean(src?.nodejs?.allow_public_key_retrieval));
    setNodeTlsVerify(
      src?.nodejs?.tls_verify === true
        ? 'true'
        : src?.nodejs?.tls_verify === false
          ? 'false'
          : 'auto'
    );
    setAspProvider(src?.asp?.provider ?? '');
    setAspConnStr(src?.asp?.connection_string_override ?? '');
    setAspCommandTimeoutSec(
      src?.asp?.command_timeout_sec ? String(src.asp.command_timeout_sec) : ''
    );

    const seqRef = dialogSeqRef;
    return () => {
      seqRef.current += 1;
    };
  }, [driverInspection, editing, initialDraft, open, site.runtime]);

  // Silently fetch driver readiness for new connections when no cached inspection exists yet.
  useEffect(() => {
    if (!open || editing || offlineCachedMode || !site.id || dialogInspection) return;
    const dSeq = dialogSeqRef.current;
    void api
      .inspectDatabaseDrivers(site.id, {})
      .then((res) => {
        if (!mountedRef.current || dSeq !== dialogSeqRef.current) return;
        setDialogInspection(res.inspection);
      })
      .catch(() => {
        // best-effort readiness hint
      });
  }, [dialogInspection, editing, offlineCachedMode, open, site.id]);

  const effectiveInspection = dialogInspection ?? driverInspection;
  const engineReadiness = buildEngineReadinessMap(effectiveInspection, enginePresets, site.runtime);

  // For brand-new connections without an explicit draft engine, prefer the first ready engine.
  useEffect(() => {
    if (!open || editing || initialDraft?.engine || userSelectedEngineRef.current) return;
    if (engineReadiness.size === 0) return;
    if (engineReadiness.get(engine) === true) return;
    const readyPreset = enginePresets.find((p) => engineReadiness.get(p.engine) === true);
    if (!readyPreset || readyPreset.engine === engine) return;
    setEngine(readyPreset.engine);
    setPort(readyPreset.defaultPort > 0 ? String(readyPreset.defaultPort) : '');
    setSslMode(readyPreset.sslModes[0] ?? '');
    setCharset(
      resolveDefaultCharsetForRuntime(site.runtime, readyPreset.engine, readyPreset.defaultCharset)
    );
    setDatabase(readyPreset.defaultDatabase ?? '');
  }, [editing, engine, enginePresets, engineReadiness, initialDraft?.engine, open, site.runtime]);

  const engineMeta = getEngineMeta(engine, enginePresets);
  const isSqlite = engine === 'sqlite';
  const defaultJavaDriverPlaceholder = engineMeta.javaDrivers?.[0] || 'com.example.jdbc.Driver';
  const defaultJavaJarPlaceholder = getEngineDriverJarPlaceholder(engine);
  const defaultPhpBackendsPlaceholder = engineMeta.phpBackends?.length
    ? engineMeta.phpBackends.join(', ')
    : t('db.conn_php_backend_order_placeholder');
  const defaultDotnetProviderPlaceholder = engineMeta.dotnetProviders?.[0] || 'System.Data.Odbc';
  const defaultDotnetPathsPlaceholder = engineMeta.dotnetProviders?.[0]
    ? `/opt/drivers/${engineMeta.dotnetProviders[0]}.dll`
    : '/opt/drivers/DbProvider.dll';
  const defaultNodeBackend =
    engineMeta.runtimeSupport?.default_backend || engineMeta.nodeBackends?.[0] || '';
  const defaultNodeCliPlaceholder = getEngineNodeCliPlaceholder(engine);
  const defaultAspProviderPlaceholder = engineMeta.aspProviders?.[0] || 'MSOLEDBSQL';

  const handleEngineChange = (nextEngine: DatabaseEngine) => {
    userSelectedEngineRef.current = true;
    const engineChanged = nextEngine !== engine;
    const prevMeta = getEngineMeta(engine, enginePresets);
    const meta = getEngineMeta(nextEngine, enginePresets);
    setEngine(nextEngine);
    if (engineChanged) {
      setPort(meta.defaultPort > 0 ? String(meta.defaultPort) : '');
      setSslMode(meta.sslModes[0] ?? '');
      setCharset(resolveDefaultCharsetForRuntime(site.runtime, nextEngine, meta.defaultCharset));
      if (!database || (prevMeta.defaultDatabase && database === prevMeta.defaultDatabase)) {
        setDatabase(meta.defaultDatabase ?? '');
      }
      if (nextEngine !== 'generic') {
        setDialectFamily('');
      }
      setUrlOverride('');
      setPropertiesText('');
      setJavaDriverClass('');
      setJavaDriverLibs('');
    }
  };

  const handleParseConnectionString = () => {
    const parsed = parseConnectionString(pasteRaw);
    if (!parsed) {
      setFormError(t('db.conn_parse_failed'));
      return;
    }
    setFormError('');
    const targetEng = parsed.engine ?? engine;
    const meta = getEngineMeta(targetEng, enginePresets);
    if (parsed.engine) {
      userSelectedEngineRef.current = true;
      setEngine(parsed.engine);
    }
    if (parsed.dialect_family !== undefined) setDialectFamily(parsed.dialect_family);
    if (parsed.host !== undefined) setHost(parsed.host);
    if (parsed.port !== undefined) setPort(String(parsed.port));
    if (parsed.path !== undefined) setDbPath(parsed.path);
    if (parsed.database !== undefined) setDatabase(parsed.database);
    if (parsed.schema !== undefined) setSchema(parsed.schema);
    if (parsed.username !== undefined) setUsername(parsed.username);
    if (parsed.password !== undefined) setPassword(parsed.password);
    if (parsed.charset !== undefined) setCharset(parsed.charset);
    else if (parsed.engine) {
      setCharset(resolveDefaultCharsetForRuntime(site.runtime, parsed.engine, meta.defaultCharset));
    }
    if (parsed.ssl_mode !== undefined) setSslMode(parsed.ssl_mode);
    else if (parsed.engine) setSslMode(meta.sslModes[0] ?? '');
    if (parsed.ssl_verify !== undefined) setSslVerify(parsed.ssl_verify);
    if (parsed.ca_cert_path !== undefined) setCaCertPath(parsed.ca_cert_path);
    if (parsed.url_override !== undefined) {
      overrideFieldRef.current = 'url_override';
      setUrlOverride(parsed.url_override);
    } else if (parsed.connection_string_override !== undefined) {
      overrideFieldRef.current = 'connection_string_override';
      setUrlOverride(parsed.connection_string_override);
    } else {
      overrideFieldRef.current = 'url_override';
      setUrlOverride('');
    }
    setJavaDriverClass(parsed.java?.driver_class ?? '');
    setJavaDriverLibs((parsed.java?.driver_libs ?? []).join('\n'));
    const nextOraAddr = parsed.oracle?.address_mode ?? parsed.java?.oracle_address_mode;
    const nextOraLogin = parsed.oracle?.login_mode ?? parsed.java?.oracle_login_mode;
    if (nextOraAddr) setOracleAddressMode(nextOraAddr);
    if (nextOraLogin) setOracleLoginMode(nextOraLogin);
    setPropertiesText(formatPropsText(parsed.properties));
    if (
      parsed.url_override ||
      parsed.connection_string_override ||
      parsed.ssl_verify ||
      parsed.ca_cert_path ||
      parsed.properties ||
      parsed.java?.driver_class ||
      parsed.java?.driver_libs?.length
    ) {
      setAdvancedOpen(true);
    }
    if (!name.trim()) {
      const labelHost = parsed.database || parsed.path || parsed.host || parsed.engine || 'db';
      setName(`${parsed.engine || engine}-${labelHost}`);
    }
    pushToast(t('db.conn_parse_ok'), 'success');
  };

  const handleApplyDiscovered = (ep: DiscoveredDbEndpoint) => {
    userSelectedEngineRef.current = true;
    const meta = getEngineMeta(ep.engine, enginePresets);
    setEngine(ep.engine);
    setHost(ep.host);
    setPort(String(ep.port));
    setCharset(resolveDefaultCharsetForRuntime(site.runtime, ep.engine, meta.defaultCharset));
    setSslMode(meta.sslModes[0] ?? '');
    if (meta.defaultDatabase && !database) {
      setDatabase(meta.defaultDatabase);
    }
    if (!name.trim()) {
      setName(`${ep.engine}-${ep.port}`);
    }
  };

  const buildInputPayload = (): DatabaseConnectionInput => {
    const base = editing ?? initialDraft ?? null;
    const libs = javaDriverLibs
      .split(/\r?\n/)
      .map((s) => s.trim())
      .filter(Boolean);
    const dnPaths = dotnetPaths
      .split(/\r?\n/)
      .map((s) => s.trim())
      .filter(Boolean);
    const phpBackends = phpBackendOrder
      .split(/[,\r\n]+/)
      .map((s) => s.trim())
      .filter(Boolean);
    const nodeArgs = nodeCliArgs
      .split(/\s+/)
      .map((s) => s.trim())
      .filter(Boolean);

    const trimmedOverride = urlOverride.trim();
    const overrideField = overrideFieldRef.current;
    const nextUrlOverride =
      overrideField === 'url_override' ? trimmedOverride || undefined : base?.url_override;
    const nextConnStrOverride =
      overrideField === 'connection_string_override'
        ? trimmedOverride || undefined
        : base?.connection_string_override;

    const parsedProps = parsePropsText(propertiesText);

    const nextOracle =
      engine === 'oracle'
        ? {
            address_mode: oracleAddressMode,
            login_mode: oracleLoginMode,
          }
        : undefined;

    const nextPoolLocator: DatabasePoolLocator = {
      source_type: poolSourceType.trim() || undefined,
      context_label: poolContextLabel.trim() || undefined,
      bean_name: poolBeanName.trim() || undefined,
      pool_class: poolClass.trim() || undefined,
      jdbc_url: poolJdbcUrl.trim() || undefined,
      driver_class: poolDriverClass.trim() || undefined,
      identity_hash: poolIdentityHash.trim() || undefined,
    };
    const hasPoolLocator = Object.values(nextPoolLocator).some((v) => v !== undefined);

    const {
      oracle_address_mode: _legacyOracleAddressMode,
      oracle_login_mode: _legacyOracleLoginMode,
      ...baseJava
    } = base?.java ?? {};

    const nextJava =
      site.runtime === 'java' ||
      javaBorrowFromPool ||
      hasPoolLocator ||
      Boolean(javaDriverClass.trim()) ||
      libs.length > 0 ||
      Boolean(base?.java?.driver_class) ||
      Boolean(base?.java?.driver_libs?.length)
        ? {
            ...baseJava,
            driver_class: javaDriverClass.trim() || undefined,
            driver_libs: libs.length > 0 ? libs : undefined,
            borrow_from_pool: javaBorrowFromPool || undefined,
            pool_locator: hasPoolLocator ? nextPoolLocator : undefined,
          }
        : undefined;

    const nextPhp =
      site.runtime === 'php' ||
      phpBackends.length > 0 ||
      Boolean(phpOdbcDsn.trim()) ||
      Boolean(phpOdbcDriver.trim())
        ? {
            ...base?.php,
            backend_order: phpBackends.length > 0 ? phpBackends : undefined,
            odbc_dsn: phpOdbcDsn.trim() || undefined,
            odbc_driver: phpOdbcDriver.trim() || undefined,
          }
        : undefined;

    const nextDotnet =
      site.runtime === 'dotnet' || Boolean(dotnetProvider.trim()) || dnPaths.length > 0
        ? {
            ...base?.dotnet,
            provider: dotnetProvider.trim() || undefined,
            provider_paths: dnPaths.length > 0 ? dnPaths : undefined,
          }
        : undefined;

    const nextNodejs =
      site.runtime === 'nodejs' ||
      Boolean(nodeBackend.trim()) ||
      Boolean(nodeCliPath.trim()) ||
      nodeArgs.length > 0 ||
      nodeAllowPubKey ||
      nodeTlsVerify !== 'auto'
        ? {
            ...base?.nodejs,
            backend: nodeBackend.trim() || undefined,
            cli_path: nodeCliPath.trim() || undefined,
            cli_args: nodeArgs.length > 0 ? nodeArgs : undefined,
            allow_public_key_retrieval: nodeAllowPubKey || undefined,
            tls_verify:
              nodeTlsVerify === 'true' ? true : nodeTlsVerify === 'false' ? false : undefined,
          }
        : undefined;

    const aspTimeoutNum = aspCommandTimeoutSec.trim()
      ? Number(aspCommandTimeoutSec.trim())
      : undefined;
    const nextAsp =
      site.runtime === 'asp' ||
      Boolean(aspProvider.trim()) ||
      Boolean(aspConnStr.trim()) ||
      (aspTimeoutNum !== undefined && aspTimeoutNum > 0)
        ? {
            ...base?.asp,
            provider: aspProvider.trim() || undefined,
            connection_string_override: aspConnStr.trim() || undefined,
            command_timeout_sec:
              aspTimeoutNum !== undefined && Number.isFinite(aspTimeoutNum) && aspTimeoutNum > 0
                ? Math.floor(aspTimeoutNum)
                : undefined,
          }
        : undefined;

    const cleanObj = <T extends Record<string, unknown>>(obj: T | undefined): T | undefined => {
      if (!obj) return undefined;
      return Object.values(obj).some((v) => v !== undefined) ? obj : undefined;
    };

    return {
      name: name.trim(),
      engine,
      dialect_family: engine === 'generic' && dialectFamily ? dialectFamily : undefined,
      host: isSqlite ? undefined : host.trim(),
      port: isSqlite ? undefined : port.trim() ? Number(port.trim()) : undefined,
      path: isSqlite ? dbPath.trim() : undefined,
      database: isSqlite ? dbPath.trim() : database.trim() || undefined,
      schema: schema.trim() || undefined,
      username: username.trim() || undefined,
      password: password || undefined,
      charset: charset.trim() || undefined,
      ssl_mode: sslMode || undefined,
      ssl_verify: sslVerify || undefined,
      ca_cert_path: caCertPath.trim() || undefined,
      read_only: readOnly,
      connect_timeout_ms: Number(connectTimeoutMs) || DEFAULT_DB_CONNECT_TIMEOUT_MS,
      query_timeout_ms: Number(queryTimeoutMs) || DEFAULT_DB_QUERY_TIMEOUT_MS,
      url_override: nextUrlOverride,
      connection_string_override: nextConnStrOverride,
      properties: parsedProps,
      notes: notes.trim() || undefined,
      oracle: cleanObj(nextOracle),
      java: cleanObj(nextJava),
      php: cleanObj(nextPhp),
      dotnet: cleanObj(nextDotnet),
      nodejs: cleanObj(nextNodejs),
      asp: cleanObj(nextAsp),
    };
  };

  const activeTargetConn = editing ?? persistedConn;
  const busy = saving || testing || deleting;

  const handleDialogOpenChange = (nextOpen: boolean) => {
    if (!nextOpen && (saving || deleting)) return;
    if (!nextOpen) {
      rollbackUnsavedTestChanges();
      setPersistedConn(null);
    }
    onOpenChange(nextOpen);
  };

  const persistConnection = async (
    seq: number,
    mode: 'save' | 'test'
  ): Promise<DatabaseConnection> => {
    const payload = buildInputPayload();
    if (!payload.name) {
      throw new Error(t('db.conn_name_required'));
    }
    if (javaBorrowFromPool) {
      const loc = payload.java?.pool_locator;
      const hasIdentifier = Boolean(
        loc?.bean_name ||
        loc?.jdbc_url ||
        loc?.identity_hash ||
        loc?.context_label ||
        payload.url_override
      );
      if (!hasIdentifier) {
        throw new Error(t('db.conn_pool_locator_required'));
      }
    } else if (
      isSqlite &&
      !payload.path &&
      !payload.url_override &&
      !payload.connection_string_override
    ) {
      throw new Error(t('db.conn_sqlite_path_required'));
    }
    if (!isSqlite && port.trim()) {
      const parsedPort = Number(port.trim());
      if (!Number.isInteger(parsedPort) || parsedPort < 1 || parsedPort > 65535) {
        throw new Error(t('db.conn_invalid_port'));
      }
    }
    const validateTimeoutField = (raw: string) => {
      const trimmed = raw.trim();
      if (!trimmed) return;
      const num = Number(trimmed);
      if (!Number.isInteger(num) || num <= 0) {
        throw new Error(t('db.conn_invalid_timeout'));
      }
    };
    validateTimeoutField(connectTimeoutMs);
    validateTimeoutField(queryTimeoutMs);

    const targetSiteId = site.id;
    if (activeTargetConn) {
      if (mode === 'test' && editing && !mutatedExistingRef.current) {
        mutatedExistingRef.current = {
          siteId: targetSiteId,
          id: editing.id,
          originalPayload: buildEditingSnapshot(editing),
        };
      }
      const res = await api.updateDatabaseConnection(targetSiteId, activeTargetConn.id, payload);
      if (seq !== dialogSeqRef.current) {
        if (mode === 'test' && mutatedExistingRef.current) {
          rollbackUnsavedTestChanges();
        }
        return res.connection;
      }
      setPersistedConn(res.connection);
      return res.connection;
    }
    const res = await api.createDatabaseConnection(targetSiteId, payload);
    if (seq !== dialogSeqRef.current) {
      if (mode === 'test') {
        void api.deleteDatabaseConnection(targetSiteId, res.connection.id).catch(() => {});
      }
      return res.connection;
    }
    if (mode === 'test') {
      tempCreatedConnRef.current = { siteId: targetSiteId, id: res.connection.id };
    }
    setPersistedConn(res.connection);
    return res.connection;
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (busy) return;
    const seq = dialogSeqRef.current;
    const targetSiteId = site.id;
    setFormError('');
    setSaving(true);
    try {
      const wasExisting = Boolean(editing);
      const saved = await persistConnection(seq, 'save');
      tempCreatedConnRef.current = null;
      mutatedExistingRef.current = null;
      if (mountedRef.current && siteIdRef.current === targetSiteId) {
        onSaved(saved);
      }
      if (seq !== dialogSeqRef.current) return;
      pushToast(
        wasExisting
          ? t('db.toast_conn_updated', { name: saved.name })
          : t('db.toast_conn_created', { name: saved.name }),
        'success'
      );
      onOpenChange(false);
    } catch (err) {
      if (seq !== dialogSeqRef.current) return;
      setFormError(formatErrorHint(err));
    } finally {
      if (seq === dialogSeqRef.current) {
        setSaving(false);
      }
    }
  };

  const handleTest = async () => {
    if (offlineCachedMode || busy) return;
    const seq = dialogSeqRef.current;
    setFormError('');
    setTestResult(null);
    setTestError(null);
    setTesting(true);
    try {
      const tested = await persistConnection(seq, 'test');
      if (seq !== dialogSeqRef.current) return;
      const res = await api.testDatabaseConnection(site.id, tested.id);
      if (seq !== dialogSeqRef.current) return;
      setTestResult(res.result);
    } catch (err) {
      if (seq !== dialogSeqRef.current) return;
      setTestError(classifyError(err, locale));
    } finally {
      if (seq === dialogSeqRef.current) {
        setTesting(false);
      }
    }
  };

  const handleDelete = async () => {
    const target = editing ?? persistedConn;
    if (!target || busy) return;
    const seq = dialogSeqRef.current;
    const targetSiteId = site.id;
    setDeleting(true);
    try {
      await api.deleteDatabaseConnection(site.id, target.id);
      tempCreatedConnRef.current = null;
      mutatedExistingRef.current = null;
      if (mountedRef.current && siteIdRef.current === targetSiteId) {
        onDeleted?.(target.id);
      }
      if (seq !== dialogSeqRef.current) return;
      setDeleteConfirmOpen(false);
      pushToast(t('db.toast_conn_deleted', { name: target.name }), 'info');
      onOpenChange(false);
    } catch (err) {
      if (seq !== dialogSeqRef.current) return;
      setFormError(formatErrorHint(err));
    } finally {
      if (seq === dialogSeqRef.current) {
        setDeleting(false);
      }
    }
  };

  const inspectDialogDrivers = async (overrideLibs?: string[]) => {
    if (offlineCachedMode) return;
    const seq = ++diagInspectSeqRef.current;
    const dSeq = dialogSeqRef.current;
    const libs =
      overrideLibs ??
      javaDriverLibs
        .split(/\r?\n/)
        .map((s) => s.trim())
        .filter(Boolean);
    setDialogInspectingDrivers(true);
    try {
      const res = await api.inspectDatabaseDrivers(site.id, {
        engine,
        connection_id: activeTargetConn?.id,
        libs: libs.length > 0 ? libs : undefined,
      });
      if (
        !mountedRef.current ||
        seq !== diagInspectSeqRef.current ||
        dSeq !== dialogSeqRef.current
      ) {
        return;
      }
      setDialogInspection(res.inspection);
    } catch (err) {
      if (
        !mountedRef.current ||
        seq !== diagInspectSeqRef.current ||
        dSeq !== dialogSeqRef.current
      ) {
        return;
      }
      pushToast(formatErrorHint(err), 'error');
    } finally {
      if (mountedRef.current && seq === diagInspectSeqRef.current) {
        setDialogInspectingDrivers(false);
      }
    }
  };

  const handleDialogJarUploaded = async (remotePath: string) => {
    const existingLines = javaDriverLibs
      .split(/\r?\n/)
      .map((line) => line.trim())
      .filter(Boolean);
    const nextLibs = existingLines.includes(remotePath)
      ? existingLines
      : [...existingLines, remotePath];
    setJavaDriverLibs(nextLibs.join('\n'));
    setAdvancedOpen(true);
    pushToast(t('db.driver_jar_autofilled'), 'success');
    await inspectDialogDrivers(nextLibs);
  };

  const sqlitePathRequired =
    !urlOverride.trim() &&
    !(editing?.connection_string_override || initialDraft?.connection_string_override);
  const sqliteMissingPath = isSqlite && !javaBorrowFromPool && sqlitePathRequired && !dbPath.trim();
  const nodeBackendOptions = isSqlite
    ? (['sqlite_cli', 'cli'] as const)
    : engineMeta.family === 'mysql'
      ? (['mysql_wire', 'cli'] as const)
      : engineMeta.family === 'postgresql'
        ? (['pg_wire', 'cli'] as const)
        : (['mysql_wire', 'pg_wire', 'sqlite_cli', 'cli'] as const);
  const showNodeTlsVerify = !isSqlite;
  const showNodeAllowPubKey = engineMeta.family === 'mysql' || engine === 'generic';

  return (
    <>
      <Dialog open={open} onOpenChange={handleDialogOpenChange}>
        <DialogContent
          scrollable={false}
          className="flex max-h-[88vh] flex-col sm:max-w-2xl"
          data-testid="db-connection-dialog"
        >
          <DialogHeader>
            <div className="flex flex-wrap items-center justify-between gap-2 pr-6">
              <DialogTitle>
                {editing ? t('db.conn_dialog_edit_title') : t('db.conn_dialog_new_title')}
              </DialogTitle>
              {onOpenSiteInspector && !editing && (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  disabled={offlineCachedMode || busy}
                  data-testid="db-conn-auto-discover-btn"
                  onClick={() => {
                    handleDialogOpenChange(false);
                    onOpenSiteInspector();
                  }}
                >
                  <HugeiconsIcon icon={Radar01Icon} strokeWidth={2} data-icon="inline-start" />
                  {t('db.conn_auto_discover')}
                </Button>
              )}
            </div>
          </DialogHeader>

          <form
            onSubmit={handleSubmit}
            className="flex min-h-0 flex-1 flex-col gap-4 overflow-hidden"
          >
            <ScrollArea
              className="min-h-0 flex-1"
              viewportClassName="flex flex-col gap-4 pr-4 pb-4"
            >
              {/* One-click connection string paste parser */}
              <div
                className="flex flex-col gap-2 rounded-lg border border-border bg-muted/20 p-3"
                data-testid="db-conn-paste-box"
              >
                <div className="flex items-center gap-2 text-xs font-medium text-foreground">
                  <HugeiconsIcon
                    icon={Link01Icon}
                    strokeWidth={2}
                    className="size-4 text-primary"
                  />
                  <span>{t('db.conn_paste_title')}</span>
                </div>
                <div className="flex items-center gap-2">
                  <Input
                    size="sm"
                    type="text"
                    autoComplete="off"
                    value={pasteRaw}
                    onChange={(e) => setPasteRaw(e.target.value)}
                    aria-label={t('db.conn_paste_title')}
                    placeholder={t('db.conn_paste_placeholder')}
                    className="min-w-0 flex-1 font-mono text-xs"
                    data-testid="db-conn-paste-input"
                  />
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={!pasteRaw.trim()}
                    data-testid="db-conn-parse-btn"
                    onClick={handleParseConnectionString}
                  >
                    {t('db.conn_parse_btn')}
                  </Button>
                </div>

                {discoveredEndpoints.length > 0 && (
                  <div
                    className="flex flex-wrap items-center gap-1 pt-1"
                    data-testid="db-discovered-endpoints"
                  >
                    <span className="inline-flex items-center gap-1 text-2xs text-muted-foreground">
                      <HugeiconsIcon
                        icon={FlashIcon}
                        strokeWidth={2}
                        className="size-3 text-status-warn"
                      />
                      {t('db.discovered_endpoints_label')}
                    </span>
                    {discoveredEndpoints.map((ep) => (
                      <button
                        key={ep.id}
                        type="button"
                        data-testid={`db-discovered-pill-${ep.port}`}
                        onClick={() => handleApplyDiscovered(ep)}
                        className="inline-flex items-center gap-1 rounded-md border border-border bg-background px-2 py-1 font-mono text-3xs text-foreground transition-colors hover:border-primary hover:text-primary"
                      >
                        <span>{getEngineMeta(ep.engine).shortLabel}</span>
                        <span>
                          {ep.host}:{ep.port}
                        </span>
                        {ep.processName && (
                          <span className="text-muted-foreground">({ep.processName})</span>
                        )}
                      </button>
                    ))}
                  </div>
                )}
              </div>

              {formError && (
                <div
                  className="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive"
                  data-testid="db-conn-form-error"
                >
                  {formError}
                </div>
              )}

              <FieldGroup>
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <Field>
                    <FieldLabel htmlFor="db-conn-name">{t('db.conn_name')}</FieldLabel>
                    <Input
                      id="db-conn-name"
                      size="sm"
                      type="text"
                      autoComplete="off"
                      value={name}
                      onChange={(e) => setName(e.target.value)}
                      placeholder={t('db.conn_name_placeholder')}
                      data-testid="db-conn-name-input"
                      required
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="db-conn-engine">{t('db.conn_engine')}</FieldLabel>
                    <NativeSelect
                      id="db-conn-engine"
                      size="sm"
                      value={engine}
                      onChange={(e) => handleEngineChange(e.target.value as DatabaseEngine)}
                      data-testid="db-conn-engine-select"
                    >
                      {enginePresets.map((item) => {
                        const ready = engineReadiness.get(item.engine);
                        const suffix =
                          ready === true
                            ? ` · ${t('db.driver_ready_tag')}`
                            : ready === false
                              ? ` · ${t('db.driver_missing_tag')}`
                              : '';
                        return (
                          <NativeSelectOption key={item.engine} value={item.engine}>
                            {item.label}
                            {suffix}
                          </NativeSelectOption>
                        );
                      })}
                    </NativeSelect>
                  </Field>
                </div>

                {(site.runtime === 'java' || javaBorrowFromPool) && (
                  <div className="flex flex-col gap-2 rounded-lg border border-border bg-muted/20 p-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="text-xs font-medium text-foreground">
                        {t('db.conn_auth_mode_label')}
                      </span>
                      <SegmentedControl
                        size="sm"
                        value={javaBorrowFromPool ? 'borrow' : 'direct'}
                        onValueChange={(next) => setJavaBorrowFromPool(next === 'borrow')}
                        data-testid="db-conn-java-auth-mode"
                      >
                        <SegmentedControlItem value="direct">
                          {t('db.conn_auth_mode_direct')}
                        </SegmentedControlItem>
                        <SegmentedControlItem value="borrow">
                          {t('db.conn_auth_mode_borrow')}
                        </SegmentedControlItem>
                      </SegmentedControl>
                    </div>
                    {javaBorrowFromPool && (
                      <div className="flex flex-col gap-2">
                        <p className="text-2xs text-muted-foreground">
                          {t('db.conn_auth_borrow_desc')}
                        </p>
                        <div className="text-xs font-semibold text-foreground">
                          {t('db.conn_pool_locator_title')}
                        </div>
                        <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                          <Field>
                            <FieldLabel htmlFor="db-conn-pool-bean">
                              {t('db.conn_pool_bean_name')}
                            </FieldLabel>
                            <Input
                              id="db-conn-pool-bean"
                              size="sm"
                              className="font-mono"
                              value={poolBeanName}
                              onChange={(e) => setPoolBeanName(e.target.value)}
                              data-testid="db-conn-pool-bean-input"
                            />
                          </Field>
                          <Field>
                            <FieldLabel htmlFor="db-conn-pool-class">
                              {t('db.conn_pool_class')}
                            </FieldLabel>
                            <Input
                              id="db-conn-pool-class"
                              size="sm"
                              className="font-mono"
                              value={poolClass}
                              onChange={(e) => setPoolClass(e.target.value)}
                              data-testid="db-conn-pool-class-input"
                            />
                          </Field>
                          <Field className="sm:col-span-2">
                            <FieldLabel htmlFor="db-conn-pool-url">
                              {t('db.conn_pool_jdbc_url')}
                            </FieldLabel>
                            <Input
                              id="db-conn-pool-url"
                              size="sm"
                              className="font-mono"
                              value={poolJdbcUrl}
                              onChange={(e) => setPoolJdbcUrl(e.target.value)}
                              data-testid="db-conn-pool-url-input"
                            />
                          </Field>
                          <Field>
                            <FieldLabel htmlFor="db-conn-pool-source">
                              {t('db.conn_pool_source_type')}
                            </FieldLabel>
                            <Input
                              id="db-conn-pool-source"
                              size="sm"
                              className="font-mono"
                              value={poolSourceType}
                              onChange={(e) => setPoolSourceType(e.target.value)}
                            />
                          </Field>
                          <Field>
                            <FieldLabel htmlFor="db-conn-pool-context">
                              {t('db.conn_pool_context')}
                            </FieldLabel>
                            <Input
                              id="db-conn-pool-context"
                              size="sm"
                              className="font-mono"
                              value={poolContextLabel}
                              onChange={(e) => setPoolContextLabel(e.target.value)}
                            />
                          </Field>
                          <Field>
                            <FieldLabel htmlFor="db-conn-pool-driver">
                              {t('db.conn_pool_driver_class')}
                            </FieldLabel>
                            <Input
                              id="db-conn-pool-driver"
                              size="sm"
                              className="font-mono"
                              value={poolDriverClass}
                              onChange={(e) => setPoolDriverClass(e.target.value)}
                            />
                          </Field>
                          <Field>
                            <FieldLabel htmlFor="db-conn-pool-hash">
                              {t('db.conn_pool_identity_hash')}
                            </FieldLabel>
                            <Input
                              id="db-conn-pool-hash"
                              size="sm"
                              className="font-mono"
                              value={poolIdentityHash}
                              onChange={(e) => setPoolIdentityHash(e.target.value)}
                            />
                          </Field>
                        </div>
                      </div>
                    )}
                  </div>
                )}

                {javaBorrowFromPool ? null : isSqlite ? (
                  <Field>
                    <FieldLabel htmlFor="db-conn-sqlite-path">
                      {t('db.conn_sqlite_path')}
                    </FieldLabel>
                    <Input
                      id="db-conn-sqlite-path"
                      size="sm"
                      type="text"
                      autoComplete="off"
                      value={dbPath}
                      onChange={(e) => setDbPath(e.target.value)}
                      placeholder="/var/data/app.sqlite3"
                      className="font-mono"
                      data-testid="db-conn-sqlite-path-input"
                      required={sqlitePathRequired}
                    />
                    <FieldDescription>{t('db.conn_sqlite_path_desc')}</FieldDescription>
                  </Field>
                ) : (
                  <>
                    <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                      <Field className="sm:col-span-2">
                        <FieldLabel htmlFor="db-conn-host">{t('db.conn_host')}</FieldLabel>
                        <Input
                          id="db-conn-host"
                          size="sm"
                          type="text"
                          autoComplete="off"
                          value={host}
                          onChange={(e) => setHost(e.target.value)}
                          placeholder="127.0.0.1"
                          className="font-mono"
                          data-testid="db-conn-host-input"
                        />
                      </Field>
                      <Field>
                        <FieldLabel htmlFor="db-conn-port">{t('db.conn_port')}</FieldLabel>
                        <Input
                          id="db-conn-port"
                          size="sm"
                          type="text"
                          autoComplete="off"
                          value={port}
                          onChange={(e) => setPort(e.target.value)}
                          placeholder={String(engineMeta.defaultPort || 3306)}
                          className="font-mono"
                          data-testid="db-conn-port-input"
                        />
                      </Field>
                    </div>

                    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                      <Field>
                        <FieldLabel htmlFor="db-conn-database">
                          {engine === 'oracle'
                            ? t('db.conn_oracle_service_sid')
                            : t('db.conn_database')}
                        </FieldLabel>
                        <Input
                          id="db-conn-database"
                          size="sm"
                          type="text"
                          autoComplete="off"
                          value={database}
                          onChange={(e) => setDatabase(e.target.value)}
                          className="font-mono"
                          data-testid="db-conn-database-input"
                        />
                      </Field>
                      <Field>
                        <FieldLabel htmlFor="db-conn-schema">{t('db.conn_schema')}</FieldLabel>
                        <Input
                          id="db-conn-schema"
                          size="sm"
                          type="text"
                          autoComplete="off"
                          value={schema}
                          onChange={(e) => setSchema(e.target.value)}
                          className="font-mono"
                          data-testid="db-conn-schema-input"
                        />
                      </Field>
                    </div>

                    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                      <Field>
                        <FieldLabel htmlFor="db-conn-username">{t('db.conn_username')}</FieldLabel>
                        <Input
                          id="db-conn-username"
                          size="sm"
                          type="text"
                          autoComplete="off"
                          value={username}
                          onChange={(e) => setUsername(e.target.value)}
                          className="font-mono"
                          data-testid="db-conn-username-input"
                        />
                      </Field>
                      <Field>
                        <FieldLabel htmlFor="db-conn-password">{t('db.conn_password')}</FieldLabel>
                        <Input
                          id="db-conn-password"
                          size="sm"
                          type="text"
                          autoComplete="off"
                          value={password}
                          onChange={(e) => setPassword(e.target.value)}
                          className="font-mono"
                          data-testid="db-conn-password-input"
                        />
                      </Field>
                    </div>
                  </>
                )}

                <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                  {engineMeta.sslModes.length > 0 && (
                    <Field>
                      <FieldLabel htmlFor="db-conn-ssl">{t('db.conn_ssl_mode')}</FieldLabel>
                      <NativeSelect
                        id="db-conn-ssl"
                        size="sm"
                        value={sslMode}
                        onChange={(e) => setSslMode(e.target.value)}
                        data-testid="db-conn-ssl-select"
                      >
                        {engineMeta.sslModes.map((m) => (
                          <NativeSelectOption key={m} value={m}>
                            {m}
                          </NativeSelectOption>
                        ))}
                      </NativeSelect>
                    </Field>
                  )}
                  <Field>
                    <FieldLabel htmlFor="db-conn-charset">{t('db.conn_charset')}</FieldLabel>
                    <Input
                      id="db-conn-charset"
                      size="sm"
                      type="text"
                      autoComplete="off"
                      value={charset}
                      onChange={(e) => setCharset(e.target.value)}
                      className="font-mono"
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="db-conn-readonly">{t('db.conn_read_only')}</FieldLabel>
                    <div className="flex h-8 items-center gap-2">
                      <Switch
                        id="db-conn-readonly"
                        checked={readOnly}
                        onCheckedChange={setReadOnly}
                        data-testid="db-conn-readonly-switch"
                      />
                      <span className="text-xs text-muted-foreground">
                        {readOnly ? t('db.conn_read_only_on') : t('db.conn_read_only_off')}
                      </span>
                    </div>
                  </Field>
                </div>
              </FieldGroup>

              {/* Collapsible Runtime / Driver Advanced Section */}
              <div className="flex flex-col gap-2 rounded-lg border border-border bg-muted/15 p-3">
                <button
                  type="button"
                  className="flex items-center justify-between text-left text-xs font-medium text-foreground"
                  data-testid="db-conn-advanced-toggle"
                  onClick={() => setAdvancedOpen((v) => !v)}
                >
                  <span className="flex items-center gap-2">
                    <HugeiconsIcon
                      icon={advancedOpen ? ArrowDown01Icon : ArrowRight01Icon}
                      strokeWidth={2}
                      className="size-4"
                    />
                    <span>{t('db.conn_advanced_section')}</span>
                  </span>
                  <div className="flex items-center gap-1">
                    {site.runtime === 'java' && mountedJars.length > 0 && (
                      <Badge variant="info" className="h-4 px-1 font-mono text-3xs">
                        <span>
                          {t('db.conn_java_mounted_jar_badge', { count: mountedJars.length })}
                        </span>
                      </Badge>
                    )}
                    <Badge variant="outline" className="h-4 px-1 font-mono text-3xs">
                      <span>{site.runtime}</span>
                    </Badge>
                  </div>
                </button>

                {advancedOpen && (
                  <FieldGroup className="pt-2">
                    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                      <Field>
                        <FieldLabel htmlFor="db-conn-connect-timeout">
                          {t('db.conn_connect_timeout')}
                        </FieldLabel>
                        <Input
                          id="db-conn-connect-timeout"
                          size="sm"
                          type="text"
                          autoComplete="off"
                          value={connectTimeoutMs}
                          onChange={(e) => setConnectTimeoutMs(e.target.value)}
                          className="font-mono"
                        />
                      </Field>
                      <Field>
                        <FieldLabel htmlFor="db-conn-query-timeout">
                          {t('db.conn_query_timeout')}
                        </FieldLabel>
                        <Input
                          id="db-conn-query-timeout"
                          size="sm"
                          type="text"
                          autoComplete="off"
                          value={queryTimeoutMs}
                          onChange={(e) => setQueryTimeoutMs(e.target.value)}
                          className="font-mono"
                        />
                      </Field>
                    </div>

                    <Field>
                      <FieldLabel htmlFor="db-conn-url-override">
                        {t('db.conn_url_override')}
                      </FieldLabel>
                      <Input
                        id="db-conn-url-override"
                        size="sm"
                        type="text"
                        autoComplete="off"
                        value={urlOverride}
                        onChange={(e) => {
                          setUrlOverride(e.target.value);
                        }}
                        className="font-mono"
                      />
                    </Field>

                    {engine === 'generic' && (
                      <Field>
                        <FieldLabel htmlFor="db-conn-dialect-family">
                          {t('db.conn_dialect_family')}
                        </FieldLabel>
                        <NativeSelect
                          id="db-conn-dialect-family"
                          size="sm"
                          value={dialectFamily}
                          onChange={(e) =>
                            setDialectFamily(e.target.value as DatabaseDialectFamily | '')
                          }
                        >
                          <NativeSelectOption value="">
                            {t('db.conn_dialect_family_auto')}
                          </NativeSelectOption>
                          <NativeSelectOption value="mysql">{'MySQL'}</NativeSelectOption>
                          <NativeSelectOption value="postgresql">{'PostgreSQL'}</NativeSelectOption>
                          <NativeSelectOption value="oracle">{'Oracle'}</NativeSelectOption>
                          <NativeSelectOption value="sqlserver">{'SQL Server'}</NativeSelectOption>
                          <NativeSelectOption value="sqlite">{'SQLite'}</NativeSelectOption>
                        </NativeSelect>
                      </Field>
                    )}

                    {!isSqlite && (
                      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                        <Field>
                          <FieldLabel htmlFor="db-conn-ssl-verify">
                            {t('db.conn_ssl_verify')}
                          </FieldLabel>
                          <div className="flex h-8 items-center gap-2">
                            <Switch
                              id="db-conn-ssl-verify"
                              checked={sslVerify}
                              onCheckedChange={setSslVerify}
                            />
                          </div>
                        </Field>
                        <Field>
                          <FieldLabel htmlFor="db-conn-ca-cert">
                            {t('db.conn_ca_cert_path')}
                          </FieldLabel>
                          <Input
                            id="db-conn-ca-cert"
                            size="sm"
                            type="text"
                            autoComplete="off"
                            value={caCertPath}
                            onChange={(e) => setCaCertPath(e.target.value)}
                            placeholder={
                              (site.host_os?.os_family || '').toLowerCase() === 'windows'
                                ? t('db.conn_ca_cert_ph_windows')
                                : t('db.conn_ca_cert_ph')
                            }
                            className="font-mono"
                          />
                        </Field>
                      </div>
                    )}

                    {engine === 'oracle' && (
                      <div className="grid grid-cols-2 gap-3">
                        <Field>
                          <FieldLabel htmlFor="db-conn-ora-addr">
                            {t('db.conn_oracle_address_mode')}
                          </FieldLabel>
                          <NativeSelect
                            id="db-conn-ora-addr"
                            size="sm"
                            value={oracleAddressMode}
                            onChange={(e) =>
                              setOracleAddressMode(e.target.value as 'service' | 'sid')
                            }
                          >
                            <NativeSelectOption value="service">
                              {t('db.oracle_addr_service')}
                            </NativeSelectOption>
                            <NativeSelectOption value="sid">SID</NativeSelectOption>
                          </NativeSelect>
                        </Field>
                        <Field>
                          <FieldLabel htmlFor="db-conn-ora-role">
                            {t('db.conn_oracle_login_mode')}
                          </FieldLabel>
                          <NativeSelect
                            id="db-conn-ora-role"
                            size="sm"
                            value={oracleLoginMode}
                            onChange={(e) =>
                              setOracleLoginMode(e.target.value as 'normal' | 'sysdba' | 'sysoper')
                            }
                          >
                            <NativeSelectOption value="normal">
                              {t('db.oracle_role_normal')}
                            </NativeSelectOption>
                            <NativeSelectOption value="sysdba">SYSDBA</NativeSelectOption>
                            <NativeSelectOption value="sysoper">SYSOPER</NativeSelectOption>
                          </NativeSelect>
                        </Field>
                      </div>
                    )}

                    {site.runtime === 'java' && (
                      <>
                        <Field>
                          <FieldLabel htmlFor="db-conn-java-driver">
                            {t('db.conn_java_driver_class')}
                          </FieldLabel>
                          <Input
                            id="db-conn-java-driver"
                            size="sm"
                            type="text"
                            autoComplete="off"
                            value={javaDriverClass}
                            onChange={(e) => setJavaDriverClass(e.target.value)}
                            placeholder={defaultJavaDriverPlaceholder}
                            className="font-mono"
                          />
                        </Field>
                        <Field>
                          <FieldLabel htmlFor="db-conn-java-libs">
                            {t('db.conn_java_driver_libs')}
                          </FieldLabel>
                          <Textarea
                            id="db-conn-java-libs"
                            rows={2}
                            value={javaDriverLibs}
                            onChange={(e) => setJavaDriverLibs(e.target.value)}
                            placeholder={defaultJavaJarPlaceholder}
                            className="font-mono text-xs"
                          />
                          <FieldDescription>{t('db.conn_java_driver_libs_hint')}</FieldDescription>
                          {mountedJars.length > 0 && (
                            <div
                              className="flex flex-col gap-1 pt-1"
                              data-testid="db-conn-java-mounted-jars"
                            >
                              <span className="text-2xs font-medium text-muted-foreground">
                                {t('db.conn_java_mounted_jars_label')}
                              </span>
                              <div className="flex flex-wrap items-center gap-1">
                                {mountedJars.map((jar) => {
                                  const jarRef = `jar:${jar.jar_id}`;
                                  const existingLines = javaDriverLibs
                                    .split(/\r?\n/)
                                    .map((line) => line.trim())
                                    .filter(Boolean);
                                  const alreadyAdded =
                                    existingLines.includes(jarRef) ||
                                    existingLines.includes(jar.jar_id);
                                  return (
                                    <button
                                      key={jar.jar_id}
                                      type="button"
                                      disabled={alreadyAdded}
                                      data-testid={`db-conn-mounted-jar-${jar.jar_id}`}
                                      onClick={() => {
                                        if (alreadyAdded) return;
                                        const nextLines = [...existingLines, jarRef];
                                        setJavaDriverLibs(nextLines.join('\n'));
                                        pushToast(
                                          t('db.conn_java_mounted_jar_added', { ref: jarRef }),
                                          'success',
                                          2000
                                        );
                                      }}
                                      className="inline-flex items-center gap-1 rounded-md border border-border bg-background px-2 py-1 font-mono text-2xs text-foreground transition-colors hover:bg-muted disabled:border-primary/40 disabled:bg-primary/10 disabled:text-primary"
                                    >
                                      <HugeiconsIcon
                                        icon={alreadyAdded ? Tick02Icon : Layers01Icon}
                                        strokeWidth={2}
                                        className="size-3 shrink-0"
                                      />
                                      <span className="max-w-44 truncate">
                                        {jar.label || jar.jar_id}
                                      </span>
                                      <span className="text-3xs text-muted-foreground">
                                        ({jarRef})
                                      </span>
                                      {jar.mode && (
                                        <Badge variant="outline" className="font-mono text-3xs">
                                          <span>{jar.mode}</span>
                                        </Badge>
                                      )}
                                    </button>
                                  );
                                })}
                              </div>
                            </div>
                          )}
                        </Field>
                      </>
                    )}

                    {site.runtime === 'php' && (
                      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                        <Field>
                          <FieldLabel htmlFor="db-conn-php-dsn">
                            {t('db.conn_php_odbc_dsn')}
                          </FieldLabel>
                          <Input
                            id="db-conn-php-dsn"
                            size="sm"
                            type="text"
                            autoComplete="off"
                            value={phpOdbcDsn}
                            onChange={(e) => setPhpOdbcDsn(e.target.value)}
                            className="font-mono"
                          />
                        </Field>
                        <Field>
                          <FieldLabel htmlFor="db-conn-php-driver">
                            {t('db.conn_php_odbc_driver')}
                          </FieldLabel>
                          <Input
                            id="db-conn-php-driver"
                            size="sm"
                            type="text"
                            autoComplete="off"
                            value={phpOdbcDriver}
                            onChange={(e) => setPhpOdbcDriver(e.target.value)}
                            className="font-mono"
                          />
                        </Field>
                        <Field className="sm:col-span-2">
                          <FieldLabel htmlFor="db-conn-php-backends">
                            {t('db.conn_php_backend_order')}
                          </FieldLabel>
                          <Input
                            id="db-conn-php-backends"
                            size="sm"
                            type="text"
                            autoComplete="off"
                            value={phpBackendOrder}
                            onChange={(e) => setPhpBackendOrder(e.target.value)}
                            placeholder={defaultPhpBackendsPlaceholder}
                            className="font-mono"
                          />
                        </Field>
                      </div>
                    )}

                    {site.runtime === 'dotnet' && (
                      <>
                        <Field>
                          <FieldLabel htmlFor="db-conn-dotnet-provider">
                            {t('db.conn_dotnet_provider')}
                          </FieldLabel>
                          <Input
                            id="db-conn-dotnet-provider"
                            size="sm"
                            type="text"
                            autoComplete="off"
                            value={dotnetProvider}
                            onChange={(e) => setDotnetProvider(e.target.value)}
                            placeholder={defaultDotnetProviderPlaceholder}
                            className="font-mono"
                          />
                        </Field>
                        <Field>
                          <FieldLabel htmlFor="db-conn-dotnet-paths">
                            {t('db.conn_dotnet_paths')}
                          </FieldLabel>
                          <Textarea
                            id="db-conn-dotnet-paths"
                            rows={2}
                            value={dotnetPaths}
                            onChange={(e) => setDotnetPaths(e.target.value)}
                            placeholder={defaultDotnetPathsPlaceholder}
                            className="font-mono text-xs"
                          />
                        </Field>
                      </>
                    )}

                    {site.runtime === 'nodejs' && (
                      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                        {engineMeta.runtimeSupport?.requires_cli_path && (
                          <div className="rounded-md border border-status-warn/40 bg-status-warn/10 px-3 py-2 text-2xs text-status-warn sm:col-span-2">
                            {t('db.conn_runtime_cli_hint')}
                          </div>
                        )}
                        <Field>
                          <FieldLabel htmlFor="db-conn-node-backend">
                            {t('db.conn_node_backend')}
                          </FieldLabel>
                          <NativeSelect
                            id="db-conn-node-backend"
                            size="sm"
                            value={
                              nodeBackend &&
                              (nodeBackendOptions as readonly string[]).includes(nodeBackend)
                                ? nodeBackend
                                : ''
                            }
                            onChange={(e) => setNodeBackend(e.target.value)}
                          >
                            <NativeSelectOption value="">
                              {defaultNodeBackend
                                ? `${t('db.conn_option_auto')} (${defaultNodeBackend})`
                                : t('db.conn_option_auto')}
                            </NativeSelectOption>
                            {nodeBackendOptions.map((opt) => (
                              <NativeSelectOption key={opt} value={opt}>
                                {opt}
                              </NativeSelectOption>
                            ))}
                          </NativeSelect>
                        </Field>
                        {showNodeTlsVerify && (
                          <Field>
                            <FieldLabel htmlFor="db-conn-node-tls-verify">
                              {t('db.conn_node_tls_verify')}
                            </FieldLabel>
                            <NativeSelect
                              id="db-conn-node-tls-verify"
                              size="sm"
                              value={nodeTlsVerify}
                              onChange={(e) =>
                                setNodeTlsVerify(e.target.value as 'auto' | 'true' | 'false')
                              }
                            >
                              <NativeSelectOption value="auto">
                                {t('db.conn_option_auto')}
                              </NativeSelectOption>
                              <NativeSelectOption value="true">
                                {t('db.conn_option_enabled')}
                              </NativeSelectOption>
                              <NativeSelectOption value="false">
                                {t('db.conn_option_disabled')}
                              </NativeSelectOption>
                            </NativeSelect>
                          </Field>
                        )}
                        <Field>
                          <FieldLabel htmlFor="db-conn-node-cli">
                            {t('db.conn_node_cli_path')}
                          </FieldLabel>
                          <Input
                            id="db-conn-node-cli"
                            size="sm"
                            type="text"
                            autoComplete="off"
                            value={nodeCliPath}
                            onChange={(e) => setNodeCliPath(e.target.value)}
                            placeholder={defaultNodeCliPlaceholder}
                            className="font-mono"
                          />
                        </Field>
                        <Field>
                          <FieldLabel htmlFor="db-conn-node-cli-args">
                            {t('db.conn_node_cli_args')}
                          </FieldLabel>
                          <Input
                            id="db-conn-node-cli-args"
                            size="sm"
                            type="text"
                            autoComplete="off"
                            value={nodeCliArgs}
                            onChange={(e) => setNodeCliArgs(e.target.value)}
                            className="font-mono"
                          />
                        </Field>
                        {showNodeAllowPubKey && (
                          <Field>
                            <FieldLabel htmlFor="db-conn-node-pk">
                              {t('db.conn_allow_public_key')}
                            </FieldLabel>
                            <div className="flex h-8 items-center gap-2">
                              <Switch
                                id="db-conn-node-pk"
                                checked={nodeAllowPubKey}
                                onCheckedChange={setNodeAllowPubKey}
                              />
                            </div>
                          </Field>
                        )}
                      </div>
                    )}

                    {site.runtime === 'asp' && (
                      <>
                        <Field>
                          <FieldLabel htmlFor="db-conn-asp-provider">
                            {t('db.conn_asp_provider')}
                          </FieldLabel>
                          <Input
                            id="db-conn-asp-provider"
                            size="sm"
                            type="text"
                            autoComplete="off"
                            value={aspProvider}
                            onChange={(e) => setAspProvider(e.target.value)}
                            placeholder={defaultAspProviderPlaceholder}
                            className="font-mono"
                          />
                        </Field>
                        <Field>
                          <FieldLabel htmlFor="db-conn-asp-connstr">
                            {t('db.conn_asp_connstr')}
                          </FieldLabel>
                          <Input
                            id="db-conn-asp-connstr"
                            size="sm"
                            type="text"
                            autoComplete="off"
                            value={aspConnStr}
                            onChange={(e) => setAspConnStr(e.target.value)}
                            className="font-mono"
                          />
                        </Field>
                        <Field>
                          <FieldLabel htmlFor="db-conn-asp-timeout">
                            {t('db.conn_asp_command_timeout')}
                          </FieldLabel>
                          <Input
                            id="db-conn-asp-timeout"
                            size="sm"
                            type="text"
                            autoComplete="off"
                            value={aspCommandTimeoutSec}
                            onChange={(e) => setAspCommandTimeoutSec(e.target.value)}
                            className="font-mono"
                          />
                        </Field>
                      </>
                    )}

                    <Field>
                      <FieldLabel htmlFor="db-conn-properties">
                        {t('db.conn_properties')}
                      </FieldLabel>
                      <Textarea
                        id="db-conn-properties"
                        rows={2}
                        value={propertiesText}
                        onChange={(e) => setPropertiesText(e.target.value)}
                        placeholder={t('db.conn_properties_placeholder')}
                        className="font-mono text-xs"
                      />
                    </Field>

                    <Field>
                      <FieldLabel htmlFor="db-conn-notes">{t('db.conn_notes')}</FieldLabel>
                      <Textarea
                        id="db-conn-notes"
                        rows={2}
                        value={notes}
                        onChange={(e) => setNotes(e.target.value)}
                        className="text-xs"
                      />
                    </Field>
                  </FieldGroup>
                )}
              </div>

              {/* Inline Test Connection Status Bar */}
              {testResult && (
                <div
                  data-testid="db-conn-test-success"
                  className="flex items-center justify-between gap-2 rounded-md border border-status-ok/40 bg-status-ok/10 px-3 py-2 text-xs text-status-ok"
                >
                  <span className="flex items-center gap-2">
                    <HugeiconsIcon
                      icon={CheckmarkCircle02Icon}
                      strokeWidth={2}
                      className="size-4"
                    />
                    <span>
                      {t('db.conn_test_ok', {
                        server:
                          [testResult.server?.product, testResult.server?.version]
                            .filter(Boolean)
                            .join(' ') || engineMeta.label,
                        ms: testResult.elapsed_ms ?? 0,
                      })}
                    </span>
                  </span>
                  <div className="flex items-center gap-1">
                    {testResult.session?.borrowed_from_pool && (
                      <Badge variant="info" className="h-4 px-1 font-mono text-3xs">
                        <span>{t('db.conn_borrowed_badge')}</span>
                      </Badge>
                    )}
                    {testResult.mode && (
                      <Badge variant="outline" className="h-4 px-1 font-mono text-3xs">
                        <span>{testResult.mode}</span>
                      </Badge>
                    )}
                  </div>
                </div>
              )}

              {testError && (
                <div
                  data-testid="db-conn-test-error"
                  className="flex flex-col gap-2 rounded-md border border-destructive/40 bg-destructive/10 p-3 text-xs"
                >
                  <div className="font-medium text-destructive">{testError.title}</div>
                  <div className="text-foreground/90">{testError.summary}</div>
                  <ErrorDetailsDisclosure error={testError} />
                  {!offlineCachedMode && DRIVER_DIAGNOSTICS_ERROR_CODES.has(testError.code) && (
                    <div>
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="db-conn-jump-diagnostics-btn"
                        onClick={() => {
                          setDiagnosticsOpen(true);
                          void inspectDialogDrivers();
                        }}
                      >
                        <HugeiconsIcon
                          icon={Wrench01Icon}
                          strokeWidth={2}
                          data-icon="inline-start"
                        />
                        {site.runtime === 'java'
                          ? t('db.jump_driver_diagnostics')
                          : t('db.jump_driver_diagnostics_only')}
                      </Button>
                    </div>
                  )}
                </div>
              )}
            </ScrollArea>

            <DialogFooter className="flex-wrap justify-between gap-2 border-t border-border pt-3">
              <div className="flex items-center gap-2">
                {editing && (
                  <Button
                    type="button"
                    size="sm"
                    variant="destructive-ghost"
                    disabled={deleting || saving || testing}
                    data-testid="db-conn-delete-btn"
                    onClick={() => setDeleteConfirmOpen(true)}
                  >
                    {deleting ? (
                      <Spinner data-icon="inline-start" />
                    ) : (
                      <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} data-icon="inline-start" />
                    )}
                    {t('common.delete')}
                  </Button>
                )}
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  disabled={offlineCachedMode || busy || !name.trim() || sqliteMissingPath}
                  data-testid="db-conn-test-btn"
                  onClick={() => void handleTest()}
                >
                  {testing ? (
                    <Spinner data-icon="inline-start" />
                  ) : (
                    <HugeiconsIcon icon={Plug01Icon} strokeWidth={2} data-icon="inline-start" />
                  )}
                  {t('db.conn_test_btn')}
                </Button>
              </div>

              <div className="flex items-center gap-2">
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  disabled={saving || deleting}
                  onClick={() => handleDialogOpenChange(false)}
                >
                  {t('common.cancel')}
                </Button>
                <Button
                  type="submit"
                  size="sm"
                  disabled={busy || !name.trim() || sqliteMissingPath}
                  data-testid="db-conn-save-btn"
                >
                  {saving && <Spinner data-icon="inline-start" />}
                  {t('common.save')}
                </Button>
              </div>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <AlertDialog open={deleteConfirmOpen} onOpenChange={setDeleteConfirmOpen}>
        <AlertDialogContent data-testid="db-conn-delete-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('db.conn_delete_confirm_title')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('db.conn_delete_confirm_desc', { name: activeTargetConn?.name || name })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={deleting}
              data-testid="db-conn-delete-confirm-btn"
              onClick={() => void handleDelete()}
            >
              {deleting && <Spinner data-icon="inline-start" />}
              {t('common.delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <Sheet open={diagnosticsOpen} onOpenChange={setDiagnosticsOpen}>
        <SheetContent
          side="right"
          overlayClassName="z-[60]"
          className="z-[60] flex w-full flex-col p-0 sm:max-w-md"
          data-testid="db-conn-diagnostics-sheet"
        >
          <SheetHeader className="border-b border-border pr-12">
            <SheetTitle>
              {site.runtime === 'java'
                ? t('db.jump_driver_diagnostics')
                : t('db.jump_driver_diagnostics_only')}
            </SheetTitle>
          </SheetHeader>
          <DatabaseDiagnosticsContent
            site={site}
            server={testResult?.server ?? null}
            capabilities={testResult?.capabilities ?? null}
            inspection={dialogInspection}
            inspectingDrivers={dialogInspectingDrivers}
            offlineCachedMode={offlineCachedMode}
            transfers={transfers}
            suppressUploadedToast
            onInspectDrivers={() => void inspectDialogDrivers()}
            onDriverJarUploaded={handleDialogJarUploaded}
          />
        </SheetContent>
      </Sheet>
    </>
  );
};
