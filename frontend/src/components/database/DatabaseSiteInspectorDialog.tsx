import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Add01Icon,
  Alert02Icon,
  ArrowDown01Icon,
  ArrowRight01Icon,
  CheckmarkCircle02Icon,
  Database02Icon,
  PencilEdit01Icon,
  Plug01Icon,
  Radar01Icon,
  RefreshIcon,
  Wrench01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError, formatErrorHint, type AppError } from '@/api';
import { getEngineMeta } from '@/components/database/dbUtils';
import {
  createScanRequestTracker,
  groupDiscoveredCandidates,
  importUnsavedCandidates,
  isCandidateSaved,
  resolveCandidateSavedConnectionId,
  type SiteInspectorGroupKey,
} from '@/components/database/siteInspectorLogic';
import { EmptyState } from '@/components/empty/EmptyState';
import { FailedState } from '@/components/empty/FailedState';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import { pushToast } from '@/components/ui/toast';
import { useI18n, type I18nKey } from '@/lib/i18n';
import type {
  DatabaseConnection,
  DatabaseConnectionInput,
  DiscoveredDatabaseCandidate,
  Site,
  SiteDatabaseInspectionResult,
} from '@/types';

interface Props {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  site: Site;
  existingConnections: DatabaseConnection[];
  offlineCachedMode: boolean;
  onConnectionCreated: (conn: DatabaseConnection, selectAndConnect: boolean) => void;
  onSelectConnection: (connId: string) => void;
  onEditCandidate: (draft: DatabaseConnectionInput) => void;
  onCreateManual: () => void;
}

const GROUP_LABEL_KEY: Record<SiteInspectorGroupKey, I18nKey> = {
  runtime_pool: 'db.inspector_group_runtime_pool',
  env_var: 'db.inspector_group_env_var',
  config_file: 'db.inspector_group_config_file',
  local_db_file: 'db.inspector_group_local_db_file',
  other: 'db.inspector_group_other',
};

function getGroupLabelKey(groupKey: SiteInspectorGroupKey, runtime: string): I18nKey {
  if (groupKey === 'runtime_pool' && runtime !== 'java') {
    return 'db.inspector_group_runtime_pool_non_java';
  }
  return GROUP_LABEL_KEY[groupKey];
}

function formatCandidateTarget(candidate: DiscoveredDatabaseCandidate): string {
  if (candidate.path) {
    return candidate.path;
  }
  const host = candidate.host || '';
  const port = candidate.port ? `:${candidate.port}` : '';
  const db = candidate.database ? `/${candidate.database}` : '';
  const schema = candidate.schema ? ` (${candidate.schema})` : '';
  const combined = `${host}${port}${db}${schema}`.trim();
  return combined || candidate.suggested_config?.path || '';
}

function getConfidenceBadgeProps(confidence: string): {
  labelKey: I18nKey;
  className: string;
} {
  switch (confidence.toLowerCase()) {
    case 'high':
      return {
        labelKey: 'db.inspector_confidence_high',
        className: 'border-status-ok/40 bg-status-ok/10 text-status-ok',
      };
    case 'low':
      return {
        labelKey: 'db.inspector_confidence_low',
        className: 'border-border bg-muted/60 text-muted-foreground',
      };
    default:
      return {
        labelKey: 'db.inspector_confidence_medium',
        className: 'border-status-warn/40 bg-status-warn/10 text-status-warn',
      };
  }
}

export const DatabaseSiteInspectorDialog: React.FC<Props> = ({
  open,
  onOpenChange,
  site,
  existingConnections,
  offlineCachedMode,
  onConnectionCreated,
  onSelectConnection,
  onEditCandidate,
  onCreateManual,
}) => {
  const { t, locale } = useI18n();
  const [scanning, setScanning] = useState(false);
  const [result, setResult] = useState<SiteDatabaseInspectionResult | null>(null);
  const [scanError, setScanError] = useState<AppError | null>(null);
  const [driversOpen, setDriversOpen] = useState(false);
  const [importingId, setImportingId] = useState<string | null>(null);
  const [importingAll, setImportingAll] = useState(false);
  const [sessionSavedByCandidateId, setSessionSavedByCandidateId] = useState<Map<string, string>>(
    () => new Map()
  );

  const trackerRef = useRef(createScanRequestTracker());
  const openRef = useRef(open);
  openRef.current = open;
  const mountedRef = useRef(true);
  const siteIdRef = useRef(site.id);
  siteIdRef.current = site.id;
  const importGenRef = useRef(0);
  const localeRef = useRef(locale);
  localeRef.current = locale;

  useEffect(() => {
    mountedRef.current = true;
    const tracker = trackerRef.current;
    return () => {
      mountedRef.current = false;
      tracker.cancel();
    };
  }, []);

  const runScan = useCallback(async () => {
    if (offlineCachedMode) return;
    const { seq, signal } = trackerRef.current.begin();
    setScanning(true);
    setScanError(null);
    try {
      const res = await api.inspectSiteDatabases(site.id, undefined, signal);
      if (!mountedRef.current || !openRef.current || !trackerRef.current.isCurrent(seq, signal)) {
        return;
      }
      setResult(res.result);
    } catch (err) {
      if (!mountedRef.current || !openRef.current || !trackerRef.current.isCurrent(seq, signal)) {
        return;
      }
      setScanError(classifyError(err, localeRef.current));
    } finally {
      if (mountedRef.current && trackerRef.current.isCurrent(seq, signal)) {
        setScanning(false);
      }
    }
  }, [offlineCachedMode, site.id]);

  useEffect(() => {
    if (!open) {
      trackerRef.current.cancel();
      setScanning(false);
      setImportingId(null);
      setImportingAll(false);
      return;
    }
    setResult(null);
    setScanError(null);
    setDriversOpen(false);
    setSessionSavedByCandidateId(new Map());
    void runScan();
  }, [open, runScan]);

  const candidates = useMemo(() => result?.candidates ?? [], [result?.candidates]);
  const groupedCandidates = useMemo(() => groupDiscoveredCandidates(candidates), [candidates]);
  const availableDrivers = result?.available_drivers ?? [];
  const warnings = result?.warnings ?? [];

  const unsavedCandidates = useMemo(
    () =>
      candidates.filter(
        (c) => !isCandidateSaved(c, sessionSavedByCandidateId, existingConnections)
      ),
    [candidates, existingConnections, sessionSavedByCandidateId]
  );

  const busy = scanning || importingAll || importingId !== null;
  const importing = importingAll || importingId !== null;

  const handleDialogOpenChange = (nextOpen: boolean) => {
    if (!nextOpen && importing) return;
    onOpenChange(nextOpen);
  };

  const handleImportSingle = async (candidate: DiscoveredDatabaseCandidate) => {
    if (busy || offlineCachedMode) return;
    const targetSiteId = site.id;
    const gen = ++importGenRef.current;
    setImportingId(candidate.id);
    let createdInFlight: DatabaseConnection | null = null;
    try {
      const batch = await importUnsavedCandidates({
        candidates: [candidate],
        existingConnections,
        sessionSavedByCandidateId,
        createConnection: async (input) => {
          const res = await api.createDatabaseConnection(targetSiteId, input);
          createdInFlight = res.connection;
          return res.connection;
        },
        shouldContinue: () => mountedRef.current && siteIdRef.current === targetSiteId,
      });
      const created = batch.firstImported ?? createdInFlight;
      if (created && mountedRef.current && siteIdRef.current === targetSiteId) {
        setSessionSavedByCandidateId((prev) => {
          const next = new Map(prev);
          next.set(candidate.id, created.id);
          return next;
        });
        onConnectionCreated(created, openRef.current);
      }
      if (!mountedRef.current || !openRef.current || gen !== importGenRef.current) return;
      if (created) {
        pushToast(t('db.inspector_toast_imported', { name: created.name }), 'success');
        onOpenChange(false);
      } else if (batch.failed[0]) {
        pushToast(formatErrorHint(batch.failed[0].error), 'error', 4500);
      }
    } finally {
      if (mountedRef.current && gen === importGenRef.current) {
        setImportingId(null);
      }
    }
  };

  const handleBorrowSingle = async (candidate: DiscoveredDatabaseCandidate) => {
    if (busy || offlineCachedMode) return;
    const targetSiteId = site.id;
    const gen = ++importGenRef.current;
    setImportingId(candidate.id);
    try {
      const baseCfg = candidate.suggested_config ?? ({} as DatabaseConnectionInput);
      const borrowInput: DatabaseConnectionInput = {
        ...baseCfg,
        name: baseCfg.name || candidate.name_hint || candidate.id,
        engine: baseCfg.engine || candidate.engine,
        java: {
          ...baseCfg.java,
          driver_class: baseCfg.java?.driver_class || candidate.driver_class,
          driver_libs: baseCfg.java?.driver_libs ?? candidate.driver_libs,
          borrow_from_pool: true,
          pool_locator: candidate.pool_locator ?? baseCfg.java?.pool_locator,
        },
      };
      const res = await api.createDatabaseConnection(targetSiteId, borrowInput);
      const created = res.connection;
      if (mountedRef.current && siteIdRef.current === targetSiteId) {
        setSessionSavedByCandidateId((prev) => {
          const next = new Map(prev);
          next.set(candidate.id, created.id);
          return next;
        });
        onConnectionCreated(created, openRef.current);
      }
      if (!mountedRef.current || !openRef.current || gen !== importGenRef.current) return;
      pushToast(t('db.inspector_toast_imported', { name: created.name }), 'success');
      onOpenChange(false);
    } catch (err) {
      if (mountedRef.current && openRef.current && gen === importGenRef.current) {
        pushToast(formatErrorHint(err), 'error', 4500);
      }
    } finally {
      if (mountedRef.current && gen === importGenRef.current) {
        setImportingId(null);
      }
    }
  };

  const handleImportAllUnsaved = async () => {
    if (busy || offlineCachedMode || unsavedCandidates.length === 0) return;
    const targetSiteId = site.id;
    const gen = ++importGenRef.current;
    setImportingAll(true);
    try {
      const batch = await importUnsavedCandidates({
        candidates: unsavedCandidates,
        existingConnections,
        sessionSavedByCandidateId,
        createConnection: async (input) => {
          const res = await api.createDatabaseConnection(targetSiteId, input);
          if (mountedRef.current && siteIdRef.current === targetSiteId) {
            onConnectionCreated(res.connection, false);
          }
          return res.connection;
        },
        shouldContinue: () =>
          mountedRef.current && openRef.current && siteIdRef.current === targetSiteId,
        onImportedEach: (candidate, created) => {
          if (!mountedRef.current || siteIdRef.current !== targetSiteId) return;
          setSessionSavedByCandidateId((prev) => {
            const next = new Map(prev);
            next.set(candidate.id, created.id);
            return next;
          });
        },
      });
      if (!mountedRef.current || !openRef.current || gen !== importGenRef.current) return;
      if (batch.firstImported) {
        onSelectConnection(batch.firstImported.id);
      }
      if (batch.failed.length > 0) {
        pushToast(
          t('db.inspector_toast_batch_partial', {
            imported: batch.imported.length,
            failed: batch.failed.length,
          }),
          'error',
          4800
        );
      } else if (batch.imported.length > 0) {
        pushToast(
          t('db.inspector_toast_batch_imported', { count: batch.imported.length }),
          'success'
        );
        onOpenChange(false);
      }
    } finally {
      if (mountedRef.current && gen === importGenRef.current) {
        setImportingAll(false);
      }
    }
  };

  const runtimeSummary = [result?.runtime?.language, result?.runtime?.version, result?.runtime?.os]
    .filter(Boolean)
    .join(' · ');

  return (
    <Dialog open={open} onOpenChange={handleDialogOpenChange}>
      <DialogContent
        scrollable={false}
        className="flex max-h-[88vh] flex-col sm:max-w-3xl"
        data-testid="db-site-inspector-dialog"
      >
        <DialogHeader className="gap-2">
          <div className="flex flex-wrap items-start justify-between gap-2 pr-6">
            <div className="flex flex-col gap-1">
              <DialogTitle className="flex items-center gap-2">
                <HugeiconsIcon icon={Radar01Icon} strokeWidth={2} className="size-4 text-primary" />
                <span>{t('db.inspector_title')}</span>
              </DialogTitle>
              <DialogDescription>
                {site.runtime === 'java'
                  ? t('db.inspector_subtitle')
                  : t('db.inspector_subtitle_non_java')}
              </DialogDescription>
            </div>
            <Button
              type="button"
              size="xs"
              variant="outline"
              disabled={busy || offlineCachedMode}
              data-testid="db-inspector-rescan-btn"
              onClick={() => void runScan()}
            >
              {scanning ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
              )}
              {t('db.inspector_rescan')}
            </Button>
          </div>

          {result && (
            <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
              <Badge variant="secondary" className="h-5 px-2 font-mono text-2xs">
                <span>
                  {t('db.inspector_summary', {
                    count: candidates.length,
                    unsaved: unsavedCandidates.length,
                  })}
                </span>
              </Badge>
              {runtimeSummary && (
                <Badge variant="outline" className="h-5 px-2 font-mono text-2xs">
                  <span>{runtimeSummary}</span>
                </Badge>
              )}
              {result.elapsed_ms !== undefined && (
                <span className="font-mono text-2xs">
                  {t('db.inspector_elapsed', { ms: result.elapsed_ms })}
                </span>
              )}
            </div>
          )}
        </DialogHeader>

        <ScrollArea className="min-h-0 flex-1" viewportClassName="flex flex-col gap-4 pr-4">
          {scanning && !result ? (
            <div
              data-testid="db-inspector-loading"
              className="flex min-h-48 flex-col items-center justify-center gap-3 py-8 text-xs text-muted-foreground"
            >
              <Spinner className="size-5" />
              <span>{t('db.inspector_scanning')}</span>
            </div>
          ) : scanError && !result ? (
            <FailedState
              size="card"
              data-testid="db-inspector-error"
              error={scanError}
              title={t('db.inspector_error_title')}
              onRetry={() => void runScan()}
              retrying={scanning}
            />
          ) : (
            <>
              {scanError && result && (
                <Alert variant="destructive" data-testid="db-inspector-error">
                  <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
                  <AlertTitle>{scanError.title}</AlertTitle>
                  <AlertDescription>{scanError.summary}</AlertDescription>
                </Alert>
              )}

              {warnings.length > 0 && (
                <Alert data-testid="db-inspector-warnings">
                  <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
                  <AlertTitle>
                    {t('db.inspector_warnings_title', { count: warnings.length })}
                  </AlertTitle>
                  <AlertDescription>
                    <ul className="mt-1 flex list-disc flex-col gap-1 pl-4 font-mono text-2xs">
                      {warnings.map((w, idx) => (
                        <li key={`${idx}-${w}`}>{w}</li>
                      ))}
                    </ul>
                  </AlertDescription>
                </Alert>
              )}

              {groupedCandidates.length === 0 ? (
                <EmptyState
                  size="card"
                  data-testid="db-inspector-empty"
                  icon={{ name: 'snapshot', tone: 'neutral' }}
                  title={t('db.inspector_empty_title')}
                  description={t('db.inspector_empty_desc')}
                  actions={[
                    {
                      label: t('db.inspector_rescan'),
                      onClick: () => void runScan(),
                      variant: 'secondary',
                      icon: RefreshIcon,
                      disabled: busy || offlineCachedMode,
                    },
                    {
                      label: t('db.new_connection'),
                      onClick: () => {
                        onOpenChange(false);
                        onCreateManual();
                      },
                      variant: 'primary',
                      icon: Add01Icon,
                    },
                  ]}
                />
              ) : (
                <div className="flex flex-col gap-4" data-testid="db-inspector-groups">
                  {groupedCandidates.map((group) => (
                    <section
                      key={group.key}
                      data-testid={`db-inspector-group-${group.key}`}
                      className="flex flex-col gap-2"
                    >
                      <div className="flex items-center justify-between gap-2 border-b border-border/70 pb-1">
                        <h3 className="text-xs font-semibold text-foreground">
                          {t(getGroupLabelKey(group.key, site.runtime))}
                        </h3>
                        <Badge variant="secondary" className="h-4 px-2 font-mono text-3xs">
                          <span>{group.candidates.length}</span>
                        </Badge>
                      </div>

                      <div className="flex flex-col gap-2">
                        {group.candidates.map((candidate) => {
                          const engineMeta = getEngineMeta(candidate.engine);
                          const confidenceBadge = getConfidenceBadgeProps(candidate.confidence);
                          const saved = isCandidateSaved(
                            candidate,
                            sessionSavedByCandidateId,
                            existingConnections
                          );
                          const matchedId = resolveCandidateSavedConnectionId(
                            candidate,
                            sessionSavedByCandidateId,
                            existingConnections
                          );
                          const targetStr = formatCandidateTarget(candidate);
                          const urlValue =
                            candidate.url || candidate.suggested_config?.url_override || '';
                          const connStrValue =
                            candidate.connection_string ||
                            candidate.suggested_config?.connection_string_override ||
                            '';
                          const usernameValue =
                            candidate.username ?? candidate.suggested_config?.username ?? '';
                          const passwordValue =
                            candidate.password ?? candidate.suggested_config?.password ?? '';
                          const driverClassValue =
                            candidate.driver_class ||
                            candidate.suggested_config?.java?.driver_class ||
                            '';
                          const driverLibs =
                            candidate.driver_libs && candidate.driver_libs.length > 0
                              ? candidate.driver_libs
                              : (candidate.suggested_config?.java?.driver_libs ?? []);
                          const propertiesEntries = Object.entries(
                            candidate.properties ?? candidate.suggested_config?.properties ?? {}
                          );
                          const isImportingThis = importingId === candidate.id;

                          return (
                            <div
                              key={candidate.id}
                              data-testid={`db-inspector-candidate-${candidate.id}`}
                              className="flex flex-col gap-2 rounded-2xl border border-border bg-card p-3"
                            >
                              <div className="flex flex-wrap items-start justify-between gap-2">
                                <div className="flex min-w-0 flex-1 flex-col gap-1">
                                  <div className="flex flex-wrap items-center gap-2">
                                    <Badge
                                      variant="secondary"
                                      className="h-5 px-2 font-mono text-3xs"
                                    >
                                      <span>{engineMeta.shortLabel}</span>
                                    </Badge>
                                    <span className="truncate text-xs font-semibold text-foreground">
                                      {candidate.name_hint ||
                                        candidate.suggested_config?.name ||
                                        candidate.id}
                                    </span>
                                    <Badge
                                      variant="outline"
                                      className={cn('h-5 px-2 text-3xs', confidenceBadge.className)}
                                    >
                                      <span>{t(confidenceBadge.labelKey)}</span>
                                    </Badge>
                                    {candidate.pool_type && (
                                      <Badge
                                        variant="outline"
                                        className="h-5 px-2 font-mono text-3xs"
                                      >
                                        <span>{candidate.pool_type}</span>
                                      </Badge>
                                    )}
                                    {candidate.decrypted_via && (
                                      <Badge
                                        variant="success"
                                        className="h-5 px-2 font-mono text-3xs"
                                        data-testid={`db-inspector-decrypted-badge-${candidate.id}`}
                                      >
                                        <span>
                                          {t('db.inspector_decrypted_via', {
                                            method: candidate.decrypted_via,
                                          })}
                                        </span>
                                      </Badge>
                                    )}
                                    {(candidate.borrowable || candidate.pool_locator) && (
                                      <Badge
                                        variant="info"
                                        className="h-5 px-2 font-mono text-3xs"
                                        data-testid={`db-inspector-borrowable-badge-${candidate.id}`}
                                      >
                                        <span>{t('db.inspector_borrowable_badge')}</span>
                                      </Badge>
                                    )}
                                    {saved && (
                                      <Badge
                                        variant="outline"
                                        data-testid={`db-inspector-saved-badge-${candidate.id}`}
                                        className="h-5 border-status-ok/40 bg-status-ok/10 px-2 text-3xs text-status-ok"
                                      >
                                        <HugeiconsIcon
                                          icon={CheckmarkCircle02Icon}
                                          strokeWidth={2}
                                          className="mr-1 size-3"
                                        />
                                        <span>{t('db.inspector_already_added')}</span>
                                      </Badge>
                                    )}
                                  </div>
                                  <div className="flex flex-wrap items-center gap-2 font-mono text-2xs text-muted-foreground">
                                    <span className="rounded-sm bg-muted px-1 py-1 text-3xs">
                                      {candidate.source_type}
                                    </span>
                                    <span className="break-all">{candidate.source_detail}</span>
                                  </div>
                                </div>

                                <div className="flex shrink-0 items-center gap-2">
                                  {saved ? (
                                    matchedId && (
                                      <Button
                                        type="button"
                                        size="xs"
                                        variant="outline"
                                        data-testid={`db-inspector-switch-${candidate.id}`}
                                        onClick={() => {
                                          onSelectConnection(matchedId);
                                          onOpenChange(false);
                                        }}
                                      >
                                        <HugeiconsIcon
                                          icon={Database02Icon}
                                          strokeWidth={2}
                                          data-icon="inline-start"
                                        />
                                        {t('db.inspector_switch_conn')}
                                      </Button>
                                    )
                                  ) : (
                                    <>
                                      <Button
                                        type="button"
                                        size="xs"
                                        variant="outline"
                                        disabled={busy}
                                        data-testid={`db-inspector-edit-${candidate.id}`}
                                        onClick={() => {
                                          onOpenChange(false);
                                          const baseCfg = candidate.suggested_config;
                                          onEditCandidate(
                                            candidate.pool_locator
                                              ? {
                                                  ...baseCfg,
                                                  java: {
                                                    ...baseCfg.java,
                                                    pool_locator:
                                                      baseCfg.java?.pool_locator ??
                                                      candidate.pool_locator,
                                                  },
                                                }
                                              : baseCfg
                                          );
                                        }}
                                      >
                                        <HugeiconsIcon
                                          icon={PencilEdit01Icon}
                                          strokeWidth={2}
                                          data-icon="inline-start"
                                        />
                                        {t('common.edit')}
                                      </Button>
                                      {(candidate.borrowable || candidate.pool_locator) && (
                                        <Button
                                          type="button"
                                          size="xs"
                                          variant="secondary"
                                          disabled={busy || offlineCachedMode}
                                          data-testid={`db-inspector-borrow-${candidate.id}`}
                                          onClick={() => void handleBorrowSingle(candidate)}
                                        >
                                          {isImportingThis ? (
                                            <Spinner data-icon="inline-start" />
                                          ) : (
                                            <HugeiconsIcon
                                              icon={Database02Icon}
                                              strokeWidth={2}
                                              data-icon="inline-start"
                                            />
                                          )}
                                          {t('db.inspector_borrow_btn')}
                                        </Button>
                                      )}
                                      <Button
                                        type="button"
                                        size="xs"
                                        variant="default"
                                        disabled={busy || offlineCachedMode}
                                        data-testid={`db-inspector-import-${candidate.id}`}
                                        onClick={() => void handleImportSingle(candidate)}
                                      >
                                        {isImportingThis ? (
                                          <Spinner data-icon="inline-start" />
                                        ) : (
                                          <HugeiconsIcon
                                            icon={Plug01Icon}
                                            strokeWidth={2}
                                            data-icon="inline-start"
                                          />
                                        )}
                                        {t('db.inspector_import_connect')}
                                      </Button>
                                    </>
                                  )}
                                </div>
                              </div>

                              {/* Full plaintext connection details per Full-Visibility / No-Redaction Policy */}
                              <dl className="grid grid-cols-1 gap-x-4 gap-y-1 rounded-md border border-border/70 bg-muted/20 px-3 py-2 text-2xs sm:grid-cols-2">
                                {targetStr && (
                                  <div className="flex min-w-0 flex-col gap-1">
                                    <dt className="text-3xs font-medium text-muted-foreground">
                                      {t('db.inspector_field_target')}
                                    </dt>
                                    <dd className="break-all font-mono text-foreground select-text">
                                      {targetStr}
                                    </dd>
                                  </div>
                                )}
                                {usernameValue && (
                                  <div className="flex min-w-0 flex-col gap-1">
                                    <dt className="text-3xs font-medium text-muted-foreground">
                                      {t('db.inspector_field_username')}
                                    </dt>
                                    <dd className="break-all font-mono text-foreground select-text">
                                      {usernameValue}
                                    </dd>
                                  </div>
                                )}
                                {passwordValue !== '' && (
                                  <div className="flex min-w-0 flex-col gap-1">
                                    <dt className="text-3xs font-medium text-muted-foreground">
                                      {t('db.inspector_field_password')}
                                    </dt>
                                    <dd
                                      data-testid={`db-inspector-password-${candidate.id}`}
                                      className="break-all font-mono text-foreground select-text"
                                    >
                                      {passwordValue}
                                    </dd>
                                  </div>
                                )}
                                {candidate.raw_encrypted_value && (
                                  <div className="flex min-w-0 flex-col gap-1 sm:col-span-2">
                                    <dt className="text-3xs font-medium text-muted-foreground">
                                      {t('db.inspector_decrypted_via', {
                                        method: candidate.decrypted_via || 'cipher',
                                      })}
                                    </dt>
                                    <dd
                                      data-testid={`db-inspector-raw-encrypted-${candidate.id}`}
                                      className="break-all font-mono text-muted-foreground select-text"
                                    >
                                      {t('db.inspector_raw_encrypted', {
                                        raw: candidate.raw_encrypted_value,
                                      })}
                                    </dd>
                                  </div>
                                )}
                                {candidate.pool_locator && (
                                  <div className="flex min-w-0 flex-col gap-1 sm:col-span-2">
                                    <dt className="text-3xs font-medium text-muted-foreground">
                                      {t('db.conn_pool_locator_title')}
                                    </dt>
                                    <dd className="break-all font-mono text-foreground select-text">
                                      {[
                                        candidate.pool_locator.bean_name &&
                                          `bean=${candidate.pool_locator.bean_name}`,
                                        candidate.pool_locator.pool_class &&
                                          `pool=${candidate.pool_locator.pool_class}`,
                                        candidate.pool_locator.context_label &&
                                          `ctx=${candidate.pool_locator.context_label}`,
                                        candidate.pool_locator.jdbc_url &&
                                          `url=${candidate.pool_locator.jdbc_url}`,
                                      ]
                                        .filter(Boolean)
                                        .join(' · ')}
                                    </dd>
                                  </div>
                                )}
                                {urlValue && (
                                  <div className="flex min-w-0 flex-col gap-1 sm:col-span-2">
                                    <dt className="text-3xs font-medium text-muted-foreground">
                                      {t('db.inspector_field_url')}
                                    </dt>
                                    <dd className="break-all font-mono text-foreground select-text">
                                      {urlValue}
                                    </dd>
                                  </div>
                                )}
                                {connStrValue && connStrValue !== urlValue && (
                                  <div className="flex min-w-0 flex-col gap-1 sm:col-span-2">
                                    <dt className="text-3xs font-medium text-muted-foreground">
                                      {t('db.inspector_field_conn_string')}
                                    </dt>
                                    <dd className="break-all font-mono text-foreground select-text">
                                      {connStrValue}
                                    </dd>
                                  </div>
                                )}
                                {driverClassValue && (
                                  <div className="flex min-w-0 flex-col gap-1">
                                    <dt className="text-3xs font-medium text-muted-foreground">
                                      {t('db.inspector_field_driver')}
                                    </dt>
                                    <dd className="break-all font-mono text-foreground select-text">
                                      {driverClassValue}
                                    </dd>
                                  </div>
                                )}
                                {driverLibs.length > 0 && (
                                  <div className="flex min-w-0 flex-col gap-1 sm:col-span-2">
                                    <dt className="text-3xs font-medium text-muted-foreground">
                                      {t('db.inspector_field_driver_libs')}
                                    </dt>
                                    <dd className="break-all font-mono text-foreground select-text">
                                      {driverLibs.join(', ')}
                                    </dd>
                                  </div>
                                )}
                                {propertiesEntries.length > 0 && (
                                  <div className="flex min-w-0 flex-col gap-1 sm:col-span-2">
                                    <dt className="text-3xs font-medium text-muted-foreground">
                                      {t('db.inspector_field_properties')}
                                    </dt>
                                    <dd className="break-all font-mono text-foreground select-text">
                                      {propertiesEntries.map(([k, v]) => `${k}=${v}`).join('; ')}
                                    </dd>
                                  </div>
                                )}
                              </dl>
                            </div>
                          );
                        })}
                      </div>
                    </section>
                  ))}
                </div>
              )}

              {availableDrivers.length > 0 && (
                <div className="flex flex-col gap-2 rounded-lg border border-border bg-muted/15 p-3">
                  <button
                    type="button"
                    data-testid="db-inspector-drivers-toggle"
                    className="flex items-center justify-between text-left text-xs font-medium text-foreground"
                    onClick={() => setDriversOpen((v) => !v)}
                  >
                    <span className="flex items-center gap-2">
                      <HugeiconsIcon
                        icon={driversOpen ? ArrowDown01Icon : ArrowRight01Icon}
                        strokeWidth={2}
                        className="size-4"
                      />
                      <HugeiconsIcon
                        icon={Wrench01Icon}
                        strokeWidth={2}
                        className="size-4 text-muted-foreground"
                      />
                      <span>
                        {t('db.inspector_drivers_title', { count: availableDrivers.length })}
                      </span>
                    </span>
                  </button>

                  {driversOpen && (
                    <div
                      data-testid="db-inspector-drivers-list"
                      className="flex flex-col gap-2 pt-1"
                    >
                      {availableDrivers.map((drv, idx) => (
                        <div
                          key={`${idx}-${drv.driver_class || drv.provider || drv.backend || drv.jar_path || idx}`}
                          className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border/60 bg-background px-3 py-2 font-mono text-2xs"
                        >
                          <div className="flex min-w-0 flex-col gap-1">
                            {drv.driver_class && (
                              <span className="break-all font-medium text-foreground">
                                {drv.driver_class}
                              </span>
                            )}
                            {drv.provider && (
                              <span className="break-all text-foreground">
                                {t('db.inspector_field_provider')}: {drv.provider}
                              </span>
                            )}
                            {drv.backend && (
                              <span className="break-all text-foreground">
                                {t('db.inspector_field_backend')}: {drv.backend}
                              </span>
                            )}
                            {drv.jar_path && (
                              <span className="break-all text-3xs text-muted-foreground">
                                {drv.jar_path}
                              </span>
                            )}
                          </div>
                          {drv.engine_hint && (
                            <Badge variant="outline" className="h-4 px-2 font-mono text-3xs">
                              <span>{drv.engine_hint}</span>
                            </Badge>
                          )}
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              )}
            </>
          )}
        </ScrollArea>

        <DialogFooter className="flex-wrap justify-between gap-2 border-t border-border pt-3">
          <div>
            {unsavedCandidates.length > 0 && (
              <Button
                type="button"
                size="sm"
                variant="default"
                disabled={busy || offlineCachedMode}
                data-testid="db-inspector-import-all-btn"
                onClick={() => void handleImportAllUnsaved()}
              >
                {importingAll ? (
                  <>
                    <Spinner data-icon="inline-start" />
                    {t('db.inspector_importing')}
                  </>
                ) : (
                  <>
                    <HugeiconsIcon icon={Add01Icon} strokeWidth={2} data-icon="inline-start" />
                    {t('db.inspector_import_all', { count: unsavedCandidates.length })}
                  </>
                )}
              </Button>
            )}
          </div>
          <Button type="button" size="sm" variant="ghost" onClick={() => onOpenChange(false)}>
            {t('common.close')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
};
