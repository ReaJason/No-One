import React, { useEffect, useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  Cancel01Icon,
  Copy01Icon,
  Image01Icon,
  Maximize01Icon,
  Minimize01Icon,
  PencilEdit01Icon,
  Search01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { FileTypeIcon } from '@/components/file-manager/FileIcons';
import { fmtSize, getPathBaseName } from '@/components/file-manager/pathUtils';
import {
  formatHexAsciiDump,
  hexToBytes,
  inferImageMime,
} from '@/components/file-manager/viewerUtils';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { copyText } from '@/lib/clipboard';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group';
import { Spinner } from '@/components/ui/spinner';
import { Textarea } from '@/components/ui/textarea';
import { pushToast } from '@/components/ui/toast';
import { TooltipGroup, TooltipLabel } from '@/components/ui/tooltip';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useI18n } from '@/lib/i18n';
import type { FsReadResponse } from '@/types';

interface Props {
  activeFile: FsReadResponse;
  readMode: 'bytes' | 'lines';
  editing: boolean;
  editorText: string;
  isEditorDirty: boolean;
  viewerMaximized: boolean;
  busy: boolean;
  onToggleMaximize: () => void;
  onClose: () => void;
  onSwitchReadMode: (mode: 'bytes' | 'lines') => void;
  onTailFile: () => void;
  onStartEdit: () => void;
  onEditorTextChange: (val: string) => void;
  onSaveEdit: () => void;
  onCancelEdit: () => void;
  onLoadNext: () => void;
}

export const FileViewerPanel: React.FC<Props> = ({
  activeFile,
  readMode,
  editing,
  editorText,
  isEditorDirty,
  viewerMaximized,
  busy,
  onToggleMaximize,
  onClose,
  onSwitchReadMode,
  onTailFile,
  onStartEdit,
  onEditorTextChange,
  onSaveEdit,
  onCancelEdit,
  onLoadNext,
}) => {
  const { t } = useI18n();
  const showSaveSpinner = useDelayedLoading(busy && editing);

  const [previewSearch, setPreviewSearch] = useState('');
  const [binaryViewMode, setBinaryViewMode] = useState<'image' | 'hex'>('image');
  const [imagePreviewUrl, setImagePreviewUrl] = useState<string | null>(null);
  const [imageDims, setImageDims] = useState<{ w: number; h: number } | null>(null);

  const activeFileName = getPathBaseName(activeFile.resolved_path);

  useEffect(() => {
    setPreviewSearch('');
  }, [activeFile.resolved_path]);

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

  const previewLines = useMemo(() => {
    if (activeFile.content_text === undefined) return [];
    const lines = activeFile.content_text.split('\n');
    const q = previewSearch.trim().toLowerCase();
    const mapped = lines.map((line, i) => ({ num: i + 1, text: line }));
    if (!q) return mapped;
    return mapped.filter((item) => item.text.toLowerCase().includes(q));
  }, [activeFile.content_text, previewSearch]);

  const formattedHexDump = useMemo(() => {
    if (!activeFile.is_binary) return '';
    return formatHexAsciiDump(
      activeFile.content_hex || '',
      activeFile.offset || 0,
      viewerMaximized ? 16 : 8
    );
  }, [activeFile.is_binary, activeFile.content_hex, activeFile.offset, viewerMaximized]);

  return (
    <div
      className={cn(
        'flex min-h-0 min-w-0 flex-col overflow-hidden bg-background pl-3',
        viewerMaximized ? 'flex-1' : 'w-[44%] min-w-[320px] max-w-[540px] shrink-0'
      )}
      data-testid="fs-file-viewer"
    >
      {/* Viewer Header */}
      <div className="flex shrink-0 flex-col gap-2 pb-2.5">
        <div className="flex items-start justify-between gap-2">
          <div className="flex min-w-0 items-start gap-2">
            <FileTypeIcon fileName={activeFileName} className="mt-0.5 size-4 shrink-0" />
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <span className="truncate font-mono text-xs font-semibold text-foreground">
                  {activeFileName}
                </span>
                {isEditorDirty && (
                  <span
                    className="text-[11px] font-medium text-status-warn"
                    data-testid="fs-editor-dirty-badge"
                  >
                    {t('fm.unsaved_badge')}
                  </span>
                )}
              </div>
              <div className="mt-0.5 font-mono text-[11px] tabular-nums text-muted-foreground">
                {fmtSize(activeFile.file_size, false)} · {activeFile.encoding} ·{' '}
                {activeFile.offset}→{activeFile.next_offset}
                {activeFile.eof ? ' EOF' : ''}
              </div>
            </div>
          </div>

          <TooltipGroup
            tight
            side="bottom"
            sideOffset={4}
            className="flex shrink-0 items-center gap-0.5"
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

        {/* Viewer Toolbar */}
        <div className="flex flex-wrap items-center gap-1">
          <Button
            size="xs"
            variant={readMode === 'bytes' ? 'secondary' : 'ghost'}
            data-testid="fs-mode-bytes"
            onClick={() => onSwitchReadMode('bytes')}
            disabled={busy}
          >
            {t('fm.bytes')}
          </Button>
          <Button
            size="xs"
            variant={readMode === 'lines' ? 'secondary' : 'ghost'}
            data-testid="fs-mode-lines"
            onClick={() => onSwitchReadMode('lines')}
            disabled={busy}
          >
            {t('fm.lines')}
          </Button>
          {!activeFile.is_binary && activeFile.file_size > 65536 && (
            <TooltipLabel content={t('fm.tail_64k_title')} side="bottom">
              <Button
                size="xs"
                variant="ghost"
                data-testid="fs-tail-btn"
                onClick={onTailFile}
                disabled={busy}
              >
                {t('fm.tail_64k')}
              </Button>
            </TooltipLabel>
          )}
          {!activeFile.is_binary && !editing && activeFile.file_size <= 512 * 1024 && (
            <Button size="xs" data-testid="fs-edit-btn" onClick={onStartEdit} disabled={busy}>
              <HugeiconsIcon icon={PencilEdit01Icon} strokeWidth={2} data-icon="inline-start" />
              {t('common.edit')}
            </Button>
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
          {editing && (
            <>
              <Button
                size="xs"
                data-testid="fs-save-edit-btn"
                onClick={onSaveEdit}
                disabled={busy}
              >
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
          {!activeFile.eof && (
            <Button
              size="xs"
              variant="outline"
              data-testid="fs-read-next-btn"
              disabled={busy}
              onClick={onLoadNext}
            >
              {t('fm.load_next')}
            </Button>
          )}
        </div>
      </div>

      {/* Viewer Body */}
      <div className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden">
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
                {imagePreviewUrl && (
                  <div className="flex items-center gap-1">
                    <Button
                      type="button"
                      size="xs"
                      variant={binaryViewMode === 'image' ? 'secondary' : 'ghost'}
                      data-testid="fs-binary-image-tab"
                      onClick={() => setBinaryViewMode('image')}
                    >
                      {t('fm.preview')}
                    </Button>
                    <Button
                      type="button"
                      size="xs"
                      variant={binaryViewMode === 'hex' ? 'secondary' : 'ghost'}
                      data-testid="fs-binary-hex-tab"
                      onClick={() => setBinaryViewMode('hex')}
                    >
                      {t('fm.hex_dump')}
                    </Button>
                  </div>
                )}
              </AlertDescription>
            </Alert>
            {imagePreviewUrl && binaryViewMode === 'image' ? (
              <div
                className="flex min-h-0 flex-1 flex-col items-center justify-center gap-3 overflow-auto rounded-md border border-border/60 bg-muted/25 p-4"
                data-testid="fs-image-preview"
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
                  <span className="font-mono text-[11px] tabular-nums text-muted-foreground">
                    {imageDims.w} × {imageDims.h} px · {fmtSize(activeFile.file_size, false)}
                  </span>
                )}
              </div>
            ) : (
              <pre
                className="min-h-0 flex-1 overflow-auto rounded-md bg-muted/35 p-3 font-mono text-[11px] leading-relaxed text-foreground"
                data-testid="fs-hex-dump"
              >
                {formattedHexDump}
              </pre>
            )}
          </div>
        ) : editing ? (
          <div className="flex min-h-0 flex-1 flex-col">
            <Textarea
              className="min-h-0 flex-1 resize-none font-mono text-xs leading-relaxed"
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
            <InputGroup className="w-full shrink-0">
              <InputGroupAddon align="inline-start">
                <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
              </InputGroupAddon>
              <InputGroupInput
                placeholder={t('fm.filter_lines')}
                value={previewSearch}
                onChange={(e) => setPreviewSearch(e.target.value)}
              />
            </InputGroup>
            <div
              className="min-h-0 flex-1 overflow-auto rounded-md bg-muted/30 font-mono text-xs leading-relaxed text-foreground"
              data-testid="fs-file-content"
            >
              {previewLines.length === 0 ? (
                <div className="p-3 text-muted-foreground">
                  {previewSearch.trim() ? t('common.no_matches') : t('fm.empty_file_marker')}
                </div>
              ) : (
                <div className="py-1.5">
                  {previewLines.map((ln) => (
                    <div key={ln.num} className="flex gap-3 px-2.5 hover:bg-muted/60">
                      <span className="w-9 shrink-0 select-none pr-2 text-right text-[11px] tabular-nums text-muted-foreground/50">
                        {ln.num}
                      </span>
                      <span className="min-w-0 flex-1 whitespace-pre-wrap break-all">
                        {ln.text || ' '}
                      </span>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </>
        )}
      </div>
    </div>
  );
};
