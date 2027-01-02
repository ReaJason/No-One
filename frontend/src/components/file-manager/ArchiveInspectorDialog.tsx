import React, { useCallback, useEffect, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  ArchiveRestoreIcon,
  ArrowLeft01Icon,
  ArrowRight01Icon,
  CheckmarkCircle02Icon,
  Folder01Icon,
  Link01Icon,
  RefreshIcon,
  Search01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError } from '@/api';
import { InlineErrorAlert, type InlineErrorValue } from '@/components/InlineErrorAlert';
import {
  fmtSize,
  getParentRemotePath,
  getPathBaseName,
  joinRemotePath,
} from '@/components/file-manager/pathUtils';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group';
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
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useI18n } from '@/lib/i18n';
import type { FsArchiveListResponse } from '@/types';

interface Props {
  siteId: string;
  archivePath: string | null;
  currentDir: string;
  onClose: () => void;
  onExtracted: (outputDir: string) => void | Promise<void>;
}

function defaultExtractOutput(archivePath: string): string {
  const parent = getParentRemotePath(archivePath);
  const base = getPathBaseName(archivePath);
  const stripped = base.replace(/\.zip$/i, '');
  const folder = stripped && stripped !== base ? stripped : `${base}_extracted`;
  return joinRemotePath(parent, folder);
}

export const ArchiveInspectorDialog: React.FC<Props> = ({
  siteId,
  archivePath,
  currentDir,
  onClose,
  onExtracted,
}) => {
  const { t, locale } = useI18n();
  const [listResp, setListResp] = useState<FsArchiveListResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [listError, setListError] = useState<InlineErrorValue>('');
  const [filterInput, setFilterInput] = useState('');
  const [appliedFilter, setAppliedFilter] = useState('');
  const [page, setPage] = useState(1);

  const [outputDir, setOutputDir] = useState('');
  const [overwrite, setOverwrite] = useState(false);
  const [password, setPassword] = useState('');
  const [extracting, setExtracting] = useState(false);
  const [extractError, setExtractError] = useState<InlineErrorValue>('');

  const reqSeqRef = useRef(0);
  const showLoadSpinner = useDelayedLoading(loading);
  const showExtractSpinner = useDelayedLoading(extracting);

  useEffect(() => {
    if (!archivePath) {
      reqSeqRef.current++;
      setListResp(null);
      setListError('');
      setExtractError('');
      setFilterInput('');
      setAppliedFilter('');
      setPage(1);
      setOverwrite(false);
      setPassword('');
      setLoading(false);
      setExtracting(false);
      return;
    }
    setOutputDir(defaultExtractOutput(archivePath));
    setFilterInput('');
    setAppliedFilter('');
    setPage(1);
    setOverwrite(false);
    setPassword('');
    setExtractError('');
  }, [archivePath]);

  useEffect(() => {
    if (!archivePath) return;
    const timer = window.setTimeout(() => {
      setAppliedFilter(filterInput.trim());
      setPage(1);
    }, 150);
    return () => window.clearTimeout(timer);
  }, [filterInput, archivePath]);

  const fetchArchiveList = useCallback(
    async (targetArchive: string, targetPage: number, targetFilter: string) => {
      const seq = ++reqSeqRef.current;
      setLoading(true);
      setListError('');
      try {
        const res = await api.fileArchiveList(siteId, {
          archive: targetArchive,
          format: 'zip',
          page: targetPage,
          page_size: 200,
          filter: targetFilter || undefined,
        });
        if (seq !== reqSeqRef.current) return;
        setListResp(res);
      } catch (err) {
        if (seq !== reqSeqRef.current) return;
        setListResp(null);
        setListError(classifyError(err, locale, { context: 'filesystem' }));
      } finally {
        if (seq === reqSeqRef.current) {
          setLoading(false);
        }
      }
    },
    [locale, siteId]
  );

  useEffect(() => {
    if (!archivePath) return;
    void fetchArchiveList(archivePath, page, appliedFilter);
  }, [archivePath, page, appliedFilter, fetchArchiveList]);

  async function handleExtractSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!archivePath || !listResp?.safe) return;
    const trimmedOut = outputDir.trim();
    if (!trimmedOut) return;
    const resolvedOutput = joinRemotePath(
      currentDir || getParentRemotePath(archivePath),
      trimmedOut
    );
    setExtracting(true);
    setExtractError('');
    try {
      const res = await api.fileArchiveExtract(siteId, {
        archive: archivePath,
        output: resolvedOutput,
        format: 'zip',
        ...(password.length > 0 ? { password } : {}),
        overwrite,
      });
      pushToast(
        t('fm.archive_extract_toast_success', {
          files: res.files,
          size: fmtSize(res.bytes_extracted, false),
          output: res.output,
        }),
        'success',
        4500
      );
      await onExtracted(res.output);
      onClose();
    } catch (err) {
      setExtractError(classifyError(err, locale, { context: 'filesystem' }));
    } finally {
      setExtracting(false);
    }
  }

  const archiveName = archivePath ? getPathBaseName(archivePath) : '';

  return (
    <Dialog
      open={Boolean(archivePath)}
      onOpenChange={(open) => {
        if (!open && !extracting) onClose();
      }}
    >
      <DialogContent
        scrollable={false}
        className="flex h-[min(700px,90vh)] flex-col overflow-hidden sm:max-w-4xl"
        data-testid="fs-archive-inspector-modal"
      >
        <DialogHeader className="shrink-0">
          <DialogTitle className="flex items-center gap-2">
            <HugeiconsIcon icon={ArchiveRestoreIcon} strokeWidth={2} className="size-4 shrink-0" />
            <span>{t('fm.archive_inspect_title')}</span>
            {archiveName && (
              <span className="truncate font-mono text-xs font-normal text-muted-foreground">
                {archiveName}
              </span>
            )}
          </DialogTitle>
        </DialogHeader>

        {archivePath && (
          <div
            className="shrink-0 truncate font-mono text-2xs text-muted-foreground"
            data-testid="fs-archive-inspector-path"
          >
            {archivePath}
          </div>
        )}

        {listError && (
          <InlineErrorAlert
            error={listError}
            className="shrink-0"
            data-testid="fs-archive-list-error"
          />
        )}

        {listResp && (
          <>
            <div
              className="flex shrink-0 flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-muted/40 px-3 py-2 text-xs"
              data-testid="fs-archive-summary"
            >
              <span className="font-mono text-2xs tabular-nums text-muted-foreground">
                {t('fm.archive_summary_meta', {
                  files: listResp.files,
                  dirs: listResp.directories,
                  symlinks: listResp.symlinks,
                  archiveSize: fmtSize(listResp.size, false),
                  uncompressedSize: fmtSize(listResp.total_uncompressed_bytes, false),
                })}
              </span>
              <Button
                type="button"
                size="xs"
                variant="ghost"
                disabled={loading || extracting}
                onClick={() =>
                  archivePath && void fetchArchiveList(archivePath, page, appliedFilter)
                }
              >
                <HugeiconsIcon
                  icon={RefreshIcon}
                  strokeWidth={2}
                  data-icon="inline-start"
                  className={cn(showLoadSpinner && 'animate-spin')}
                />
                {t('common.refresh')}
              </Button>
            </div>

            {listResp.safe ? (
              <Alert
                className="shrink-0 border-status-ok/40 bg-status-ok/5 py-2"
                data-testid="fs-archive-safety-banner"
                data-safe="true"
              >
                <HugeiconsIcon
                  icon={CheckmarkCircle02Icon}
                  strokeWidth={2}
                  className="text-status-ok"
                />
                <AlertDescription className="text-xs text-foreground">
                  {t('fm.archive_preflight_safe')}
                </AlertDescription>
              </Alert>
            ) : (
              <Alert
                variant="destructive"
                className="shrink-0 py-2"
                data-testid="fs-archive-safety-banner"
                data-safe="false"
              >
                <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                <AlertDescription className="text-xs">
                  {t('fm.archive_preflight_unsafe', {
                    count: listResp.violation_count,
                    first: listResp.first_violation || '',
                  })}
                </AlertDescription>
              </Alert>
            )}
          </>
        )}

        <div className="flex shrink-0 items-center justify-between gap-2">
          <InputGroup size="sm" className="w-72">
            <InputGroupAddon align="inline-start">
              <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
            </InputGroupAddon>
            <InputGroupInput
              aria-label={t('fm.archive_filter_placeholder')}
              placeholder={t('fm.archive_filter_placeholder')}
              data-testid="fs-archive-filter-input"
              value={filterInput}
              onChange={(e) => setFilterInput(e.target.value)}
            />
          </InputGroup>
          {listResp && (
            <div className="flex items-center gap-2">
              <span className="font-mono text-2xs tabular-nums text-muted-foreground">
                {t('fm.archive_entries_page', {
                  page: listResp.page,
                  shown: listResp.entries.length,
                  total: listResp.filtered_entries,
                })}
              </span>
              <Button
                type="button"
                size="xs"
                variant="ghost"
                disabled={loading || page <= 1}
                onClick={() => setPage((p) => Math.max(1, p - 1))}
              >
                <HugeiconsIcon icon={ArrowLeft01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('common.previous')}
              </Button>
              <Button
                type="button"
                size="xs"
                variant="ghost"
                disabled={loading || !listResp.has_more}
                onClick={() => setPage((p) => p + 1)}
              >
                {t('common.next')}
                <HugeiconsIcon icon={ArrowRight01Icon} strokeWidth={2} data-icon="inline-end" />
              </Button>
            </div>
          )}
        </div>

        <ScrollArea
          orientation="both"
          className="min-h-0 flex-1 rounded-lg border border-border"
          viewportClassName="pr-4 pb-4"
        >
          <Table data-testid="fs-archive-entries-table" containerClassName="overflow-visible">
            <TableHeader className="sticky top-0 z-10 bg-background/95 backdrop-blur-xs">
              <TableRow>
                <TableHead>{t('fm.archive_col_entry')}</TableHead>
                <TableHead className="w-20">{t('fm.archive_col_type')}</TableHead>
                <TableHead className="w-24 text-right">{t('fm.archive_col_size')}</TableHead>
                <TableHead className="w-20">{t('fm.archive_col_method')}</TableHead>
                <TableHead className="w-48">{t('fm.archive_col_status')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {loading && !listResp ? (
                <TableRow>
                  <TableCell colSpan={5} className="py-8 text-center text-xs text-muted-foreground">
                    <span className="inline-flex items-center gap-2">
                      <Spinner className="size-3" />
                      {t('common.loading')}
                    </span>
                  </TableCell>
                </TableRow>
              ) : listResp && listResp.entries.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={5} className="py-8 text-center text-xs text-muted-foreground">
                    {t('fm.archive_empty_entries')}
                  </TableCell>
                </TableRow>
              ) : (
                (listResp?.entries || []).map((entry, idx) => {
                  const unsafe = Boolean(entry.unsafe_reason);
                  return (
                    <TableRow
                      key={`${entry.name}-${idx}`}
                      className={cn(unsafe && 'bg-destructive/8 hover:bg-destructive/12')}
                      data-testid={unsafe ? 'fs-archive-entry-unsafe' : 'fs-archive-entry-safe'}
                    >
                      <TableCell className="font-mono text-xs">
                        <div className="flex flex-col gap-1">
                          <span className="break-all text-foreground">{entry.name}</span>
                          {entry.symlink_target && (
                            <span className="inline-flex items-center gap-1 text-2xs text-muted-foreground">
                              <HugeiconsIcon icon={Link01Icon} strokeWidth={2} className="size-3" />
                              <span className="break-all">→ {entry.symlink_target}</span>
                            </span>
                          )}
                        </div>
                      </TableCell>
                      <TableCell className="font-mono text-2xs text-muted-foreground">
                        {entry.type}
                      </TableCell>
                      <TableCell className="text-right font-mono text-2xs tabular-nums text-muted-foreground">
                        {fmtSize(entry.size, entry.type === 'dir')}
                      </TableCell>
                      <TableCell className="font-mono text-2xs text-muted-foreground">
                        {entry.method || '-'}
                      </TableCell>
                      <TableCell>
                        <div className="flex flex-wrap items-center gap-1">
                          {entry.encrypted && (
                            <Badge
                              variant="outline"
                              className="font-mono text-2xs"
                              data-testid="fs-archive-entry-encrypted"
                            >
                              {t('fm.archive_status_encrypted')}
                            </Badge>
                          )}
                          {unsafe ? (
                            <Badge
                              variant="destructive"
                              className="h-auto whitespace-normal font-mono text-2xs"
                              data-testid="fs-archive-unsafe-reason"
                            >
                              {entry.unsafe_reason}
                            </Badge>
                          ) : (
                            <Badge variant="secondary" className="font-mono text-2xs">
                              {t('fm.archive_status_safe')}
                            </Badge>
                          )}
                        </div>
                      </TableCell>
                    </TableRow>
                  );
                })
              )}
            </TableBody>
          </Table>
        </ScrollArea>

        {listResp && !listResp.safe ? (
          <div className="flex shrink-0 flex-col gap-3 rounded-lg border border-destructive/35 bg-destructive/5 p-3">
            <span className="text-xs font-medium text-destructive">
              {t('fm.archive_extract_blocked_hint')}
            </span>
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={extracting}
                onClick={onClose}
              >
                {t('common.close')}
              </Button>
              <Button type="button" size="sm" data-testid="fs-archive-extract-submit" disabled>
                <HugeiconsIcon icon={ArchiveRestoreIcon} strokeWidth={2} data-icon="inline-start" />
                {t('fm.archive_extract_submit')}
              </Button>
            </DialogFooter>
          </div>
        ) : (
          <form
            onSubmit={handleExtractSubmit}
            className="flex shrink-0 flex-col gap-2 rounded-lg border border-border bg-muted/35 p-3"
          >
            <div className="text-xs font-medium text-foreground">
              {t('fm.archive_extract_section')}
            </div>
            {extractError && (
              <InlineErrorAlert
                error={extractError}
                className="py-2"
                data-testid="fs-archive-extract-error"
              />
            )}
            <div className="flex flex-wrap items-end gap-2">
              <Field className="min-w-60 flex-1">
                <FieldLabel htmlFor="fs-archive-extract-output-input">
                  {t('fm.archive_extract_output')}
                </FieldLabel>
                <Input
                  id="fs-archive-extract-output-input"
                  size="sm"
                  className="font-mono"
                  data-testid="fs-archive-extract-output"
                  value={outputDir}
                  onChange={(e) => setOutputDir(e.target.value)}
                  disabled={extracting}
                  required
                />
              </Field>
              {currentDir && (
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  data-testid="fs-archive-extract-use-cwd"
                  disabled={extracting}
                  onClick={() => setOutputDir(currentDir)}
                >
                  <HugeiconsIcon icon={Folder01Icon} strokeWidth={2} data-icon="inline-start" />
                  {t('fm.archive_extract_use_cwd')}
                </Button>
              )}
            </div>
            <Field>
              <FieldLabel htmlFor="fs-archive-extract-password-input">
                {t('fm.archive_password')}
              </FieldLabel>
              <Input
                id="fs-archive-extract-password-input"
                size="sm"
                type="text"
                autoComplete="off"
                className="font-mono"
                data-testid="fs-archive-extract-password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                disabled={extracting}
              />
              <span className="text-2xs leading-relaxed text-muted-foreground">
                {t('fm.archive_password_hint')}
              </span>
            </Field>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <Field orientation="horizontal" className="w-auto">
                <Checkbox
                  id="fs-archive-extract-overwrite-check"
                  data-testid="fs-archive-extract-overwrite"
                  checked={overwrite}
                  disabled={extracting || !listResp?.safe}
                  onCheckedChange={(checked) => setOverwrite(checked)}
                />
                <FieldLabel htmlFor="fs-archive-extract-overwrite-check" className="font-normal">
                  {t('fm.archive_extract_overwrite')}
                </FieldLabel>
              </Field>
            </div>
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={extracting}
                onClick={onClose}
              >
                {t('common.close')}
              </Button>
              <Button
                type="submit"
                size="sm"
                data-testid="fs-archive-extract-submit"
                disabled={loading || extracting || !listResp?.safe || !outputDir.trim()}
              >
                {showExtractSpinner && <Spinner data-icon="inline-start" />}
                <HugeiconsIcon icon={ArchiveRestoreIcon} strokeWidth={2} data-icon="inline-start" />
                {t('fm.archive_extract_submit')}
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
};
