import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Add01Icon,
  AlertCircleIcon,
  ArrowDown01Icon,
  ArrowRight01Icon,
  Delete02Icon,
  RefreshIcon,
} from '@hugeicons/core-free-icons';

import { Button } from '@/components/ui/button';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Textarea } from '@/components/ui/textarea';
import { DisabledTooltipWrapper } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';
import {
  MATCH_LOCATIONS,
  MATCH_OPS,
  REQUEST_CARRIERS,
  REQUEST_METHODS,
  RESPONSE_CARRIERS,
  TRAFFIC_ENCODINGS,
  carrierNeedsFieldName,
  formatTrafficByteLimit,
  isBodyCarrier,
  isEncodingAllowedForCarrier,
  isJsonProfile,
  isNonBodyCarrier,
  isRequestCarrierAllowed,
  sanitizeTrafficProfile,
  shortContractHash,
} from '@/lib/trafficProfile';
import type {
  TrafficCarrierType,
  TrafficEncoding,
  TrafficMatchLocation,
  TrafficMatchOp,
  TrafficMatchRule,
  TrafficProfile,
  TrafficProfilePreview,
  TrafficRequestSpec,
} from '@/types';

interface Props {
  profile: TrafficProfile | undefined;
  rawJSON: string;
  jsonError: string;
  mode: 'structured' | 'json';
  readOnly?: boolean;
  muteDefaultGateWarning?: boolean;
  preview: TrafficProfilePreview | null;
  onChangeMode: (nextMode: 'structured' | 'json') => void;
  onChangeProfile: (next: TrafficProfile) => void;
  onChangeRawJSON: (raw: string) => void;
  onResetToLastValidJSON: () => void;
}

export const TrafficProfileEditorFields: React.FC<Props> = ({
  profile,
  rawJSON,
  jsonError,
  mode,
  readOnly = false,
  muteDefaultGateWarning = false,
  preview,
  onChangeMode,
  onChangeProfile,
  onChangeRawJSON,
  onResetToLastValidJSON,
}) => {
  const { t } = useI18n();
  const [showFallback, setShowFallback] = useState(false);

  const reqCarrierType = profile?.request.carrier.type || 'raw_body';
  const respCarrierType = profile?.response.carrier.type || 'raw_body';
  const reqMethod = profile?.request.method || 'POST';
  const matchRules = profile?.request.match || [];

  function updateStructured(updater: (current: TrafficProfile) => TrafficProfile) {
    if (!profile || readOnly) return;
    onChangeProfile(sanitizeTrafficProfile(updater(profile)));
  }

  function updateMatchRule(index: number, patch: Partial<TrafficMatchRule>) {
    updateStructured((current) => {
      const rules = [...(current.request.match || [])];
      rules[index] = { ...rules[index], ...patch };
      return {
        ...current,
        request: {
          ...current.request,
          match: rules,
        },
      };
    });
  }

  function addMatchRule() {
    updateStructured((current) => ({
      ...current,
      request: {
        ...current.request,
        match: [
          ...(current.request.match || []),
          { location: 'header', name: 'X-Gate', op: 'exact', value: '' },
        ],
      },
    }));
  }

  function removeMatchRule(index: number) {
    updateStructured((current) => ({
      ...current,
      request: {
        ...current.request,
        match: (current.request.match || []).filter((_, idx) => idx !== index),
      },
    }));
  }

  const hasNonBodyGate = matchRules.some((rule) =>
    ['header', 'query', 'cookie', 'path'].includes(rule.location)
  );
  const showJsonBadge = isJsonProfile(profile);

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-muted-foreground">
        <div className="flex items-center gap-1.5">
          <span>{t('tp.mode_label')}</span>
          <DisabledTooltipWrapper
            reason={mode === 'json' && jsonError ? t('tp.json_fix_before_switch') : undefined}
          >
            <button
              type="button"
              data-testid="traffic-profile-mode-structured"
              disabled={mode === 'json' && Boolean(jsonError)}
              className={
                mode === 'structured'
                  ? 'font-semibold text-primary'
                  : 'text-muted-foreground hover:text-foreground disabled:cursor-not-allowed disabled:opacity-40'
              }
              onClick={() => {
                if (mode === 'json' && jsonError) return;
                onChangeMode('structured');
              }}
            >
              {t('tp.mode_structured')}
            </button>
          </DisabledTooltipWrapper>
          <span>/</span>
          <button
            type="button"
            data-testid="traffic-profile-mode-json"
            className={
              mode === 'json'
                ? 'font-semibold text-primary'
                : 'text-muted-foreground hover:text-foreground'
            }
            onClick={() => onChangeMode('json')}
          >
            {t('tp.mode_json')}
          </button>
        </div>
        {profile && (
          <span className="font-mono text-[10px] text-muted-foreground">
            {profile.request.method} · {profile.request.carrier.type} ({profile.request.encoding}) →{' '}
            {profile.response.carrier.type} ({profile.response.encoding})
          </span>
        )}
      </div>

      {mode === 'structured' && profile ? (
        <div className="flex flex-col gap-3">
          {/* Request Spec */}
          <div className="grid grid-cols-2 gap-2">
            <Field>
              <FieldLabel>{t('tp.req_method')}</FieldLabel>
              <NativeSelect
                data-testid="tp-req-method"
                disabled={readOnly}
                value={reqMethod}
                onChange={(e) =>
                  updateStructured((cur) => ({
                    ...cur,
                    request: {
                      ...cur.request,
                      method: e.target.value as TrafficRequestSpec['method'],
                    },
                  }))
                }
              >
                {REQUEST_METHODS.map((m) => (
                  <NativeSelectOption key={m} value={m}>
                    {m}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            </Field>

            <Field>
              <FieldLabel>{t('tp.req_carrier')}</FieldLabel>
              <NativeSelect
                data-testid="tp-req-carrier"
                disabled={readOnly}
                value={reqCarrierType}
                onChange={(e) =>
                  updateStructured((cur) => ({
                    ...cur,
                    request: {
                      ...cur.request,
                      carrier: {
                        ...cur.request.carrier,
                        type: e.target.value as TrafficCarrierType,
                      },
                    },
                  }))
                }
              >
                {REQUEST_CARRIERS.map((carrier) => (
                  <NativeSelectOption
                    key={carrier}
                    value={carrier}
                    disabled={!isRequestCarrierAllowed(reqMethod, carrier)}
                  >
                    {carrier}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            </Field>

            <Field>
              <FieldLabel>{t('tp.req_encoding')}</FieldLabel>
              <NativeSelect
                data-testid="tp-req-encoding"
                disabled={readOnly}
                value={profile.request.encoding}
                onChange={(e) =>
                  updateStructured((cur) => ({
                    ...cur,
                    request: {
                      ...cur.request,
                      encoding: e.target.value as TrafficEncoding,
                    },
                  }))
                }
              >
                {TRAFFIC_ENCODINGS.map((enc) => (
                  <NativeSelectOption
                    key={enc}
                    value={enc}
                    disabled={!isEncodingAllowedForCarrier(reqCarrierType, enc)}
                  >
                    {enc}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            </Field>

            <Field>
              <FieldLabel>{t('tp.req_content_type')}</FieldLabel>
              <Input
                data-testid="tp-req-content-type"
                className="font-mono text-xs"
                disabled={readOnly}
                value={profile.request.content_type || ''}
                onChange={(e) =>
                  updateStructured((cur) => ({
                    ...cur,
                    request: { ...cur.request, content_type: e.target.value },
                  }))
                }
                placeholder="application/json"
              />
            </Field>

            {carrierNeedsFieldName(reqCarrierType) && (
              <Field>
                <FieldLabel>{t('tp.req_field_name')}</FieldLabel>
                <Input
                  data-testid="tp-req-field-name"
                  className="font-mono text-xs"
                  disabled={readOnly}
                  value={profile.request.carrier.field_name || ''}
                  onChange={(e) =>
                    updateStructured((cur) => ({
                      ...cur,
                      request: {
                        ...cur.request,
                        carrier: { ...cur.request.carrier, field_name: e.target.value },
                      },
                    }))
                  }
                />
              </Field>
            )}

            {reqCarrierType === 'multipart_field' && (
              <Field>
                <FieldLabel>{t('tp.req_file_name')}</FieldLabel>
                <Input
                  data-testid="tp-req-file-name"
                  className="font-mono text-xs"
                  disabled={readOnly}
                  value={profile.request.carrier.file_name || ''}
                  onChange={(e) =>
                    updateStructured((cur) => ({
                      ...cur,
                      request: {
                        ...cur.request,
                        carrier: { ...cur.request.carrier, file_name: e.target.value },
                      },
                    }))
                  }
                  placeholder="blob.bin"
                />
              </Field>
            )}
          </div>

          {reqCarrierType === 'template' && (
            <div className="flex flex-col gap-2 rounded-md border border-border/60 bg-background/50 p-2">
              <Field>
                <FieldLabel>{t('tp.req_template')}</FieldLabel>
                <Textarea
                  data-testid="tp-req-template"
                  className="min-h-16 font-mono text-[11px]"
                  disabled={readOnly}
                  value={profile.request.carrier.template || ''}
                  onChange={(e) =>
                    updateStructured((cur) => ({
                      ...cur,
                      request: {
                        ...cur.request,
                        carrier: { ...cur.request.carrier, template: e.target.value },
                      },
                    }))
                  }
                  placeholder='{"payload":"{{payload}}"}'
                />
                <span className="text-[10px] text-muted-foreground">{t('tp.template_hint')}</span>
              </Field>
              <div className="grid grid-cols-2 gap-2">
                <Field>
                  <FieldLabel>{t('tp.left_anchor')}</FieldLabel>
                  <Input
                    data-testid="tp-req-left-anchor"
                    className="h-7 font-mono text-[11px]"
                    disabled={readOnly}
                    value={profile.request.carrier.left_anchor || ''}
                    onChange={(e) =>
                      updateStructured((cur) => ({
                        ...cur,
                        request: {
                          ...cur.request,
                          carrier: { ...cur.request.carrier, left_anchor: e.target.value },
                        },
                      }))
                    }
                  />
                </Field>
                <Field>
                  <FieldLabel>{t('tp.right_anchor')}</FieldLabel>
                  <Input
                    data-testid="tp-req-right-anchor"
                    className="h-7 font-mono text-[11px]"
                    disabled={readOnly}
                    value={profile.request.carrier.right_anchor || ''}
                    onChange={(e) =>
                      updateStructured((cur) => ({
                        ...cur,
                        request: {
                          ...cur.request,
                          carrier: { ...cur.request.carrier, right_anchor: e.target.value },
                        },
                      }))
                    }
                  />
                </Field>
              </div>
            </div>
          )}

          {/* Response Spec */}
          <div className="grid grid-cols-2 gap-2 border-t border-border/50 pt-2">
            <Field>
              <FieldLabel>{t('tp.resp_carrier')}</FieldLabel>
              <NativeSelect
                data-testid="tp-resp-carrier"
                disabled={readOnly}
                value={respCarrierType}
                onChange={(e) =>
                  updateStructured((cur) => ({
                    ...cur,
                    response: {
                      ...cur.response,
                      carrier: {
                        ...cur.response.carrier,
                        type: e.target.value as TrafficCarrierType,
                      },
                    },
                  }))
                }
              >
                {RESPONSE_CARRIERS.map((carrier) => (
                  <NativeSelectOption key={carrier} value={carrier}>
                    {carrier}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            </Field>

            <Field>
              <FieldLabel>{t('tp.resp_encoding')}</FieldLabel>
              <NativeSelect
                data-testid="tp-resp-encoding"
                disabled={readOnly}
                value={profile.response.encoding}
                onChange={(e) =>
                  updateStructured((cur) => ({
                    ...cur,
                    response: {
                      ...cur.response,
                      encoding: e.target.value as TrafficEncoding,
                    },
                  }))
                }
              >
                {TRAFFIC_ENCODINGS.map((enc) => (
                  <NativeSelectOption
                    key={enc}
                    value={enc}
                    disabled={!isEncodingAllowedForCarrier(respCarrierType, enc)}
                  >
                    {enc}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            </Field>

            <Field>
              <FieldLabel>{t('tp.resp_content_type')}</FieldLabel>
              <Input
                data-testid="tp-resp-content-type"
                className="font-mono text-xs"
                disabled={readOnly}
                value={profile.response.content_type || ''}
                onChange={(e) =>
                  updateStructured((cur) => ({
                    ...cur,
                    response: { ...cur.response, content_type: e.target.value },
                  }))
                }
              />
            </Field>

            <Field>
              <FieldLabel>{t('tp.resp_status_code')}</FieldLabel>
              <Input
                data-testid="tp-resp-status-code"
                type="number"
                min={100}
                max={599}
                disabled={readOnly}
                value={profile.response.status_code || 200}
                onChange={(e) =>
                  updateStructured((cur) => ({
                    ...cur,
                    response: { ...cur.response, status_code: Number(e.target.value) || 200 },
                  }))
                }
              />
            </Field>

            {carrierNeedsFieldName(respCarrierType) && (
              <Field className="col-span-2">
                <FieldLabel>{t('tp.resp_field_name')}</FieldLabel>
                <Input
                  data-testid="tp-resp-field-name"
                  className="font-mono text-xs"
                  disabled={readOnly}
                  value={profile.response.carrier.field_name || ''}
                  onChange={(e) =>
                    updateStructured((cur) => ({
                      ...cur,
                      response: {
                        ...cur.response,
                        carrier: { ...cur.response.carrier, field_name: e.target.value },
                      },
                    }))
                  }
                />
              </Field>
            )}
          </div>

          {respCarrierType === 'template' && (
            <div className="flex flex-col gap-2 rounded-md border border-border/60 bg-background/50 p-2">
              <Field>
                <FieldLabel>{t('tp.resp_template')}</FieldLabel>
                <Textarea
                  data-testid="tp-resp-template"
                  className="min-h-16 font-mono text-[11px]"
                  disabled={readOnly}
                  value={profile.response.carrier.template || ''}
                  onChange={(e) =>
                    updateStructured((cur) => ({
                      ...cur,
                      response: {
                        ...cur.response,
                        carrier: { ...cur.response.carrier, template: e.target.value },
                      },
                    }))
                  }
                  placeholder='{"result":"{{payload}}"}'
                />
                <span className="text-[10px] text-muted-foreground">{t('tp.template_hint')}</span>
              </Field>
              <div className="grid grid-cols-2 gap-2">
                <Field>
                  <FieldLabel>{t('tp.left_anchor')}</FieldLabel>
                  <Input
                    data-testid="tp-resp-left-anchor"
                    className="h-7 font-mono text-[11px]"
                    disabled={readOnly}
                    value={profile.response.carrier.left_anchor || ''}
                    onChange={(e) =>
                      updateStructured((cur) => ({
                        ...cur,
                        response: {
                          ...cur.response,
                          carrier: { ...cur.response.carrier, left_anchor: e.target.value },
                        },
                      }))
                    }
                  />
                </Field>
                <Field>
                  <FieldLabel>{t('tp.right_anchor')}</FieldLabel>
                  <Input
                    data-testid="tp-resp-right-anchor"
                    className="h-7 font-mono text-[11px]"
                    disabled={readOnly}
                    value={profile.response.carrier.right_anchor || ''}
                    onChange={(e) =>
                      updateStructured((cur) => ({
                        ...cur,
                        response: {
                          ...cur.response,
                          carrier: { ...cur.response.carrier, right_anchor: e.target.value },
                        },
                      }))
                    }
                  />
                </Field>
              </div>
            </div>
          )}

          {/* Entry Gate Rules (Match Rules) */}
          <div className="flex flex-col gap-1.5 border-t border-border/50 pt-2">
            <div className="flex items-center justify-between gap-2">
              <span className="text-[11px] font-medium text-foreground">{t('tp.match_rules')}</span>
              {!readOnly && (
                <button
                  type="button"
                  data-testid="tp-add-match-rule-btn"
                  className="inline-flex items-center gap-0.5 text-[11px] text-primary hover:underline"
                  onClick={addMatchRule}
                >
                  <HugeiconsIcon icon={Add01Icon} strokeWidth={2} className="size-3" />
                  {t('tp.match_add')}
                </button>
              )}
            </div>
            {matchRules.length === 0 ? (
              <p className="text-[11px] text-muted-foreground">{t('tp.match_empty')}</p>
            ) : (
              <div className="flex flex-col gap-1.5" data-testid="tp-match-rules-list">
                {matchRules.map((rule, idx) => (
                  <div key={idx} className="grid grid-cols-12 items-center gap-1">
                    <NativeSelect
                      className="col-span-3 h-7 text-[11px]"
                      aria-label={t('tp.match_location')}
                      disabled={readOnly}
                      value={rule.location}
                      onChange={(e) =>
                        updateMatchRule(idx, { location: e.target.value as TrafficMatchLocation })
                      }
                    >
                      {MATCH_LOCATIONS.map((loc) => (
                        <NativeSelectOption key={loc} value={loc}>
                          {loc}
                        </NativeSelectOption>
                      ))}
                    </NativeSelect>
                    <Input
                      className="col-span-3 h-7 font-mono text-[11px]"
                      aria-label={t('tp.match_name')}
                      placeholder={t('tp.match_name')}
                      disabled={readOnly || rule.location === 'path' || rule.location === 'content_type'}
                      value={rule.name || ''}
                      onChange={(e) => updateMatchRule(idx, { name: e.target.value })}
                    />
                    <NativeSelect
                      className="col-span-2 h-7 text-[11px]"
                      aria-label={t('tp.match_op')}
                      disabled={readOnly}
                      value={rule.op}
                      onChange={(e) =>
                        updateMatchRule(idx, { op: e.target.value as TrafficMatchOp })
                      }
                    >
                      {MATCH_OPS.map((op) => (
                        <NativeSelectOption key={op} value={op}>
                          {op}
                        </NativeSelectOption>
                      ))}
                    </NativeSelect>
                    <Input
                      className="col-span-3 h-7 font-mono text-[11px]"
                      aria-label={t('tp.match_value')}
                      placeholder={t('tp.match_value')}
                      disabled={readOnly || rule.op === 'exists'}
                      value={rule.value || ''}
                      onChange={(e) => updateMatchRule(idx, { value: e.target.value })}
                    />
                    {!readOnly && (
                      <Button
                        type="button"
                        size="icon-xs"
                        variant="ghost"
                        className="col-span-1 justify-self-end"
                        aria-label={t('common.delete')}
                        onClick={() => removeMatchRule(idx)}
                      >
                        <HugeiconsIcon
                          icon={Delete02Icon}
                          strokeWidth={2}
                          className="size-3.5 text-muted-foreground"
                        />
                      </Button>
                    )}
                  </div>
                ))}
              </div>
            )}
          </div>

          {/* Collapsible Fallback Response */}
          <div className="flex flex-col gap-2 border-t border-border/50 pt-2">
            <button
              type="button"
              data-testid="tp-toggle-fallback-btn"
              aria-expanded={showFallback}
              className="flex cursor-pointer items-center justify-between text-left text-[11px] font-medium text-muted-foreground transition-colors hover:text-foreground"
              onClick={() => setShowFallback((v) => !v)}
            >
              <span className="flex items-center gap-1.5">
                <HugeiconsIcon
                  icon={showFallback ? ArrowDown01Icon : ArrowRight01Icon}
                  strokeWidth={2}
                  className="size-3 shrink-0"
                />
                <span>{t('tp.fallback_section')}</span>
              </span>
              <span className="font-mono text-[10px]">
                {profile.response.fallback_status ?? 200}
              </span>
            </button>
            {showFallback && (
              <div className="grid grid-cols-2 gap-2" data-testid="tp-fallback-editor">
                <Field>
                  <FieldLabel>{t('tp.fallback_status')}</FieldLabel>
                  <Input
                    type="number"
                    min={100}
                    max={599}
                    disabled={readOnly}
                    value={profile.response.fallback_status ?? 200}
                    onChange={(e) =>
                      updateStructured((cur) => ({
                        ...cur,
                        response: {
                          ...cur.response,
                          fallback_status: Number(e.target.value) || 200,
                        },
                      }))
                    }
                  />
                </Field>
                <Field>
                  <FieldLabel>{t('tp.fallback_content_type')}</FieldLabel>
                  <Input
                    className="font-mono text-xs"
                    disabled={readOnly}
                    value={profile.response.fallback_content_type || ''}
                    onChange={(e) =>
                      updateStructured((cur) => ({
                        ...cur,
                        response: { ...cur.response, fallback_content_type: e.target.value },
                      }))
                    }
                    placeholder="application/json"
                  />
                </Field>
                <Field className="col-span-2">
                  <FieldLabel>{t('tp.fallback_body')}</FieldLabel>
                  <Textarea
                    className="min-h-16 font-mono text-[11px]"
                    disabled={readOnly}
                    value={profile.response.fallback_body || ''}
                    onChange={(e) =>
                      updateStructured((cur) => ({
                        ...cur,
                        response: { ...cur.response, fallback_body: e.target.value },
                      }))
                    }
                    placeholder='{"status":"ok"}'
                  />
                </Field>
              </div>
            )}
          </div>
        </div>
      ) : (
        <div className="flex flex-col gap-1.5">
          <Textarea
            className="min-h-48 font-mono text-[11px]"
            data-testid="traffic-profile-editor"
            readOnly={readOnly}
            value={rawJSON}
            onChange={(e) => onChangeRawJSON(e.target.value)}
            placeholder='{"request":{"method":"POST","carrier":{"type":"raw_body"},"encoding":"raw"},"response":{"status_code":200,"content_type":"application/octet-stream","carrier":{"type":"raw_body"},"encoding":"raw"}}'
          />
          {jsonError && (
            <div
              className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-destructive/40 bg-destructive/10 px-2.5 py-1.5 text-[11px] text-destructive"
              data-testid="traffic-profile-json-error"
            >
              <span className="flex min-w-0 flex-1 items-start gap-1.5">
                <HugeiconsIcon
                  icon={AlertCircleIcon}
                  strokeWidth={2}
                  className="mt-0.5 size-3.5 shrink-0"
                />
                <span className="break-words">
                  {t('tp.json_error_title')}: {jsonError}
                </span>
              </span>
              {!readOnly && (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="traffic-profile-json-reset-btn"
                  onClick={onResetToLastValidJSON}
                >
                  <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                  {t('tp.json_reset_last_valid')}
                </Button>
              )}
            </div>
          )}
        </div>
      )}

      {/* Warnings & Wire Preview */}
      <div className="flex flex-col gap-1 text-[11px] text-muted-foreground">
        {isNonBodyCarrier(reqCarrierType) && (
          <span className="text-status-warn">{t('tp.non_body_warning')}</span>
        )}
        {isBodyCarrier(reqCarrierType) && !hasNonBodyGate && (
          <span className={muteDefaultGateWarning ? 'text-muted-foreground' : 'text-status-warn'}>
            {t('tp.body_gate_warning')}
          </span>
        )}
        {preview && (
          <div className="flex flex-col gap-1.5 pt-1" data-testid="traffic-profile-preview-box">
            <div className="text-[10px] font-semibold text-foreground">{t('tp.preview_run_result')}</div>
            <div className="flex flex-wrap items-center gap-2 font-mono text-[10px]">
              <span className="text-foreground">
                {t('tp.script_hash_label')} {shortContractHash(preview.contract_hash)}
              </span>
              <span>
                · {t('tp.preview_req_cap')}{' '}
                {formatTrafficByteLimit(preview.max_encoded_request_bytes)}
              </span>
              <span>
                · {t('tp.preview_resp_cap')}{' '}
                {formatTrafficByteLimit(preview.max_encoded_response_bytes)}
              </span>
              {showJsonBadge && (
                <span
                  className={
                    preview.json_valid
                      ? 'rounded-sm bg-status-ok/15 px-1.5 py-0.5 text-status-ok'
                      : 'rounded-sm bg-destructive/15 px-1.5 py-0.5 text-destructive'
                  }
                  data-testid="traffic-preview-json-badge"
                >
                  {preview.json_valid
                    ? t('tp.preview_json_valid')
                    : t('tp.preview_json_invalid')}
                </span>
              )}
            </div>
            <pre className="max-h-32 overflow-auto rounded-md bg-background p-2 font-mono text-[10px] text-foreground">
              {preview.request_text}
              {'\n\n'}
              {preview.response_text}
            </pre>
          </div>
        )}
      </div>
    </div>
  );
};
