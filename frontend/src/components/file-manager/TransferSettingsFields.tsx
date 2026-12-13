import React from 'react';
import { cn } from 'cn';

import { Button } from '@/components/ui/button';
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Switch } from '@/components/ui/switch';
import { useI18n } from '@/lib/i18n';
import {
  CHUNK_SIZE_PRESETS_KIB,
  MAX_CHUNK_SIZE_KIB,
  MIN_CHUNK_SIZE_KIB,
  clampChunkSizeKiB,
  formatChunkSize,
} from '@/lib/transferSettings';
import type { FileTransferSettings } from '@/types';

interface Props {
  settings: FileTransferSettings;
  onChange: (patch: Partial<FileTransferSettings>) => void;
  compact?: boolean;
  idPrefix?: string;
}

export const TransferSettingsFields: React.FC<Props> = ({
  settings,
  onChange,
  compact = false,
  idPrefix = 'xfer-opt',
}) => {
  const { t } = useI18n();

  return (
    <FieldGroup className={cn(compact ? 'gap-3' : 'gap-4')}>
      <div className={cn('grid gap-3', compact ? 'grid-cols-1 lg:grid-cols-2' : 'grid-cols-1')}>
        <Field>
          <FieldLabel htmlFor={`${idPrefix}-chunk-kib`}>{t('fm.chunk_size_label')}</FieldLabel>
          <div className="flex flex-wrap items-center gap-1.5">
            {CHUNK_SIZE_PRESETS_KIB.map((preset) => {
              const active = settings.chunkSizeKiB === preset;
              return (
                <Button
                  key={preset}
                  type="button"
                  size="xs"
                  variant={active ? 'default' : 'outline'}
                  data-testid={`${idPrefix}-chunk-preset-${preset}`}
                  onClick={() => onChange({ chunkSizeKiB: preset })}
                >
                  {formatChunkSize(preset * 1024)}
                </Button>
              );
            })}
            <div className="flex items-center gap-1.5">
              <Input
                id={`${idPrefix}-chunk-kib`}
                type="number"
                min={MIN_CHUNK_SIZE_KIB}
                max={MAX_CHUNK_SIZE_KIB}
                step={1}
                data-testid={`${idPrefix}-chunk-input`}
                aria-label={t('fm.chunk_size_custom_kib')}
                className="h-7 w-24 font-mono text-xs tabular-nums"
                value={settings.chunkSizeKiB}
                onChange={(e) => {
                  const n = Number(e.target.value);
                  if (Number.isFinite(n) && n > 0) {
                    onChange({ chunkSizeKiB: clampChunkSizeKiB(n) });
                  }
                }}
              />
              <span className="font-mono text-[11px] text-muted-foreground">KiB</span>
            </div>
          </div>
          <FieldDescription>{t('fm.chunk_size_hint')}</FieldDescription>
        </Field>

        <Field>
          <div className="flex items-center justify-between gap-3">
            <FieldLabel htmlFor={`${idPrefix}-verify-switch`} className="cursor-pointer">
              {t('fm.verify_checksum_label')}
            </FieldLabel>
            <Switch
              id={`${idPrefix}-verify-switch`}
              data-testid={`${idPrefix}-verify-switch`}
              checked={settings.verifyChecksum}
              onCheckedChange={(checked) => onChange({ verifyChecksum: Boolean(checked) })}
            />
          </div>
          {settings.verifyChecksum && (
            <div className="mt-1.5 flex items-center gap-2">
              <FieldLabel
                htmlFor={`${idPrefix}-checksum-algo`}
                className="shrink-0 text-xs font-normal text-muted-foreground"
              >
                {t('fm.checksum_algo_label')}
              </FieldLabel>
              <NativeSelect
                id={`${idPrefix}-checksum-algo`}
                size="sm"
                className="w-36"
                data-testid={`${idPrefix}-checksum-algo`}
                value={settings.checksumAlgorithm}
                onChange={(e) =>
                  onChange({ checksumAlgorithm: e.target.value === 'md5' ? 'md5' : 'sha256' })
                }
              >
                <NativeSelectOption value="sha256">{t('fm.checksum_sha256')}</NativeSelectOption>
                <NativeSelectOption value="md5">{t('fm.checksum_md5')}</NativeSelectOption>
              </NativeSelect>
            </div>
          )}
          <FieldDescription>{t('fm.verify_checksum_hint')}</FieldDescription>
        </Field>
      </div>

      <div className={cn('grid gap-2.5', compact ? 'grid-cols-1 sm:grid-cols-2' : 'grid-cols-1')}>
        <div className="flex items-center justify-between gap-3 rounded-md border bg-muted/25 px-3 py-2">
          <FieldLabel
            htmlFor={`${idPrefix}-create-parents`}
            className="cursor-pointer text-xs font-normal"
          >
            {t('fm.create_parents_upload_label')}
          </FieldLabel>
          <Switch
            id={`${idPrefix}-create-parents`}
            data-testid={`${idPrefix}-create-parents`}
            checked={settings.createParents}
            onCheckedChange={(checked) => onChange({ createParents: Boolean(checked) })}
          />
        </div>

        <div className="flex items-center justify-between gap-3 rounded-md border bg-muted/25 px-3 py-2">
          <FieldLabel
            htmlFor={`${idPrefix}-auto-save`}
            className="cursor-pointer text-xs font-normal"
          >
            {t('fm.auto_save_browser_dl_label')}
          </FieldLabel>
          <Switch
            id={`${idPrefix}-auto-save`}
            data-testid={`${idPrefix}-auto-save`}
            checked={settings.autoSaveBrowserDownloads}
            onCheckedChange={(checked) =>
              onChange({ autoSaveBrowserDownloads: Boolean(checked) })
            }
          />
        </div>
      </div>
    </FieldGroup>
  );
};
