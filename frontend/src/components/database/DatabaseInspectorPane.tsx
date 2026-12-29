import React, { useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Copy01Icon,
  Download01Icon,
  RefreshIcon,
  Search01Icon,
  Upload01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api } from '@/api';
import type { SelectedGridCell } from '@/components/database/DatabaseDataGrid';
import {
  base64ToBytes,
  cellToPlainText,
  detectImageMimeFromBase64,
  detectMarkupMode,
  formatBase64HexDump,
  isBinaryCell,
  tryParseJsonString,
} from '@/components/database/dbUtils';
import { formatBytes } from '@/components/diagnostics/formatters';
import { EmptyState } from '@/components/empty/EmptyState';
import { JsonTreeView } from '@/components/http-repeater/JsonTreeView';
import { MarkupCodeView } from '@/components/http-repeater/MarkupCodeView';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Spinner } from '@/components/ui/spinner';
import { Textarea } from '@/components/ui/textarea';
import { pushToast } from '@/components/ui/toast';
import type { SiteTransfersController } from '@/hooks/useSiteTransfers';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import { saveBlobWithPicker } from '@/lib/saveFile';
import type {
  DatabaseCapabilities,
  DatabaseCellValue,
  DatabaseConnection,
  DatabaseInspectionResult,
  DatabaseServerInfo,
  Site,
} from '@/types';

export type DatabaseInspectorTab = 'record' | 'payload' | 'diagnostics';

export interface NormalizedDiagnosticBackend {
  key: string;
  label: string;
  version?: string;
  available: boolean;
}

export interface NormalizedDiagnosticCandidate {
  key: string;
  label: string;
  loaded: boolean;
}

function readDiagnosticString(item: unknown, keys: readonly string[]): string {
  if (!item || typeof item !== 'object') return '';
  const record = item as Record<string, unknown>;
  for (const key of keys) {
    const val = record[key];
    if (typeof val === 'string' && val.trim()) {
      return val.trim();
    }
  }
  return '';
}

export function normalizeDiagnosticLists(inspection: DatabaseInspectionResult | null): {
  backends: NormalizedDiagnosticBackend[];
  candidates: NormalizedDiagnosticCandidate[];
} {
  if (!inspection) return { backends: [], candidates: [] };
  const rawRecord = inspection as DatabaseInspectionResult & {
    providers?: Array<Record<string, unknown>>;
  };
  const backendMap = new Map<string, NormalizedDiagnosticBackend>();
  const rawBackends: unknown[] = [
    ...(inspection.backends ?? []),
    ...(Array.isArray(rawRecord.providers) ? rawRecord.providers : []),
  ];
  rawBackends.forEach((entry, idx) => {
    const rec = entry as Record<string, unknown>;
    const label = readDiagnosticString(rec, [
      'name',
      'backend',
      'driver',
      'invariant',
      'provider',
      'id',
    ]);
    const version = readDiagnosticString(rec, ['version']);
    const available =
      typeof rec.available === 'boolean'
        ? rec.available
        : typeof rec.loaded === 'boolean'
          ? rec.loaded
          : true;
    const displayLabel = label || (version ? `#${idx + 1}` : '');
    if (!displayLabel) return;
    const dedupeKey = displayLabel.toLowerCase();
    const existing = backendMap.get(dedupeKey);
    if (!existing) {
      backendMap.set(dedupeKey, {
        key: `${dedupeKey}-${idx}`,
        label: displayLabel,
        version: version || undefined,
        available,
      });
    } else if (!existing.available && available) {
      backendMap.set(dedupeKey, {
        ...existing,
        version: version || existing.version,
        available: true,
      });
    }
  });

  const candidateMap = new Map<string, NormalizedDiagnosticCandidate>();
  (inspection.candidates ?? []).forEach((cand, idx) => {
    const rec = cand as unknown as Record<string, unknown>;
    const label = readDiagnosticString(rec, ['driver', 'backend', 'invariant', 'name', 'provider']);
    if (!label) return;
    const dedupeKey = label.toLowerCase();
    // Avoid duplicate rows when backends/providers already contain the exact same driver entry.
    if (backendMap.has(dedupeKey)) return;
    const loaded =
      typeof rec.loaded === 'boolean'
        ? rec.loaded
        : typeof rec.available === 'boolean'
          ? rec.available
          : false;
    const existing = candidateMap.get(dedupeKey);
    if (!existing || (!existing.loaded && loaded)) {
      candidateMap.set(dedupeKey, {
        key: `${dedupeKey}-${idx}`,
        label,
        loaded,
      });
    }
  });

  return {
    backends: Array.from(backendMap.values()),
    candidates: Array.from(candidateMap.values()),
  };
}

export interface DatabaseDiagnosticsContentProps {
  site: Site;
  server?: DatabaseServerInfo | null;
  capabilities?: DatabaseCapabilities | null;
  inspection: DatabaseInspectionResult | null;
  inspectingDrivers: boolean;
  offlineCachedMode: boolean;
  transfers?: SiteTransfersController;
  suppressUploadedToast?: boolean;
  onInspectDrivers: () => void;
  onDriverJarUploaded?: (remotePath: string) => Promise<void> | void;
}

export const DatabaseDiagnosticsContent: React.FC<DatabaseDiagnosticsContentProps> = ({
  site,
  server = null,
  capabilities = null,
  inspection,
  inspectingDrivers,
  offlineCachedMode,
  transfers,
  suppressUploadedToast = false,
  onInspectDrivers,
  onDriverJarUploaded,
}) => {
  const { t } = useI18n();
  const [driverUploadDir, setDriverUploadDir] = useState('/tmp/noone-drivers');
  const [uploadingJar, setUploadingJar] = useState(false);
  const jarInputRef = useRef<HTMLInputElement | null>(null);
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const waitForUploadCompletion = async (
    taskId: string
  ): Promise<'completed' | 'failed' | 'canceled' | 'unmounted'> => {
    const deadline = Date.now() + 120_000;
    while (mountedRef.current && Date.now() < deadline) {
      const { transfer } = await api.getFileTransfer(site.id, taskId);
      if (!mountedRef.current) return 'unmounted';
      if (transfer.status === 'completed') return 'completed';
      if (transfer.status === 'failed') {
        throw new Error(transfer.error_message || transfer.error_code || 'upload_failed');
      }
      if (transfer.status === 'canceled') return 'canceled';
      await new Promise((resolve) => window.setTimeout(resolve, 300));
    }
    if (!mountedRef.current) return 'unmounted';
    throw new Error('upload_timeout');
  };

  const handleJarFileSelected = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file || !transfers) return;
    const baseDir = driverUploadDir.trim().replace(/\/+$/, '') || '/tmp/noone-drivers';
    const remotePath = `${baseDir}/${file.name}`;
    setUploadingJar(true);
    try {
      const created = await transfers.enqueueUploads([{ remotePath, file, overwrite: true }]);
      if (!created.length) return;
      const task = created[0];
      const status =
        task.status === 'completed'
          ? 'completed'
          : task.status === 'canceled'
            ? 'canceled'
            : task.status === 'failed'
              ? (() => {
                  throw new Error(task.error_message || task.error_code || 'upload_failed');
                })()
              : await waitForUploadCompletion(task.id);
      if (status === 'unmounted') return;
      if (status === 'canceled') {
        pushToast(t('db.driver_jar_upload_cancelled'), 'info');
        return;
      }
      if (!suppressUploadedToast) {
        pushToast(t('db.driver_jar_uploaded', { path: remotePath }), 'success');
      }
      await onDriverJarUploaded?.(remotePath);
    } catch (err) {
      if (!mountedRef.current) return;
      const reason = err instanceof Error ? err.message : String(err);
      pushToast(t('db.driver_jar_upload_failed', { reason }), 'error', 4800);
    } finally {
      if (mountedRef.current) {
        setUploadingJar(false);
      }
    }
  };

  const capabilityEntries = useMemo(() => {
    if (!capabilities) return [];
    return [
      {
        key: 'transactions_interactive',
        label: t('db.cap_tx_interactive'),
        on: Boolean(capabilities.transactions_interactive),
      },
      {
        key: 'transactions_batch',
        label: t('db.cap_tx_batch'),
        on: Boolean(capabilities.transactions_batch),
      },
      { key: 'cursors', label: t('db.cap_cursors'), on: Boolean(capabilities.cursors) },
      { key: 'cancel', label: t('db.cap_cancel'), on: Boolean(capabilities.cancel) },
      { key: 'ddl_extract', label: t('db.cap_ddl'), on: Boolean(capabilities.ddl_extract) },
      {
        key: 'structured_mutate',
        label: t('db.cap_mutate'),
        on: capabilities.structured_mutate !== false,
      },
      {
        key: 'read_only_session',
        label: t('db.cap_readonly'),
        on: Boolean(capabilities.read_only_session),
      },
    ];
  }, [capabilities, t]);

  return (
    <ScrollArea
      className="min-h-0 flex-1"
      viewportClassName="flex flex-col gap-4 p-3 pr-4 text-xs"
      data-testid="db-inspector-diagnostics-view"
    >
      <div className="flex items-center justify-between gap-2">
        <span className="font-semibold text-foreground">{t('db.diag_environment')}</span>
        <Button
          type="button"
          size="xs"
          variant="outline"
          disabled={offlineCachedMode || inspectingDrivers}
          data-testid="db-inspector-inspect-drivers-btn"
          onClick={onInspectDrivers}
        >
          {inspectingDrivers ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
          )}
          {t('db.diag_recheck')}
        </Button>
      </div>

      {server && (
        <div className="flex flex-col gap-2 rounded-2xl border border-border bg-card p-3">
          <div className="flex items-center justify-between gap-3">
            <span className="shrink-0 whitespace-nowrap text-muted-foreground">
              {t('db.diag_server')}
            </span>
            <span className="min-w-0 truncate text-right font-mono text-foreground">
              {[server.product, server.version].filter(Boolean).join(' ') || '—'}
            </span>
          </div>
          <div className="flex items-center justify-between gap-3">
            <span className="shrink-0 whitespace-nowrap text-muted-foreground">
              {t('db.diag_driver')}
            </span>
            <span className="min-w-0 truncate text-right font-mono text-foreground">
              {[server.driver, server.driver_version].filter(Boolean).join(' ') ||
                server.backend ||
                '—'}
            </span>
          </div>
        </div>
      )}

      {capabilityEntries.length > 0 && (
        <div className="flex flex-col gap-2">
          <span className="font-medium text-foreground">{t('db.diag_capabilities')}</span>
          <div className="flex flex-wrap gap-1">
            {capabilityEntries.map((cap) => (
              <Badge
                key={cap.key}
                variant={cap.on ? 'secondary' : 'outline'}
                className={cn(
                  'h-5 px-2 font-mono text-3xs',
                  cap.on ? 'text-status-ok' : 'text-muted-foreground opacity-60'
                )}
              >
                <span>{cap.label}</span>
              </Badge>
            ))}
          </div>
        </div>
      )}

      {inspection &&
        (() => {
          const { backends: normalizedBackends, candidates: normalizedCandidates } =
            normalizeDiagnosticLists(inspection);
          return (
            <div className="flex flex-col gap-3">
              {inspection.runtime && (
                <div className="flex flex-col gap-1 rounded-lg border border-border bg-muted/20 p-3 font-mono text-2xs">
                  <div>
                    {inspection.runtime.language} {inspection.runtime.version}
                    {inspection.runtime.bits !== undefined
                      ? ` (${t('db.diag_process_bits', { bits: inspection.runtime.bits })})`
                      : inspection.runtime.arch
                        ? ` (${inspection.runtime.arch})`
                        : ''}
                  </div>
                  {inspection.runtime.class_major !== undefined && (
                    <div className="text-muted-foreground">
                      {t('db.diag_jvm_major', { major: inspection.runtime.class_major })}
                    </div>
                  )}
                </div>
              )}

              {normalizedBackends.length > 0 && (
                <div className="flex flex-col gap-1">
                  <span className="font-medium text-foreground">{t('db.diag_backends')}</span>
                  {normalizedBackends.map((be) => (
                    <div
                      key={be.key}
                      className="flex items-center justify-between gap-2 rounded-md border border-border/70 px-2 py-1 font-mono text-2xs"
                    >
                      <span className="min-w-0 truncate">
                        {be.label}
                        {be.version ? ` ${be.version}` : ''}
                      </span>
                      <Badge
                        variant={be.available ? 'secondary' : 'outline'}
                        className="h-4 shrink-0 px-1 text-3xs"
                      >
                        <span>{be.available ? t('db.loaded') : t('db.missing')}</span>
                      </Badge>
                    </div>
                  ))}
                </div>
              )}

              {inspection.warnings && inspection.warnings.length > 0 && (
                <div className="flex flex-col gap-1 rounded-md border border-status-warn/40 bg-status-warn/10 p-2 text-2xs text-status-warn">
                  <span className="font-medium">{t('db.diag_warnings')}</span>
                  {inspection.warnings.map((warn, idx) => (
                    <div key={idx} className="break-words">
                      {warn}
                    </div>
                  ))}
                </div>
              )}

              {inspection.jars && inspection.jars.length > 0 && (
                <div className="flex flex-col gap-2">
                  <span className="font-medium text-foreground">{t('db.diag_jars')}</span>
                  {inspection.jars.map((jar) => (
                    <div
                      key={jar.path}
                      className="flex flex-col gap-1 rounded-2xl border border-border bg-card p-3 font-mono text-2xs"
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="truncate font-medium text-foreground">{jar.path}</span>
                        <Badge
                          variant={jar.compatible ? 'secondary' : 'destructive'}
                          className="h-4 shrink-0 px-1 text-3xs"
                        >
                          <span>{jar.compatible ? t('db.compatible') : t('db.incompatible')}</span>
                        </Badge>
                      </div>
                      {jar.services && jar.services.length > 0 && (
                        <div className="truncate text-muted-foreground">
                          {jar.services.join(', ')}
                        </div>
                      )}
                      {jar.errors && jar.errors.length > 0 && (
                        <div className="text-destructive">{jar.errors.join('; ')}</div>
                      )}
                    </div>
                  ))}
                </div>
              )}

              {normalizedCandidates.length > 0 && (
                <div className="flex flex-col gap-1">
                  <span className="font-medium text-foreground">{t('db.diag_candidates')}</span>
                  {normalizedCandidates.map((cand) => (
                    <div
                      key={cand.key}
                      className="flex items-center justify-between gap-2 rounded-md border border-border/70 px-2 py-1 font-mono text-2xs"
                    >
                      <span className="min-w-0 truncate">{cand.label}</span>
                      <Badge
                        variant={cand.loaded ? 'secondary' : 'outline'}
                        className="h-4 shrink-0 px-1 text-3xs"
                      >
                        <span>{cand.loaded ? t('db.loaded') : t('db.missing')}</span>
                      </Badge>
                    </div>
                  ))}
                </div>
              )}
            </div>
          );
        })()}

      {site.runtime === 'java' && transfers && !offlineCachedMode && (
        <div
          className="flex flex-col gap-2 rounded-2xl border border-border bg-card p-3"
          data-testid="db-driver-upload-box"
        >
          <span className="font-medium text-foreground">{t('db.driver_upload_title')}</span>
          <p className="text-2xs text-muted-foreground">{t('db.driver_upload_desc')}</p>
          <Input
            size="sm"
            value={driverUploadDir}
            onChange={(e) => setDriverUploadDir(e.target.value)}
            aria-label={t('db.driver_dir_label')}
            placeholder="/tmp/noone-drivers"
            className="h-7 font-mono text-xs"
            data-testid="db-driver-upload-dir-input"
          />
          <input
            ref={jarInputRef}
            type="file"
            accept=".jar"
            className="hidden"
            onChange={handleJarFileSelected}
          />
          <Button
            type="button"
            size="xs"
            variant="outline"
            disabled={uploadingJar}
            data-testid="db-driver-upload-jar-btn"
            onClick={() => jarInputRef.current?.click()}
          >
            {uploadingJar ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <HugeiconsIcon icon={Upload01Icon} strokeWidth={2} data-icon="inline-start" />
            )}
            {t('db.driver_upload_action')}
          </Button>
        </div>
      )}
    </ScrollArea>
  );
};

interface Props {
  width: number;
  site: Site;
  activeTab: DatabaseInspectorTab;
  connection: DatabaseConnection | null;
  server: DatabaseServerInfo | null;
  capabilities: DatabaseCapabilities | null;
  inspection: DatabaseInspectionResult | null;
  inspectingDrivers: boolean;
  selectedCell: SelectedGridCell | null;
  editable: boolean;
  offlineCachedMode: boolean;
  transfers?: SiteTransfersController;
  onChangeTab: (tab: DatabaseInspectorTab) => void;
  onEditField?: (colName: string, nextValue: DatabaseCellValue) => void;
  onInspectDrivers: () => void;
  onDriverJarUploaded?: (remotePath: string) => Promise<void> | void;
}

export const DatabaseInspectorPane: React.FC<Props> = ({
  width,
  site,
  activeTab,
  server,
  capabilities,
  inspection,
  inspectingDrivers,
  selectedCell,
  editable,
  offlineCachedMode,
  transfers,
  onChangeTab,
  onEditField,
  onInspectDrivers,
  onDriverJarUploaded,
}) => {
  const { t } = useI18n();
  const [fieldFilter, setFieldFilter] = useState('');
  const [payloadSearch, setPayloadSearch] = useState('');

  const [imageUrl, setImageUrl] = useState<string | null>(null);
  const [binaryMode, setBinaryMode] = useState<'image' | 'hex'>('image');

  const binaryCell = selectedCell && isBinaryCell(selectedCell.value) ? selectedCell.value : null;
  const detectedImageMime = useMemo(
    () => (binaryCell ? detectImageMimeFromBase64(binaryCell.$bin) : null),
    [binaryCell]
  );

  useEffect(() => {
    if (!binaryCell || !detectedImageMime) {
      setImageUrl(null);
      return;
    }
    const bytes = base64ToBytes(binaryCell.$bin);
    const blob = new Blob([bytes.buffer as ArrayBuffer], { type: detectedImageMime });
    const url = URL.createObjectURL(blob);
    setImageUrl(url);
    setBinaryMode('image');
    return () => {
      URL.revokeObjectURL(url);
    };
  }, [binaryCell, detectedImageMime]);

  const recordEntries = useMemo(() => {
    if (!selectedCell?.row) return [];
    const q = fieldFilter.trim().toLowerCase();
    return Object.entries(selectedCell.row).filter(([k]) => !q || k.toLowerCase().includes(q));
  }, [fieldFilter, selectedCell]);

  const payloadString = useMemo(() => {
    if (!selectedCell || selectedCell.value === null || isBinaryCell(selectedCell.value)) {
      return '';
    }
    return String(selectedCell.value);
  }, [selectedCell]);

  const parsedJson = useMemo(() => tryParseJsonString(payloadString), [payloadString]);
  const markupMode = useMemo(() => detectMarkupMode(payloadString), [payloadString]);
  const hexDump = useMemo(
    () => (binaryCell ? formatBase64HexDump(binaryCell.$bin) : ''),
    [binaryCell]
  );

  const handleCopyRowJson = () => {
    if (!selectedCell?.row) return;
    void copyText(JSON.stringify(selectedCell.row, null, 2)).then((ok) => {
      pushToast(ok ? t('common.copied') : t('common.copy_failed'), ok ? 'success' : 'error');
    });
  };

  const handleDownloadBinary = () => {
    if (!binaryCell || !selectedCell) return;
    const bytes = base64ToBytes(binaryCell.$bin);
    const ext = detectedImageMime
      ? detectedImageMime.split('/')[1]?.replace('+xml', '') || 'bin'
      : 'bin';
    const blob = new Blob([bytes.buffer as ArrayBuffer], {
      type: detectedImageMime || 'application/octet-stream',
    });
    void saveBlobWithPicker(`${selectedCell.column.name}.${ext}`, blob);
  };

  return (
    <aside
      style={{ width }}
      data-testid="db-inspector-pane"
      className="flex min-h-0 shrink-0 flex-col border-l border-border bg-muted/10 select-text"
    >
      <div className="flex shrink-0 items-center justify-between gap-2 border-b border-border/70 p-2">
        <SegmentedControl
          size="sm"
          value={activeTab}
          onValueChange={onChangeTab}
          className="w-full"
          aria-label={t('db.inspector_tabs_aria')}
        >
          <SegmentedControlItem
            value="record"
            className="flex-1"
            data-testid="db-inspector-tab-record"
          >
            {t('db.inspector_record')}
          </SegmentedControlItem>
          <SegmentedControlItem
            value="payload"
            className="flex-1"
            data-testid="db-inspector-tab-payload"
          >
            {t('db.inspector_payload')}
          </SegmentedControlItem>
          <SegmentedControlItem
            value="diagnostics"
            className="flex-1"
            data-testid="db-inspector-tab-diagnostics"
          >
            {t('db.inspector_diagnostics')}
          </SegmentedControlItem>
        </SegmentedControl>
      </div>

      {activeTab === 'record' && (
        <div
          className="flex min-h-0 flex-1 flex-col overflow-hidden"
          data-testid="db-inspector-record-view"
        >
          {!selectedCell ? (
            <div className="flex flex-1 items-center justify-center p-4">
              <EmptyState
                size="card"
                icon={{ name: 'log', tone: 'neutral' }}
                title={t('db.inspector_no_row')}
              />
            </div>
          ) : (
            <>
              <div className="flex shrink-0 items-center gap-2 border-b border-border/70 p-2">
                <InputGroup size="sm" className="min-w-0 flex-1">
                  <InputGroupAddon align="inline-start">
                    <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
                  </InputGroupAddon>
                  <InputGroupInput
                    value={fieldFilter}
                    onChange={(e) => setFieldFilter(e.target.value)}
                    aria-label={t('db.inspector_filter_fields')}
                    placeholder={t('db.inspector_filter_fields')}
                    data-testid="db-inspector-field-filter"
                  />
                </InputGroup>
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="db-inspector-copy-row-json"
                  onClick={handleCopyRowJson}
                >
                  <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                  JSON
                </Button>
              </div>
              <ScrollArea
                className="min-h-0 flex-1"
                viewportClassName="flex flex-col gap-3 p-3 pr-4"
              >
                {recordEntries.map(([colName, val]) => {
                  const isBin = isBinaryCell(val);
                  const isNull = val === null || val === undefined;
                  return (
                    <div
                      key={colName}
                      className="flex flex-col gap-1 border-b border-border/50 pb-2 last:border-b-0"
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="truncate font-mono text-2xs font-semibold text-foreground">
                          {colName}
                        </span>
                        <div className="flex items-center gap-1">
                          {editable && !isBin && onEditField && (
                            <button
                              type="button"
                              className="font-mono text-3xs text-muted-foreground hover:text-foreground"
                              onClick={() => onEditField(colName, null)}
                            >
                              NULL
                            </button>
                          )}
                          <button
                            type="button"
                            aria-label={t('common.copy')}
                            className="text-muted-foreground hover:text-foreground"
                            onClick={() => {
                              void copyText(cellToPlainText(val)).then((ok) => {
                                pushToast(
                                  ok ? t('common.copied') : t('common.copy_failed'),
                                  ok ? 'success' : 'error'
                                );
                              });
                            }}
                          >
                            <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-3" />
                          </button>
                        </div>
                      </div>
                      {isBin ? (
                        <div className="font-mono text-xs text-muted-foreground">
                          {t('db.cell_blob_size', { size: formatBytes(val.size) })}
                        </div>
                      ) : editable && onEditField ? (
                        <Textarea
                          aria-label={colName}
                          value={isNull ? '' : String(val)}
                          placeholder={isNull ? 'NULL' : ''}
                          rows={String(val || '').includes('\n') ? 3 : 1}
                          onChange={(e) => onEditField(colName, e.target.value)}
                          className="min-h-7 font-mono text-xs"
                        />
                      ) : (
                        <div
                          className={cn(
                            'break-all whitespace-pre-wrap font-mono text-xs',
                            isNull ? 'italic text-muted-foreground' : 'text-foreground'
                          )}
                        >
                          {isNull ? 'NULL' : String(val)}
                        </div>
                      )}
                    </div>
                  );
                })}
              </ScrollArea>
            </>
          )}
        </div>
      )}

      {activeTab === 'payload' && (
        <div
          className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden p-3"
          data-testid="db-inspector-payload-view"
        >
          {!selectedCell ? (
            <EmptyState
              size="card"
              icon={{ name: 'log', tone: 'neutral' }}
              title={t('db.inspector_no_cell')}
            />
          ) : binaryCell ? (
            <>
              <div className="flex shrink-0 items-center justify-between gap-2">
                <span className="truncate font-mono text-xs font-medium">
                  {selectedCell.column.name} · {formatBytes(binaryCell.size)}
                </span>
                <div className="flex items-center gap-1">
                  {imageUrl && (
                    <SegmentedControl size="sm" value={binaryMode} onValueChange={setBinaryMode}>
                      <SegmentedControlItem value="image">
                        {t('db.preview_image')}
                      </SegmentedControlItem>
                      <SegmentedControlItem value="hex">hex</SegmentedControlItem>
                    </SegmentedControl>
                  )}
                  <Button
                    type="button"
                    size="icon-xs"
                    variant="outline"
                    aria-label={t('db.download_binary')}
                    data-testid="db-inspector-download-bin"
                    onClick={handleDownloadBinary}
                  >
                    <HugeiconsIcon icon={Download01Icon} strokeWidth={2} />
                  </Button>
                </div>
              </div>
              {binaryCell.truncated && (
                <div className="rounded-md border border-status-warn/40 bg-status-warn/10 px-2 py-1 text-2xs text-status-warn">
                  {t('db.cell_truncated_notice')}
                </div>
              )}
              {imageUrl && binaryMode === 'image' ? (
                <ScrollArea
                  orientation="both"
                  className="min-h-0 flex-1 rounded-md border border-border bg-muted/30"
                  viewportClassName="flex min-h-full items-center justify-center p-4"
                  padContent={false}
                >
                  <img
                    src={imageUrl}
                    alt={selectedCell.column.name}
                    className="max-h-72 max-w-full object-contain"
                    data-testid="db-inspector-image-preview"
                  />
                </ScrollArea>
              ) : (
                <ScrollArea
                  as="pre"
                  orientation="both"
                  className="min-h-0 flex-1 rounded-md border border-border bg-muted/20"
                  viewportClassName="p-2 pr-4 pb-4 font-mono text-2xs leading-relaxed text-foreground"
                  padContent={false}
                >
                  {hexDump}
                </ScrollArea>
              )}
            </>
          ) : selectedCell.value === null ? (
            <EmptyState size="card" title={t('db.cell_is_null')} />
          ) : parsedJson.ok ? (
            <>
              <div className="flex shrink-0 items-center gap-2">
                <Input
                  size="sm"
                  value={payloadSearch}
                  onChange={(e) => setPayloadSearch(e.target.value)}
                  aria-label={t('db.search_json_placeholder')}
                  placeholder={t('db.search_json_placeholder')}
                  className="h-7 text-xs"
                />
              </div>
              <JsonTreeView data={parsedJson.value} searchQuery={payloadSearch} />
            </>
          ) : markupMode ? (
            <MarkupCodeView source={payloadString} mode={markupMode} pretty />
          ) : (
            <div className="flex min-h-0 flex-1 flex-col gap-2">
              <div className="flex items-center justify-between">
                <span className="font-mono text-xs font-medium">{selectedCell.column.name}</span>
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  onClick={() => {
                    void copyText(payloadString).then((ok) => {
                      pushToast(
                        ok ? t('common.copied') : t('common.copy_failed'),
                        ok ? 'success' : 'error'
                      );
                    });
                  }}
                >
                  <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                  {t('common.copy')}
                </Button>
              </div>
              <ScrollArea
                as="pre"
                orientation="both"
                className="min-h-0 flex-1 rounded-md border border-border bg-muted/20"
                viewportClassName="p-3 pr-4 pb-4 font-mono text-xs whitespace-pre-wrap break-all text-foreground"
                padContent={false}
              >
                {payloadString}
              </ScrollArea>
            </div>
          )}
        </div>
      )}

      {activeTab === 'diagnostics' && (
        <DatabaseDiagnosticsContent
          site={site}
          server={server}
          capabilities={capabilities}
          inspection={inspection}
          inspectingDrivers={inspectingDrivers}
          offlineCachedMode={offlineCachedMode}
          transfers={transfers}
          onInspectDrivers={onInspectDrivers}
          onDriverJarUploaded={onDriverJarUploaded}
        />
      )}
    </aside>
  );
};
