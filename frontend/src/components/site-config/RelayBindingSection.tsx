import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { ArrowDataTransferHorizontalIcon } from '@hugeicons/core-free-icons';

import { Badge } from '@/components/ui/badge';
import { Field, FieldDescription, FieldError, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { useI18n } from '@/lib/i18n';
import type { RelayPipelineSpec } from '@/types';

interface Props {
  idPrefix: string;
  pipelines: RelayPipelineSpec[];
  selectedPipelineId: string;
  relayVars: Record<string, string>;
  onSelectPipeline: (pipelineId: string) => void;
  onChangeRelayVar: (key: string, value: string) => void;
}

export const RelayBindingSection: React.FC<Props> = ({
  idPrefix,
  pipelines,
  selectedPipelineId,
  relayVars,
  onSelectPipeline,
  onChangeRelayVar,
}) => {
  const { t } = useI18n();
  const selectedPipeline = pipelines.find((p) => p.id === selectedPipelineId) || null;
  const inputs = selectedPipeline?.inputs || [];

  return (
    <div
      className="flex flex-col gap-3 border-t border-border/60 pt-3"
      data-testid="site-relay-binding-section"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <HugeiconsIcon
            icon={ArrowDataTransferHorizontalIcon}
            strokeWidth={2}
            className="size-4 shrink-0 text-primary"
          />
          <span className="text-xs font-medium text-foreground">
            {t('relay.site_binding_title')}
          </span>
        </div>
        {selectedPipeline && (
          <Badge variant={selectedPipeline.concurrency === 'serial' ? 'warning' : 'outline'}>
            {selectedPipeline.concurrency === 'serial'
              ? t('relay.concurrency_serial')
              : t('relay.concurrency_independent')}
          </Badge>
        )}
      </div>

      <Field>
        <FieldLabel htmlFor={`${idPrefix}-relay-pipeline-select`}>
          {t('relay.site_pipeline_label')}
        </FieldLabel>
        <NativeSelect
          id={`${idPrefix}-relay-pipeline-select`}
          size="sm"
          className="w-full"
          data-testid="site-relay-pipeline-select"
          value={selectedPipelineId}
          onChange={(e) => onSelectPipeline(e.target.value)}
        >
          <NativeSelectOption value="">{t('relay.site_pipeline_none')}</NativeSelectOption>
          {pipelines.map((pipeline) => (
            <NativeSelectOption key={pipeline.id} value={pipeline.id}>
              {pipeline.name}
            </NativeSelectOption>
          ))}
        </NativeSelect>
        {selectedPipeline?.description ? (
          <FieldDescription data-testid="site-relay-pipeline-desc">
            {selectedPipeline.description}
          </FieldDescription>
        ) : (
          <FieldDescription>{t('relay.site_binding_hint')}</FieldDescription>
        )}
      </Field>

      {selectedPipeline && inputs.length > 0 && (
        <div
          className="flex flex-col gap-3 rounded-lg border border-border/70 bg-muted/20 p-4"
          data-testid="site-relay-vars-fields"
        >
          <span className="text-2xs font-semibold text-foreground">
            {t('relay.site_vars_title')}
          </span>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            {inputs.map((field) => {
              const currentValue = relayVars[field.key] ?? field.default_value ?? '';
              const missingRequired = Boolean(field.required && !currentValue.trim());
              return (
                <Field key={field.key}>
                  <FieldLabel htmlFor={`${idPrefix}-relay-var-${field.key}`}>
                    {field.label || field.key}
                    {field.required ? ' *' : ''}
                  </FieldLabel>
                  <Input
                    id={`${idPrefix}-relay-var-${field.key}`}
                    size="sm"
                    className="font-mono text-xs"
                    data-testid={`site-relay-var-${field.key}`}
                    aria-invalid={missingRequired || undefined}
                    placeholder={field.placeholder || field.default_value || ''}
                    value={currentValue}
                    onChange={(e) => onChangeRelayVar(field.key, e.target.value)}
                  />
                  {field.description && <FieldDescription>{field.description}</FieldDescription>}
                  {missingRequired && (
                    <FieldError>
                      {t('relay.input_required_error', {
                        label: field.label || field.key,
                      })}
                    </FieldError>
                  )}
                </Field>
              );
            })}
          </div>
        </div>
      )}
    </div>
  );
};
