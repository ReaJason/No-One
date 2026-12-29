import React, { useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  CodeIcon,
  Copy01Icon,
  Database01Icon,
  Download01Icon,
  Folder01Icon,
  RefreshIcon,
  Search01Icon,
} from '@hugeicons/core-free-icons';

import { extractParentDirectory } from '@/components/plugins/pluginCatalog';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldDescription, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Progress } from '@/components/ui/progress';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import { Switch } from '@/components/ui/switch';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { pushToast } from '@/components/ui/toast';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import {
  filterHeapHistogramRows,
  normalizeJvmClassNameForInspect,
} from '@/lib/java/javaInspectorHelpers';
import type {
  JavaInspectorHeapDumpData,
  JavaInspectorHeapHistogramData,
  JavaInspectorHeapHistogramRow,
  JavaInspectorHeapInfoData,
} from '@/types';

import { asArray, asRecord, asStr, formatNumBytes } from './shared';

interface Props {
  liveDisabled: boolean;
  heapInfoLoading: boolean;
  heapHistLoading: boolean;
  heapDumpLoading: boolean;
  heapInfo: JavaInspectorHeapInfoData | null;
  heapHist: JavaInspectorHeapHistogramData | null;
  heapDump: JavaInspectorHeapDumpData | null;
  onRefreshInfo: () => void;
  onRequestHistogram: (params: { top: number; liveOnly: boolean }) => void;
  onExecuteDump: (params: {
    path?: string;
    live: boolean;
    compress: boolean;
    overwrite: boolean;
    timeout_ms: number;
  }) => void;
  onNavigateToFiles?: (dirPath: string) => void;
  onInspectClassFromHistogram: (className: string) => void;
  onSearchObjectsFromHistogram: (className: string) => void;
}

export const JavaInspectorHeapPanel: React.FC<Props> = ({
  liveDisabled,
  heapInfoLoading,
  heapHistLoading,
  heapDumpLoading,
  heapInfo,
  heapHist,
  heapDump,
  onRefreshInfo,
  onRequestHistogram,
  onExecuteDump,
  onNavigateToFiles,
  onInspectClassFromHistogram,
  onSearchObjectsFromHistogram,
}) => {
  const { t } = useI18n();

  // Inline histogram strip state
  const [histTop, setHistTop] = useState('100');
  const [histLiveOnly, setHistLiveOnly] = useState(false);
  const [histFilterQuery, setHistFilterQuery] = useState('');

  // HPROF dump dialog state
  const [dumpDialogOpen, setDumpDialogOpen] = useState(false);
  const [dumpPath, setDumpPath] = useState('');
  const [dumpLiveOnly, setDumpLiveOnly] = useState(true);
  const [dumpCompress, setDumpCompress] = useState(false);
  const [dumpOverwrite, setDumpOverwrite] = useState(true);
  const [dumpTimeoutMs, setDumpTimeoutMs] = useState('180000');

  const heapMetrics = useMemo(() => {
    const used = Number(heapInfo?.heap_used ?? 0);
    const committed = Number(heapInfo?.heap_committed ?? 0);
    const max = Number(heapInfo?.heap_max ?? 0);
    const denom = max > 0 ? max : committed > 0 ? committed : 0;
    const pct = denom > 0 ? Math.min(100, Math.max(0, Math.round((used / denom) * 100))) : 0;
    return { used, committed, max, pct };
  }, [heapInfo]);

  const rawHistRows = useMemo(
    () =>
      asArray<JavaInspectorHeapHistogramRow>(
        asRecord(heapHist).classes ?? asRecord(heapHist).entries ?? heapHist?.rows
      ),
    [heapHist]
  );

  const filteredHistRows = useMemo(
    () => filterHeapHistogramRows(rawHistRows, histFilterQuery),
    [histFilterQuery, rawHistRows]
  );

  const handleCopy = async (text: string) => {
    if (!text) return;
    const ok = await copyText(text);
    if (ok) pushToast(t('ji.copied'), 'success', 1600);
  };

  const handleSubmitHistogram = () => {
    const parsedTop = Number(histTop);
    const top =
      Number.isFinite(parsedTop) && parsedTop >= 1 ? Math.min(1000, Math.floor(parsedTop)) : 100;
    onRequestHistogram({ top, liveOnly: histLiveOnly });
  };

  const handleConfirmDump = () => {
    const parsedTimeout = Number(dumpTimeoutMs);
    const timeoutMs =
      Number.isFinite(parsedTimeout) && parsedTimeout >= 10000
        ? Math.min(600000, Math.floor(parsedTimeout))
        : 180000;
    setDumpDialogOpen(false);
    onExecuteDump({
      path: dumpPath.trim() || undefined,
      live: dumpLiveOnly,
      compress: dumpCompress,
      overwrite: dumpOverwrite,
      timeout_ms: timeoutMs,
    });
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden" data-testid="ji-panel-heap">
      {/* Compact top toolbar replacing old dual PluginSchemaForm cards */}
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-card p-3">
        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="button"
            size="sm"
            variant="outline"
            data-testid="ji-heap-info-btn"
            disabled={liveDisabled || heapInfoLoading}
            onClick={onRefreshInfo}
          >
            {heapInfoLoading ? (
              <Spinner className="size-3" />
            ) : (
              <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
            )}
            <span>{t('ji.heap_info_btn')}</span>
          </Button>

          <div className="flex flex-wrap items-center gap-2 rounded-md border border-border/60 bg-background px-2 py-1">
            <span className="text-2xs text-muted-foreground">{t('ji.heap_top')}</span>
            <Input
              size="sm"
              className="w-20"
              disabled={liveDisabled}
              aria-label={t('ji.heap_top')}
              data-testid="ji-heap-hist-top-input"
              value={histTop}
              onChange={(e) => setHistTop(e.target.value)}
            />
            <label className="flex cursor-pointer items-center gap-1 text-2xs text-foreground select-none">
              <Checkbox
                disabled={liveDisabled}
                checked={histLiveOnly}
                data-testid="ji-heap-hist-live-checkbox"
                onCheckedChange={(checked) => setHistLiveOnly(checked)}
              />
              <span>{t('ji.heap_live_only_flag')}</span>
            </label>
            <Button
              type="button"
              size="sm"
              variant="outline"
              data-testid="ji-heap-hist-btn"
              disabled={liveDisabled || heapHistLoading}
              onClick={handleSubmitHistogram}
            >
              {heapHistLoading ? (
                <Spinner className="size-3" />
              ) : (
                <HugeiconsIcon icon={Database01Icon} strokeWidth={2} data-icon="inline-start" />
              )}
              <span>{t('ji.heap_hist_btn')}</span>
            </Button>
          </div>
        </div>

        <Button
          type="button"
          size="sm"
          variant="destructive"
          data-testid="ji-heap-dump-btn"
          disabled={liveDisabled || heapDumpLoading}
          onClick={() => setDumpDialogOpen(true)}
        >
          {heapDumpLoading ? (
            <Spinner className="size-3" />
          ) : (
            <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
          )}
          <span>{t('ji.heap_dump_btn')}</span>
        </Button>
      </div>

      {/* Scrollable content: Heap Info (Progress + Pools + GC) + Dump Result + Histogram Table */}
      <ScrollArea className="min-h-0 flex-1" viewportClassName="pe-4">
        <div className="flex flex-col gap-3">
          {heapInfo && (
            <div className="flex flex-col gap-3 rounded-lg border border-border bg-card p-4">
              <div className="flex flex-col gap-2">
                <div className="flex items-center justify-between gap-2 text-xs">
                  <span className="font-semibold text-foreground">{t('ji.heap_usage_title')}</span>
                  <span className="font-mono text-2xs text-muted-foreground">
                    {t('ji.heap_usage_pct', { pct: heapMetrics.pct })}
                  </span>
                </div>
                <Progress
                  value={heapMetrics.pct}
                  indicatorClassName={
                    heapMetrics.pct >= 85
                      ? 'bg-status-danger'
                      : heapMetrics.pct >= 70
                        ? 'bg-status-warn'
                        : 'bg-primary'
                  }
                />
                <div className="grid grid-cols-2 gap-3 pt-1 text-xs md:grid-cols-4">
                  <div>
                    <div className="text-2xs text-muted-foreground">{t('ji.heap_used')}</div>
                    <div className="font-mono font-semibold text-foreground">
                      {formatNumBytes(heapInfo.heap_used, t('ji.heap_unlimited'))}
                    </div>
                  </div>
                  <div>
                    <div className="text-2xs text-muted-foreground">{t('ji.heap_committed')}</div>
                    <div className="font-mono font-semibold text-foreground">
                      {formatNumBytes(heapInfo.heap_committed, t('ji.heap_unlimited'))}
                    </div>
                  </div>
                  <div>
                    <div className="text-2xs text-muted-foreground">{t('ji.heap_max')}</div>
                    <div className="font-mono font-semibold text-foreground">
                      {formatNumBytes(heapInfo.heap_max, t('ji.heap_unlimited'))}
                    </div>
                  </div>
                  <div>
                    <div className="text-2xs text-muted-foreground">{t('ji.heap_non_heap')}</div>
                    <div className="font-mono font-semibold text-foreground">
                      {formatNumBytes(heapInfo.non_heap_used, t('ji.heap_unlimited'))}
                    </div>
                  </div>
                </div>
              </div>

              {asArray(heapInfo.pools).length > 0 && (
                <div className="flex flex-col gap-2 border-t border-border/60 pt-3">
                  <div className="text-xs font-semibold text-foreground">{t('ji.heap_pools')}</div>
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>{t('ji.threads_col_name')}</TableHead>
                        <TableHead className="w-28">{t('ji.objects_col_type')}</TableHead>
                        <TableHead className="w-28 text-right">{t('ji.heap_used')}</TableHead>
                        <TableHead className="w-28 text-right">{t('ji.heap_committed')}</TableHead>
                        <TableHead className="w-28 text-right">{t('ji.heap_max')}</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {asArray<Record<string, unknown>>(heapInfo.pools).map((p, idx) => (
                        <TableRow key={idx}>
                          <TableCell className="font-mono text-xs">{asStr(p.name, '-')}</TableCell>
                          <TableCell className="font-mono text-2xs text-muted-foreground">
                            {asStr(p.type, '-')}
                          </TableCell>
                          <TableCell className="text-right font-mono text-xs">
                            {formatNumBytes(p.used, t('ji.heap_unlimited'))}
                          </TableCell>
                          <TableCell className="text-right font-mono text-xs">
                            {formatNumBytes(p.committed, t('ji.heap_unlimited'))}
                          </TableCell>
                          <TableCell className="text-right font-mono text-xs">
                            {formatNumBytes(p.max, t('ji.heap_unlimited'))}
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>
              )}

              {asArray(heapInfo.gc).length > 0 && (
                <div className="flex flex-col gap-2 border-t border-border/60 pt-3">
                  <div className="text-xs font-semibold text-foreground">{t('ji.heap_gc')}</div>
                  <div className="flex flex-wrap gap-2">
                    {asArray<Record<string, unknown>>(heapInfo.gc).map((g, idx) => (
                      <Badge key={idx} variant="outline" className="font-mono text-2xs">
                        <span>
                          {`${asStr(g.name, '-')} · ${asStr(g.count, '0')}x (${asStr(g.time_ms, '0')} ms)`}
                        </span>
                      </Badge>
                    ))}
                  </div>
                </div>
              )}
            </div>
          )}

          {heapDump && (
            <div className="flex flex-col gap-2 rounded-lg border border-border bg-card p-4 text-xs">
              <div className="flex items-start justify-between gap-2">
                <div className="min-w-0 font-mono font-medium break-all text-foreground">
                  {heapDump.path || '-'}
                </div>
                {heapDump.path && (
                  <Button
                    type="button"
                    size="icon-xs"
                    variant="ghost"
                    aria-label={t('ji.copy_path')}
                    onClick={() => void handleCopy(heapDump.path!)}
                  >
                    <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                  </Button>
                )}
              </div>
              <div className="text-muted-foreground">
                {t('ji.heap_file_size')}:{' '}
                <span className="font-mono text-foreground">
                  {formatNumBytes(heapDump.file_size)}
                </span>
              </div>
              {heapDump.sha256 && (
                <div className="font-mono text-2xs break-all text-muted-foreground">
                  SHA-256: {heapDump.sha256}
                </div>
              )}
              {heapDump.path && onNavigateToFiles && (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  className="self-start"
                  data-testid="ji-heap-open-files-btn"
                  onClick={() => onNavigateToFiles(extractParentDirectory(heapDump.path!))}
                >
                  <HugeiconsIcon icon={Folder01Icon} strokeWidth={2} data-icon="inline-start" />
                  <span>{t('ji.heap_open_files')}</span>
                </Button>
              )}
            </div>
          )}

          {heapHist && (
            <div className="flex flex-col gap-3 rounded-lg border border-border bg-card p-4">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2">
                  <span className="text-xs font-semibold text-foreground">
                    {t('ji.heap_hist_btn')}
                  </span>
                  <Badge variant="secondary" className="font-mono text-3xs">
                    <span>
                      {t('ji.heap_hist_summary', {
                        shown: filteredHistRows.length,
                        total: rawHistRows.length,
                      })}
                    </span>
                  </Badge>
                </div>
                <Input
                  size="sm"
                  className="w-64"
                  data-testid="ji-heap-hist-filter-input"
                  value={histFilterQuery}
                  onChange={(e) => setHistFilterQuery(e.target.value)}
                  aria-label={t('ji.heap_class_filter_placeholder')}
                  placeholder={t('ji.heap_class_filter_placeholder')}
                />
              </div>

              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{t('ji.heap_col_class')}</TableHead>
                    <TableHead className="w-28 text-right">{t('ji.heap_col_instances')}</TableHead>
                    <TableHead className="w-28 text-right">{t('ji.heap_col_bytes')}</TableHead>
                    <TableHead className="w-40 text-right">{t('ji.heap_col_actions')}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {filteredHistRows.map((row, idx) => {
                    const displayName = asStr(row.display_name || row.class_name, '-');
                    const inspectableName = normalizeJvmClassNameForInspect(
                      asStr(row.class_name || row.display_name, '')
                    );
                    return (
                      <TableRow key={`${row.class_name}:${idx}`} data-testid="ji-heap-hist-row">
                        <TableCell className="font-mono text-xs break-all">{displayName}</TableCell>
                        <TableCell className="text-right font-mono text-xs">
                          {asStr(row.instances, '0')}
                        </TableCell>
                        <TableCell className="text-right font-mono text-xs">
                          {formatNumBytes(row.bytes)}
                        </TableCell>
                        <TableCell className="text-right">
                          {inspectableName && (
                            <div className="inline-flex items-center justify-end gap-1">
                              <Button
                                type="button"
                                size="xs"
                                variant="ghost"
                                data-testid="ji-heap-row-inspect-class"
                                onClick={() => onInspectClassFromHistogram(inspectableName)}
                              >
                                <HugeiconsIcon
                                  icon={CodeIcon}
                                  strokeWidth={2}
                                  data-icon="inline-start"
                                />
                                <span>{t('ji.heap_action_inspect_class')}</span>
                              </Button>
                              <Button
                                type="button"
                                size="xs"
                                variant="ghost"
                                data-testid="ji-heap-row-search-objects"
                                onClick={() => onSearchObjectsFromHistogram(inspectableName)}
                              >
                                <HugeiconsIcon
                                  icon={Search01Icon}
                                  strokeWidth={2}
                                  data-icon="inline-start"
                                />
                                <span>{t('ji.heap_action_search_objects')}</span>
                              </Button>
                            </div>
                          )}
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </div>
          )}
        </div>
      </ScrollArea>

      {/* Compact HPROF Heap Dump Dialog with explicit STW pause risk banner */}
      <Dialog open={dumpDialogOpen} onOpenChange={setDumpDialogOpen}>
        <DialogContent className="sm:max-w-md" data-testid="ji-heap-dump-dialog">
          <DialogHeader>
            <DialogTitle>{t('ji.heap_confirm_dump_title')}</DialogTitle>
            <DialogDescription>{t('ji.heap_confirm_dump_desc')}</DialogDescription>
          </DialogHeader>

          <Alert variant="destructive" data-testid="ji-heap-stw-alert">
            <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
            <AlertDescription className="text-2xs">
              {t('ji.heap_dump_stw_warning')}
            </AlertDescription>
          </Alert>

          <div className="flex flex-col gap-3">
            <Field>
              <FieldLabel>{t('ji.heap_path')}</FieldLabel>
              <Input
                size="sm"
                value={dumpPath}
                onChange={(e) => setDumpPath(e.target.value)}
                placeholder={t('ji.heap_path_placeholder')}
              />
            </Field>

            <Field>
              <FieldLabel>{t('ji.heap_timeout_ms')}</FieldLabel>
              <Input
                size="sm"
                value={dumpTimeoutMs}
                onChange={(e) => setDumpTimeoutMs(e.target.value)}
              />
            </Field>

            <div className="flex items-center justify-between gap-2">
              <span className="text-xs text-foreground">{t('ji.heap_live')}</span>
              <Switch checked={dumpLiveOnly} onCheckedChange={setDumpLiveOnly} />
            </div>

            <div className="flex flex-col gap-1">
              <div className="flex items-center justify-between gap-2">
                <span className="text-xs text-foreground">{t('ji.heap_compress')}</span>
                <Switch checked={dumpCompress} onCheckedChange={setDumpCompress} />
              </div>
              <FieldDescription>{t('ji.heap_compress_note')}</FieldDescription>
            </div>

            <div className="flex items-center justify-between gap-2">
              <span className="text-xs text-foreground">{t('ji.heap_overwrite')}</span>
              <Switch checked={dumpOverwrite} onCheckedChange={setDumpOverwrite} />
            </div>
          </div>

          <DialogFooter>
            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={() => setDumpDialogOpen(false)}
            >
              <span>{t('ji.common_cancel')}</span>
            </Button>
            <Button
              type="button"
              size="sm"
              variant="destructive"
              data-testid="ji-heap-dump-confirm-btn"
              disabled={liveDisabled}
              onClick={handleConfirmDump}
            >
              <span>{t('ji.heap_dump_execute')}</span>
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
};
