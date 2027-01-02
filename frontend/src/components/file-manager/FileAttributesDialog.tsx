import React from 'react';

import { InlineErrorAlert, type InlineErrorValue } from '@/components/InlineErrorAlert';
import { isWindowsPath } from '@/components/file-manager/pathUtils';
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
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Spinner } from '@/components/ui/spinner';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useI18n } from '@/lib/i18n';
import type { FsEntry } from '@/types';

import {
  MODE_BITS,
  formatPermissionOctal,
  hasKnownPermissionMode,
  parsePermissionOctal,
  togglePermissionBit,
} from './fileAttributes';

interface Props {
  target: FsEntry | null;
  mode: string;
  windowsReadOnly?: boolean;
  mtime: string;
  atime: string;
  error?: InlineErrorValue;
  busy: boolean;
  onModeChange: (value: string) => void;
  onWindowsReadOnlyChange?: (readOnly: boolean) => void;
  onMtimeChange: (value: string) => void;
  onAtimeChange: (value: string) => void;
  onClose: () => void;
  onSubmit: (e: React.FormEvent) => void;
}

export const FileAttributesDialog: React.FC<Props> = ({
  target,
  mode,
  windowsReadOnly = false,
  mtime,
  atime,
  error,
  busy,
  onModeChange,
  onWindowsReadOnlyChange,
  onMtimeChange,
  onAtimeChange,
  onClose,
  onSubmit,
}) => {
  const { t } = useI18n();
  const showBusySpinner = useDelayedLoading(busy);
  const isWindowsTarget = Boolean(
    target && !hasKnownPermissionMode(target.mode) && isWindowsPath(target.path)
  );
  const trimmedMode = mode.trim();
  const parsedMode = trimmedMode === '' ? null : parsePermissionOctal(trimmedMode);
  const modeInvalid = !isWindowsTarget && trimmedMode !== '' && parsedMode === null;
  const fallbackBaseMode = hasKnownPermissionMode(target?.mode) ? target.mode : 0;
  const effectiveMode = parsedMode ?? fallbackBaseMode;
  const displayOctal =
    parsedMode !== null
      ? formatPermissionOctal(parsedMode)
      : hasKnownPermissionMode(target?.mode) && trimmedMode === ''
        ? formatPermissionOctal(target.mode)
        : '----';

  return (
    <Dialog
      open={Boolean(target)}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="sm:max-w-lg" data-testid="fs-attributes-modal">
        <DialogHeader>
          <DialogTitle>{t('fm.attr_title')}</DialogTitle>
          <DialogDescription>{t('fm.attr_desc')}</DialogDescription>
        </DialogHeader>
        {error && <InlineErrorAlert error={error} data-testid="fs-attributes-error" />}
        {target && (
          <form onSubmit={onSubmit} className="flex flex-col gap-4">
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="fs-attributes-path">{t('fm.attr_path')}</FieldLabel>
                <Input
                  id="fs-attributes-path"
                  size="sm"
                  className="font-mono"
                  value={target.path}
                  readOnly
                />
              </Field>

              {isWindowsTarget ? (
                <Field>
                  <div className="flex items-start gap-2 rounded-lg border border-border bg-muted/30 px-3 py-2">
                    <Checkbox
                      id="fs-attributes-windows-readonly"
                      data-testid="fs-attributes-windows-readonly"
                      checked={windowsReadOnly}
                      disabled={busy}
                      onCheckedChange={(checked) => onWindowsReadOnlyChange?.(checked)}
                    />
                    <div className="flex flex-col gap-1">
                      <FieldLabel
                        htmlFor="fs-attributes-windows-readonly"
                        className="cursor-pointer font-medium"
                      >
                        {t('fm.attr_windows_readonly')}
                      </FieldLabel>
                      <FieldDescription>{t('fm.attr_windows_readonly_hint')}</FieldDescription>
                    </div>
                  </div>
                </Field>
              ) : (
                <>
                  <Field>
                    <FieldLabel htmlFor="fs-attributes-octal">
                      {t('fm.attr_permissions')}
                    </FieldLabel>
                    <div className="flex flex-wrap items-center gap-3">
                      <Input
                        id="fs-attributes-octal"
                        size="sm"
                        className="w-28 font-mono"
                        data-testid="fs-attributes-octal"
                        inputMode="numeric"
                        placeholder="----"
                        value={mode}
                        aria-invalid={modeInvalid || undefined}
                        onChange={(e) => onModeChange(e.target.value)}
                      />
                      <span className="font-mono text-2xs text-muted-foreground">
                        {displayOctal}
                      </span>
                    </div>
                    <FieldDescription>{t('fm.attr_mode_hint')}</FieldDescription>
                  </Field>

                  <div
                    className="overflow-hidden rounded-lg border border-border"
                    data-testid="fs-attributes-rwx"
                  >
                    <div className="grid grid-cols-[5rem_repeat(3,minmax(0,1fr))] items-center gap-2 border-b border-border bg-muted/40 px-3 py-2 text-2xs font-medium text-muted-foreground">
                      <span>{t('fm.attr_rwx')}</span>
                      <span className="text-center">R</span>
                      <span className="text-center">W</span>
                      <span className="text-center">X</span>
                    </div>
                    {(['owner', 'group', 'other'] as const).map((bucket) => (
                      <div
                        key={bucket}
                        className="grid grid-cols-[5rem_repeat(3,minmax(0,1fr))] items-center gap-2 px-3 py-2"
                      >
                        <span className="text-xs text-muted-foreground">
                          {t(
                            bucket === 'owner'
                              ? 'fm.attr_owner'
                              : bucket === 'group'
                                ? 'fm.attr_group'
                                : 'fm.attr_other'
                          )}
                        </span>
                        {MODE_BITS.filter((bit) => bit.key === bucket).map((bit) => (
                          <span key={bit.action} className="flex justify-center">
                            <Checkbox
                              aria-label={`${t(`fm.attr_${bucket}`)} ${bit.action}`}
                              data-testid={`fs-attributes-${bucket}-${bit.action}`}
                              checked={parsedMode !== null && (effectiveMode & bit.mask) !== 0}
                              disabled={modeInvalid}
                              onCheckedChange={(checked) =>
                                onModeChange(
                                  formatPermissionOctal(
                                    togglePermissionBit(effectiveMode, bit.mask, checked)
                                  )
                                )
                              }
                            />
                          </span>
                        ))}
                      </div>
                    ))}
                  </div>
                </>
              )}

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field>
                  <FieldLabel htmlFor="fs-attributes-mtime">{t('fm.attr_mtime')}</FieldLabel>
                  <Input
                    id="fs-attributes-mtime"
                    type="datetime-local"
                    step={1}
                    size="sm"
                    className="font-mono"
                    data-testid="fs-attributes-mtime"
                    value={mtime}
                    onChange={(e) => onMtimeChange(e.target.value)}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="fs-attributes-atime">{t('fm.attr_atime')}</FieldLabel>
                  <Input
                    id="fs-attributes-atime"
                    type="datetime-local"
                    step={1}
                    size="sm"
                    className="font-mono"
                    data-testid="fs-attributes-atime"
                    value={atime}
                    onChange={(e) => onAtimeChange(e.target.value)}
                  />
                </Field>
              </div>
              <FieldDescription>{t('fm.attr_time_hint')}</FieldDescription>
            </FieldGroup>
            <DialogFooter>
              <Button type="button" variant="outline" size="sm" onClick={onClose}>
                {t('common.cancel')}
              </Button>
              <Button type="submit" size="sm" data-testid="fs-attributes-submit" disabled={busy}>
                {showBusySpinner && <Spinner data-icon="inline-start" />}
                {t('fm.attr_submit')}
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
};
