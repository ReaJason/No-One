import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowDown01Icon,
  ArrowUp01Icon,
  Delete02Icon,
  PlusSignIcon,
} from '@hugeicons/core-free-icons';

import { RelayKeyValueEditor } from '@/components/relay-pipelines/RelayKeyValueEditor';
import {
  createBlankStep,
  formatIntCSV,
  formatStringCSV,
  parseIntCSV,
  parseStringCSV,
  RELAY_CONDITION_OPS,
  RELAY_EXTRACT_FROMS,
  RELAY_EXTRACT_MODES,
  RELAY_HTTP_METHODS,
  RELAY_STEP_TYPES,
  RELAY_TRANSFORM_OPS,
} from '@/components/relay-pipelines/relayPipelineUtils';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Textarea } from '@/components/ui/textarea';
import { useI18n, type I18nKey } from '@/lib/i18n';
import type {
  RelayConditionOp,
  RelayExtractFrom,
  RelayExtractMode,
  RelayStepCondition,
  RelayStepSpec,
  RelayStepType,
  RelayTransformOpName,
  RelayTransformOpSpec,
  RelayVarScope,
} from '@/types';

const STEP_TYPE_LABEL_KEYS: Record<RelayStepType, I18nKey> = {
  http_request: 'relay.step_type_http_request',
  extract: 'relay.step_type_extract',
  transform: 'relay.step_type_transform',
  set_var: 'relay.step_type_set_var',
  set_request: 'relay.step_type_set_request',
};

const CONDITION_OP_LABEL_KEYS: Record<RelayConditionOp, I18nKey> = {
  empty: 'relay.cond_op_empty',
  not_empty: 'relay.cond_op_not_empty',
  eq: 'relay.cond_op_eq',
  neq: 'relay.cond_op_neq',
  contains: 'relay.cond_op_contains',
  status_eq: 'relay.cond_op_status_eq',
  status_in: 'relay.cond_op_status_in',
};

const EXTRACT_MODE_LABEL_KEYS: Record<RelayExtractMode, I18nKey> = {
  raw: 'relay.extract_mode_raw',
  regex: 'relay.extract_mode_regex',
  json_path: 'relay.extract_mode_json_path',
  html_attr: 'relay.extract_mode_html_attr',
  html_meta: 'relay.extract_mode_html_meta',
  cookie: 'relay.extract_mode_cookie',
  header: 'relay.extract_mode_header',
};

interface Props {
  phase: 'pre_request' | 'post_response';
  title: string;
  steps: RelayStepSpec[];
  readOnly?: boolean;
  onChange: (next: RelayStepSpec[]) => void;
}

export const RelayStepEditor: React.FC<Props> = ({
  phase,
  title,
  steps,
  readOnly = false,
  onChange,
}) => {
  const { t } = useI18n();
  const allowedStepTypes =
    phase === 'post_response'
      ? RELAY_STEP_TYPES.filter((type) => type !== 'set_request')
      : RELAY_STEP_TYPES;
  const [newStepType, setNewStepType] = useState<RelayStepType>(
    phase === 'pre_request' ? 'http_request' : 'extract'
  );

  function addStep() {
    onChange([...steps, createBlankStep(newStepType, steps, phase)]);
  }

  function updateStep(index: number, nextStep: RelayStepSpec) {
    onChange(steps.map((step, i) => (i === index ? nextStep : step)));
  }

  function moveStep(index: number, delta: -1 | 1) {
    const target = index + delta;
    if (target < 0 || target >= steps.length) return;
    const copy = [...steps];
    const [item] = copy.splice(index, 1);
    copy.splice(target, 0, item);
    onChange(copy);
  }

  function removeStep(index: number) {
    onChange(steps.filter((_, i) => i !== index));
  }

  function switchStepType(index: number, nextType: RelayStepType) {
    const current = steps[index];
    const blank = createBlankStep(nextType, steps, phase);
    updateStep(index, {
      ...blank,
      id: current.id,
      name: current.name,
      when: current.when,
    });
  }

  function toggleCondition(index: number, enabled: boolean) {
    const current = steps[index];
    const nextWhen: RelayStepCondition | undefined = enabled
      ? { var: 'session.token', op: 'empty' }
      : undefined;
    updateStep(index, { ...current, when: nextWhen });
  }

  return (
    <section
      className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
      data-testid={`relay-steps-${phase}`}
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <h4 className="text-xs font-semibold text-foreground">{title}</h4>
          <Badge variant="secondary" className="font-mono text-2xs tabular-nums">
            {steps.length}
          </Badge>
        </div>

        {!readOnly && (
          <div className="flex items-center gap-2">
            <NativeSelect
              size="sm"
              aria-label={t('relay.step_type')}
              data-testid={`relay-add-step-type-${phase}`}
              value={newStepType}
              onChange={(e) => setNewStepType(e.target.value as RelayStepType)}
            >
              {allowedStepTypes.map((type) => (
                <NativeSelectOption key={type} value={type}>
                  {t(STEP_TYPE_LABEL_KEYS[type])}
                </NativeSelectOption>
              ))}
            </NativeSelect>
            <Button
              type="button"
              size="sm"
              variant="outline"
              data-testid={`relay-add-step-btn-${phase}`}
              onClick={addStep}
            >
              <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} data-icon="inline-start" />
              {t('relay.add_step')}
            </Button>
          </div>
        )}
      </div>

      {steps.length === 0 ? (
        <p className="text-2xs text-muted-foreground">{t('relay.steps_empty')}</p>
      ) : (
        <div className="flex flex-col gap-3">
          {steps.map((step, index) => (
            <div
              key={`${phase}-${index}`}
              className="flex flex-col gap-3 rounded-lg border border-border/80 bg-muted/20 p-4"
              data-testid={`relay-step-card-${phase}-${index}`}
            >
              {/* Step Header */}
              <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/60 pb-2">
                <div className="flex flex-wrap items-center gap-2">
                  <Badge variant="outline" className="font-mono text-2xs tabular-nums">
                    #{index + 1}
                  </Badge>
                  <Badge variant="info">{t(STEP_TYPE_LABEL_KEYS[step.type])}</Badge>
                </div>

                <div className="flex items-center gap-1">
                  {!readOnly && (
                    <>
                      <Button
                        type="button"
                        size="icon-sm"
                        variant="ghost"
                        aria-label={t('relay.move_step_up')}
                        data-testid={`relay-step-up-${phase}-${index}`}
                        disabled={index === 0}
                        onClick={() => moveStep(index, -1)}
                      >
                        <HugeiconsIcon icon={ArrowUp01Icon} strokeWidth={2} />
                      </Button>
                      <Button
                        type="button"
                        size="icon-sm"
                        variant="ghost"
                        aria-label={t('relay.move_step_down')}
                        data-testid={`relay-step-down-${phase}-${index}`}
                        disabled={index === steps.length - 1}
                        onClick={() => moveStep(index, 1)}
                      >
                        <HugeiconsIcon icon={ArrowDown01Icon} strokeWidth={2} />
                      </Button>
                      <Button
                        type="button"
                        size="icon-sm"
                        variant="ghost"
                        aria-label={t('common.delete')}
                        data-testid={`relay-step-delete-${phase}-${index}`}
                        onClick={() => removeStep(index)}
                      >
                        <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                      </Button>
                    </>
                  )}
                </div>
              </div>

              {/* Common Step Identity */}
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                <Field>
                  <FieldLabel htmlFor={`${phase}-step-id-${index}`}>
                    {t('relay.step_id')}
                  </FieldLabel>
                  <Input
                    id={`${phase}-step-id-${index}`}
                    size="sm"
                    disabled={readOnly}
                    className="font-mono text-xs"
                    value={step.id}
                    onChange={(e) => updateStep(index, { ...step, id: e.target.value })}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor={`${phase}-step-name-${index}`}>
                    {t('relay.step_name')}
                  </FieldLabel>
                  <Input
                    id={`${phase}-step-name-${index}`}
                    size="sm"
                    disabled={readOnly}
                    placeholder={t('relay.step_name_placeholder')}
                    value={step.name || ''}
                    onChange={(e) =>
                      updateStep(index, { ...step, name: e.target.value || undefined })
                    }
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor={`${phase}-step-type-${index}`}>
                    {t('relay.step_type')}
                  </FieldLabel>
                  <NativeSelect
                    id={`${phase}-step-type-${index}`}
                    size="sm"
                    className="w-full"
                    disabled={readOnly}
                    value={step.type}
                    onChange={(e) => switchStepType(index, e.target.value as RelayStepType)}
                  >
                    {allowedStepTypes.map((type) => (
                      <NativeSelectOption key={type} value={type}>
                        {t(STEP_TYPE_LABEL_KEYS[type])}
                      </NativeSelectOption>
                    ))}
                  </NativeSelect>
                </Field>
              </div>

              {/* Optional When Condition */}
              <div className="flex flex-col gap-2 rounded-md border border-border/60 bg-background/60 p-3">
                <Field orientation="horizontal">
                  <Checkbox
                    id={`${phase}-step-when-${index}`}
                    disabled={readOnly}
                    checked={Boolean(step.when)}
                    onCheckedChange={(checked) => toggleCondition(index, checked)}
                  />
                  <FieldLabel
                    htmlFor={`${phase}-step-when-${index}`}
                    className="text-2xs font-medium"
                  >
                    {t('relay.step_when_toggle')}
                  </FieldLabel>
                </Field>

                {step.when && (
                  <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                    <Field>
                      <FieldLabel htmlFor={`${phase}-when-var-${index}`}>
                        {t('relay.cond_var')}
                      </FieldLabel>
                      <Input
                        id={`${phase}-when-var-${index}`}
                        size="sm"
                        disabled={readOnly}
                        className="font-mono text-xs"
                        placeholder="session.token"
                        value={step.when.var || ''}
                        onChange={(e) =>
                          updateStep(index, {
                            ...step,
                            when: { ...step.when!, var: e.target.value || undefined },
                          })
                        }
                      />
                    </Field>
                    <Field>
                      <FieldLabel htmlFor={`${phase}-when-op-${index}`}>
                        {t('relay.cond_op')}
                      </FieldLabel>
                      <NativeSelect
                        id={`${phase}-when-op-${index}`}
                        size="sm"
                        className="w-full"
                        disabled={readOnly}
                        value={step.when.op}
                        onChange={(e) =>
                          updateStep(index, {
                            ...step,
                            when: { ...step.when!, op: e.target.value as RelayConditionOp },
                          })
                        }
                      >
                        {RELAY_CONDITION_OPS.map((op) => (
                          <NativeSelectOption key={op} value={op}>
                            {t(CONDITION_OP_LABEL_KEYS[op])}
                          </NativeSelectOption>
                        ))}
                      </NativeSelect>
                    </Field>
                    {step.when.op === 'status_in' ? (
                      <Field>
                        <FieldLabel htmlFor={`${phase}-when-values-${index}`}>
                          {t('relay.cond_values')}
                        </FieldLabel>
                        <Input
                          id={`${phase}-when-values-${index}`}
                          size="sm"
                          disabled={readOnly}
                          className="font-mono text-xs"
                          placeholder="401, 403"
                          value={formatStringCSV(step.when.values)}
                          onChange={(e) => {
                            const list = parseStringCSV(e.target.value);
                            updateStep(index, {
                              ...step,
                              when: {
                                ...step.when!,
                                values: list.length > 0 ? list : undefined,
                              },
                            });
                          }}
                        />
                      </Field>
                    ) : step.when.op !== 'empty' && step.when.op !== 'not_empty' ? (
                      <Field>
                        <FieldLabel htmlFor={`${phase}-when-value-${index}`}>
                          {t('relay.cond_value')}
                        </FieldLabel>
                        <Input
                          id={`${phase}-when-value-${index}`}
                          size="sm"
                          disabled={readOnly}
                          className="font-mono text-xs"
                          value={step.when.value || ''}
                          onChange={(e) =>
                            updateStep(index, {
                              ...step,
                              when: { ...step.when!, value: e.target.value || undefined },
                            })
                          }
                        />
                      </Field>
                    ) : null}
                  </div>
                )}
              </div>

              {/* Step-Specific Fields */}
              {step.type === 'http_request' && step.http_request && (
                <div className="flex flex-col gap-3">
                  <div className="grid grid-cols-1 gap-2 sm:grid-cols-[120px_minmax(0,1fr)]">
                    <Field>
                      <FieldLabel htmlFor={`${phase}-http-method-${index}`}>
                        {t('relay.http_method')}
                      </FieldLabel>
                      <NativeSelect
                        id={`${phase}-http-method-${index}`}
                        size="sm"
                        className="w-full"
                        disabled={readOnly}
                        value={step.http_request.method || 'GET'}
                        onChange={(e) =>
                          updateStep(index, {
                            ...step,
                            http_request: { ...step.http_request!, method: e.target.value },
                          })
                        }
                      >
                        {RELAY_HTTP_METHODS.map((m) => (
                          <NativeSelectOption key={m} value={m}>
                            {m}
                          </NativeSelectOption>
                        ))}
                      </NativeSelect>
                    </Field>
                    <Field>
                      <FieldLabel htmlFor={`${phase}-http-path-${index}`}>
                        {t('relay.http_path')}
                      </FieldLabel>
                      <Input
                        id={`${phase}-http-path-${index}`}
                        size="sm"
                        disabled={readOnly}
                        className="font-mono text-xs"
                        placeholder="/login"
                        value={step.http_request.path}
                        onChange={(e) =>
                          updateStep(index, {
                            ...step,
                            http_request: { ...step.http_request!, path: e.target.value },
                          })
                        }
                      />
                    </Field>
                  </div>

                  <div className="grid grid-cols-1 gap-2 sm:grid-cols-4">
                    <Field>
                      <FieldLabel htmlFor={`${phase}-http-ct-${index}`}>
                        {t('relay.http_content_type')}
                      </FieldLabel>
                      <Input
                        id={`${phase}-http-ct-${index}`}
                        size="sm"
                        disabled={readOnly}
                        className="font-mono text-xs"
                        placeholder="application/json"
                        value={step.http_request.content_type || ''}
                        onChange={(e) =>
                          updateStep(index, {
                            ...step,
                            http_request: {
                              ...step.http_request!,
                              content_type: e.target.value || undefined,
                            },
                          })
                        }
                      />
                    </Field>
                    <Field>
                      <FieldLabel htmlFor={`${phase}-http-expect-${index}`}>
                        {t('relay.http_expect_status')}
                      </FieldLabel>
                      <Input
                        id={`${phase}-http-expect-${index}`}
                        size="sm"
                        disabled={readOnly}
                        className="font-mono text-xs"
                        placeholder="200, 204"
                        value={formatIntCSV(step.http_request.expect_status)}
                        onChange={(e) => {
                          const nums = parseIntCSV(e.target.value);
                          updateStep(index, {
                            ...step,
                            http_request: {
                              ...step.http_request!,
                              expect_status: nums.length > 0 ? nums : undefined,
                            },
                          });
                        }}
                      />
                    </Field>
                    <Field>
                      <FieldLabel htmlFor={`${phase}-http-timeout-${index}`}>
                        {t('relay.http_timeout_ms')}
                      </FieldLabel>
                      <Input
                        id={`${phase}-http-timeout-${index}`}
                        size="sm"
                        type="number"
                        disabled={readOnly}
                        className="font-mono text-xs"
                        value={step.http_request.timeout_ms ?? ''}
                        onChange={(e) => {
                          const num = Number.parseInt(e.target.value, 10);
                          updateStep(index, {
                            ...step,
                            http_request: {
                              ...step.http_request!,
                              timeout_ms: Number.isFinite(num) && num > 0 ? num : undefined,
                            },
                          });
                        }}
                      />
                    </Field>
                    <Field>
                      <FieldLabel htmlFor={`${phase}-http-redirects-${index}`}>
                        {t('relay.http_max_redirects')}
                      </FieldLabel>
                      <Input
                        id={`${phase}-http-redirects-${index}`}
                        size="sm"
                        type="number"
                        disabled={readOnly}
                        className="font-mono text-xs"
                        value={step.http_request.max_redirects ?? ''}
                        onChange={(e) => {
                          const num = Number.parseInt(e.target.value, 10);
                          updateStep(index, {
                            ...step,
                            http_request: {
                              ...step.http_request!,
                              max_redirects: Number.isFinite(num) && num >= 0 ? num : undefined,
                            },
                          });
                        }}
                      />
                    </Field>
                  </div>

                  <Field orientation="horizontal">
                    <Checkbox
                      id={`${phase}-http-inherit-${index}`}
                      disabled={readOnly}
                      checked={step.http_request.inherit_site_headers !== false}
                      onCheckedChange={(checked) =>
                        updateStep(index, {
                          ...step,
                          http_request: {
                            ...step.http_request!,
                            inherit_site_headers: checked,
                          },
                        })
                      }
                    />
                    <FieldLabel
                      htmlFor={`${phase}-http-inherit-${index}`}
                      className="text-2xs font-normal"
                    >
                      {t('relay.http_inherit_headers')}
                    </FieldLabel>
                  </Field>

                  <RelayKeyValueEditor
                    label={t('relay.http_headers')}
                    record={step.http_request.headers}
                    readOnly={readOnly}
                    keyPlaceholder={t('modal.header_name_placeholder')}
                    valuePlaceholder={t('modal.header_value_placeholder')}
                    onChange={(next) =>
                      updateStep(index, {
                        ...step,
                        http_request: { ...step.http_request!, headers: next },
                      })
                    }
                  />

                  <RelayKeyValueEditor
                    label={t('relay.http_query')}
                    record={step.http_request.query}
                    readOnly={readOnly}
                    keyPlaceholder={t('modal.query_name_placeholder')}
                    valuePlaceholder={t('modal.query_value_placeholder')}
                    onChange={(next) =>
                      updateStep(index, {
                        ...step,
                        http_request: { ...step.http_request!, query: next },
                      })
                    }
                  />

                  <Field>
                    <FieldLabel htmlFor={`${phase}-http-body-${index}`}>
                      {t('relay.http_body')}
                    </FieldLabel>
                    <Textarea
                      id={`${phase}-http-body-${index}`}
                      disabled={readOnly}
                      className="min-h-16 font-mono text-xs"
                      value={step.http_request.body || ''}
                      onChange={(e) =>
                        updateStep(index, {
                          ...step,
                          http_request: {
                            ...step.http_request!,
                            body: e.target.value || undefined,
                          },
                        })
                      }
                    />
                  </Field>
                </div>
              )}

              {step.type === 'extract' && step.extract && (
                <div className="flex flex-col gap-3">
                  <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                    <Field>
                      <FieldLabel htmlFor={`${phase}-ext-from-${index}`}>
                        {t('relay.extract_from')}
                      </FieldLabel>
                      <NativeSelect
                        id={`${phase}-ext-from-${index}`}
                        size="sm"
                        className="w-full"
                        disabled={readOnly}
                        value={step.extract.from}
                        onChange={(e) =>
                          updateStep(index, {
                            ...step,
                            extract: { ...step.extract!, from: e.target.value as RelayExtractFrom },
                          })
                        }
                      >
                        {RELAY_EXTRACT_FROMS.map((from) => (
                          <NativeSelectOption key={from} value={from}>
                            {from}
                          </NativeSelectOption>
                        ))}
                      </NativeSelect>
                    </Field>
                    <Field>
                      <FieldLabel htmlFor={`${phase}-ext-mode-${index}`}>
                        {t('relay.extract_mode')}
                      </FieldLabel>
                      <NativeSelect
                        id={`${phase}-ext-mode-${index}`}
                        size="sm"
                        className="w-full"
                        disabled={readOnly}
                        value={step.extract.mode}
                        onChange={(e) =>
                          updateStep(index, {
                            ...step,
                            extract: { ...step.extract!, mode: e.target.value as RelayExtractMode },
                          })
                        }
                      >
                        {RELAY_EXTRACT_MODES.map((mode) => (
                          <NativeSelectOption key={mode} value={mode}>
                            {t(EXTRACT_MODE_LABEL_KEYS[mode])}
                          </NativeSelectOption>
                        ))}
                      </NativeSelect>
                    </Field>
                    <Field>
                      <FieldLabel htmlFor={`${phase}-ext-name-${index}`}>
                        {t('relay.extract_source_name')}
                      </FieldLabel>
                      <Input
                        id={`${phase}-ext-name-${index}`}
                        size="sm"
                        disabled={readOnly}
                        className="font-mono text-xs"
                        placeholder="X-CSRF-Token"
                        value={step.extract.name || ''}
                        onChange={(e) =>
                          updateStep(index, {
                            ...step,
                            extract: { ...step.extract!, name: e.target.value || undefined },
                          })
                        }
                      />
                    </Field>
                  </div>

                  {step.extract.mode === 'regex' && (
                    <div className="grid grid-cols-1 gap-2 sm:grid-cols-[minmax(0,1fr)_120px]">
                      <Field>
                        <FieldLabel htmlFor={`${phase}-ext-pattern-${index}`}>
                          {t('relay.extract_pattern')}
                        </FieldLabel>
                        <Input
                          id={`${phase}-ext-pattern-${index}`}
                          size="sm"
                          disabled={readOnly}
                          className="font-mono text-xs"
                          value={step.extract.pattern || ''}
                          onChange={(e) =>
                            updateStep(index, {
                              ...step,
                              extract: { ...step.extract!, pattern: e.target.value || undefined },
                            })
                          }
                        />
                      </Field>
                      <Field>
                        <FieldLabel htmlFor={`${phase}-ext-group-${index}`}>
                          {t('relay.extract_group')}
                        </FieldLabel>
                        <Input
                          id={`${phase}-ext-group-${index}`}
                          size="sm"
                          type="number"
                          disabled={readOnly}
                          className="font-mono text-xs"
                          value={step.extract.group ?? ''}
                          onChange={(e) => {
                            const num = Number.parseInt(e.target.value, 10);
                            updateStep(index, {
                              ...step,
                              extract: {
                                ...step.extract!,
                                group: Number.isFinite(num) && num >= 0 ? num : undefined,
                              },
                            });
                          }}
                        />
                      </Field>
                    </div>
                  )}

                  {step.extract.mode === 'json_path' && (
                    <Field>
                      <FieldLabel htmlFor={`${phase}-ext-path-${index}`}>
                        {t('relay.extract_json_path')}
                      </FieldLabel>
                      <Input
                        id={`${phase}-ext-path-${index}`}
                        size="sm"
                        disabled={readOnly}
                        className="font-mono text-xs"
                        placeholder="data.token"
                        value={step.extract.path || ''}
                        onChange={(e) =>
                          updateStep(index, {
                            ...step,
                            extract: { ...step.extract!, path: e.target.value || undefined },
                          })
                        }
                      />
                    </Field>
                  )}

                  {(step.extract.mode === 'html_attr' || step.extract.mode === 'html_meta') && (
                    <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                      <Field>
                        <FieldLabel htmlFor={`${phase}-ext-selector-${index}`}>
                          {t('relay.extract_selector')}
                        </FieldLabel>
                        <Input
                          id={`${phase}-ext-selector-${index}`}
                          size="sm"
                          disabled={readOnly}
                          className="font-mono text-xs"
                          placeholder={t('relay.extract_selector_placeholder')}
                          value={step.extract.selector || ''}
                          onChange={(e) =>
                            updateStep(index, {
                              ...step,
                              extract: { ...step.extract!, selector: e.target.value || undefined },
                            })
                          }
                        />
                      </Field>
                      <Field>
                        <FieldLabel htmlFor={`${phase}-ext-attr-${index}`}>
                          {t('relay.extract_attr')}
                        </FieldLabel>
                        <Input
                          id={`${phase}-ext-attr-${index}`}
                          size="sm"
                          disabled={readOnly}
                          className="font-mono text-xs"
                          placeholder={t('relay.extract_attr_placeholder')}
                          value={step.extract.attr || ''}
                          onChange={(e) =>
                            updateStep(index, {
                              ...step,
                              extract: { ...step.extract!, attr: e.target.value || undefined },
                            })
                          }
                        />
                      </Field>
                    </div>
                  )}

                  <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                    <Field>
                      <FieldLabel htmlFor={`${phase}-ext-saveto-${index}`}>
                        {t('relay.save_to')}
                      </FieldLabel>
                      <Input
                        id={`${phase}-ext-saveto-${index}`}
                        size="sm"
                        disabled={readOnly}
                        className="font-mono text-xs"
                        value={step.extract.save_to}
                        onChange={(e) =>
                          updateStep(index, {
                            ...step,
                            extract: { ...step.extract!, save_to: e.target.value },
                          })
                        }
                      />
                    </Field>
                    <Field>
                      <FieldLabel htmlFor={`${phase}-ext-scope-${index}`}>
                        {t('relay.var_scope')}
                      </FieldLabel>
                      <NativeSelect
                        id={`${phase}-ext-scope-${index}`}
                        size="sm"
                        className="w-full"
                        disabled={readOnly}
                        value={step.extract.scope || 'vars'}
                        onChange={(e) =>
                          updateStep(index, {
                            ...step,
                            extract: {
                              ...step.extract!,
                              scope: e.target.value as RelayVarScope,
                            },
                          })
                        }
                      >
                        <NativeSelectOption value="vars">
                          {t('relay.scope_vars')}
                        </NativeSelectOption>
                        <NativeSelectOption value="session">
                          {t('relay.scope_session')}
                        </NativeSelectOption>
                      </NativeSelect>
                    </Field>
                    <Field>
                      <FieldLabel htmlFor={`${phase}-ext-default-${index}`}>
                        {t('relay.input_default')}
                      </FieldLabel>
                      <Input
                        id={`${phase}-ext-default-${index}`}
                        size="sm"
                        disabled={readOnly}
                        className="font-mono text-xs"
                        value={step.extract.default_value || ''}
                        onChange={(e) =>
                          updateStep(index, {
                            ...step,
                            extract: {
                              ...step.extract!,
                              default_value: e.target.value || undefined,
                            },
                          })
                        }
                      />
                    </Field>
                  </div>

                  <Field orientation="horizontal">
                    <Checkbox
                      id={`${phase}-ext-optional-${index}`}
                      disabled={readOnly}
                      checked={Boolean(step.extract.optional)}
                      onCheckedChange={(checked) =>
                        updateStep(index, {
                          ...step,
                          extract: { ...step.extract!, optional: checked },
                        })
                      }
                    />
                    <FieldLabel
                      htmlFor={`${phase}-ext-optional-${index}`}
                      className="text-2xs font-normal"
                    >
                      {t('relay.extract_optional')}
                    </FieldLabel>
                  </Field>
                </div>
              )}

              {step.type === 'transform' && step.transform && (
                <div className="flex flex-col gap-3">
                  <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                    <Field>
                      <FieldLabel htmlFor={`${phase}-tr-input-${index}`}>
                        {t('relay.transform_input')}
                      </FieldLabel>
                      <Input
                        id={`${phase}-tr-input-${index}`}
                        size="sm"
                        disabled={readOnly}
                        className="font-mono text-xs"
                        value={step.transform.input}
                        onChange={(e) =>
                          updateStep(index, {
                            ...step,
                            transform: { ...step.transform!, input: e.target.value },
                          })
                        }
                      />
                    </Field>
                    <Field>
                      <FieldLabel htmlFor={`${phase}-tr-saveto-${index}`}>
                        {t('relay.save_to')}
                      </FieldLabel>
                      <Input
                        id={`${phase}-tr-saveto-${index}`}
                        size="sm"
                        disabled={readOnly}
                        className="font-mono text-xs"
                        value={step.transform.save_to}
                        onChange={(e) =>
                          updateStep(index, {
                            ...step,
                            transform: { ...step.transform!, save_to: e.target.value },
                          })
                        }
                      />
                    </Field>
                    <Field>
                      <FieldLabel htmlFor={`${phase}-tr-scope-${index}`}>
                        {t('relay.var_scope')}
                      </FieldLabel>
                      <NativeSelect
                        id={`${phase}-tr-scope-${index}`}
                        size="sm"
                        className="w-full"
                        disabled={readOnly}
                        value={step.transform.scope || 'vars'}
                        onChange={(e) =>
                          updateStep(index, {
                            ...step,
                            transform: {
                              ...step.transform!,
                              scope: e.target.value as RelayVarScope,
                            },
                          })
                        }
                      >
                        <NativeSelectOption value="vars">
                          {t('relay.scope_vars')}
                        </NativeSelectOption>
                        <NativeSelectOption value="session">
                          {t('relay.scope_session')}
                        </NativeSelectOption>
                      </NativeSelect>
                    </Field>
                  </div>

                  <div className="flex flex-col gap-2">
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-2xs font-medium text-muted-foreground">
                        {t('relay.transform_ops')}
                      </span>
                      {!readOnly && (
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          onClick={() =>
                            updateStep(index, {
                              ...step,
                              transform: {
                                ...step.transform!,
                                ops: [...step.transform!.ops, { op: 'trim' }],
                              },
                            })
                          }
                        >
                          <HugeiconsIcon
                            icon={PlusSignIcon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          {t('relay.add_transform_op')}
                        </Button>
                      )}
                    </div>
                    {step.transform.ops.map((opSpec, opIndex) => {
                      const updateOp = (patch: Partial<RelayTransformOpSpec>) =>
                        updateStep(index, {
                          ...step,
                          transform: {
                            ...step.transform!,
                            ops: step.transform!.ops.map((item, i) =>
                              i === opIndex ? { ...item, ...patch } : item
                            ),
                          },
                        });
                      return (
                        <div
                          key={opIndex}
                          className="flex flex-wrap items-end gap-2 rounded-md border border-border/60 bg-background/60 p-2"
                        >
                          <Field className="min-w-40 flex-1">
                            <FieldLabel htmlFor={`${phase}-tr-op-${index}-${opIndex}`}>
                              {t('relay.transform_op')}
                            </FieldLabel>
                            <NativeSelect
                              id={`${phase}-tr-op-${index}-${opIndex}`}
                              size="sm"
                              className="w-full"
                              disabled={readOnly}
                              value={opSpec.op}
                              onChange={(e) =>
                                updateOp({ op: e.target.value as RelayTransformOpName })
                              }
                            >
                              {RELAY_TRANSFORM_OPS.map((opName) => (
                                <NativeSelectOption key={opName} value={opName}>
                                  {opName}
                                </NativeSelectOption>
                              ))}
                            </NativeSelect>
                          </Field>

                          {(opSpec.op === 'hmac_sha256_hex' ||
                            opSpec.op === 'hmac_sha256_base64') && (
                            <Field className="min-w-40 flex-1">
                              <FieldLabel htmlFor={`${phase}-tr-key-${index}-${opIndex}`}>
                                {t('relay.transform_key')}
                              </FieldLabel>
                              <Input
                                id={`${phase}-tr-key-${index}-${opIndex}`}
                                size="sm"
                                disabled={readOnly}
                                className="font-mono text-xs"
                                value={opSpec.key || ''}
                                onChange={(e) => updateOp({ key: e.target.value || undefined })}
                              />
                            </Field>
                          )}

                          {opSpec.op === 'replace' && (
                            <>
                              <Field className="min-w-32 flex-1">
                                <FieldLabel htmlFor={`${phase}-tr-old-${index}-${opIndex}`}>
                                  {t('relay.transform_old')}
                                </FieldLabel>
                                <Input
                                  id={`${phase}-tr-old-${index}-${opIndex}`}
                                  size="sm"
                                  disabled={readOnly}
                                  className="font-mono text-xs"
                                  value={opSpec.old || ''}
                                  onChange={(e) => updateOp({ old: e.target.value })}
                                />
                              </Field>
                              <Field className="min-w-32 flex-1">
                                <FieldLabel htmlFor={`${phase}-tr-new-${index}-${opIndex}`}>
                                  {t('relay.transform_new')}
                                </FieldLabel>
                                <Input
                                  id={`${phase}-tr-new-${index}-${opIndex}`}
                                  size="sm"
                                  disabled={readOnly}
                                  className="font-mono text-xs"
                                  value={opSpec.new || ''}
                                  onChange={(e) => updateOp({ new: e.target.value })}
                                />
                              </Field>
                            </>
                          )}

                          {opSpec.op === 'regex_replace' && (
                            <>
                              <Field className="min-w-32 flex-1">
                                <FieldLabel htmlFor={`${phase}-tr-pat-${index}-${opIndex}`}>
                                  {t('relay.extract_pattern')}
                                </FieldLabel>
                                <Input
                                  id={`${phase}-tr-pat-${index}-${opIndex}`}
                                  size="sm"
                                  disabled={readOnly}
                                  className="font-mono text-xs"
                                  value={opSpec.pattern || ''}
                                  onChange={(e) => updateOp({ pattern: e.target.value })}
                                />
                              </Field>
                              <Field className="min-w-32 flex-1">
                                <FieldLabel htmlFor={`${phase}-tr-rnew-${index}-${opIndex}`}>
                                  {t('relay.transform_new')}
                                </FieldLabel>
                                <Input
                                  id={`${phase}-tr-rnew-${index}-${opIndex}`}
                                  size="sm"
                                  disabled={readOnly}
                                  className="font-mono text-xs"
                                  value={opSpec.new || ''}
                                  onChange={(e) => updateOp({ new: e.target.value })}
                                />
                              </Field>
                            </>
                          )}

                          {opSpec.op === 'slice' && (
                            <>
                              <Field className="w-24">
                                <FieldLabel htmlFor={`${phase}-tr-start-${index}-${opIndex}`}>
                                  {t('relay.transform_start')}
                                </FieldLabel>
                                <Input
                                  id={`${phase}-tr-start-${index}-${opIndex}`}
                                  size="sm"
                                  type="number"
                                  disabled={readOnly}
                                  className="font-mono text-xs"
                                  value={opSpec.start ?? 0}
                                  onChange={(e) =>
                                    updateOp({ start: Number.parseInt(e.target.value, 10) || 0 })
                                  }
                                />
                              </Field>
                              <Field className="w-24">
                                <FieldLabel htmlFor={`${phase}-tr-end-${index}-${opIndex}`}>
                                  {t('relay.transform_end')}
                                </FieldLabel>
                                <Input
                                  id={`${phase}-tr-end-${index}-${opIndex}`}
                                  size="sm"
                                  type="number"
                                  disabled={readOnly}
                                  className="font-mono text-xs"
                                  value={opSpec.has_end ? (opSpec.end ?? '') : ''}
                                  onChange={(e) => {
                                    const rawVal = e.target.value.trim();
                                    if (!rawVal) {
                                      updateOp({ end: undefined, has_end: false });
                                    } else {
                                      const parsed = Number.parseInt(rawVal, 10);
                                      updateOp({
                                        end: Number.isFinite(parsed) ? parsed : 0,
                                        has_end: true,
                                      });
                                    }
                                  }}
                                />
                              </Field>
                            </>
                          )}

                          {!readOnly && (
                            <Button
                              type="button"
                              size="icon-sm"
                              variant="ghost"
                              aria-label={t('common.delete')}
                              onClick={() =>
                                updateStep(index, {
                                  ...step,
                                  transform: {
                                    ...step.transform!,
                                    ops: step.transform!.ops.filter((_, i) => i !== opIndex),
                                  },
                                })
                              }
                            >
                              <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                            </Button>
                          )}
                        </div>
                      );
                    })}
                  </div>
                </div>
              )}

              {step.type === 'set_var' && step.set_var && (
                <div className="flex flex-col gap-2">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-2xs font-medium text-muted-foreground">
                      {t('relay.set_var_assignments')}
                    </span>
                    {!readOnly && (
                      <Button
                        type="button"
                        size="xs"
                        variant="ghost"
                        onClick={() =>
                          updateStep(index, {
                            ...step,
                            set_var: {
                              assignments: [
                                ...step.set_var!.assignments,
                                { scope: 'vars', name: '', value: '' },
                              ],
                            },
                          })
                        }
                      >
                        <HugeiconsIcon
                          icon={PlusSignIcon}
                          strokeWidth={2}
                          data-icon="inline-start"
                        />
                        {t('relay.add_entry')}
                      </Button>
                    )}
                  </div>
                  {step.set_var.assignments.map((assign, aIndex) => (
                    <div key={aIndex} className="flex flex-wrap items-center gap-2">
                      <NativeSelect
                        size="sm"
                        disabled={readOnly}
                        className="w-28"
                        aria-label={t('relay.var_scope')}
                        value={assign.scope || 'vars'}
                        onChange={(e) =>
                          updateStep(index, {
                            ...step,
                            set_var: {
                              assignments: step.set_var!.assignments.map((item, i) =>
                                i === aIndex
                                  ? { ...item, scope: e.target.value as RelayVarScope }
                                  : item
                              ),
                            },
                          })
                        }
                      >
                        <NativeSelectOption value="vars">
                          {t('relay.scope_vars')}
                        </NativeSelectOption>
                        <NativeSelectOption value="session">
                          {t('relay.scope_session')}
                        </NativeSelectOption>
                      </NativeSelect>
                      <Input
                        size="sm"
                        disabled={readOnly}
                        className="min-w-32 flex-1 font-mono text-xs"
                        placeholder={t('relay.var_name_placeholder')}
                        aria-label={t('relay.var_name_placeholder')}
                        value={assign.name}
                        onChange={(e) =>
                          updateStep(index, {
                            ...step,
                            set_var: {
                              assignments: step.set_var!.assignments.map((item, i) =>
                                i === aIndex ? { ...item, name: e.target.value } : item
                              ),
                            },
                          })
                        }
                      />
                      <Input
                        size="sm"
                        disabled={readOnly}
                        className="min-w-40 flex-1 font-mono text-xs"
                        placeholder={t('relay.var_value_placeholder')}
                        aria-label={t('relay.var_value_placeholder')}
                        value={assign.value}
                        onChange={(e) =>
                          updateStep(index, {
                            ...step,
                            set_var: {
                              assignments: step.set_var!.assignments.map((item, i) =>
                                i === aIndex ? { ...item, value: e.target.value } : item
                              ),
                            },
                          })
                        }
                      />
                      {!readOnly && (
                        <Button
                          type="button"
                          size="icon-sm"
                          variant="ghost"
                          aria-label={t('common.delete')}
                          onClick={() =>
                            updateStep(index, {
                              ...step,
                              set_var: {
                                assignments: step.set_var!.assignments.filter(
                                  (_, i) => i !== aIndex
                                ),
                              },
                            })
                          }
                        >
                          <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                        </Button>
                      )}
                    </div>
                  ))}
                </div>
              )}

              {step.type === 'set_request' && step.set_request && (
                <div className="flex flex-col gap-3">
                  <RelayKeyValueEditor
                    label={t('relay.mutation_headers')}
                    record={step.set_request.headers}
                    readOnly={readOnly}
                    keyPlaceholder={t('modal.header_name_placeholder')}
                    valuePlaceholder={t('modal.header_value_placeholder')}
                    onChange={(next) =>
                      updateStep(index, {
                        ...step,
                        set_request: { ...step.set_request!, headers: next },
                      })
                    }
                  />
                  <RelayKeyValueEditor
                    label={t('relay.mutation_query')}
                    record={step.set_request.query}
                    readOnly={readOnly}
                    keyPlaceholder={t('modal.query_name_placeholder')}
                    valuePlaceholder={t('modal.query_value_placeholder')}
                    onChange={(next) =>
                      updateStep(index, {
                        ...step,
                        set_request: { ...step.set_request!, query: next },
                      })
                    }
                  />
                  <RelayKeyValueEditor
                    label={t('relay.mutation_cookies')}
                    record={step.set_request.cookies}
                    readOnly={readOnly}
                    keyPlaceholder={t('relay.cookie_name_placeholder')}
                    valuePlaceholder={t('relay.var_value_placeholder')}
                    onChange={(next) =>
                      updateStep(index, {
                        ...step,
                        set_request: { ...step.set_request!, cookies: next },
                      })
                    }
                  />
                  <RelayKeyValueEditor
                    label={t('relay.mutation_form_fields')}
                    record={step.set_request.form_fields}
                    readOnly={readOnly}
                    keyPlaceholder={t('relay.field_name_placeholder')}
                    valuePlaceholder={t('relay.var_value_placeholder')}
                    onChange={(next) =>
                      updateStep(index, {
                        ...step,
                        set_request: { ...step.set_request!, form_fields: next },
                      })
                    }
                  />
                  <RelayKeyValueEditor
                    label={t('relay.mutation_placeholders')}
                    record={step.set_request.placeholders}
                    readOnly={readOnly}
                    keyPlaceholder={t('relay.placeholder_name_placeholder')}
                    valuePlaceholder={t('relay.var_value_placeholder')}
                    onChange={(next) =>
                      updateStep(index, {
                        ...step,
                        set_request: { ...step.set_request!, placeholders: next },
                      })
                    }
                  />
                </div>
              )}
            </div>
          ))}
        </div>
      )}
    </section>
  );
};
