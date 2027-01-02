import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  ArchiveRestoreIcon,
  ArrowDown01Icon,
  ArrowLeft01Icon,
  ArrowRight01Icon,
  ArrowUp01Icon,
  Cancel01Icon,
  Copy01Icon,
  Database02Icon,
  Image01Icon,
  Maximize01Icon,
  Minimize01Icon,
  PencilEdit01Icon,
  Search01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { EmptyState } from '@/components/empty/EmptyState';
import { InlineErrorAlert, type InlineErrorValue } from '@/components/InlineErrorAlert';
import { FileTypeIcon } from '@/components/file-manager/FileIcons';
import { fmtSize, getPathBaseName } from '@/components/file-manager/pathUtils';
import {
  BYTES_CHUNK_LIMIT_DEFAULT,
  BYTES_CHUNK_LIMIT_OPTIONS,
  LINES_CHUNK_LIMIT_OPTIONS,
  buildPreviewLines,
  getChunkPaginationMeta,
  type FileReadMode,
} from '@/components/file-manager/viewerPagination';
import {
  formatHexAsciiDump,
  hexToBytes,
  inferImageMime,
} from '@/components/file-manager/viewerUtils';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  ScrollArea,
  collectDomSearchMatches,
  scrollElementIntoViewport,
  type ScrollSearchMatch,
} from '@/components/ui/scroll-area';
import { Input } from '@/components/ui/input';
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from '@/components/ui/input-group';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Spinner } from '@/components/ui/spinner';
import { Textarea } from '@/components/ui/textarea';
import { pushToast } from '@/components/ui/toast';
import { DisabledTooltipWrapper, TooltipGroup, TooltipLabel } from '@/components/ui/tooltip';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import { formatLocalDateTime } from '@/lib/time';
import type { CachedFSFileEntry, FsReadResponse } from '@/types';

interface Props {
  activeFile: FsReadResponse;
  activeFileWritable?: boolean;
  offlineCachedMode?: boolean;
  cachedAt?: string | null;
  cachedChunks?: CachedFSFileEntry[];
  activeCachedChunkId?: string;
  onSelectCachedChunk?: (chunkId: string) => void;
  readMode: FileReadMode;
  bytesChunkLimit: number;
  linesChunkLimit: number;
  editing: boolean;
  editorText: string;
  isEditorDirty: boolean;
  viewerMaximized: boolean;
  busy: boolean;
  loadingFile: boolean;
  viewerError?: InlineErrorValue;
  onDismissViewerError?: () => void;
  onToggleMaximize: () => void;
  onClose: () => void;
  onSwitchReadMode: (mode: FileReadMode) => void;
  onTailFile: () => void;
  onStartEdit: () => void;
  onEditorTextChange: (val: string) => void;
  onSaveEdit: () => void;
  onCancelEdit: () => void;
  onLoadFirst: () => void;
  onLoadPrev: () => void;
  onLoadNext: () => void;
  onJumpChunk: (rawInput: string) => boolean;
  onChangeChunkLimit: (limit: number) => void;
  onInspectArchive?: (path: string) => void;
  onOpenSqlInDatabase?: (remotePath: string) => void;
}

export const FileViewerPanel: React.FC<Props> = ({
  activeFile,
  activeFileWritable,
  offlineCachedMode = false,
  cachedAt = null,
  cachedChunks = [],
  activeCachedChunkId = '',
  onSelectCachedChunk,
  readMode,
  bytesChunkLimit,
  linesChunkLimit,
  editing,
  editorText,
  isEditorDirty,
  viewerMaximized,
  busy,
  loadingFile,
  viewerError,
  onDismissViewerError,
  onToggleMaximize,
  onClose,
  onSwitchReadMode,
  onTailFile,
  onStartEdit,
  onEditorTextChange,
  onSaveEdit,
  onCancelEdit,
  onLoadFirst,
  onLoadPrev,
  onLoadNext,
  onJumpChunk,
  onChangeChunkLimit,
  onInspectArchive,
  onOpenSqlInDatabase,
}) => {
  const { t } = useI18n();
  const showSaveSpinner = useDelayedLoading(busy && editing);
  const showChunkSpinner = useDelayedLoading(loadingFile && !editing);

  const [previewSearchState, setPreviewSearchState] = useState<{ path: string; value: string }>({
    path: activeFile.resolved_path,
    value: '',
  });
  const previewSearch =
    previewSearchState.path === activeFile.resolved_path ? previewSearchState.value : '';
  const setPreviewSearch = useCallback(
    (value: string) => {
      setPreviewSearchState({ path: activeFile.resolved_path, value });
    },
    [activeFile.resolved_path]
  );
  const [binaryViewMode, setBinaryViewMode] = useState<'image' | 'hex'>('image');
  const [imagePreviewUrl, setImagePreviewUrl] = useState<string | null>(null);
  const [imageDims, setImageDims] = useState<{ w: number; h: number } | null>(null);
  const [panelWidth, setPanelWidth] = useState<number | null>(null);
  const [resizingPanel, setResizingPanel] = useState(false);

  const viewerRef = useRef<HTMLDivElement | null>(null);
  const resizeCleanupRef = useRef<(() => void) | null>(null);
  const textScrollRef = useRef<HTMLDivElement | null>(null);
  const hexScrollRef = useRef<HTMLPreElement | null>(null);

  useEffect(() => {
    return () => {
      resizeCleanupRef.current?.();
      resizeCleanupRef.current = null;
    };
  }, []);

  const handleResizePointerDown = useCallback((e: React.PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    e.preventDefault();
    const viewerEl = viewerRef.current;
    if (!viewerEl) return;
    const startX = e.clientX;
    const startWidth = viewerEl.getBoundingClientRect().width;
    const parentWidth = viewerEl.parentElement?.getBoundingClientRect().width ?? window.innerWidth;
    const minWidth = 320;
    const maxWidth = Math.max(420, Math.floor(parentWidth * 0.72));

    resizeCleanupRef.current?.();
    setResizingPanel(true);

    const onMove = (ev: PointerEvent) => {
      const next = Math.round(
        Math.min(maxWidth, Math.max(minWidth, startWidth - (ev.clientX - startX)))
      );
      setPanelWidth(next);
    };
    const cleanup = () => {
      window.removeEventListener('pointermove', onMove);
      window.removeEventListener('pointerup', cleanup);
      window.removeEventListener('pointercancel', cleanup);
      window.removeEventListener('blur', cleanup);
      resizeCleanupRef.current = null;
      setResizingPanel(false);
    };
    resizeCleanupRef.current = cleanup;
    window.addEventListener('pointermove', onMove);
    window.addEventListener('pointerup', cleanup);
    window.addEventListener('pointercancel', cleanup);
    window.addEventListener('blur', cleanup);
  }, []);

  const activeFileName = getPathBaseName(activeFile.resolved_path);
  const pagination = useMemo(
    () => getChunkPaginationMeta(activeFile, readMode, bytesChunkLimit, linesChunkLimit),
    [activeFile, readMode, bytesChunkLimit, linesChunkLimit]
  );

  const syncedJumpValue =
    pagination.effectiveMode === 'lines'
      ? String(pagination.rangeStart)
      : String(pagination.currentPage);
  const jumpSyncKey = `${syncedJumpValue}\0${activeFile.resolved_path}\0${activeFile.offset}\0${activeFile.next_offset}\0${pagination.effectiveMode}\0${pagination.chunkLimit}`;
  const [jumpInputState, setJumpInputState] = useState<{ key: string; value: string } | null>(null);
  const jumpInput =
    jumpInputState && jumpInputState.key === jumpSyncKey ? jumpInputState.value : syncedJumpValue;
  const [jumpError, setJumpError] = useState('');

  useEffect(() => {
    if (textScrollRef.current) textScrollRef.current.scrollTop = 0;
    if (hexScrollRef.current) hexScrollRef.current.scrollTop = 0;
  }, [
    activeFile.resolved_path,
    activeFile.offset,
    activeFile.next_offset,
    pagination.effectiveMode,
  ]);

  useEffect(() => {
    setImageDims(null);
    if (
      !activeFile.is_binary ||
      !activeFile.content_hex ||
      activeFile.offset !== 0 ||
      !activeFile.eof
    ) {
      setImagePreviewUrl(null);
      return;
    }
    const mime = inferImageMime(activeFileName);
    if (!mime) {
      setImagePreviewUrl(null);
      return;
    }
    const bytes = hexToBytes(activeFile.content_hex);
    const blob = new Blob([bytes.buffer as ArrayBuffer], { type: mime });
    const url = URL.createObjectURL(blob);
    setImagePreviewUrl(url);
    setBinaryViewMode('image');
    return () => {
      URL.revokeObjectURL(url);
    };
  }, [
    activeFileName,
    activeFile.is_binary,
    activeFile.content_hex,
    activeFile.offset,
    activeFile.eof,
  ]);

  const previewLines = useMemo(
    () =>
      buildPreviewLines(
        activeFile.content_text,
        pagination.effectiveMode,
        activeFile.offset,
        previewSearch
      ),
    [activeFile.content_text, pagination.effectiveMode, activeFile.offset, previewSearch]
  );

  const [previewScrollMatches, setPreviewScrollMatches] = useState<ScrollSearchMatch[]>([]);
  const trimmedPreviewSearch = previewSearch.trim();
  const previewMatchScopeKey = `${trimmedPreviewSearch}\0${activeFile.resolved_path}\0${activeFile.offset}`;
  const [activePreviewMatchState, setActivePreviewMatchState] = useState<{
    key: string;
    idx: number;
  }>({ key: previewMatchScopeKey, idx: 0 });
  const activePreviewMatchIdx =
    activePreviewMatchState.key === previewMatchScopeKey ? activePreviewMatchState.idx : 0;

  useEffect(() => {
    const vp = textScrollRef.current;
    if (!vp || !trimmedPreviewSearch || previewLines.length === 0) {
      setPreviewScrollMatches([]);
      return;
    }

    const collect = () => {
      const next = collectDomSearchMatches(
        vp,
        'mark[data-scroll-match="true"]',
        activePreviewMatchIdx,
        (idx) => setActivePreviewMatchState({ key: previewMatchScopeKey, idx }),
        (el) => el.closest('[data-preview-line]')?.getAttribute('data-preview-line') ?? undefined
      );
      setPreviewScrollMatches(next);
    };

    const rafId = requestAnimationFrame(collect);
    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(collect);
      ro.observe(vp);
      if (vp.firstElementChild) ro.observe(vp.firstElementChild);
    }
    return () => {
      cancelAnimationFrame(rafId);
      ro?.disconnect();
    };
  }, [trimmedPreviewSearch, previewLines, activePreviewMatchIdx, previewMatchScopeKey]);

  const totalPreviewMatches = useMemo(() => {
    if (!trimmedPreviewSearch || previewLines.length === 0) return 0;
    const q = trimmedPreviewSearch.toLowerCase();
    let count = 0;
    for (const line of previewLines) {
      const lower = line.text.toLowerCase();
      let idx = lower.indexOf(q, 0);
      while (idx >= 0) {
        count += 1;
        idx = lower.indexOf(q, idx + trimmedPreviewSearch.length);
      }
    }
    return count;
  }, [previewLines, trimmedPreviewSearch]);

  useEffect(() => {
    const vp = textScrollRef.current;
    if (!vp || !trimmedPreviewSearch || totalPreviewMatches === 0) return;
    const clampedIdx = Math.max(0, Math.min(activePreviewMatchIdx, totalPreviewMatches - 1));
    const el = vp.querySelector<HTMLElement>(`mark[data-scroll-match-index="${clampedIdx}"]`);
    if (el) {
      scrollElementIntoViewport(vp, el, { targetFraction: 0.35, durationMs: 420 });
    }
  }, [activePreviewMatchIdx, trimmedPreviewSearch, totalPreviewMatches]);

  const previewMatchCounter = { current: 0 };
  const MAX_PREVIEW_HIGHLIGHT_MARKS = 800;

  function renderPreviewLineText(text: string): React.ReactNode {
    if (!trimmedPreviewSearch || !text) return text || ' ';
    const lower = text.toLowerCase();
    const q = trimmedPreviewSearch.toLowerCase();
    if (!lower.includes(q)) return text;
    const parts: React.ReactNode[] = [];
    let cursor = 0;
    let idx = lower.indexOf(q, cursor);
    let keyIdx = 0;
    while (idx >= 0) {
      const matchIdx = previewMatchCounter.current++;
      if (matchIdx < MAX_PREVIEW_HIGHLIGHT_MARKS || matchIdx === activePreviewMatchIdx) {
        if (idx > cursor) parts.push(text.slice(cursor, idx));
        const isCurrent = matchIdx === activePreviewMatchIdx;
        parts.push(
          <mark
            key={keyIdx++}
            data-scroll-match="true"
            data-scroll-match-index={matchIdx}
            data-current={isCurrent ? 'true' : undefined}
            className={cn(
              'rounded-sm px-0 text-foreground',
              isCurrent ? 'bg-primary/25 ring-1 ring-primary/60' : 'bg-status-warn/30'
            )}
          >
            {text.slice(idx, idx + trimmedPreviewSearch.length)}
          </mark>
        );
        cursor = idx + trimmedPreviewSearch.length;
      }
      idx = lower.indexOf(q, idx + trimmedPreviewSearch.length);
    }
    if (parts.length === 0) return text;
    if (cursor < text.length) parts.push(text.slice(cursor));
    return parts;
  }

  const formattedHexDump = useMemo(() => {
    if (!activeFile.is_binary) return '';
    return formatHexAsciiDump(
      activeFile.content_hex || '',
      activeFile.offset || 0,
      viewerMaximized ? 16 : 8,
      t('fm.empty_file_marker')
    );
  }, [activeFile.is_binary, activeFile.content_hex, activeFile.offset, viewerMaximized, t]);

  const headerRangeLabel =
    pagination.effectiveMode === 'lines'
      ? pagination.hasLines
        ? t('fm.chunk_range_lines', { start: pagination.rangeStart, end: pagination.rangeEnd })
        : t('fm.chunk_line_single', { start: pagination.rangeStart })
      : `${activeFile.offset}→${activeFile.next_offset}`;

  const chunkSummaryLabel =
    pagination.effectiveMode === 'lines'
      ? pagination.hasLines
        ? t('fm.chunk_range_lines', { start: pagination.rangeStart, end: pagination.rangeEnd })
        : t('fm.chunk_line_single', { start: pagination.rangeStart })
      : t('fm.chunk_progress_bytes', {
          current: pagination.currentPage,
          total: pagination.totalPages ?? 1,
        });

  const emptyContentBeyondEof =
    activeFile.file_size > 0 &&
    ((pagination.effectiveMode === 'lines' && activeFile.offset > 1) ||
      (pagination.effectiveMode === 'bytes' && activeFile.offset > 0));

  function handleJumpSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (busy) return;
    if (!onJumpChunk(jumpInput)) {
      setJumpError(t('fm.chunk_jump_invalid'));
      setJumpInputState(null);
    } else {
      setJumpError('');
    }
  }

  const navigableMatchCount = Math.min(totalPreviewMatches, MAX_PREVIEW_HIGHLIGHT_MARKS);

  const stepPreviewMatch = useCallback(
    (delta: 1 | -1) => {
      if (navigableMatchCount <= 0) return;
      setActivePreviewMatchState((prev) => {
        const current = prev.key === previewMatchScopeKey ? prev.idx : 0;
        return {
          key: previewMatchScopeKey,
          idx: (current + delta + navigableMatchCount) % navigableMatchCount,
        };
      });
    },
    [navigableMatchCount, previewMatchScopeKey]
  );

  return (
    <div
      ref={viewerRef}
      style={!viewerMaximized && panelWidth !== null ? { width: `${panelWidth}px` } : undefined}
      className={cn(
        'relative flex min-h-0 min-w-0 flex-col overflow-hidden bg-background pl-3',
        resizingPanel && 'select-none',
        viewerMaximized
          ? 'flex-1'
          : panelWidth !== null
            ? 'shrink-0'
            : 'w-[44%] min-w-[320px] max-w-[540px] shrink-0'
      )}
      data-testid="fs-file-viewer"
    >
      {!viewerMaximized && (
        <div
          role="separator"
          aria-label={t('fm.preview')}
          aria-orientation="vertical"
          tabIndex={0}
          data-testid="fs-viewer-resize-handle"
          onPointerDown={handleResizePointerDown}
          onDoubleClick={() => setPanelWidth(null)}
          className={cn(
            'absolute inset-y-0 left-0 z-10 w-1 cursor-col-resize transition-colors hover:bg-primary/40',
            resizingPanel && 'bg-primary'
          )}
        />
      )}
      <div className="flex shrink-0 flex-col gap-2 pb-3">
        <div className="flex items-start justify-between gap-2">
          <div className="flex min-w-0 items-start gap-2">
            <FileTypeIcon fileName={activeFileName} className="size-4 shrink-0" />
            <div className="flex min-w-0 flex-col gap-1">
              <div className="flex flex-wrap items-center gap-2">
                <span className="truncate font-mono text-xs font-semibold text-foreground">
                  {activeFileName}
                </span>
                {activeFileWritable === false && (
                  <Badge
                    variant="outline"
                    className="h-4 border-status-warn-border bg-status-warn-subtle px-2 font-mono text-3xs text-status-warn-fg"
                    data-testid="fs-viewer-readonly-badge"
                  >
                    {t('fm.readonly_badge')}
                  </Badge>
                )}
                {isEditorDirty && (
                  <span
                    className="text-2xs font-medium text-status-warn"
                    data-testid="fs-editor-dirty-badge"
                  >
                    {t('fm.unsaved_badge')}
                  </span>
                )}
              </div>
              <div
                className="font-mono text-2xs tabular-nums text-muted-foreground"
                data-testid="fs-viewer-meta"
              >
                {fmtSize(activeFile.file_size, false)} · {activeFile.encoding} · {headerRangeLabel}
                {activeFile.eof ? ' EOF' : ''}
              </div>
            </div>
          </div>

          <TooltipGroup
            tight
            side="bottom"
            sideOffset={4}
            className="flex shrink-0 items-center gap-1"
          >
            <TooltipLabel
              content={viewerMaximized ? t('fm.restore_split') : t('fm.maximize_viewer')}
            >
              <Button
                size="icon-xs"
                variant="ghost"
                aria-label={viewerMaximized ? t('fm.restore_split') : t('fm.maximize_viewer')}
                data-testid="fs-viewer-maximize-btn"
                onClick={onToggleMaximize}
              >
                <HugeiconsIcon
                  icon={viewerMaximized ? Minimize01Icon : Maximize01Icon}
                  strokeWidth={2}
                />
              </Button>
            </TooltipLabel>
            <TooltipLabel content={t('fm.close_viewer')}>
              <Button
                size="icon-xs"
                variant="ghost"
                aria-label={t('fm.close_viewer')}
                data-testid="fs-close-viewer-btn"
                onClick={onClose}
              >
                <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} />
              </Button>
            </TooltipLabel>
          </TooltipGroup>
        </div>

        {offlineCachedMode && (
          <div
            className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-status-warn/30 bg-status-warn/5 px-2 py-1 text-2xs text-status-warn"
            data-testid="fs-viewer-cached-banner"
          >
            <span>
              {t('fm.cached_file_replay_banner', {
                time: cachedAt ? formatLocalDateTime(cachedAt) : '-',
              })}
            </span>
            {cachedChunks.length > 1 && onSelectCachedChunk && (
              <NativeSelect
                size="sm"
                aria-label={t('fm.cached_chunk_selector')}
                data-testid="fs-viewer-cached-chunk-select"
                value={activeCachedChunkId}
                onChange={(e) => onSelectCachedChunk(e.target.value)}
                className="w-56 [&_select]:h-6 [&_select]:py-0 [&_select]:pr-6 [&_select]:pl-2 [&_select]:font-mono [&_select]:text-2xs"
              >
                {cachedChunks.map((chunk) => {
                  const endOffset = chunk.offset + (chunk.response?.bytes_read ?? 0);
                  const label =
                    chunk.mode === 'lines'
                      ? t('fm.cached_chunk_lines', {
                          start: chunk.start_line,
                          time: formatLocalDateTime(chunk.cached_at),
                        })
                      : t('fm.cached_chunk_bytes', {
                          offset: fmtSize(chunk.offset, false),
                          end: fmtSize(endOffset, false),
                          time: formatLocalDateTime(chunk.cached_at),
                        });
                  return (
                    <NativeSelectOption key={chunk.id} value={chunk.id}>
                      {label}
                    </NativeSelectOption>
                  );
                })}
              </NativeSelect>
            )}
          </div>
        )}

        <div className="flex flex-wrap items-center gap-2">
          <SegmentedControl
            size="sm"
            aria-label={t('fm.read_mode_aria')}
            value={pagination.effectiveMode}
            disabled={busy || offlineCachedMode}
            onValueChange={(v) => onSwitchReadMode(v)}
          >
            <SegmentedControlItem value="bytes" data-testid="fs-mode-bytes">
              {t('fm.bytes')}
            </SegmentedControlItem>
            <DisabledTooltipWrapper
              reason={activeFile.is_binary ? t('fm.lines_binary_disabled') : undefined}
              side="bottom"
            >
              <SegmentedControlItem
                value="lines"
                data-testid="fs-mode-lines"
                disabled={busy || offlineCachedMode || activeFile.is_binary}
              >
                {t('fm.lines')}
              </SegmentedControlItem>
            </DisabledTooltipWrapper>
          </SegmentedControl>
          {!activeFile.is_binary && <span aria-hidden="true" className="h-4 w-px bg-border" />}
          {!offlineCachedMode &&
            !activeFile.is_binary &&
            activeFile.file_size > BYTES_CHUNK_LIMIT_DEFAULT && (
              <TooltipLabel
                content={t('fm.tail_chunk_title', { size: fmtSize(bytesChunkLimit, false) })}
                side="bottom"
              >
                <Button
                  size="xs"
                  variant="ghost"
                  data-testid="fs-tail-btn"
                  onClick={onTailFile}
                  disabled={busy}
                >
                  {t('fm.tail_chunk')}
                </Button>
              </TooltipLabel>
            )}
          {!offlineCachedMode && !activeFile.is_binary && !editing && (
            <DisabledTooltipWrapper
              reason={
                activeFileWritable === false
                  ? t('fm.readonly_edit_disabled')
                  : activeFile.file_size > 512 * 1024
                    ? t('fm.toast_edit_too_large')
                    : undefined
              }
              side="bottom"
            >
              <Button
                size="xs"
                data-testid="fs-edit-btn"
                onClick={onStartEdit}
                disabled={busy || activeFileWritable === false || activeFile.file_size > 512 * 1024}
              >
                <HugeiconsIcon icon={PencilEdit01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('common.edit')}
              </Button>
            </DisabledTooltipWrapper>
          )}
          {!activeFile.is_binary && !editing && (
            <Button
              size="xs"
              variant="ghost"
              onClick={async () => {
                if (await copyText(activeFile.content_text || '')) {
                  pushToast(t('fm.toast_copied_preview'), 'success');
                }
              }}
            >
              <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
              {t('common.copy')}
            </Button>
          )}
          {!activeFile.is_binary &&
            !editing &&
            onOpenSqlInDatabase &&
            /\.(?:sql|ddl)$/i.test(activeFileName) && (
              <Button
                size="xs"
                variant="outline"
                data-testid="fs-viewer-open-sql-btn"
                onClick={() => onOpenSqlInDatabase(activeFile.resolved_path)}
              >
                <HugeiconsIcon icon={Database02Icon} strokeWidth={2} data-icon="inline-start" />
                {t('db.open_in_database_query')}
              </Button>
            )}
          {editing && (
            <>
              <Button size="xs" data-testid="fs-save-edit-btn" onClick={onSaveEdit} disabled={busy}>
                {showSaveSpinner && <Spinner data-icon="inline-start" />}
                {t('common.save')}
              </Button>
              <Button
                size="xs"
                variant="ghost"
                data-testid="fs-cancel-edit-btn"
                onClick={onCancelEdit}
              >
                {t('common.cancel')}
              </Button>
            </>
          )}
        </div>
      </div>

      <div className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden">
        {viewerError && (
          <InlineErrorAlert
            error={viewerError}
            className="shrink-0 py-2"
            data-testid="fs-viewer-error"
            action={
              onDismissViewerError ? (
                <Button type="button" size="xs" variant="ghost" onClick={onDismissViewerError}>
                  {t('common.close')}
                </Button>
              ) : undefined
            }
          />
        )}
        {activeFile.is_binary ? (
          <div className="flex min-h-0 flex-1 flex-col gap-2" data-testid="fs-binary-notice">
            <Alert className="shrink-0 border-status-warn/40 py-2">
              <HugeiconsIcon
                icon={imagePreviewUrl ? Image01Icon : Alert02Icon}
                strokeWidth={2}
                className={imagePreviewUrl ? 'text-primary' : 'text-status-warn'}
              />
              <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
                <span>
                  {imagePreviewUrl ? t('fm.binary_image_notice') : t('fm.binary_hex_notice')}
                </span>
                {!offlineCachedMode && onInspectArchive && /\.zip$/i.test(activeFileName) && (
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    data-testid="fs-viewer-inspect-archive-btn"
                    onClick={() => onInspectArchive(activeFile.resolved_path)}
                  >
                    <HugeiconsIcon
                      icon={ArchiveRestoreIcon}
                      strokeWidth={2}
                      data-icon="inline-start"
                    />
                    {t('fm.archive_inspect_action')}
                  </Button>
                )}
                {imagePreviewUrl && (
                  <SegmentedControl
                    size="sm"
                    aria-label={t('fm.binary_view_aria')}
                    value={binaryViewMode}
                    onValueChange={(v) => setBinaryViewMode(v === 'hex' ? 'hex' : 'image')}
                  >
                    <SegmentedControlItem value="image" data-testid="fs-binary-image-tab">
                      {t('fm.preview')}
                    </SegmentedControlItem>
                    <SegmentedControlItem value="hex" data-testid="fs-binary-hex-tab">
                      {t('fm.hex_dump')}
                    </SegmentedControlItem>
                  </SegmentedControl>
                )}
              </AlertDescription>
            </Alert>
            {imagePreviewUrl && binaryViewMode === 'image' ? (
              <ScrollArea
                orientation="both"
                className="min-h-0 flex-1 rounded-3xl border border-border/60 bg-muted/25"
                viewportClassName="flex flex-col items-center justify-center gap-3 p-4"
                viewportProps={{ 'data-testid': 'fs-image-preview' }}
                padContent={false}
              >
                <div className="rounded-md border border-border/70 bg-[repeating-conic-gradient(var(--muted)_0%_25%,transparent_0%_50%)] bg-[length:16px_16px] p-3">
                  <img
                    src={imagePreviewUrl}
                    alt={activeFileName}
                    className="max-h-80 max-w-full object-contain"
                    style={{
                      imageRendering: imageDims && imageDims.w <= 64 ? 'pixelated' : 'auto',
                    }}
                    onLoad={(e) => {
                      const img = e.currentTarget;
                      setImageDims({ w: img.naturalWidth, h: img.naturalHeight });
                    }}
                  />
                </div>
                {imageDims && (
                  <span className="font-mono text-2xs tabular-nums text-muted-foreground">
                    {imageDims.w} × {imageDims.h} px · {fmtSize(activeFile.file_size, false)}
                  </span>
                )}
              </ScrollArea>
            ) : (
              <ScrollArea
                as="pre"
                orientation="both"
                className="min-h-0 flex-1 rounded-md bg-muted/35"
                viewportRef={hexScrollRef}
                viewportClassName={cn(
                  'noone-log-text p-3 pr-4 pb-4 font-mono leading-relaxed text-foreground transition-opacity',
                  loadingFile && !editing && 'opacity-70'
                )}
                viewportProps={{ 'data-testid': 'fs-hex-dump' }}
                padContent={false}
              >
                {formattedHexDump}
              </ScrollArea>
            )}
          </div>
        ) : editing ? (
          <div className="flex min-h-0 flex-1 flex-col">
            <Textarea
              className="noone-log-text min-h-0 flex-1 resize-none font-mono leading-relaxed"
              aria-label={t('fm.editor_content_label')}
              data-testid="fs-editor-textarea"
              value={editorText}
              onChange={(e) => onEditorTextChange(e.target.value)}
              onKeyDown={(e) => {
                if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
                  e.preventDefault();
                  onSaveEdit();
                }
              }}
            />
          </div>
        ) : (
          <>
            <InputGroup size="sm" className="w-full shrink-0">
              <InputGroupAddon align="inline-start">
                <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
              </InputGroupAddon>
              <InputGroupInput
                aria-label={t('fm.filter_lines')}
                placeholder={t('fm.filter_lines')}
                data-testid="fs-viewer-search-input"
                value={previewSearch}
                onChange={(e) => setPreviewSearch(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && navigableMatchCount > 0) {
                    e.preventDefault();
                    stepPreviewMatch(e.shiftKey ? -1 : 1);
                  } else if (e.key === 'Escape' && previewSearch) {
                    e.stopPropagation();
                    setPreviewSearch('');
                  }
                }}
              />
              {trimmedPreviewSearch && (
                <InputGroupAddon align="inline-end" className="gap-1">
                  <span
                    data-testid="fs-viewer-match-count"
                    className="font-mono text-2xs tabular-nums text-muted-foreground"
                  >
                    {totalPreviewMatches > 0
                      ? t('common.match_counter', {
                          current: Math.min(activePreviewMatchIdx + 1, totalPreviewMatches),
                          total: totalPreviewMatches,
                        })
                      : t('common.no_matches')}
                  </span>
                  <InputGroupButton
                    size="icon-xs"
                    aria-label={t('common.prev_match')}
                    data-testid="fs-viewer-prev-match"
                    disabled={navigableMatchCount === 0}
                    onClick={() => stepPreviewMatch(-1)}
                  >
                    <HugeiconsIcon icon={ArrowUp01Icon} strokeWidth={2} className="size-3" />
                  </InputGroupButton>
                  <InputGroupButton
                    size="icon-xs"
                    aria-label={t('common.next_match')}
                    data-testid="fs-viewer-next-match"
                    disabled={navigableMatchCount === 0}
                    onClick={() => stepPreviewMatch(1)}
                  >
                    <HugeiconsIcon icon={ArrowDown01Icon} strokeWidth={2} className="size-3" />
                  </InputGroupButton>
                  <InputGroupButton
                    size="icon-xs"
                    aria-label={t('common.clear')}
                    data-testid="fs-viewer-clear-search"
                    onClick={() => setPreviewSearch('')}
                  >
                    <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-3" />
                  </InputGroupButton>
                </InputGroupAddon>
              )}
            </InputGroup>
            <ScrollArea
              orientation="both"
              className="min-h-0 flex-1 rounded-md bg-muted/30"
              viewportRef={textScrollRef}
              viewportClassName={cn(
                'noone-log-text pr-4 pb-4 font-mono leading-relaxed text-foreground select-text transition-opacity',
                loadingFile && !editing && 'opacity-70'
              )}
              viewportProps={{ 'data-testid': 'fs-file-content' }}
              searchMatches={previewScrollMatches}
            >
              {previewLines.length === 0 ? (
                previewSearch.trim() ? (
                  <EmptyState
                    size="row"
                    announce
                    title={t('empty.fm_no_lines', { query: previewSearch.trim() })}
                    actions={[
                      {
                        label: t('empty.clear_filter'),
                        onClick: () => setPreviewSearch(''),
                        variant: 'link',
                      },
                    ]}
                  />
                ) : (
                  <div className="p-3 text-muted-foreground">
                    {emptyContentBeyondEof
                      ? t('fm.chunk_empty_beyond_eof')
                      : t('fm.empty_file_marker')}
                  </div>
                )
              ) : (
                <div className="py-2">
                  {previewLines.map((ln) => (
                    <div
                      key={ln.num}
                      data-scroll-match-context="true"
                      data-preview-line={`L${ln.num}`}
                      className="flex gap-3 px-3 hover:bg-muted/60"
                    >
                      <span className="min-w-10 shrink-0 select-none pr-2 text-right text-2xs tabular-nums text-muted-foreground/50">
                        {ln.num}
                      </span>
                      <span className="min-w-0 flex-1 whitespace-pre-wrap wrap-anywhere">
                        {renderPreviewLineText(ln.text)}
                      </span>
                    </div>
                  ))}
                </div>
              )}
            </ScrollArea>
          </>
        )}
      </div>

      {!editing && pagination.showPagination && (
        <div
          className="mt-2 flex shrink-0 flex-col gap-2 border-t border-border/60 pt-2"
          data-testid="fs-viewer-pagination"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex min-w-0 items-center gap-2">
              {showChunkSpinner && <Spinner className="size-3 shrink-0 text-muted-foreground" />}
              <span
                className="truncate font-mono text-2xs tabular-nums text-muted-foreground"
                data-testid="fs-chunk-info"
              >
                {chunkSummaryLabel}
                {pagination.eof ? ' · EOF' : ''}
              </span>
              <NativeSelect
                size="sm"
                className="w-24 [&_select]:h-6 [&_select]:py-0 [&_select]:pr-6 [&_select]:pl-2 [&_select]:font-mono [&_select]:text-2xs [&_svg]:right-2 [&_svg]:size-3"
                aria-label={t('fm.chunk_size_aria')}
                data-testid="fs-chunk-size-select"
                value={pagination.chunkLimit}
                disabled={busy || offlineCachedMode}
                onChange={(e) => onChangeChunkLimit(Number(e.target.value))}
              >
                {pagination.effectiveMode === 'lines'
                  ? LINES_CHUNK_LIMIT_OPTIONS.map((opt) => (
                      <NativeSelectOption key={opt} value={opt}>
                        {t('fm.chunk_lines_option', { count: opt })}
                      </NativeSelectOption>
                    ))
                  : BYTES_CHUNK_LIMIT_OPTIONS.map((opt) => (
                      <NativeSelectOption key={opt} value={opt}>
                        {t('fm.chunk_bytes_option', { kib: Math.round(opt / 1024) })}
                      </NativeSelectOption>
                    ))}
              </NativeSelect>
            </div>

            <form className="flex shrink-0 flex-col items-end gap-1" onSubmit={handleJumpSubmit}>
              <div className="flex items-center gap-1">
                <Input
                  type="text"
                  size="sm"
                  inputMode="numeric"
                  aria-invalid={Boolean(jumpError)}
                  aria-describedby={jumpError ? 'fs-chunk-jump-error' : undefined}
                  className={cn(
                    'h-6 w-16 px-2 font-mono text-2xs tabular-nums',
                    jumpError && 'border-destructive focus-visible:ring-destructive/40'
                  )}
                  data-testid="fs-chunk-jump-input"
                  aria-label={
                    pagination.effectiveMode === 'lines'
                      ? t('fm.chunk_jump_line_aria')
                      : t('fm.chunk_jump_page_aria')
                  }
                  placeholder={
                    pagination.effectiveMode === 'lines'
                      ? t('fm.chunk_jump_line_placeholder')
                      : t('fm.chunk_jump_page_placeholder')
                  }
                  value={jumpInput}
                  disabled={busy || offlineCachedMode}
                  onChange={(e) => {
                    setJumpInputState({ key: jumpSyncKey, value: e.target.value });
                    if (jumpError) setJumpError('');
                  }}
                />
                <Button
                  type="submit"
                  size="xs"
                  variant="ghost"
                  data-testid="fs-chunk-jump-btn"
                  disabled={busy || offlineCachedMode}
                >
                  {t('fm.chunk_jump_go')}
                </Button>
              </div>
              {jumpError && (
                <span
                  id="fs-chunk-jump-error"
                  role="alert"
                  className="text-3xs text-destructive"
                  data-testid="fs-chunk-jump-error"
                >
                  {jumpError}
                </span>
              )}
            </form>
          </div>

          <div className="flex items-center justify-between gap-2">
            <div className="flex min-w-0 items-center gap-2">
              <TooltipLabel content={t('fm.load_first_title')} side="top">
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  data-testid="fs-read-first-btn"
                  disabled={busy || offlineCachedMode || !pagination.hasPrev}
                  onClick={onLoadFirst}
                >
                  {t('fm.load_first')}
                </Button>
              </TooltipLabel>
              {pagination.effectiveMode === 'bytes' && (
                <span className="truncate font-mono text-2xs tabular-nums text-muted-foreground/80">
                  {fmtSize(pagination.rangeStart, false)}–{fmtSize(pagination.rangeEnd, false)}
                </span>
              )}
            </div>

            <div className="flex shrink-0 items-center gap-2">
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="fs-read-prev-btn"
                disabled={busy || offlineCachedMode || !pagination.hasPrev}
                onClick={onLoadPrev}
              >
                <HugeiconsIcon icon={ArrowLeft01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('fm.load_prev')}
              </Button>
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="fs-read-next-btn"
                disabled={busy || offlineCachedMode || !pagination.hasNext}
                onClick={onLoadNext}
              >
                {t('fm.load_next')}
                <HugeiconsIcon icon={ArrowRight01Icon} strokeWidth={2} data-icon="inline-end" />
              </Button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
};
