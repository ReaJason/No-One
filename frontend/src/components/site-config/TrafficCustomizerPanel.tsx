import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { RefreshIcon, SlidersHorizontalIcon } from '@hugeicons/core-free-icons';

import { Button } from '@/components/ui/button';
import { Field, FieldDescription, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Switch } from '@/components/ui/switch';
import { useI18n } from '@/lib/i18n';
import {
  allowedCustomizerRequestEncodings,
  allowedCustomizerResponseEncodings,
  resolveCustomizerRequestLocation,
  resolveCustomizerResponseLocation,
  type CustomizerRequestLocation,
  type CustomizerResponseLocation,
} from '@/lib/traffic/trafficProfile';
import type { TrafficCarrierType, TrafficEncoding, TrafficProfile } from '@/types';

interface Props {
  profile: TrafficProfile;
  readOnly?: boolean;
  onChangeProfile: (next: TrafficProfile) => void;
}

type RequestLocation = CustomizerRequestLocation;
type ResponseLocation = CustomizerResponseLocation;
type RandomNumericField = 'query_params' | 'headers' | 'cookies' | 'name_length' | 'value_length';
type ChunkDelayField = 'chunk_delay_min_ms' | 'chunk_delay_max_ms';

const DEFAULT_RANDOM_ALPHABET = 'abcdefghijklmnopqrstuvwxyz0123456789';
const DEFAULT_CHUNK_DELAY_MIN_MS = 10;
const DEFAULT_CHUNK_DELAY_MAX_MS = 60;
const MAX_CHUNK_DELAY_MS = 5000;

const RANDOM_NUMERIC_BOUNDS: Record<RandomNumericField, { min: number; max: number }> = {
  query_params: { min: 0, max: 8 },
  headers: { min: 0, max: 8 },
  cookies: { min: 0, max: 8 },
  name_length: { min: 4, max: 32 },
  value_length: { min: 1, max: 512 },
};

function randomSpecFrom(profile: TrafficProfile) {
  const current = profile.request.random;
  const isDubbo = profile.protocol === 'dubbo';
  return {
    enabled: current?.enabled ?? false,
    query_params: current?.query_params ?? (isDubbo ? 0 : 1),
    headers: current?.headers ?? (isDubbo ? 1 : 0),
    cookies: current?.cookies ?? 0,
    name_length: current?.name_length ?? 8,
    value_length: current?.value_length ?? 12,
    alphabet: current?.alphabet ?? DEFAULT_RANDOM_ALPHABET,
  };
}

export const TrafficCustomizerPanel: React.FC<Props> = ({ profile, readOnly, onChangeProfile }) => {
  const { t } = useI18n();
  const hasHTTPCarrierControls = (profile.protocol || 'http') === 'http';
  const isDubboMode = profile.protocol === 'dubbo';
  const requestLocation: RequestLocation | null = resolveCustomizerRequestLocation(
    profile.request.carrier.type
  );
  const responseLocation: ResponseLocation | null = resolveCustomizerResponseLocation(
    profile.response.carrier.type
  );
  const random = randomSpecFrom(profile);
  const chunkDelayMin = profile.request.chunk_delay_min_ms ?? 0;
  const chunkDelayMax = profile.request.chunk_delay_max_ms ?? 0;
  const chunkDelayEnabled = chunkDelayMax > 0 || chunkDelayMin > 0;
  const numericDraftsScopeKey = `${profile.id}\0${String(random.enabled)}\0${String(chunkDelayEnabled)}`;
  const [numericDraftsState, setNumericDraftsState] = useState<{
    key: string;
    drafts: Partial<Record<RandomNumericField | ChunkDelayField, string>>;
  }>({ key: numericDraftsScopeKey, drafts: {} });
  const numericDrafts =
    numericDraftsState.key === numericDraftsScopeKey ? numericDraftsState.drafts : {};

  function patchRequest(patch: Partial<TrafficProfile['request']>) {
    onChangeProfile({ ...profile, request: { ...profile.request, ...patch } });
  }
  function patchResponse(patch: Partial<TrafficProfile['response']>) {
    onChangeProfile({ ...profile, response: { ...profile.response, ...patch } });
  }
  function patchRandom(patch: Partial<ReturnType<typeof randomSpecFrom>>) {
    const next = { ...random, ...patch };
    patchRequest({ random: next.enabled ? next : undefined });
  }

  function handleChunkDelayToggle(enabled: boolean) {
    if (!enabled) {
      patchRequest({ chunk_delay_min_ms: undefined, chunk_delay_max_ms: undefined });
      return;
    }
    const minMs = chunkDelayMin > 0 ? chunkDelayMin : DEFAULT_CHUNK_DELAY_MIN_MS;
    const maxMs = Math.max(minMs, chunkDelayMax > 0 ? chunkDelayMax : DEFAULT_CHUNK_DELAY_MAX_MS);
    patchRequest({ chunk_delay_min_ms: minMs, chunk_delay_max_ms: maxMs });
  }

  function handleChunkDelayChange(field: ChunkDelayField, raw: string) {
    setNumericDraftsState((prev) => {
      const current = prev.key === numericDraftsScopeKey ? prev.drafts : {};
      return { key: numericDraftsScopeKey, drafts: { ...current, [field]: raw } };
    });
    const trimmed = raw.trim();
    if (!/^\d+$/.test(trimmed)) return;
    const parsed = Number.parseInt(trimmed, 10);
    if (!Number.isFinite(parsed) || parsed < 0 || parsed > MAX_CHUNK_DELAY_MS) return;
    if (field === 'chunk_delay_min_ms') {
      patchRequest({
        chunk_delay_min_ms: parsed,
        chunk_delay_max_ms: Math.max(parsed, chunkDelayMax),
      });
    } else {
      patchRequest({
        chunk_delay_min_ms: Math.min(chunkDelayMin, parsed),
        chunk_delay_max_ms: parsed,
      });
    }
  }

  function handleChunkDelayBlur(field: ChunkDelayField) {
    const raw = numericDrafts[field];
    setNumericDraftsState((prev) => {
      if (prev.key !== numericDraftsScopeKey || !(field in prev.drafts)) return prev;
      const next = { ...prev.drafts };
      delete next[field];
      return { key: numericDraftsScopeKey, drafts: next };
    });
    if (raw === undefined) return;
    const trimmed = raw.trim();
    if (!trimmed) return;
    const parsed = Number.parseInt(trimmed, 10);
    if (!Number.isFinite(parsed)) return;
    const clamped = Math.min(MAX_CHUNK_DELAY_MS, Math.max(0, parsed));
    if (field === 'chunk_delay_min_ms') {
      patchRequest({
        chunk_delay_min_ms: clamped,
        chunk_delay_max_ms: Math.max(clamped, chunkDelayMax),
      });
    } else {
      patchRequest({
        chunk_delay_min_ms: Math.min(chunkDelayMin, clamped),
        chunk_delay_max_ms: clamped,
      });
    }
  }

  function handleRandomNumericChange(field: RandomNumericField, raw: string) {
    setNumericDraftsState((prev) => {
      const current = prev.key === numericDraftsScopeKey ? prev.drafts : {};
      return { key: numericDraftsScopeKey, drafts: { ...current, [field]: raw } };
    });
    const trimmed = raw.trim();
    if (!/^\d+$/.test(trimmed)) return;
    const parsed = Number.parseInt(trimmed, 10);
    const { min, max } = RANDOM_NUMERIC_BOUNDS[field];
    if (Number.isFinite(parsed) && parsed >= min && parsed <= max) {
      patchRandom({ [field]: parsed });
    }
  }

  function handleRandomNumericBlur(field: RandomNumericField) {
    const raw = numericDrafts[field];
    setNumericDraftsState((prev) => {
      if (prev.key !== numericDraftsScopeKey || !(field in prev.drafts)) return prev;
      const next = { ...prev.drafts };
      delete next[field];
      return { key: numericDraftsScopeKey, drafts: next };
    });
    if (raw === undefined) return;
    const trimmed = raw.trim();
    if (!trimmed) return;
    const parsed = Number.parseInt(trimmed, 10);
    if (!Number.isFinite(parsed)) return;
    const { min, max } = RANDOM_NUMERIC_BOUNDS[field];
    const clamped = Math.min(max, Math.max(min, parsed));
    if (clamped !== random[field]) {
      patchRandom({ [field]: clamped });
    }
  }

  function mergeCarrierMatch(
    existing: TrafficProfile['request']['match'],
    prevLoc: RequestLocation | null,
    prevField: string | undefined,
    nextLoc: RequestLocation,
    nextField: string
  ) {
    const preserved = (existing ?? []).filter(
      (rule) =>
        !(
          prevLoc &&
          prevLoc !== 'body' &&
          rule.location === prevLoc &&
          rule.op === 'exists' &&
          (!prevField || rule.name === prevField)
        )
    );
    if (nextLoc === 'body' || !nextField.trim())
      return preserved.length > 0 ? preserved : undefined;
    return [...preserved, { location: nextLoc, name: nextField, op: 'exists' as const }];
  }

  function applyRequestLocation(next: RequestLocation) {
    if (next === requestLocation) return;
    if (next === 'body') {
      patchRequest({
        method: profile.request.method === 'GET' ? 'POST' : profile.request.method,
        carrier: { ...profile.request.carrier, type: 'raw_body', field_name: '' },
        encoding: 'raw',
        match: mergeCarrierMatch(
          profile.request.match,
          requestLocation,
          profile.request.carrier.field_name,
          'body',
          ''
        ),
      });
      return;
    }
    const field = next === 'query' ? 'payload' : 'X-Trace-Data';
    const nextMethod = next === 'query' ? 'GET' : profile.request.method;
    patchRequest({
      method: nextMethod,
      carrier: { ...profile.request.carrier, type: next, field_name: field },
      encoding: 'base64url',
      match: mergeCarrierMatch(
        profile.request.match,
        requestLocation,
        profile.request.carrier.field_name,
        next,
        field
      ),
    });
  }

  function applyResponseLocation(next: ResponseLocation) {
    if (next === responseLocation) return;
    const type: TrafficCarrierType = next === 'header' ? 'header' : 'raw_body';
    const field = next === 'header' ? 'X-Trace-Ack' : '';
    patchResponse({
      carrier: { ...profile.response.carrier, type, field_name: field },
      encoding: next === 'header' ? 'base64url' : 'raw',
    });
  }

  if (!hasHTTPCarrierControls && !isDubboMode) return null;

  return (
    <section
      className="flex flex-col gap-3 rounded-3xl border border-border bg-card p-4"
      data-testid="tp-customizer"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <HugeiconsIcon
            icon={SlidersHorizontalIcon}
            strokeWidth={2}
            className="size-4 text-primary"
          />
          <span className="text-xs font-semibold text-foreground">{t('tp.custom_title')}</span>
        </div>
        <span className="text-2xs text-muted-foreground">{t('tp.custom_subtitle')}</span>
      </div>

      {hasHTTPCarrierControls && (
        <>
          <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
            <div className="flex flex-col gap-2 rounded-lg border border-border/80 bg-muted/20 p-3">
              <span
                id="tp-custom-req-location-label"
                className="text-2xs font-semibold text-foreground"
              >
                {t('tp.custom_request_location')}
              </span>
              <SegmentedControl
                id="tp-custom-req-location"
                aria-labelledby="tp-custom-req-location-label"
                size="sm"
                value={requestLocation ?? ''}
                onValueChange={(next) => {
                  if (!readOnly) {
                    applyRequestLocation(
                      next === 'header' ? 'header' : next === 'body' ? 'body' : 'query'
                    );
                  }
                }}
              >
                <SegmentedControlItem
                  value="body"
                  data-testid="tp-custom-req-body"
                  disabled={readOnly}
                >
                  {t('tp.custom_request_body')}
                </SegmentedControlItem>
                <SegmentedControlItem
                  value="query"
                  data-testid="tp-custom-req-query"
                  disabled={readOnly}
                >
                  {t('tp.custom_request_query')}
                </SegmentedControlItem>
                <SegmentedControlItem
                  value="header"
                  data-testid="tp-custom-req-header"
                  disabled={readOnly}
                >
                  {t('tp.custom_request_header')}
                </SegmentedControlItem>
              </SegmentedControl>
              <Field>
                <FieldLabel htmlFor="tp-custom-req-field">{t('tp.custom_field_name')}</FieldLabel>
                <Input
                  id="tp-custom-req-field"
                  size="sm"
                  className="font-mono"
                  data-testid="tp-custom-req-field"
                  readOnly={readOnly || !requestLocation || requestLocation === 'body'}
                  value={
                    requestLocation && requestLocation !== 'body'
                      ? profile.request.carrier.field_name || ''
                      : ''
                  }
                  onChange={(e) => {
                    if (!requestLocation || requestLocation === 'body') return;
                    const field = e.target.value;
                    patchRequest({
                      carrier: { ...profile.request.carrier, field_name: field },
                      match: mergeCarrierMatch(
                        profile.request.match,
                        requestLocation,
                        profile.request.carrier.field_name,
                        requestLocation,
                        field
                      ),
                    });
                  }}
                />
                <FieldDescription>{t('tp.custom_field_hint')}</FieldDescription>
              </Field>
              <Field>
                <FieldLabel htmlFor="tp-custom-req-encoding">
                  {t('tp.custom_request_format')}
                </FieldLabel>
                <NativeSelect
                  id="tp-custom-req-encoding"
                  size="sm"
                  data-testid="tp-custom-req-encoding"
                  disabled={readOnly}
                  value={profile.request.encoding}
                  onChange={(e) => patchRequest({ encoding: e.target.value as TrafficEncoding })}
                >
                  {(requestLocation
                    ? allowedCustomizerRequestEncodings(
                        requestLocation,
                        profile.request.carrier.type
                      )
                    : [profile.request.encoding]
                  ).map((encoding) => (
                    <NativeSelectOption key={encoding} value={encoding}>
                      {t(`tp.custom_encoding_${encoding}`)}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              </Field>
            </div>

            <div className="flex flex-col gap-2 rounded-lg border border-border/80 bg-muted/20 p-3">
              <span
                id="tp-custom-resp-location-label"
                className="text-2xs font-semibold text-foreground"
              >
                {t('tp.custom_response_location')}
              </span>
              <SegmentedControl
                id="tp-custom-resp-location"
                aria-labelledby="tp-custom-resp-location-label"
                size="sm"
                value={responseLocation ?? ''}
                onValueChange={(next) => {
                  if (!readOnly) applyResponseLocation(next === 'header' ? 'header' : 'body');
                }}
              >
                <SegmentedControlItem
                  value="header"
                  data-testid="tp-custom-resp-header"
                  disabled={readOnly}
                >
                  {t('tp.custom_response_header')}
                </SegmentedControlItem>
                <SegmentedControlItem
                  value="body"
                  data-testid="tp-custom-resp-body"
                  disabled={readOnly}
                >
                  {t('tp.custom_response_body')}
                </SegmentedControlItem>
              </SegmentedControl>
              <Field>
                <FieldLabel htmlFor="tp-custom-resp-field">{t('tp.custom_field_name')}</FieldLabel>
                <Input
                  id="tp-custom-resp-field"
                  size="sm"
                  className="font-mono"
                  data-testid="tp-custom-resp-field"
                  readOnly={readOnly || responseLocation !== 'header'}
                  value={
                    responseLocation === 'header' ? profile.response.carrier.field_name || '' : ''
                  }
                  onChange={(e) =>
                    patchResponse({
                      carrier: { ...profile.response.carrier, field_name: e.target.value },
                    })
                  }
                />
                <FieldDescription>{t('tp.custom_resp_field_hint')}</FieldDescription>
              </Field>
              <Field>
                <FieldLabel htmlFor="tp-custom-resp-encoding">
                  {t('tp.custom_response_format')}
                </FieldLabel>
                <NativeSelect
                  id="tp-custom-resp-encoding"
                  size="sm"
                  data-testid="tp-custom-resp-encoding"
                  disabled={readOnly}
                  value={profile.response.encoding}
                  onChange={(e) => patchResponse({ encoding: e.target.value as TrafficEncoding })}
                >
                  {(responseLocation
                    ? allowedCustomizerResponseEncodings(
                        responseLocation,
                        profile.response.carrier.type
                      )
                    : [profile.response.encoding]
                  ).map((encoding) => (
                    <NativeSelectOption key={encoding} value={encoding}>
                      {t(`tp.custom_encoding_${encoding}`)}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              </Field>
            </div>
          </div>
          <p className="text-2xs text-muted-foreground">{t('tp.custom_format_hint')}</p>
        </>
      )}

      <div className="flex flex-col gap-2 rounded-lg border border-border/80 bg-muted/20 p-3">
        <div className="flex flex-row items-center justify-between gap-3">
          <div className="flex flex-col gap-1">
            <span className="text-2xs font-semibold text-foreground">
              {t('tp.custom_random_title')}
            </span>
            <span className="text-2xs text-muted-foreground">
              {isDubboMode ? t('tp.custom_dubbo_random_desc') : t('tp.custom_random_desc')}
            </span>
          </div>
          <Switch
            data-testid="tp-custom-random-toggle"
            aria-label={t('tp.custom_random_title')}
            checked={random.enabled}
            disabled={readOnly}
            onCheckedChange={(checked) => {
              if (checked && isDubboMode && random.headers === 0) {
                patchRandom({ enabled: true, query_params: 0, headers: 1, cookies: 0 });
                return;
              }
              patchRandom({ enabled: checked });
            }}
          />
        </div>
        {random.enabled && (
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5">
            {!isDubboMode && (
              <Field>
                <FieldLabel htmlFor="tp-custom-random-query">
                  {t('tp.custom_random_query')}
                </FieldLabel>
                <Input
                  id="tp-custom-random-query"
                  size="sm"
                  type="number"
                  min={0}
                  max={8}
                  data-testid="tp-custom-random-query"
                  readOnly={readOnly}
                  value={numericDrafts.query_params ?? String(random.query_params)}
                  onChange={(e) => handleRandomNumericChange('query_params', e.target.value)}
                  onBlur={() => handleRandomNumericBlur('query_params')}
                />
              </Field>
            )}
            <Field>
              <FieldLabel htmlFor="tp-custom-random-header">
                {t('tp.custom_random_header')}
              </FieldLabel>
              <Input
                id="tp-custom-random-header"
                size="sm"
                type="number"
                min={0}
                max={8}
                data-testid="tp-custom-random-header"
                readOnly={readOnly}
                value={numericDrafts.headers ?? String(random.headers)}
                onChange={(e) => handleRandomNumericChange('headers', e.target.value)}
                onBlur={() => handleRandomNumericBlur('headers')}
              />
            </Field>
            {!isDubboMode && (
              <Field>
                <FieldLabel htmlFor="tp-custom-random-cookie">
                  {t('tp.custom_random_cookie')}
                </FieldLabel>
                <Input
                  id="tp-custom-random-cookie"
                  size="sm"
                  type="number"
                  min={0}
                  max={8}
                  data-testid="tp-custom-random-cookie"
                  readOnly={readOnly}
                  value={numericDrafts.cookies ?? String(random.cookies)}
                  onChange={(e) => handleRandomNumericChange('cookies', e.target.value)}
                  onBlur={() => handleRandomNumericBlur('cookies')}
                />
              </Field>
            )}
            <Field>
              <FieldLabel htmlFor="tp-custom-random-name">
                {t('tp.custom_random_name_length')}
              </FieldLabel>
              <Input
                id="tp-custom-random-name"
                size="sm"
                type="number"
                min={4}
                max={32}
                data-testid="tp-custom-random-name"
                readOnly={readOnly}
                value={numericDrafts.name_length ?? String(random.name_length)}
                onChange={(e) => handleRandomNumericChange('name_length', e.target.value)}
                onBlur={() => handleRandomNumericBlur('name_length')}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="tp-custom-random-value">
                {t('tp.custom_random_value_length')}
              </FieldLabel>
              <Input
                id="tp-custom-random-value"
                size="sm"
                type="number"
                min={1}
                max={512}
                data-testid="tp-custom-random-value"
                readOnly={readOnly}
                value={numericDrafts.value_length ?? String(random.value_length)}
                onChange={(e) => handleRandomNumericChange('value_length', e.target.value)}
                onBlur={() => handleRandomNumericBlur('value_length')}
              />
            </Field>
          </div>
        )}
        {random.enabled && (
          <Field>
            <FieldLabel htmlFor="tp-custom-random-alphabet">
              {t('tp.custom_random_alphabet')}
            </FieldLabel>
            <div className="flex flex-wrap items-center gap-2">
              <Input
                id="tp-custom-random-alphabet"
                size="sm"
                className="min-w-64 flex-1 font-mono"
                data-testid="tp-custom-random-alphabet"
                readOnly={readOnly}
                value={random.alphabet}
                onChange={(e) => patchRandom({ alphabet: e.target.value })}
              />
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="tp-custom-random-alphabet-reset"
                disabled={readOnly}
                onClick={() => patchRandom({ alphabet: DEFAULT_RANDOM_ALPHABET })}
              >
                <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                {t('tp.custom_random_alphabet_reset')}
              </Button>
            </div>
            <FieldDescription>{t('tp.custom_random_alphabet_hint')}</FieldDescription>
          </Field>
        )}
        <p className="text-2xs text-muted-foreground">{t('tp.custom_random_fresh_hint')}</p>
      </div>

      {hasHTTPCarrierControls && (
        <div className="flex flex-col gap-2 rounded-lg border border-border/80 bg-muted/20 p-3">
          <div className="flex flex-row items-center justify-between gap-3">
            <div className="flex flex-col gap-1">
              <span className="text-2xs font-semibold text-foreground">
                {t('tp.custom_chunk_delay_title')}
              </span>
              <span className="text-2xs text-muted-foreground">
                {t('tp.custom_chunk_delay_desc')}
              </span>
            </div>
            <Switch
              data-testid="tp-custom-chunk-delay-toggle"
              aria-label={t('tp.custom_chunk_delay_title')}
              checked={chunkDelayEnabled}
              disabled={readOnly}
              onCheckedChange={handleChunkDelayToggle}
            />
          </div>
          {chunkDelayEnabled && (
            <div className="grid grid-cols-2 gap-3 sm:max-w-xs">
              <Field>
                <FieldLabel htmlFor="tp-custom-chunk-delay-min">
                  {t('tp.custom_chunk_delay_min')}
                </FieldLabel>
                <Input
                  id="tp-custom-chunk-delay-min"
                  size="sm"
                  type="number"
                  min={0}
                  max={MAX_CHUNK_DELAY_MS}
                  data-testid="tp-custom-chunk-delay-min"
                  readOnly={readOnly}
                  value={numericDrafts.chunk_delay_min_ms ?? String(chunkDelayMin)}
                  onChange={(e) => handleChunkDelayChange('chunk_delay_min_ms', e.target.value)}
                  onBlur={() => handleChunkDelayBlur('chunk_delay_min_ms')}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="tp-custom-chunk-delay-max">
                  {t('tp.custom_chunk_delay_max')}
                </FieldLabel>
                <Input
                  id="tp-custom-chunk-delay-max"
                  size="sm"
                  type="number"
                  min={0}
                  max={MAX_CHUNK_DELAY_MS}
                  data-testid="tp-custom-chunk-delay-max"
                  readOnly={readOnly}
                  value={numericDrafts.chunk_delay_max_ms ?? String(chunkDelayMax)}
                  onChange={(e) => handleChunkDelayChange('chunk_delay_max_ms', e.target.value)}
                  onBlur={() => handleChunkDelayBlur('chunk_delay_max_ms')}
                />
              </Field>
            </div>
          )}
          <p className="text-2xs text-muted-foreground">{t('tp.custom_chunk_delay_hint')}</p>
        </div>
      )}
    </section>
  );
};
