import React, { useEffect, useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  Copy01Icon,
  Delete02Icon,
  Download01Icon,
  Folder01Icon,
  HardDriveDownloadIcon,
  Image01Icon,
} from '@hugeicons/core-free-icons';

import { ApiError, api, formatErrorHint } from '@/api';
import { getRemoteBaseName } from '@/components/file-manager/pathUtils';
import { KeyValueRow, parseNumericBytes } from '@/components/plugins/PluginExecutionResultCard';
import { extractParentDirectory } from '@/components/plugins/pluginCatalog';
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
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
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
import { saveFileWithPicker } from '@/lib/saveFile';
import type { PluginExecResponse } from '@/types';

type BusyAction = '' | 'preview' | 'save-local' | 'workspace' | 'browser' | 'delete';

interface Props {
  response: PluginExecResponse;
  siteId: string;
  onOpenPathInFiles?: (dirPath: string) => void;
}

interface DesktopDisplay {
  index?: number;
  id?: string;
  primary?: number | boolean;
  x?: number;
  y?: number;
  width?: number;
  height?: number;
  dpi?: number;
  scale_factor?: string;
  dpi_source?: string;
}

function parseDisplays(raw?: string): DesktopDisplay[] {
  if (!raw) return [];
  try {
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed) ? (parsed as DesktopDisplay[]) : [];
  } catch {
    return [];
  }
}

function decodeBase64(encoded: string): Uint8Array<ArrayBuffer> {
  const binary = atob(encoded);
  const bytes = new Uint8Array(new ArrayBuffer(binary.length));
  for (let index = 0; index < binary.length; index += 1) {
    bytes[index] = binary.charCodeAt(index);
  }
  return bytes;
}

function isPrimary(display: DesktopDisplay): boolean {
  return display.primary === 1 || display.primary === true;
}

function transferTerminal(status: string): boolean {
  return status === 'completed' || status === 'failed' || status === 'canceled';
}

async function waitForTransfer(siteId: string, taskId: string, initialStatus: string) {
  let status = initialStatus;
  const deadline = Date.now() + 5 * 60 * 1000;
  while (!transferTerminal(status)) {
    if (Date.now() > deadline) {
      throw new ApiError('timeout', 'file transfer did not complete in time', 0);
    }
    await new Promise((resolve) => window.setTimeout(resolve, 400));
    const { transfer } = await api.getFileTransfer(siteId, taskId);
    status = transfer.status;
    if (status === 'failed' || status === 'canceled') {
      throw new ApiError(
        transfer.error_code || `transfer_${status}`,
        transfer.error_message || `file transfer ${status}`,
        0
      );
    }
  }
}

export const DesktopScreenshotResult: React.FC<Props> = ({
  response,
  siteId,
  onOpenPathInFiles,
}) => {
  const { t } = useI18n();
  const [inlineUrl, setInlineUrl] = useState('');
  const [inlineError, setInlineError] = useState('');
  const [fileUrl, setFileUrl] = useState('');
  const [previewError, setPreviewError] = useState('');
  const [previewLoading, setPreviewLoading] = useState(false);
  const [busy, setBusy] = useState<BusyAction>('');
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [deleted, setDeleted] = useState(false);
  const data = response.result ?? {};
  const isProbe = data.action === 'probe';
  const ok = data.ok === '1';
  const displays = useMemo(() => parseDisplays(data.displays_json), [data.displays_json]);
  const imageBase64 = data.image_base64 || '';
  const remotePath = data.path || '';
  const inlineIncluded = data.inline_included === '1' && imageBase64.length > 0;
  const filename = remotePath ? getRemoteBaseName(remotePath) : 'desktop.png';

  useEffect(() => {
    setInlineError('');
    if (!imageBase64) {
      setInlineUrl('');
      return;
    }
    let url = '';
    try {
      url = URL.createObjectURL(new Blob([decodeBase64(imageBase64)], { type: 'image/png' }));
      setInlineUrl(url);
    } catch {
      setInlineUrl('');
      setInlineError(t('plugins.desktop_inline_decode_error'));
    }
    return () => {
      if (url) URL.revokeObjectURL(url);
    };
  }, [imageBase64, t]);

  useEffect(() => {
    setFileUrl('');
    setPreviewError('');
    setDeleted(false);
  }, [remotePath, imageBase64]);

  useEffect(() => {
    if (!fileUrl) return;
    return () => URL.revokeObjectURL(fileUrl);
  }, [fileUrl]);

  async function copyValue(value: string) {
    if (await copyText(value)) {
      pushToast(t('common.copied'), 'success', 1800);
    }
  }

  async function loadFilePreview() {
    if (!remotePath) return;
    setBusy('preview');
    setPreviewLoading(true);
    setPreviewError('');
    try {
      const { blob } = await api.fileDownloadBlob(siteId, remotePath);
      setFileUrl(URL.createObjectURL(blob));
    } catch (err) {
      setPreviewError(formatErrorHint(err));
    } finally {
      setPreviewLoading(false);
      setBusy('');
    }
  }

  async function saveInlineToLocal() {
    setBusy('save-local');
    try {
      const saved = await saveFileWithPicker({
        filename,
        content: imageBase64,
        encoding: 'base64',
        contentType: 'image/png',
      });
      if (saved.status === 'saved') {
        pushToast(
          saved.path
            ? t('plugins.desktop_toast_saved_local_path', { name: filename, path: saved.path })
            : t('plugins.desktop_toast_saved_local', { name: filename }),
          'success'
        );
      }
    } catch (err) {
      pushToast(formatErrorHint(err), 'error', 5000);
    } finally {
      setBusy('');
    }
  }

  async function saveFileToLocal() {
    setBusy('save-local');
    try {
      const { transfer } = await api.startFileDownloadTransfer(siteId, {
        path: remotePath,
        destination: 'browser',
        save_as: filename,
      });
      await waitForTransfer(siteId, transfer.id, transfer.status);
      const saved = await api.exportFileTransferArtifact(siteId, transfer.id, filename);
      if (saved.status === 'saved') {
        pushToast(
          saved.path
            ? t('plugins.desktop_toast_saved_local_path', { name: filename, path: saved.path })
            : t('plugins.desktop_toast_saved_local', { name: filename }),
          'success'
        );
      }
    } catch (err) {
      pushToast(formatErrorHint(err), 'error', 5000);
    } finally {
      setBusy('');
    }
  }

  async function saveToWorkspace() {
    setBusy('workspace');
    try {
      const res = await api.fileDownloadSave(siteId, remotePath);
      pushToast(
        t('plugins.desktop_toast_saved_workspace', {
          name: filename,
          path: res.local_path || res.resolved_path,
        }),
        'success'
      );
    } catch (err) {
      pushToast(formatErrorHint(err), 'error', 5000);
    } finally {
      setBusy('');
    }
  }

  async function downloadInBrowser() {
    setBusy('browser');
    try {
      const saved = await api.fileDownloadBrowser(siteId, remotePath);
      if (saved.status === 'saved') {
        pushToast(t('plugins.desktop_toast_downloaded', { name: filename }), 'success');
      }
    } catch (err) {
      pushToast(formatErrorHint(err), 'error', 5000);
    } finally {
      setBusy('');
    }
  }

  async function deleteRemoteFile() {
    setBusy('delete');
    try {
      await api.fileDelete(siteId, remotePath, false);
      setDeleted(true);
      setDeleteOpen(false);
      setFileUrl('');
      pushToast(t('plugins.desktop_toast_deleted', { path: remotePath }), 'success');
    } catch (err) {
      pushToast(formatErrorHint(err), 'error', 5000);
    } finally {
      setBusy('');
    }
  }

  return (
    <div className="flex flex-col gap-3" data-testid="desktop-screenshot-result">
      {!ok && (
        <Alert variant="destructive" data-testid="desktop-screenshot-error">
          <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
          <AlertDescription className="font-mono text-xs">
            {data.error_code ? `[${data.error_code}] ` : ''}
            {data.error_message || t('plugins.ext_result_failed')}
          </AlertDescription>
        </Alert>
      )}

      {isProbe && data.available === '0' && (
        <Alert variant="warning" data-testid="desktop-probe-unavailable">
          <AlertDescription>{t('plugins.desktop_probe_unavailable')}</AlertDescription>
        </Alert>
      )}

      {isProbe && data.permission_hint && (
        <Alert variant="warning">
          <AlertDescription>{data.permission_hint}</AlertDescription>
        </Alert>
      )}

      {isProbe ? (
        <div className="flex flex-col gap-3">
          <div className="grid gap-x-6 md:grid-cols-2">
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_runtime')}
              value={data.runtime}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_language_version')}
              value={data.language_version}
            />
            <KeyValueRow hideIfEmpty label={t('plugins.desktop_field_os')} value={data.os_name} />
            <KeyValueRow hideIfEmpty label={t('plugins.desktop_field_arch')} value={data.os_arch} />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_supported')}
              value={data.supported}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_available')}
              value={data.available}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_headless')}
              value={data.headless}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_module')}
              value={data.desktop_module_present}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_session_state')}
              value={data.session_state}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_reason')}
              value={data.reason_code}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_display_count')}
              value={data.display_count}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_dpi_source')}
              value={data.dpi_source}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_session_id')}
              value={data.session_id}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_window_station')}
              value={data.interactive_window_station}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_input_desktop')}
              value={data.input_desktop_accessible}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_input_desktop_name')}
              value={data.input_desktop_name}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_duration')}
              value={data.duration_ms}
            />
          </div>
          <ScrollArea orientation="both" className="rounded-md border border-border/70">
            <Table
              density="compact"
              containerClassName="overflow-visible"
              className="w-full min-w-max text-left"
            >
              <TableHeader className="bg-muted/40 text-muted-foreground">
                <TableRow className="hover:bg-transparent">
                  <TableHead className="px-3">{t('plugins.desktop_col_index')}</TableHead>
                  <TableHead className="px-3">{t('plugins.desktop_col_primary')}</TableHead>
                  <TableHead className="px-3">{t('plugins.desktop_col_bounds')}</TableHead>
                  <TableHead className="px-3">{t('plugins.desktop_col_resolution')}</TableHead>
                  <TableHead className="px-3">{t('plugins.desktop_col_dpi')}</TableHead>
                  <TableHead className="px-3">{t('plugins.desktop_col_scale')}</TableHead>
                  <TableHead className="px-3">{t('plugins.desktop_col_dpi_source')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {displays.map((display) => (
                  <TableRow key={`${display.index ?? 'x'}-${display.id ?? ''}`}>
                    <TableCell className="px-3 font-mono">
                      {display.index ?? '-'}
                      {display.id && (
                        <span className="ml-2 text-muted-foreground">{display.id}</span>
                      )}
                    </TableCell>
                    <TableCell className="px-3 font-mono">
                      {isPrimary(display)
                        ? t('plugins.desktop_primary_yes')
                        : t('plugins.desktop_primary_no')}
                    </TableCell>
                    <TableCell className="px-3 font-mono">
                      {display.x ?? '-'}, {display.y ?? '-'}
                    </TableCell>
                    <TableCell className="px-3 font-mono">
                      {display.width ?? '-'} × {display.height ?? '-'}
                    </TableCell>
                    <TableCell className="px-3 font-mono">{display.dpi ?? '-'}</TableCell>
                    <TableCell className="px-3 font-mono">{display.scale_factor || '-'}</TableCell>
                    <TableCell className="px-3 font-mono">{display.dpi_source || '-'}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </ScrollArea>
        </div>
      ) : (
        <div className="flex flex-col gap-3">
          <div className="grid gap-x-6 md:grid-cols-2">
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_target')}
              value={data.target}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_display_index')}
              value={data.display_index}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_dimensions')}
              value={data.width && data.height ? `${data.width} × ${data.height}` : ''}
            />
            <KeyValueRow hideIfEmpty label={t('plugins.desktop_field_dpi')} value={data.dpi} />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_scale')}
              value={data.scale_factor}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_dpi_source')}
              value={data.dpi_source}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_path')}
              value={remotePath}
              onCopy={remotePath ? () => void copyValue(remotePath) : undefined}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_temporary')}
              value={data.temporary}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_file_size')}
              value={data.file_size ? parseNumericBytes(data.file_size) : ''}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_sha256')}
              value={data.sha256}
              onCopy={data.sha256 ? () => void copyValue(data.sha256) : undefined}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_inline')}
              value={data.inline_included}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_inline_reason')}
              value={data.inline_skipped_reason}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_max_inline')}
              value={data.max_inline_bytes}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_captured_at')}
              value={data.captured_at}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_duration')}
              value={data.duration_ms}
            />
            <KeyValueRow
              hideIfEmpty
              label={t('plugins.desktop_field_reason')}
              value={data.reason_code}
            />
          </div>

          {(inlineUrl || fileUrl) && (
            <div className="overflow-hidden rounded-md border border-border/70 bg-muted/20">
              <img
                src={inlineUrl || fileUrl}
                alt={t('plugins.desktop_preview_alt')}
                className="max-h-[560px] w-full object-contain"
                data-testid="desktop-screenshot-preview"
              />
            </div>
          )}

          {inlineError && (
            <Alert variant="destructive">
              <AlertDescription className="text-xs">{inlineError}</AlertDescription>
            </Alert>
          )}
          {previewError && (
            <Alert variant="destructive" data-testid="desktop-preview-error">
              <AlertDescription className="text-xs">{previewError}</AlertDescription>
            </Alert>
          )}

          {remotePath && !deleted && (
            <div className="flex flex-wrap gap-2">
              {!inlineIncluded && (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="desktop-screenshot-load-preview"
                  disabled={Boolean(busy)}
                  onClick={() => void loadFilePreview()}
                >
                  {previewLoading ? (
                    <Spinner className="size-3" />
                  ) : (
                    <HugeiconsIcon icon={Image01Icon} strokeWidth={2} data-icon="inline-start" />
                  )}
                  {t('plugins.desktop_action_load_preview')}
                </Button>
              )}
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="desktop-screenshot-save-local"
                disabled={Boolean(busy)}
                onClick={() => void (inlineIncluded ? saveInlineToLocal() : saveFileToLocal())}
              >
                <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('plugins.desktop_action_save_local')}
              </Button>
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="desktop-screenshot-save-workspace"
                disabled={Boolean(busy)}
                onClick={() => void saveToWorkspace()}
              >
                <HugeiconsIcon
                  icon={HardDriveDownloadIcon}
                  strokeWidth={2}
                  data-icon="inline-start"
                />
                {t('plugins.desktop_action_save_workspace')}
              </Button>
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="desktop-screenshot-browser-download"
                disabled={Boolean(busy)}
                onClick={() => void downloadInBrowser()}
              >
                <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('plugins.desktop_action_browser_download')}
              </Button>
              {onOpenPathInFiles && (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="desktop-screenshot-open-dir"
                  disabled={Boolean(busy)}
                  onClick={() => onOpenPathInFiles(extractParentDirectory(remotePath))}
                >
                  <HugeiconsIcon icon={Folder01Icon} strokeWidth={2} data-icon="inline-start" />
                  {t('plugins.desktop_action_open_dir')}
                </Button>
              )}
              <Button
                type="button"
                size="xs"
                variant="destructive-ghost"
                data-testid="desktop-screenshot-delete"
                disabled={Boolean(busy)}
                onClick={() => setDeleteOpen(true)}
              >
                <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} data-icon="inline-start" />
                {t('plugins.desktop_action_delete_remote')}
              </Button>
            </div>
          )}

          {deleted && (
            <Alert variant="warning">
              <AlertDescription>{t('plugins.desktop_deleted_notice')}</AlertDescription>
            </Alert>
          )}

          {!inlineIncluded && !fileUrl && remotePath && !deleted && (
            <span className="text-2xs text-muted-foreground">
              {t('plugins.desktop_file_preview_hint')}
            </span>
          )}
        </div>
      )}

      <div className="flex flex-wrap gap-2 border-t border-border/60 pt-3">
        {remotePath && (
          <Button
            type="button"
            size="xs"
            variant="ghost"
            data-testid="desktop-screenshot-copy-path"
            onClick={() => void copyValue(remotePath)}
          >
            <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('plugins.desktop_action_copy_path')}
          </Button>
        )}
        {imageBase64 && (
          <Button
            type="button"
            size="xs"
            variant="ghost"
            data-testid="desktop-screenshot-copy-base64"
            onClick={() => void copyValue(imageBase64)}
          >
            <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('plugins.desktop_action_copy_base64')}
          </Button>
        )}
        <Button
          type="button"
          size="xs"
          variant="ghost"
          data-testid="desktop-screenshot-copy-json"
          onClick={() => void copyValue(JSON.stringify(data, null, 2))}
        >
          <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
          {t('plugins.desktop_action_copy_json')}
        </Button>
        <Button
          type="button"
          size="xs"
          variant="ghost"
          data-testid="desktop-screenshot-copy-logs"
          onClick={() => void copyValue(JSON.stringify(response.logs ?? [], null, 2))}
        >
          <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
          {t('plugins.desktop_action_copy_logs')}
        </Button>
      </div>

      <AlertDialog open={deleteOpen} onOpenChange={setDeleteOpen}>
        <AlertDialogContent data-testid="desktop-screenshot-delete-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('plugins.desktop_delete_title')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('plugins.desktop_delete_desc', { path: remotePath })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy === 'delete'}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              data-testid="desktop-screenshot-delete-confirm"
              disabled={busy === 'delete'}
              onClick={() => void deleteRemoteFile()}
            >
              {busy === 'delete' ? <Spinner className="size-3" /> : null}
              {t('plugins.desktop_delete_confirm')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
};
