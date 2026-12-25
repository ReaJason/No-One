import React, { useEffect, useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { AlertCircleIcon, FolderArchiveIcon, ArchiveRestoreIcon } from '@hugeicons/core-free-icons';

import { api, formatErrorHint } from '@/api';
import { formatBytes } from '@/components/diagnostics/formatters';
import { joinRemotePath } from '@/components/file-manager/pathUtils';
import {
  ARCHIVE_PREFLIGHT_MESSAGE_KEYS,
  analyzeArchivePlan,
  hasBlockingArchiveIssue,
} from '@/components/file-manager/archivePreflight';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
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
import { Spinner } from '@/components/ui/spinner';
import { Textarea } from '@/components/ui/textarea';
import { pushToast } from '@/components/ui/toast';
import { useI18n, type I18nKey } from '@/lib/i18n';
import type { Site } from '@/types';

export type TerminalCodeOperation = 'zip-compress' | 'zip-extract';

export interface CodeOperationCompletion {
  cmd: string;
  stdout: string;
  backend: string;
  durationMs: number;
}

interface Props {
  site: Site;
  cwd: string;
  operation: TerminalCodeOperation | null;
  onOpenChange: (open: boolean) => void;
  onCompleted?: (completion: CodeOperationCompletion) => void;
}

export function CodeOperationsDialog({ site, cwd, operation, onOpenChange, onCompleted }: Props) {
  const { t } = useI18n();
  const [paths, setPaths] = useState('');
  const [output, setOutput] = useState('');
  const [level, setLevel] = useState('6');
  const [password, setPassword] = useState('');
  const [includeRoot, setIncludeRoot] = useState(true);
  const [overwrite, setOverwrite] = useState(false);
  const [archive, setArchive] = useState('');
  const [extractOutput, setExtractOutput] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!operation) return;
    setError('');
    setBusy(false);
    if (operation === 'zip-compress') {
      setPaths(cwd);
      setOutput(joinRemotePath(cwd || '/', 'noone-archive.zip'));
      setLevel('6');
      setPassword('');
      setIncludeRoot(true);
      setOverwrite(false);
    } else {
      setArchive('');
      setExtractOutput(cwd);
      setPassword('');
      setOverwrite(false);
    }
  }, [operation, cwd]);

  const isCompress = operation === 'zip-compress';
  const title = isCompress ? t('term.code_op_compress_title') : t('term.code_op_extract_title');
  const compressPaths = useMemo(
    () =>
      paths
        .split(/\r?\n/)
        .map((value) => value.trim())
        .filter(Boolean),
    [paths]
  );
  const compressPlanIssues = useMemo(
    () => (operation === 'zip-compress' ? analyzeArchivePlan(compressPaths, output, cwd) : []),
    [compressPaths, cwd, operation, output]
  );
  const compressBlocking = hasBlockingArchiveIssue(compressPlanIssues);

  function preflightMessage(issue: (typeof compressPlanIssues)[number]): string {
    let params: Record<string, string> = { path: issue.paths[0] ?? '' };
    if (issue.code === 'output_inside_source') params = { source: issue.paths[0] ?? '' };
    if (issue.code === 'overlapping_sources') params = { paths: issue.paths.join(' ↔ ') };
    return t(ARCHIVE_PREFLIGHT_MESSAGE_KEYS[issue.code] as I18nKey, params);
  }

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!site || busy) return;
    setError('');
    if (isCompress) {
      const cleanPaths = paths
        .split(/\r?\n/)
        .map((value) => value.trim())
        .filter(Boolean);
      if (cleanPaths.length === 0) {
        setError(t('term.code_op_missing_paths'));
        return;
      }
      if (!output.trim()) {
        setError(t('term.code_op_missing_output'));
        return;
      }
      setBusy(true);
      try {
        const started = performance.now();
        const res = await api.fileArchive(site.id, {
          paths: cleanPaths,
          output: output.trim(),
          format: 'zip',
          level: Number(level),
          ...(password.length > 0 ? { password } : {}),
          overwrite,
          include_root: includeRoot,
        });
        const sizeText = formatBytes(res.size);
        pushToast(
          t('fm.archive_toast_success', {
            path: res.archive,
            files: res.files,
            size: sizeText,
          }),
          'success'
        );
        onCompleted?.({
          cmd: t('term.code_op_compress_cmd', { output: res.archive }),
          stdout: t('term.code_op_compress_done', {
            path: res.archive,
            files: res.files,
            dirs: res.directories,
            size: sizeText,
            sha256: res.sha256,
          }),
          backend: 'archive.pack',
          durationMs: Math.max(0, Math.round(performance.now() - started)),
        });
        onOpenChange(false);
      } catch (err) {
        setError(formatErrorHint(err));
      } finally {
        setBusy(false);
      }
      return;
    }

    if (!archive.trim()) {
      setError(t('term.code_op_missing_archive'));
      return;
    }
    if (!extractOutput.trim()) {
      setError(t('term.code_op_missing_output'));
      return;
    }
    setBusy(true);
    try {
      const preflight = await api.fileArchiveList(site.id, {
        archive: archive.trim(),
        format: 'zip',
        page: 1,
        page_size: 1,
      });
      if (!preflight.safe) {
        setError(
          t('fm.archive_preflight_unsafe', {
            count: preflight.violation_count,
            first: preflight.first_violation || '',
          })
        );
        return;
      }
      const started = performance.now();
      const res = await api.fileArchiveExtract(site.id, {
        archive: archive.trim(),
        output: extractOutput.trim(),
        format: 'zip',
        ...(password.length > 0 ? { password } : {}),
        overwrite,
      });
      const sizeText = formatBytes(res.bytes_extracted);
      pushToast(
        t('fm.archive_extract_toast_success', {
          files: res.files,
          size: sizeText,
          output: res.output,
        }),
        'success'
      );
      onCompleted?.({
        cmd: t('term.code_op_extract_cmd', { output: res.output }),
        stdout: t('term.code_op_extract_done', {
          files: res.files,
          dirs: res.directories,
          size: sizeText,
          output: res.output,
        }),
        backend: 'archive.pack',
        durationMs: Math.max(0, Math.round(performance.now() - started)),
      });
      onOpenChange(false);
    } catch (err) {
      setError(formatErrorHint(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={Boolean(operation)} onOpenChange={(open) => onOpenChange(open)}>
      <DialogContent className="sm:max-w-lg" data-testid="terminal-code-op-modal">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <HugeiconsIcon
              icon={isCompress ? FolderArchiveIcon : ArchiveRestoreIcon}
              strokeWidth={2}
              className="size-4 text-primary"
            />
            {title}
          </DialogTitle>
        </DialogHeader>
        <p className="text-xs leading-relaxed text-muted-foreground">
          {t('term.code_op_runtime_note')}
        </p>
        {error && (
          <Alert variant="destructive">
            <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
            <AlertDescription data-testid="terminal-code-op-error">{error}</AlertDescription>
          </Alert>
        )}
        <form onSubmit={(e) => void handleSubmit(e)} className="flex flex-col gap-4">
          <FieldGroup>
            {isCompress ? (
              <>
                <Field>
                  <FieldLabel htmlFor="terminal-code-op-paths">
                    {t('term.code_op_paths_label')}
                  </FieldLabel>
                  <Textarea
                    id="terminal-code-op-paths"
                    data-testid="terminal-code-op-paths"
                    className="min-h-20 font-mono text-2xs"
                    value={paths}
                    onChange={(e) => setPaths(e.target.value)}
                    placeholder={t('term.code_op_paths_placeholder')}
                    disabled={busy}
                  />
                  <FieldDescription>{t('term.code_op_paths_hint')}</FieldDescription>
                </Field>
                <Field>
                  <FieldLabel htmlFor="terminal-code-op-output">
                    {t('fm.archive_output')}
                  </FieldLabel>
                  <Input
                    id="terminal-code-op-output"
                    size="sm"
                    data-testid="terminal-code-op-output"
                    className="font-mono text-2xs"
                    value={output}
                    onChange={(e) => setOutput(e.target.value)}
                    disabled={busy}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="terminal-code-op-password">
                    {t('fm.archive_password')}
                  </FieldLabel>
                  <Input
                    id="terminal-code-op-password"
                    size="sm"
                    data-testid="terminal-code-op-password"
                    type="text"
                    autoComplete="off"
                    className="font-mono text-2xs"
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    placeholder={t('fm.archive_password_placeholder')}
                    disabled={busy}
                  />
                  <FieldDescription>{t('fm.archive_password_hint')}</FieldDescription>
                </Field>
                {compressPlanIssues.length > 0 && (
                  <Alert
                    variant={compressBlocking ? 'destructive' : undefined}
                    data-testid="terminal-code-op-preflight"
                  >
                    <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                    <AlertDescription>
                      <div className="text-xs font-medium">{t('fm.archive_preflight_title')}</div>
                      <ul className="list-disc ps-4 text-xs">
                        {compressPlanIssues.map((issue, index) => (
                          <li key={`${issue.code}-${index}`}>{preflightMessage(issue)}</li>
                        ))}
                      </ul>
                    </AlertDescription>
                  </Alert>
                )}
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <Field>
                    <FieldLabel htmlFor="terminal-code-op-level">
                      {t('fm.archive_level')}
                    </FieldLabel>
                    <NativeSelect
                      id="terminal-code-op-level"
                      data-testid="terminal-code-op-level"
                      size="sm"
                      value={level}
                      onChange={(e) => setLevel(e.target.value)}
                      disabled={busy}
                    >
                      <NativeSelectOption value="0">
                        {t('fm.archive_level_store')}
                      </NativeSelectOption>
                      <NativeSelectOption value="1">
                        {t('fm.archive_level_fastest')}
                      </NativeSelectOption>
                      <NativeSelectOption value="6">
                        {t('fm.archive_level_default')}
                      </NativeSelectOption>
                      <NativeSelectOption value="9">
                        {t('fm.archive_level_best')}
                      </NativeSelectOption>
                    </NativeSelect>
                  </Field>
                  <div className="flex flex-col gap-2 pt-4">
                    <label className="flex items-center gap-2 text-xs">
                      <Checkbox
                        checked={includeRoot}
                        onCheckedChange={(checked) => setIncludeRoot(checked)}
                        disabled={busy}
                        data-testid="terminal-code-op-include-root"
                      />
                      <span>{t('fm.archive_include_root')}</span>
                    </label>
                    <label className="flex items-center gap-2 text-xs">
                      <Checkbox
                        checked={overwrite}
                        onCheckedChange={(checked) => setOverwrite(checked)}
                        disabled={busy}
                        data-testid="terminal-code-op-overwrite"
                      />
                      <span>{t('fm.archive_overwrite')}</span>
                    </label>
                  </div>
                </div>
              </>
            ) : (
              <>
                <Field>
                  <FieldLabel htmlFor="terminal-code-op-archive">
                    {t('term.code_op_archive_label')}
                  </FieldLabel>
                  <Input
                    id="terminal-code-op-archive"
                    size="sm"
                    data-testid="terminal-code-op-archive"
                    className="font-mono text-2xs"
                    value={archive}
                    onChange={(e) => setArchive(e.target.value)}
                    placeholder="/tmp/noone-archive.zip"
                    disabled={busy}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="terminal-code-op-extract-output">
                    {t('fm.archive_extract_output')}
                  </FieldLabel>
                  <Input
                    id="terminal-code-op-extract-output"
                    size="sm"
                    data-testid="terminal-code-op-extract-output"
                    className="font-mono text-2xs"
                    value={extractOutput}
                    onChange={(e) => setExtractOutput(e.target.value)}
                    disabled={busy}
                  />
                  <FieldDescription>{t('term.code_op_extract_output_hint')}</FieldDescription>
                </Field>
                <Field>
                  <FieldLabel htmlFor="terminal-code-op-password">
                    {t('fm.archive_password')}
                  </FieldLabel>
                  <Input
                    id="terminal-code-op-password"
                    size="sm"
                    data-testid="terminal-code-op-password"
                    type="text"
                    autoComplete="off"
                    className="font-mono text-2xs"
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    placeholder={t('fm.archive_password_placeholder')}
                    disabled={busy}
                  />
                  <FieldDescription>{t('fm.archive_password_hint')}</FieldDescription>
                </Field>
                <label className="flex items-center gap-2 text-xs">
                  <Checkbox
                    checked={overwrite}
                    onCheckedChange={(checked) => setOverwrite(checked)}
                    disabled={busy}
                    data-testid="terminal-code-op-overwrite"
                  />
                  <span>{t('fm.archive_extract_overwrite')}</span>
                </label>
              </>
            )}
          </FieldGroup>
          <DialogFooter>
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={busy}
              onClick={() => onOpenChange(false)}
            >
              {t('common.cancel')}
            </Button>
            <Button
              type="submit"
              size="sm"
              data-testid="terminal-code-op-submit"
              disabled={busy || (isCompress && compressBlocking)}
            >
              {busy && <Spinner data-icon="inline-start" />}
              {isCompress ? t('fm.archive_submit') : t('fm.archive_extract_submit')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
