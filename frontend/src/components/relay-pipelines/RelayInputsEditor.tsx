import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Delete02Icon, PlusSignIcon } from '@hugeicons/core-free-icons';

import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { useI18n } from '@/lib/i18n';
import type { RelayInputFieldSpec } from '@/types';

interface Props {
  inputs: RelayInputFieldSpec[];
  readOnly?: boolean;
  onChange: (next: RelayInputFieldSpec[]) => void;
}

export const RelayInputsEditor: React.FC<Props> = ({ inputs, readOnly = false, onChange }) => {
  const { t } = useI18n();

  function addInput() {
    const used = new Set(inputs.map((item) => item.key));
    let idx = inputs.length + 1;
    let key = `var_${idx}`;
    while (used.has(key)) {
      idx++;
      key = `var_${idx}`;
    }
    onChange([
      ...inputs,
      {
        key,
        label: key,
        default_value: '',
        placeholder: '',
        description: '',
        required: false,
      },
    ]);
  }

  function updateInput(index: number, patch: Partial<RelayInputFieldSpec>) {
    onChange(inputs.map((item, i) => (i === index ? { ...item, ...patch } : item)));
  }

  function removeInput(index: number) {
    onChange(inputs.filter((_, i) => i !== index));
  }

  return (
    <section
      className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
      data-testid="relay-inputs-section"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <h4 className="text-xs font-semibold text-foreground">{t('relay.inputs_title')}</h4>
          <Badge variant="secondary" className="font-mono text-2xs tabular-nums">
            {inputs.length}
          </Badge>
        </div>
        {!readOnly && (
          <Button
            type="button"
            size="sm"
            variant="outline"
            data-testid="relay-add-input-btn"
            onClick={addInput}
          >
            <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} data-icon="inline-start" />
            {t('relay.add_input')}
          </Button>
        )}
      </div>

      {inputs.length === 0 ? (
        <p className="text-2xs text-muted-foreground">{t('relay.inputs_empty')}</p>
      ) : (
        <div className="flex flex-col gap-3">
          {inputs.map((field, index) => (
            <div
              key={index}
              className="flex flex-col gap-2 rounded-lg border border-border/70 bg-muted/20 p-3"
              data-testid={`relay-input-row-${index}`}
            >
              <div className="flex items-center justify-between gap-2">
                <span className="font-mono text-2xs text-muted-foreground">
                  {`{{inputs.${field.key || 'key'}}}`}
                </span>
                <div className="flex items-center gap-3">
                  <Field orientation="horizontal">
                    <Checkbox
                      id={`relay-input-required-${index}`}
                      disabled={readOnly}
                      checked={Boolean(field.required)}
                      onCheckedChange={(checked) => updateInput(index, { required: checked })}
                    />
                    <FieldLabel
                      htmlFor={`relay-input-required-${index}`}
                      className="text-2xs font-normal"
                    >
                      {t('relay.input_required')}
                    </FieldLabel>
                  </Field>
                  {!readOnly && (
                    <Button
                      type="button"
                      size="icon-sm"
                      variant="ghost"
                      aria-label={t('common.delete')}
                      data-testid={`relay-remove-input-${index}`}
                      onClick={() => removeInput(index)}
                    >
                      <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                    </Button>
                  )}
                </div>
              </div>

              <div className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-4">
                <Field>
                  <FieldLabel htmlFor={`relay-input-key-${index}`}>
                    {t('relay.input_key')}
                  </FieldLabel>
                  <Input
                    id={`relay-input-key-${index}`}
                    size="sm"
                    disabled={readOnly}
                    className="font-mono text-xs"
                    placeholder={t('relay.input_key_placeholder')}
                    value={field.key}
                    onChange={(e) => updateInput(index, { key: e.target.value })}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor={`relay-input-label-${index}`}>
                    {t('relay.input_label')}
                  </FieldLabel>
                  <Input
                    id={`relay-input-label-${index}`}
                    size="sm"
                    disabled={readOnly}
                    placeholder={t('relay.input_label_placeholder')}
                    value={field.label}
                    onChange={(e) => updateInput(index, { label: e.target.value })}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor={`relay-input-default-${index}`}>
                    {t('relay.input_default')}
                  </FieldLabel>
                  <Input
                    id={`relay-input-default-${index}`}
                    size="sm"
                    disabled={readOnly}
                    className="font-mono text-xs"
                    placeholder={t('relay.input_default_placeholder')}
                    value={field.default_value || ''}
                    onChange={(e) =>
                      updateInput(index, { default_value: e.target.value || undefined })
                    }
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor={`relay-input-placeholder-${index}`}>
                    {t('relay.input_placeholder')}
                  </FieldLabel>
                  <Input
                    id={`relay-input-placeholder-${index}`}
                    size="sm"
                    disabled={readOnly}
                    placeholder={t('relay.input_placeholder_hint')}
                    value={field.placeholder || ''}
                    onChange={(e) =>
                      updateInput(index, { placeholder: e.target.value || undefined })
                    }
                  />
                </Field>
              </div>

              <Field>
                <FieldLabel htmlFor={`relay-input-desc-${index}`}>
                  {t('relay.input_description')}
                </FieldLabel>
                <Input
                  id={`relay-input-desc-${index}`}
                  size="sm"
                  disabled={readOnly}
                  placeholder={t('relay.input_description_placeholder')}
                  value={field.description || ''}
                  onChange={(e) => updateInput(index, { description: e.target.value || undefined })}
                />
              </Field>
            </div>
          ))}
        </div>
      )}
    </section>
  );
};
