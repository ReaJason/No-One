import React from 'react';
import { cn } from 'cn';

import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import {
  SegmentedControl,
  SegmentedControlItem,
  SegmentedToggleGroup,
  SegmentedToggleItem,
} from '@/components/ui/segmented-control';
import { Switch } from '@/components/ui/switch';
import { useI18n } from '@/lib/i18n';
import {
  CHUNK_MAX_RETRIES_PRESETS,
  CHUNK_SIZE_PRESETS_KIB,
  MAX_CHUNK_MAX_RETRIES,
  MAX_CHUNK_SIZE_KIB,
  MIN_CHUNK_MAX_RETRIES,
  MIN_CHUNK_SIZE_KIB,
  clampChunkMaxRetries,
  clampChunkSizeKiB,
  effectiveChecksumAlgorithm,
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
  const checksumMode = effectiveChecksumAlgorithm(settings);
  const matchedPreset = CHUNK_SIZE_PRESETS_KIB.find((p) => p === settings.chunkSizeKiB);
  const matchedRetryPreset = CHUNK_MAX_RETRIES_PRESETS.find((p) => p === settings.chunkMaxRetries);

  return (
    <FieldGroup className={cn(compact ? 'gap-3' : 'gap-4')}>
      <div className={cn('grid gap-3', compact ? 'grid-cols-1 lg:grid-cols-2' : 'grid-cols-1')}>
        <Field>
          <FieldLabel id={`${idPrefix}-chunk-label`} htmlFor={`${idPrefix}-chunk-kib`}>
            {t('fm.chunk_size_label')}
          </FieldLabel>
          <div className="flex flex-wrap items-center gap-2">
            <SegmentedToggleGroup
              size="xs"
              aria-labelledby={`${idPrefix}-chunk-label`}
              value={matchedPreset !== undefined ? [String(matchedPreset)] : []}
              onValueChange={(next) => {
                const picked = next[0];
                if (picked) {
                  onChange({ chunkSizeKiB: Number(picked) });
                }
              }}
            >
              {CHUNK_SIZE_PRESETS_KIB.map((preset) => (
                <SegmentedToggleItem
                  key={preset}
                  value={String(preset)}
                  data-testid={`${idPrefix}-chunk-preset-${preset}`}
                >
                  {formatChunkSize(preset * 1024)}
                </SegmentedToggleItem>
              ))}
            </SegmentedToggleGroup>
            <div className="flex items-center gap-2">
              <Input
                id={`${idPrefix}-chunk-kib`}
                type="number"
                min={MIN_CHUNK_SIZE_KIB}
                max={MAX_CHUNK_SIZE_KIB}
                step={1}
                data-testid={`${idPrefix}-chunk-input`}
                aria-label={t('fm.chunk_size_custom_kib')}
                aria-describedby={`${idPrefix}-chunk-unit`}
                className="h-7 w-24 font-mono text-xs tabular-nums"
                value={settings.chunkSizeKiB}
                onChange={(e) => {
                  const n = Number(e.target.value);
                  if (Number.isFinite(n) && n > 0) {
                    onChange({ chunkSizeKiB: clampChunkSizeKiB(n) });
                  }
                }}
              />
              <span
                id={`${idPrefix}-chunk-unit`}
                className="font-mono text-[11px] text-muted-foreground"
              >
                KiB
              </span>
            </div>
          </div>
          <FieldDescription>{t('fm.chunk_size_hint')}</FieldDescription>
        </Field>

        <Field>
          <FieldLabel id={`${idPrefix}-checksum-label`}>{t('fm.verify_checksum_label')}</FieldLabel>
          <SegmentedControl
            size="sm"
            value={checksumMode}
            data-testid={`${idPrefix}-checksum-algo`}
            aria-labelledby={`${idPrefix}-checksum-label`}
            aria-describedby={`${idPrefix}-checksum-hint`}
            onValueChange={(next) => {
              if (next === 'none') {
                onChange({ verifyChecksum: false });
              } else if (next === 'md5') {
                onChange({ verifyChecksum: true, checksumAlgorithm: 'md5' });
              } else if (next === 'sha256') {
                onChange({ verifyChecksum: true, checksumAlgorithm: 'sha256' });
              }
            }}
          >
            <SegmentedControlItem value="none" data-testid={`${idPrefix}-checksum-none`}>
              {t('fm.checksum_off')}
            </SegmentedControlItem>
            <SegmentedControlItem value="md5" data-testid={`${idPrefix}-checksum-md5`}>
              {t('fm.checksum_md5')}
            </SegmentedControlItem>
            <SegmentedControlItem value="sha256" data-testid={`${idPrefix}-checksum-sha256`}>
              {t('fm.checksum_sha256')}
            </SegmentedControlItem>
          </SegmentedControl>
          <FieldDescription id={`${idPrefix}-checksum-hint`}>
            {t('fm.verify_checksum_hint')}
          </FieldDescription>
        </Field>
      </div>

      <Field>
        <FieldLabel id={`${idPrefix}-retries-label`} htmlFor={`${idPrefix}-retries-input`}>
          {t('fm.chunk_max_retries_label')}
        </FieldLabel>
        <div className="flex flex-wrap items-center gap-2">
          <SegmentedToggleGroup
            size="xs"
            aria-labelledby={`${idPrefix}-retries-label`}
            value={matchedRetryPreset !== undefined ? [String(matchedRetryPreset)] : []}
            onValueChange={(next) => {
              const picked = next[0];
              if (picked !== undefined) {
                onChange({ chunkMaxRetries: clampChunkMaxRetries(Number(picked)) });
              }
            }}
          >
            {CHUNK_MAX_RETRIES_PRESETS.map((preset) => (
              <SegmentedToggleItem
                key={preset}
                value={String(preset)}
                data-testid={`${idPrefix}-retries-preset-${preset}`}
              >
                {preset === 0 ? t('fm.chunk_max_retries_off') : String(preset)}
              </SegmentedToggleItem>
            ))}
          </SegmentedToggleGroup>
          <div className="flex items-center gap-2">
            <Input
              id={`${idPrefix}-retries-input`}
              type="number"
              min={MIN_CHUNK_MAX_RETRIES}
              max={MAX_CHUNK_MAX_RETRIES}
              step={1}
              data-testid={`${idPrefix}-retries-input`}
              aria-label={t('fm.chunk_max_retries_custom')}
              aria-describedby={`${idPrefix}-retries-unit`}
              className="h-7 w-20 font-mono text-xs tabular-nums"
              value={settings.chunkMaxRetries}
              onChange={(e) => {
                const raw = e.target.value.trim();
                if (raw === '') return;
                const n = Number(raw);
                if (Number.isFinite(n) && n >= MIN_CHUNK_MAX_RETRIES) {
                  onChange({ chunkMaxRetries: clampChunkMaxRetries(n) });
                }
              }}
            />
            <span
              id={`${idPrefix}-retries-unit`}
              className="font-mono text-[11px] text-muted-foreground"
            >
              {t('fm.chunk_max_retries_unit')}
            </span>
          </div>
        </div>
        <FieldDescription>{t('fm.chunk_max_retries_hint')}</FieldDescription>
      </Field>

      <div className={cn('grid gap-3', compact ? 'grid-cols-1 sm:grid-cols-2' : 'grid-cols-1')}>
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
            onCheckedChange={(checked) => onChange({ createParents: checked })}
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
            onCheckedChange={(checked) => onChange({ autoSaveBrowserDownloads: checked })}
          />
        </div>
      </div>
    </FieldGroup>
  );
};
