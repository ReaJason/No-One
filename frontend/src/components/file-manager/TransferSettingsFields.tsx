import React, { useState } from 'react';
import { cn } from 'cn';

import { TransferAdvancedFields } from '@/components/file-manager/TransferAdvancedFields';
import { Badge } from '@/components/ui/badge';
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
  MAX_CONCURRENT_TRANSFERS,
  MAX_DELAY_MS,
  MAX_RATE_KIBPS,
  MIN_CHUNK_MAX_RETRIES,
  MIN_CHUNK_SIZE_KIB,
  MIN_CONCURRENT_TRANSFERS,
  MIN_DELAY_MS,
  clampChunkMaxRetries,
  clampChunkSizeKiB,
  clampDelayMs,
  clampMaxConcurrentTransfers,
  clampMaxRateKiBps,
  effectiveChecksumAlgorithm,
  formatChunkSize,
  isEffectiveForceUnary,
} from '@/lib/transferSettings';
import type { FileTransferSettings } from '@/types';

const RANDOM_RANGE_PRESETS = [
  { min: 16, max: 64 },
  { min: 32, max: 128 },
  { min: 64, max: 256 },
  { min: 128, max: 512 },
] as const;

const CONCURRENCY_PRESETS = [1, 2, 4, 8] as const;

interface Props {
  settings: FileTransferSettings;
  onChange: (patch: Partial<FileTransferSettings>) => void;
  compact?: boolean;
  idPrefix?: string;
  activeCarrier?: string;
  siteScopeEnabled?: boolean;
  onToggleSiteScope?: (enabled: boolean) => void;
  payloadSplitBytes?: number;
  hideConcurrency?: boolean;
  defaultAdvancedExpanded?: boolean;
}

export const TransferSettingsFields: React.FC<Props> = ({
  settings,
  onChange,
  compact = false,
  idPrefix = 'xfer-opt',
  activeCarrier,
  siteScopeEnabled = false,
  onToggleSiteScope,
  payloadSplitBytes = 0,
  hideConcurrency = false,
  defaultAdvancedExpanded = false,
}) => {
  const { t } = useI18n();
  const checksumMode = effectiveChecksumAlgorithm(settings);
  const matchedPreset = CHUNK_SIZE_PRESETS_KIB.find((p) => p === settings.chunkSizeKiB);
  const matchedRetryPreset = CHUNK_MAX_RETRIES_PRESETS.find((p) => p === settings.chunkMaxRetries);
  const autoUnaryEnforced =
    settings.transportMode !== 'force_unary' && isEffectiveForceUnary(settings);

  const [chunkDraftState, setChunkDraftState] = useState<{ base: number; value: string } | null>(
    null
  );
  const chunkDraft =
    chunkDraftState && chunkDraftState.base === settings.chunkSizeKiB
      ? chunkDraftState.value
      : String(settings.chunkSizeKiB);
  const [chunkClamped, setChunkClamped] = useState(false);

  const [retriesDraftState, setRetriesDraftState] = useState<{
    base: number;
    value: string;
  } | null>(null);
  const retriesDraft =
    retriesDraftState && retriesDraftState.base === settings.chunkMaxRetries
      ? retriesDraftState.value
      : String(settings.chunkMaxRetries);
  const [retriesClamped, setRetriesClamped] = useState(false);

  function commitChunkDraft() {
    const trimmed = chunkDraft.trim();
    if (trimmed === '') {
      setChunkDraftState(null);
      setChunkClamped(false);
      return;
    }
    const parsed = Number(trimmed);
    if (!Number.isFinite(parsed)) {
      setChunkDraftState(null);
      setChunkClamped(false);
      return;
    }
    const clamped = clampChunkSizeKiB(parsed);
    const wasClamped = Math.round(parsed) !== clamped;
    setChunkClamped(wasClamped);
    setChunkDraftState(null);
    if (clamped !== settings.chunkSizeKiB) {
      onChange({ chunkSizeKiB: clamped });
    }
  }

  function commitRetriesDraft() {
    const trimmed = retriesDraft.trim();
    if (trimmed === '') {
      setRetriesDraftState(null);
      setRetriesClamped(false);
      return;
    }
    const parsed = Number(trimmed);
    if (!Number.isFinite(parsed)) {
      setRetriesDraftState(null);
      setRetriesClamped(false);
      return;
    }
    const clamped = clampChunkMaxRetries(parsed);
    const wasClamped = Math.round(parsed) !== clamped;
    setRetriesClamped(wasClamped);
    setRetriesDraftState(null);
    if (clamped !== settings.chunkMaxRetries) {
      onChange({ chunkMaxRetries: clamped });
    }
  }

  const matchedRangePreset = RANDOM_RANGE_PRESETS.find(
    (p) => p.min === settings.minChunkSizeKiB && p.max === settings.maxChunkSizeKiB
  );

  return (
    <FieldGroup className={cn(compact ? 'gap-3' : 'gap-4')}>
      {/* Site-level vs Global scope selector */}
      {onToggleSiteScope && (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border bg-muted/25 px-3 py-2">
          <div className="flex flex-wrap items-center gap-2">
            <FieldLabel
              htmlFor={`${idPrefix}-site-scope-switch`}
              className="cursor-pointer text-xs font-medium"
            >
              {t('xfer.site_scope_label')}
            </FieldLabel>
            <Badge
              variant={siteScopeEnabled ? 'default' : 'outline'}
              className="font-mono text-2xs"
              data-testid={`${idPrefix}-scope-badge`}
            >
              {siteScopeEnabled ? t('xfer.scope_site_badge') : t('xfer.scope_global_badge')}
            </Badge>
          </div>
          <Switch
            id={`${idPrefix}-site-scope-switch`}
            data-testid={`${idPrefix}-site-scope-switch`}
            checked={siteScopeEnabled}
            onCheckedChange={onToggleSiteScope}
          />
        </div>
      )}

      {payloadSplitBytes > 0 && (
        <div
          className="rounded-md border border-status-warn/30 bg-status-warn/5 px-3 py-2 text-xs text-muted-foreground"
          data-testid={`${idPrefix}-split-cap-notice`}
        >
          {t('xfer.payload_split_cap_notice', { cap: formatChunkSize(payloadSplitBytes) })}
        </div>
      )}

      {/* Chunk Sizing Mode (Fixed vs Random Range) & Checksum */}
      <div className={cn('grid gap-3', compact ? 'grid-cols-1 lg:grid-cols-2' : 'grid-cols-1')}>
        <Field>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <FieldLabel id={`${idPrefix}-chunk-label`} htmlFor={`${idPrefix}-chunk-kib`}>
              {t('fm.chunk_size_label')}
            </FieldLabel>
            <SegmentedControl
              size="sm"
              className="w-fit"
              data-testid={`${idPrefix}-chunk-mode`}
              aria-label={t('xfer.chunk_mode_aria')}
              value={settings.randomChunkSize ? 'random' : 'fixed'}
              onValueChange={(next) => onChange({ randomChunkSize: next === 'random' })}
            >
              <SegmentedControlItem value="fixed" data-testid={`${idPrefix}-chunk-mode-fixed`}>
                {t('xfer.chunk_mode_fixed')}
              </SegmentedControlItem>
              <SegmentedControlItem value="random" data-testid={`${idPrefix}-chunk-mode-random`}>
                {t('xfer.chunk_mode_random')}
              </SegmentedControlItem>
            </SegmentedControl>
          </div>

          {!settings.randomChunkSize ? (
            <>
              <div className="flex flex-wrap items-center gap-2">
                <SegmentedToggleGroup
                  size="sm"
                  aria-labelledby={`${idPrefix}-chunk-label`}
                  value={matchedPreset !== undefined ? [String(matchedPreset)] : []}
                  onValueChange={(next) => {
                    const picked = next[0];
                    if (picked) {
                      setChunkClamped(false);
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
                    size="sm"
                    type="number"
                    min={MIN_CHUNK_SIZE_KIB}
                    max={MAX_CHUNK_SIZE_KIB}
                    step={1}
                    data-testid={`${idPrefix}-chunk-input`}
                    aria-label={t('fm.chunk_size_custom_kib')}
                    aria-describedby={`${idPrefix}-chunk-unit`}
                    className="w-24 font-mono text-xs tabular-nums"
                    value={chunkDraft}
                    onChange={(e) => {
                      const raw = e.target.value;
                      setChunkDraftState({ base: settings.chunkSizeKiB, value: raw });
                      setChunkClamped(false);
                      const trimmed = raw.trim();
                      if (trimmed === '') return;
                      const n = Number(trimmed);
                      if (
                        Number.isInteger(n) &&
                        n >= MIN_CHUNK_SIZE_KIB &&
                        n <= MAX_CHUNK_SIZE_KIB
                      ) {
                        onChange({ chunkSizeKiB: n });
                      }
                    }}
                    onBlur={commitChunkDraft}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter') {
                        e.preventDefault();
                        commitChunkDraft();
                      }
                    }}
                  />
                  <span
                    id={`${idPrefix}-chunk-unit`}
                    className="font-mono text-2xs text-muted-foreground"
                  >
                    KiB
                  </span>
                </div>
              </div>
              {chunkClamped && (
                <p
                  className="text-2xs font-prose text-status-warn"
                  data-testid={`${idPrefix}-chunk-clamped`}
                >
                  {t('xfer.chunk_clamped_hint', {
                    min: MIN_CHUNK_SIZE_KIB,
                    max: MAX_CHUNK_SIZE_KIB,
                  })}
                </p>
              )}
            </>
          ) : (
            <div className="flex flex-col gap-2">
              <SegmentedToggleGroup
                size="sm"
                aria-label={t('xfer.random_chunk_presets_aria')}
                value={
                  matchedRangePreset ? [`${matchedRangePreset.min}-${matchedRangePreset.max}`] : []
                }
                onValueChange={(next) => {
                  const picked = next[0];
                  if (!picked) return;
                  const [lo, hi] = picked.split('-').map(Number);
                  if (Number.isFinite(lo) && Number.isFinite(hi)) {
                    onChange({ minChunkSizeKiB: lo, maxChunkSizeKiB: hi });
                  }
                }}
              >
                {RANDOM_RANGE_PRESETS.map((preset) => (
                  <SegmentedToggleItem
                    key={`${preset.min}-${preset.max}`}
                    value={`${preset.min}-${preset.max}`}
                    data-testid={`${idPrefix}-range-preset-${preset.min}-${preset.max}`}
                  >
                    {`${preset.min}~${preset.max} KiB`}
                  </SegmentedToggleItem>
                ))}
              </SegmentedToggleGroup>
              <div className="flex flex-wrap items-center gap-2">
                <Input
                  size="sm"
                  type="number"
                  min={MIN_CHUNK_SIZE_KIB}
                  max={MAX_CHUNK_SIZE_KIB}
                  data-testid={`${idPrefix}-min-chunk-input`}
                  aria-label={t('xfer.min_chunk_kib_label')}
                  className="w-24 font-mono text-xs tabular-nums"
                  value={settings.minChunkSizeKiB}
                  onChange={(e) => {
                    const n = Number(e.target.value);
                    if (Number.isFinite(n) && n >= MIN_CHUNK_SIZE_KIB) {
                      const clamped = clampChunkSizeKiB(n);
                      onChange({
                        minChunkSizeKiB: clamped,
                        maxChunkSizeKiB: Math.max(clamped, settings.maxChunkSizeKiB),
                      });
                    }
                  }}
                />
                <span className="font-mono text-xs text-muted-foreground">~</span>
                <Input
                  size="sm"
                  type="number"
                  min={MIN_CHUNK_SIZE_KIB}
                  max={MAX_CHUNK_SIZE_KIB}
                  data-testid={`${idPrefix}-max-chunk-input`}
                  aria-label={t('xfer.max_chunk_kib_label')}
                  className="w-24 font-mono text-xs tabular-nums"
                  value={settings.maxChunkSizeKiB}
                  onChange={(e) => {
                    const n = Number(e.target.value);
                    if (Number.isFinite(n) && n >= MIN_CHUNK_SIZE_KIB) {
                      const clamped = clampChunkSizeKiB(n);
                      onChange({
                        maxChunkSizeKiB: Math.max(settings.minChunkSizeKiB, clamped),
                      });
                    }
                  }}
                />
                <span className="font-mono text-2xs text-muted-foreground">KiB</span>
              </div>
            </div>
          )}

          <FieldDescription>
            {t('fm.chunk_size_hint')}
            {activeCarrier ? ` ${t('xfer.carrier_context', { carrier: activeCarrier })}` : ''}
          </FieldDescription>
        </Field>

        <Field>
          <FieldLabel id={`${idPrefix}-checksum-label`}>{t('fm.verify_checksum_label')}</FieldLabel>
          <div className="flex items-center">
            <SegmentedControl
              size="sm"
              className="w-fit"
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
          </div>
          <FieldDescription id={`${idPrefix}-checksum-hint`}>
            {t('fm.verify_checksum_hint')}
          </FieldDescription>
        </Field>
      </div>

      {/* Transport Channel Mode & Conflict Policy */}
      <div className={cn('grid gap-3', compact ? 'grid-cols-1 lg:grid-cols-2' : 'grid-cols-1')}>
        <Field>
          <FieldLabel id={`${idPrefix}-transport-label`}>
            {t('xfer.transport_mode_label')}
          </FieldLabel>
          <SegmentedControl
            size="sm"
            className="w-fit"
            value={settings.transportMode}
            data-testid={`${idPrefix}-transport-mode`}
            aria-labelledby={`${idPrefix}-transport-label`}
            onValueChange={(next) => onChange({ transportMode: next })}
          >
            <SegmentedControlItem value="auto_stream" data-testid={`${idPrefix}-transport-auto`}>
              {t('xfer.transport_auto_stream')}
            </SegmentedControlItem>
            <SegmentedControlItem value="force_unary" data-testid={`${idPrefix}-transport-unary`}>
              {t('xfer.transport_force_unary')}
            </SegmentedControlItem>
          </SegmentedControl>
          <FieldDescription>
            {autoUnaryEnforced
              ? t('xfer.transport_auto_unary_hint')
              : t('xfer.transport_mode_hint')}
          </FieldDescription>
        </Field>

        <Field>
          <FieldLabel id={`${idPrefix}-conflict-label`}>
            {t('xfer.conflict_policy_label')}
          </FieldLabel>
          <SegmentedControl
            size="sm"
            className="w-fit"
            value={settings.conflictPolicy}
            data-testid={`${idPrefix}-conflict-policy`}
            aria-labelledby={`${idPrefix}-conflict-label`}
            onValueChange={(next) => onChange({ conflictPolicy: next })}
          >
            <SegmentedControlItem value="ask" data-testid={`${idPrefix}-conflict-ask`}>
              {t('xfer.conflict_ask')}
            </SegmentedControlItem>
            <SegmentedControlItem value="overwrite" data-testid={`${idPrefix}-conflict-overwrite`}>
              {t('xfer.conflict_overwrite')}
            </SegmentedControlItem>
            <SegmentedControlItem value="skip" data-testid={`${idPrefix}-conflict-skip`}>
              {t('xfer.conflict_skip')}
            </SegmentedControlItem>
            <SegmentedControlItem value="rename" data-testid={`${idPrefix}-conflict-rename`}>
              {t('xfer.conflict_rename')}
            </SegmentedControlItem>
          </SegmentedControl>
          <FieldDescription>{t('xfer.conflict_policy_hint')}</FieldDescription>
        </Field>
      </div>

      {/* Jitter Delay, Rate Limit & Concurrency */}
      <div className={cn('grid gap-3', compact ? 'grid-cols-1 lg:grid-cols-2' : 'grid-cols-1')}>
        <Field>
          <div className="flex items-center justify-between gap-2">
            <FieldLabel htmlFor={`${idPrefix}-delay-switch`}>
              {t('xfer.chunk_delay_label')}
            </FieldLabel>
            <Switch
              id={`${idPrefix}-delay-switch`}
              data-testid={`${idPrefix}-delay-switch`}
              checked={settings.delayEnabled}
              onCheckedChange={(checked) => onChange({ delayEnabled: checked })}
            />
          </div>
          {settings.delayEnabled && (
            <div className="flex flex-wrap items-center gap-2">
              <Input
                size="sm"
                type="number"
                min={MIN_DELAY_MS}
                max={MAX_DELAY_MS}
                data-testid={`${idPrefix}-min-delay-input`}
                aria-label={t('xfer.min_delay_ms_label')}
                className="w-24 font-mono text-xs tabular-nums"
                value={settings.minDelayMs}
                onChange={(e) => {
                  const n = Number(e.target.value);
                  if (Number.isFinite(n) && n >= 0) {
                    const clamped = clampDelayMs(n);
                    onChange({
                      minDelayMs: clamped,
                      maxDelayMs: Math.max(clamped, settings.maxDelayMs),
                    });
                  }
                }}
              />
              <span className="font-mono text-xs text-muted-foreground">~</span>
              <Input
                size="sm"
                type="number"
                min={MIN_DELAY_MS}
                max={MAX_DELAY_MS}
                data-testid={`${idPrefix}-max-delay-input`}
                aria-label={t('xfer.max_delay_ms_label')}
                className="w-24 font-mono text-xs tabular-nums"
                value={settings.maxDelayMs}
                onChange={(e) => {
                  const n = Number(e.target.value);
                  if (Number.isFinite(n) && n >= 0) {
                    const clamped = clampDelayMs(n);
                    onChange({ maxDelayMs: Math.max(settings.minDelayMs, clamped) });
                  }
                }}
              />
              <span className="font-mono text-2xs text-muted-foreground">ms</span>
            </div>
          )}
          <FieldDescription>{t('xfer.chunk_delay_hint')}</FieldDescription>
        </Field>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Field>
            <FieldLabel htmlFor={`${idPrefix}-max-rate-input`}>
              {t('xfer.max_rate_label')}
            </FieldLabel>
            <div className="flex items-center gap-2">
              <Input
                id={`${idPrefix}-max-rate-input`}
                size="sm"
                type="number"
                min={0}
                max={MAX_RATE_KIBPS}
                data-testid={`${idPrefix}-max-rate-input`}
                className="w-24 font-mono text-xs tabular-nums"
                value={settings.maxRateKiBps}
                onChange={(e) => {
                  const n = Number(e.target.value);
                  if (Number.isFinite(n) && n >= 0) {
                    onChange({ maxRateKiBps: clampMaxRateKiBps(n) });
                  }
                }}
              />
              <span className="font-mono text-2xs text-muted-foreground">KiB/s</span>
            </div>
            <FieldDescription>{t('xfer.max_rate_hint')}</FieldDescription>
          </Field>

          {!hideConcurrency && (
            <Field>
              <FieldLabel id={`${idPrefix}-concurrency-label`}>
                {t('xfer.max_concurrent_label')}
              </FieldLabel>
              <SegmentedToggleGroup
                size="sm"
                aria-labelledby={`${idPrefix}-concurrency-label`}
                value={
                  CONCURRENCY_PRESETS.includes(
                    settings.maxConcurrentTransfers as (typeof CONCURRENCY_PRESETS)[number]
                  )
                    ? [String(settings.maxConcurrentTransfers)]
                    : []
                }
                onValueChange={(next) => {
                  const picked = next[0];
                  if (picked) {
                    onChange({
                      maxConcurrentTransfers: clampMaxConcurrentTransfers(Number(picked)),
                    });
                  }
                }}
              >
                {CONCURRENCY_PRESETS.map((n) => (
                  <SegmentedToggleItem
                    key={n}
                    value={String(n)}
                    data-testid={`${idPrefix}-concurrency-${n}`}
                  >
                    {String(n)}
                  </SegmentedToggleItem>
                ))}
              </SegmentedToggleGroup>
              <FieldDescription>
                {t('xfer.max_concurrent_hint', {
                  min: MIN_CONCURRENT_TRANSFERS,
                  max: MAX_CONCURRENT_TRANSFERS,
                })}
              </FieldDescription>
            </Field>
          )}
        </div>
      </div>

      {/* Chunk Max Retries */}
      <Field>
        <FieldLabel id={`${idPrefix}-retries-label`} htmlFor={`${idPrefix}-retries-input`}>
          {t('fm.chunk_max_retries_label')}
        </FieldLabel>
        <div className="flex flex-wrap items-center gap-2">
          <SegmentedToggleGroup
            size="sm"
            aria-labelledby={`${idPrefix}-retries-label`}
            value={matchedRetryPreset !== undefined ? [String(matchedRetryPreset)] : []}
            onValueChange={(next) => {
              const picked = next[0];
              if (picked !== undefined) {
                setRetriesClamped(false);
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
              size="sm"
              type="number"
              min={MIN_CHUNK_MAX_RETRIES}
              max={MAX_CHUNK_MAX_RETRIES}
              step={1}
              data-testid={`${idPrefix}-retries-input`}
              aria-label={t('fm.chunk_max_retries_custom')}
              aria-describedby={`${idPrefix}-retries-unit`}
              className="w-20 font-mono text-xs tabular-nums"
              value={retriesDraft}
              onChange={(e) => {
                const raw = e.target.value;
                setRetriesDraftState({ base: settings.chunkMaxRetries, value: raw });
                setRetriesClamped(false);
                const trimmed = raw.trim();
                if (trimmed === '') return;
                const n = Number(trimmed);
                if (
                  Number.isInteger(n) &&
                  n >= MIN_CHUNK_MAX_RETRIES &&
                  n <= MAX_CHUNK_MAX_RETRIES
                ) {
                  onChange({ chunkMaxRetries: n });
                }
              }}
              onBlur={commitRetriesDraft}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault();
                  commitRetriesDraft();
                }
              }}
            />
            <span
              id={`${idPrefix}-retries-unit`}
              className="font-mono text-2xs text-muted-foreground"
            >
              {t('fm.chunk_max_retries_unit')}
            </span>
          </div>
        </div>
        {retriesClamped && (
          <p
            className="text-2xs font-prose text-status-warn"
            data-testid={`${idPrefix}-retries-clamped`}
          >
            {t('xfer.retries_clamped_hint', {
              min: MIN_CHUNK_MAX_RETRIES,
              max: MAX_CHUNK_MAX_RETRIES,
            })}
          </p>
        )}
        <FieldDescription>{t('fm.chunk_max_retries_hint')}</FieldDescription>
      </Field>

      {/* Core Boolean Switches */}
      <div
        className={cn(
          'grid gap-3',
          compact ? 'grid-cols-1 sm:grid-cols-2' : 'grid-cols-1 sm:grid-cols-2'
        )}
      >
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

      {/* Collapsible Advanced Policy Section (Tier 2 + Tier 3) */}
      <TransferAdvancedFields
        settings={settings}
        onChange={onChange}
        compact={compact}
        idPrefix={idPrefix}
        defaultExpanded={defaultAdvancedExpanded}
      />
    </FieldGroup>
  );
};
