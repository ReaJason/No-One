import React, { useEffect, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowDown01Icon,
  ArrowRight01Icon,
  CheckmarkCircle02Icon,
  Delete02Icon,
  FlashIcon,
  Link01Icon,
  Plug01Icon,
  Radar01Icon,
  Wrench01Icon,
} from '@hugeicons/core-free-icons';

import { api, classifyError, formatErrorHint, type AppError } from '@/api';
import {
  DATABASE_ENGINES,
  getEngineMeta,
  parseConnectionString,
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
import { Spinner } from '@/components/ui/spinner';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { pushToast } from '@/components/ui/toast';
import { useI18n } from '@/lib/i18n';
import type {
  DatabaseConnection,
  DatabaseConnectionInput,
  DatabaseEngine,
  DatabaseSessionResult,
  Site,
} from '@/types';

interface Props {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  site: Site;
  editing: DatabaseConnection | null;
  initialDraft?: Partial<DatabaseConnectionInput> | null;
  discoveredEndpoints: DiscoveredDbEndpoint[];
  offlineCachedMode: boolean;
  onSaved: (conn: DatabaseConnection) => void;
  onDeleted?: (connId: string) => void;
  onJumpDriverDiagnostics?: () => void;
  onOpenSiteInspector?: () => void;
}

export const DatabaseConnectionDialog: React.FC<Props> = ({
  open,
  onOpenChange,
  site,
  editing,
  initialDraft,
  discoveredEndpoints,
  offlineCachedMode,
  onSaved,
  onDeleted,
  onJumpDriverDiagnostics,
  onOpenSiteInspector,
}) => {
  const { t, locale } = useI18n();

  const [pasteRaw, setPasteRaw] = useState('');
  const [name, setName] = useState('');
  const [engine, setEngine] = useState<DatabaseEngine>('mysql');
  const [host, setHost] = useState('127.0.0.1');
  const [port, setPort] = useState('3306');
  const [dbPath, setDbPath] = useState('');
  const [database, setDatabase] = useState('');
  const [schema, setSchema] = useState('');
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [charset, setCharset] = useState('utf8mb4');
  const [sslMode, setSslMode] = useState('');
  const [readOnly, setReadOnly] = useState(false);
  const [connectTimeoutMs, setConnectTimeoutMs] = useState('10000');
  const [queryTimeoutMs, setQueryTimeoutMs] = useState('30000');
  const [urlOverride, setUrlOverride] = useState('');
  const [notes, setNotes] = useState('');

  // Runtime advanced fields
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [javaDriverClass, setJavaDriverClass] = useState('');
  const [javaDriverLibs, setJavaDriverLibs] = useState('');
  const [oracleAddressMode, setOracleAddressMode] = useState<'service' | 'sid'>('service');
  const [oracleLoginMode, setOracleLoginMode] = useState<'normal' | 'sysdba' | 'sysoper'>('normal');
  const [phpOdbcDsn, setPhpOdbcDsn] = useState('');
  const [dotnetProvider, setDotnetProvider] = useState('');
  const [dotnetPaths, setDotnetPaths] = useState('');
  const [nodeCliPath, setNodeCliPath] = useState('');
  const [nodeAllowPubKey, setNodeAllowPubKey] = useState(false);
  const [aspProvider, setAspProvider] = useState('');
  const [aspConnStr, setAspConnStr] = useState('');

  const [saving, setSaving] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [deleteConfirmOpen, setDeleteConfirmOpen] = useState(false);
  const [testing, setTesting] = useState(false);
  const [persistedConn, setPersistedConn] = useState<DatabaseConnection | null>(null);
  const [testResult, setTestResult] = useState<DatabaseSessionResult | null>(null);
  const [testError, setTestError] = useState<AppError | null>(null);
  const [formError, setFormError] = useState('');
  const [parsedProperties, setParsedProperties] = useState<Record<string, string> | undefined>(
    undefined
  );

  // Monotonic dialog-session counter invalidating stale async responses across open/close cycles
  const dialogSeqRef = useRef(0);
  const mountedRef = useRef(true);
  const siteIdRef = useRef(site.id);
  siteIdRef.current = site.id;
  const overrideFieldRef = useRef<'url_override' | 'connection_string_override'>('url_override');

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  useEffect(() => {
    dialogSeqRef.current++;
    setDeleteConfirmOpen(false);
    if (!open) {
      setSaving(false);
      setDeleting(false);
      setTesting(false);
      return;
    }
    setPersistedConn(editing ?? null);
    setSaving(false);
    setDeleting(false);
    setTesting(false);
    setPasteRaw('');
    setTestResult(null);
    setTestError(null);
    setFormError('');
    setParsedProperties(undefined);
    const src = editing ?? initialDraft ?? null;
    const eng: DatabaseEngine = src?.engine ?? 'mysql';
    const meta = getEngineMeta(eng);
    const hasAdvancedValues = Boolean(
      src?.url_override ||
      src?.connection_string_override ||
      src?.java?.driver_class ||
      (src?.java?.driver_libs && src.java.driver_libs.length > 0) ||
      src?.php?.odbc_dsn ||
      src?.dotnet?.provider ||
      (src?.dotnet?.provider_paths && src.dotnet.provider_paths.length > 0) ||
      src?.nodejs?.cli_path ||
      src?.asp?.provider ||
      src?.asp?.connection_string_override
    );
    setAdvancedOpen(hasAdvancedValues);

    overrideFieldRef.current =
      src?.connection_string_override && !src?.url_override
        ? 'connection_string_override'
        : 'url_override';

    setName(src?.name ?? '');
    setEngine(eng);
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
    setCharset(src?.charset ?? (eng === 'mysql' || eng === 'mariadb' ? 'utf8mb4' : 'UTF-8'));
    setSslMode(src?.ssl_mode ?? meta.sslModes[0] ?? '');
    setReadOnly(Boolean(src?.read_only));
    setConnectTimeoutMs(String(src?.connect_timeout_ms ?? 10000));
    setQueryTimeoutMs(String(src?.query_timeout_ms ?? 30000));
    setUrlOverride(src?.url_override ?? src?.connection_string_override ?? '');
    setNotes(src?.notes ?? '');

    setJavaDriverClass(src?.java?.driver_class ?? '');
    setJavaDriverLibs((src?.java?.driver_libs ?? []).join('\n'));
    setOracleAddressMode(src?.java?.oracle_address_mode ?? 'service');
    setOracleLoginMode(src?.java?.oracle_login_mode ?? 'normal');
    setPhpOdbcDsn(src?.php?.odbc_dsn ?? '');
    setDotnetProvider(src?.dotnet?.provider ?? '');
    setDotnetPaths((src?.dotnet?.provider_paths ?? []).join('\n'));
    setNodeCliPath(src?.nodejs?.cli_path ?? '');
    setNodeAllowPubKey(Boolean(src?.nodejs?.allow_public_key_retrieval));
    setAspProvider(src?.asp?.provider ?? '');
    setAspConnStr(src?.asp?.connection_string_override ?? '');

    const seqRef = dialogSeqRef;
    return () => {
      seqRef.current += 1;
    };
  }, [editing, initialDraft, open]);

  const engineMeta = getEngineMeta(engine);
  const isSqlite = engine === 'sqlite';

  const handleEngineChange = (nextEngine: DatabaseEngine) => {
    const engineChanged = nextEngine !== engine;
    setEngine(nextEngine);
    if (engineChanged) {
      setParsedProperties(undefined);
    }
    const meta = getEngineMeta(nextEngine);
    if (!editing) {
      setPort(meta.defaultPort > 0 ? String(meta.defaultPort) : '');
      setSslMode(meta.sslModes[0] ?? '');
      if (meta.defaultDatabase && !database) {
        setDatabase(meta.defaultDatabase);
      }
      if (engineChanged) {
        setUrlOverride('');
        setJavaDriverClass('');
        setJavaDriverLibs('');
      }
    }
  };

  const handleParseConnectionString = () => {
    const parsed = parseConnectionString(pasteRaw);
    if (!parsed) {
      setFormError(t('db.conn_parse_failed'));
      return;
    }
    setFormError('');
    setParsedProperties(undefined);
    if (parsed.engine) {
      setEngine(parsed.engine);
    }
    if (parsed.host !== undefined) setHost(parsed.host);
    if (parsed.port !== undefined) setPort(String(parsed.port));
    if (parsed.path !== undefined) setDbPath(parsed.path);
    if (parsed.database !== undefined) setDatabase(parsed.database);
    if (parsed.schema !== undefined) setSchema(parsed.schema);
    if (parsed.username !== undefined) setUsername(parsed.username);
    if (parsed.password !== undefined) setPassword(parsed.password);
    if (parsed.ssl_mode !== undefined) setSslMode(parsed.ssl_mode);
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
    if (parsed.java?.oracle_address_mode) {
      setOracleAddressMode(parsed.java.oracle_address_mode);
    }
    if (parsed.url_override || parsed.java?.driver_class || parsed.java?.driver_libs?.length) {
      setAdvancedOpen(true);
    }
    if (parsed.properties) {
      setParsedProperties(parsed.properties);
    }
    if (!name.trim()) {
      const labelHost = parsed.database || parsed.path || parsed.host || parsed.engine || 'db';
      setName(`${parsed.engine || engine}-${labelHost}`);
    }
    pushToast(t('db.conn_parse_ok'), 'success');
  };

  const handleApplyDiscovered = (ep: DiscoveredDbEndpoint) => {
    setEngine(ep.engine);
    setHost(ep.host);
    setPort(String(ep.port));
    if (!name.trim()) {
      setName(`${ep.engine}-${ep.port}`);
    }
    const meta = getEngineMeta(ep.engine);
    setSslMode(meta.sslModes[0] ?? '');
  };

  const buildInputPayload = (): DatabaseConnectionInput => {
    const base = editing ?? initialDraft ?? null;
    const engineChanged = Boolean(base?.engine && base.engine !== engine);
    const libs = javaDriverLibs
      .split(/\r?\n/)
      .map((s) => s.trim())
      .filter(Boolean);
    const dnPaths = dotnetPaths
      .split(/\r?\n/)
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

    const mergedProperties =
      base?.properties || parsedProperties
        ? { ...(engineChanged ? {} : base?.properties), ...parsedProperties }
        : undefined;

    const nextJava =
      site.runtime === 'java' ||
      engine === 'oracle' ||
      Boolean(base?.java) ||
      Boolean(javaDriverClass.trim()) ||
      libs.length > 0
        ? {
            ...base?.java,
            driver_class: javaDriverClass.trim() || undefined,
            driver_libs: libs.length > 0 ? libs : undefined,
            oracle_address_mode: engine === 'oracle' ? oracleAddressMode : undefined,
            oracle_login_mode: engine === 'oracle' ? oracleLoginMode : undefined,
          }
        : undefined;

    const nextPhp =
      site.runtime === 'php' || base?.php
        ? {
            ...base?.php,
            odbc_dsn: phpOdbcDsn.trim() || undefined,
          }
        : undefined;

    const nextDotnet =
      site.runtime === 'dotnet' || base?.dotnet
        ? {
            ...base?.dotnet,
            provider: dotnetProvider.trim() || undefined,
            provider_paths: dnPaths.length > 0 ? dnPaths : undefined,
          }
        : undefined;

    const nextNodejs =
      site.runtime === 'nodejs' || base?.nodejs
        ? {
            ...base?.nodejs,
            cli_path: nodeCliPath.trim() || undefined,
            allow_public_key_retrieval: nodeAllowPubKey || undefined,
          }
        : undefined;

    const nextAsp =
      site.runtime === 'asp' || base?.asp
        ? {
            ...base?.asp,
            provider: aspProvider.trim() || undefined,
            connection_string_override: aspConnStr.trim() || undefined,
          }
        : undefined;

    const cleanObj = <T extends Record<string, unknown>>(obj: T | undefined): T | undefined => {
      if (!obj) return undefined;
      return Object.values(obj).some((v) => v !== undefined) ? obj : undefined;
    };

    return {
      name: name.trim(),
      engine,
      host: isSqlite ? undefined : host.trim(),
      port: isSqlite ? undefined : port.trim() ? Number(port.trim()) : undefined,
      path: isSqlite ? dbPath.trim() : undefined,
      database: isSqlite ? dbPath.trim() : database.trim() || undefined,
      schema: schema.trim() || undefined,
      username: username.trim() || undefined,
      password: password || undefined,
      charset: charset.trim() || undefined,
      ssl_mode: sslMode || undefined,
      ssl_verify: base?.ssl_verify,
      ca_cert_path: base?.ca_cert_path,
      read_only: readOnly,
      connect_timeout_ms: Number(connectTimeoutMs) || 10000,
      query_timeout_ms: Number(queryTimeoutMs) || 30000,
      url_override: nextUrlOverride,
      connection_string_override: nextConnStrOverride,
      properties:
        mergedProperties && Object.keys(mergedProperties).length > 0 ? mergedProperties : undefined,
      notes: notes.trim() || undefined,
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
    onOpenChange(nextOpen);
  };

  const persistConnection = async (seq: number): Promise<DatabaseConnection> => {
    const payload = buildInputPayload();
    if (!payload.name) {
      throw new Error(t('db.conn_name_required'));
    }
    if (isSqlite && !payload.path && !payload.url_override && !payload.connection_string_override) {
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

    if (activeTargetConn) {
      const res = await api.updateDatabaseConnection(site.id, activeTargetConn.id, payload);
      if (seq === dialogSeqRef.current) {
        setPersistedConn(res.connection);
      }
      return res.connection;
    }
    const res = await api.createDatabaseConnection(site.id, payload);
    if (seq === dialogSeqRef.current) {
      setPersistedConn(res.connection);
    }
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
      const wasExisting = Boolean(activeTargetConn);
      const saved = await persistConnection(seq);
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
    const targetSiteId = site.id;
    setFormError('');
    setTestResult(null);
    setTestError(null);
    setTesting(true);
    try {
      const saved = await persistConnection(seq);
      if (mountedRef.current && siteIdRef.current === targetSiteId) {
        onSaved(saved);
      }
      if (seq !== dialogSeqRef.current) return;
      const res = await api.testDatabaseConnection(site.id, saved.id);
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

  const sqlitePathRequired =
    !urlOverride.trim() &&
    !(editing?.connection_string_override || initialDraft?.connection_string_override);

  return (
    <>
      <Dialog open={open} onOpenChange={handleDialogOpenChange}>
        <DialogContent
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
                    onOpenChange(false);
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
            <ScrollArea className="min-h-0 flex-1" viewportClassName="flex flex-col gap-4 pr-4">
              {/* One-click connection string paste parser */}
              <div
                className="flex flex-col gap-2 rounded-lg border border-border bg-muted/20 p-3"
                data-testid="db-conn-paste-box"
              >
                <div className="flex items-center gap-2 text-xs font-medium text-foreground">
                  <HugeiconsIcon
                    icon={Link01Icon}
                    strokeWidth={2}
                    className="size-3.5 text-primary"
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
                    <span className="inline-flex items-center gap-1 text-[11px] text-muted-foreground">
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
                        className="inline-flex items-center gap-1 rounded-md border border-border bg-background px-2 py-1 font-mono text-[10px] text-foreground transition-colors hover:border-primary hover:text-primary"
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
                      {DATABASE_ENGINES.map((item) => (
                        <NativeSelectOption key={item.engine} value={item.engine}>
                          {item.label}
                        </NativeSelectOption>
                      ))}
                    </NativeSelect>
                  </Field>
                </div>

                {isSqlite ? (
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
                      className="size-3.5"
                    />
                    <span>{t('db.conn_advanced_section')}</span>
                  </span>
                  <Badge variant="outline" className="h-4 px-1 font-mono text-[10px]">
                    <span>{site.runtime}</span>
                  </Badge>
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
                          setParsedProperties(undefined);
                        }}
                        className="font-mono"
                      />
                    </Field>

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
                            placeholder="com.mysql.cj.jdbc.Driver"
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
                            placeholder="/opt/drivers/mysql-connector-j.jar"
                            className="font-mono text-xs"
                          />
                        </Field>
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
                                  setOracleLoginMode(
                                    e.target.value as 'normal' | 'sysdba' | 'sysoper'
                                  )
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
                      </>
                    )}

                    {site.runtime === 'php' && (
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
                            className="font-mono text-xs"
                          />
                        </Field>
                      </>
                    )}

                    {site.runtime === 'nodejs' && (
                      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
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
                            className="font-mono"
                          />
                        </Field>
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
                      </>
                    )}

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
                  {testResult.mode && (
                    <Badge variant="outline" className="h-4 px-1 font-mono text-[10px]">
                      <span>{testResult.mode}</span>
                    </Badge>
                  )}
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
                  {onJumpDriverDiagnostics && (
                    <div>
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        onClick={() => {
                          onOpenChange(false);
                          onJumpDriverDiagnostics();
                        }}
                      >
                        <HugeiconsIcon
                          icon={Wrench01Icon}
                          strokeWidth={2}
                          data-icon="inline-start"
                        />
                        {t('db.jump_driver_diagnostics')}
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
                  disabled={offlineCachedMode || busy || !name.trim()}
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
                  disabled={busy || !name.trim()}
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
    </>
  );
};
