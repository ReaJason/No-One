import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { AlertCircleIcon, PlayIcon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import type { PluginFormSubmitPayload } from '@/components/plugins/pluginForm';
import {
  collectPluginArgValues,
  getVisiblePluginArgFields,
  initialPluginArgValues,
  validatePluginArgValues,
  type PluginArgValidationIssue,
  type PluginArgValues,
} from '@/components/plugins/pluginArgsSchema';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Spinner } from '@/components/ui/spinner';
import { Textarea } from '@/components/ui/textarea';
import { useI18n, type I18nKey } from '@/lib/i18n';
import type { PluginArgDefinition } from '@/types';

interface SecondarySchemaAction {
  label: string;
  actionValue: string;
  onClick: (payload: PluginFormSubmitPayload) => void;
  disabled?: boolean;
  testId?: string;
}

interface Props {
  pluginId: string;
  schema: PluginArgDefinition[];
  disabled: boolean;
  executing: boolean;
  onExecute: (payload: PluginFormSubmitPayload) => void;
  lockedAction?: string;
  hideActionField?: boolean;
  submitLabel?: string;
  submitTestId?: string;
  submitVariant?: 'default' | 'outline' | 'destructive';
  secondaryAction?: SecondarySchemaAction;
  extraActions?: React.ReactNode;
}

function isFullSpanField(field: PluginArgDefinition): boolean {
  return (
    field.type === 'textarea' ||
    field.key === 'url' ||
    field.key === 'dest_path' ||
    field.key === 'output_path' ||
    field.key === 'paths' ||
    field.key === 'expected_sha256' ||
    field.key === 'key'
  );
}

function computeFullSpanFlags(fields: PluginArgDefinition[]): boolean[] {
  const flags = fields.map((field) => isFullSpanField(field));
  let col = 0;
  for (let i = 0; i < fields.length; i += 1) {
    if (flags[i]) {
      col = 0;
      continue;
    }
    const nextIsFull = i + 1 >= fields.length || flags[i + 1];
    if (col === 0 && nextIsFull) {
      flags[i] = true;
      col = 0;
    } else {
      col = col === 0 ? 1 : 0;
    }
  }
  return flags;
}

export const PluginSchemaForm: React.FC<Props> = ({
  pluginId,
  schema,
  disabled,
  executing,
  onExecute,
  lockedAction,
  hideActionField = false,
  submitLabel,
  submitTestId,
  submitVariant = 'default',
  secondaryAction,
  extraActions,
}) => {
  const { t } = useI18n();
  const [values, setValues] = useState<PluginArgValues>(() => initialPluginArgValues(schema));
  const [issues, setIssues] = useState<PluginArgValidationIssue[]>([]);

  function valuesForAction(actionValue?: string): PluginArgValues {
    const resolvedAction = actionValue ?? lockedAction;
    return resolvedAction ? { ...values, action: resolvedAction } : values;
  }

  const displayValues = valuesForAction(lockedAction);
  const visibleFields = getVisiblePluginArgFields(schema, displayValues).filter(
    (field) => !(hideActionField && field.key === 'action')
  );
  const useTwoColumnGrid = visibleFields.length >= 3;
  const fullSpanFlags = useTwoColumnGrid ? computeFullSpanFlags(visibleFields) : [];

  function translate(text?: string): string {
    if (!text) return '';
    if (text.startsWith('plugins.')) return t(text as I18nKey);
    if (text === '64 hexadecimal characters') {
      return t('plugins.schema.http_download_expected_sha256_placeholder');
    }
    return text;
  }

  function fieldLabel(field: PluginArgDefinition): string {
    return translate(field.label) || field.key;
  }

  function fieldId(field: PluginArgDefinition): string {
    return `plugin-schema-${pluginId.replace(/[^A-Za-z0-9_-]/g, '_')}-${field.key}`;
  }

  function setField(key: string, value: string) {
    setValues((prev) => ({ ...prev, [key]: value }));
    setIssues((prev) => prev.filter((issue) => issue.key !== key));
  }

  function issueMessage(issue: PluginArgValidationIssue): string {
    const field = schema.find((item) => item.key === issue.key);
    const label = field ? fieldLabel(field) : issue.key;
    switch (issue.code) {
      case 'required':
        return t('plugins.schema.issue_required', { field: label });
      case 'number':
        return t('plugins.schema.issue_number', { field: label });
      case 'integer':
        return t('plugins.schema.issue_integer', { field: label });
      case 'minimum':
        return t('plugins.schema.issue_minimum', { field: label, limit: issue.limit ?? '' });
      case 'maximum':
        return t('plugins.schema.issue_maximum', { field: label, limit: issue.limit ?? '' });
      case 'invalid_option':
        return t('plugins.schema.issue_option', { field: label });
      case 'invalid_boolean':
        return t('plugins.schema.issue_boolean', { field: label });
      default:
        return t('plugins.schema.issue_number', { field: label });
    }
  }

  function validateAndCollect(actionValue?: string): PluginFormSubmitPayload | null {
    const effectiveValues = valuesForAction(actionValue);
    const nextIssues = validatePluginArgValues(schema, effectiveValues);
    setIssues(nextIssues);
    if (nextIssues.length > 0) return null;
    return { args: collectPluginArgValues(schema, effectiveValues) };
  }

  function handleSubmit(event: React.FormEvent) {
    event.preventDefault();
    const payload = validateAndCollect();
    if (payload) onExecute(payload);
  }

  function handleSecondaryAction() {
    if (!secondaryAction) return;
    const payload = validateAndCollect(secondaryAction.actionValue);
    if (payload) secondaryAction.onClick(payload);
  }

  function renderFieldControl(field: PluginArgDefinition) {
    const id = fieldId(field);
    const testId = `plugin-schema-input-${field.key}`;
    const value = values[field.key] ?? '';

    if (field.type === 'textarea') {
      return (
        <Textarea
          id={id}
          data-testid={testId}
          rows={field.key === 'paths' ? 3 : 2}
          className="font-mono text-xs"
          value={value}
          placeholder={translate(field.placeholder)}
          onChange={(event) => setField(field.key, event.target.value)}
          disabled={disabled || executing}
          aria-invalid={issues.some((issue) => issue.key === field.key)}
        />
      );
    }
    if (field.type === 'select') {
      return (
        <NativeSelect
          id={id}
          data-testid={testId}
          size="sm"
          value={value}
          onChange={(event) => setField(field.key, event.target.value)}
          disabled={disabled || executing}
          aria-invalid={issues.some((issue) => issue.key === field.key)}
        >
          {(field.options ?? []).map((option) => (
            <NativeSelectOption key={option.value} value={option.value}>
              {translate(option.label) || option.value}
            </NativeSelectOption>
          ))}
        </NativeSelect>
      );
    }
    if (field.type === 'number') {
      return (
        <Input
          id={id}
          data-testid={testId}
          size="sm"
          type="number"
          className="font-mono"
          value={value}
          min={field.minimum}
          max={field.maximum}
          step={field.step ?? (field.integer ? 1 : 'any')}
          placeholder={translate(field.placeholder)}
          onChange={(event) => setField(field.key, event.target.value)}
          disabled={disabled || executing}
          aria-invalid={issues.some((issue) => issue.key === field.key)}
        />
      );
    }
    if (field.type === 'boolean') {
      const checked = value === '1' || value.toLowerCase() === 'true';
      return (
        <div className="flex items-center gap-2">
          <Checkbox
            id={id}
            data-testid={testId}
            checked={checked}
            onCheckedChange={(next) => setField(field.key, next ? '1' : '0')}
            disabled={disabled || executing}
          />
          <FieldLabel htmlFor={id} className="font-normal">
            {fieldLabel(field)}
          </FieldLabel>
        </div>
      );
    }
    return (
      <Input
        id={id}
        data-testid={testId}
        size="sm"
        className="font-mono text-xs"
        value={value}
        placeholder={translate(field.placeholder)}
        onChange={(event) => setField(field.key, event.target.value)}
        disabled={disabled || executing}
        aria-invalid={issues.some((issue) => issue.key === field.key)}
      />
    );
  }

  return (
    <form
      onSubmit={handleSubmit}
      noValidate
      className="flex flex-col gap-4"
      data-testid={`plugin-form-${pluginId}`}
    >
      {issues.length > 0 && (
        <Alert variant="destructive" data-testid="plugin-schema-errors">
          <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
          <AlertDescription>
            <ul className="flex list-disc flex-col gap-1 ps-4 text-xs">
              {issues.map((issue) => (
                <li key={`${issue.key}-${issue.code}`}>{issueMessage(issue)}</li>
              ))}
            </ul>
          </AlertDescription>
        </Alert>
      )}
      <FieldGroup
        className={cn(useTwoColumnGrid && 'grid grid-cols-1 items-start gap-3 md:grid-cols-2')}
      >
        {visibleFields.map((field, index) => {
          const invalid = issues.some((issue) => issue.key === field.key);
          const id = fieldId(field);
          return (
            <Field
              key={field.key}
              data-testid={`plugin-schema-field-${field.key}`}
              className={cn(useTwoColumnGrid && fullSpanFlags[index] && 'md:col-span-2')}
            >
              {field.type !== 'boolean' && (
                <FieldLabel htmlFor={id}>
                  {fieldLabel(field)}
                  {field.required && <span className="text-destructive"> *</span>}
                </FieldLabel>
              )}
              {renderFieldControl(field)}
              {field.description && (
                <FieldDescription className={invalid ? 'text-destructive' : undefined}>
                  {translate(field.description)}
                </FieldDescription>
              )}
            </Field>
          );
        })}
      </FieldGroup>
      <div className="flex flex-wrap items-center justify-end gap-2">
        {extraActions}
        {secondaryAction && (
          <Button
            type="button"
            size="sm"
            variant="outline"
            disabled={disabled || executing || secondaryAction.disabled}
            data-testid={secondaryAction.testId ?? 'plugin-secondary-execute-btn'}
            onClick={handleSecondaryAction}
          >
            {secondaryAction.label}
          </Button>
        )}
        <Button
          type="submit"
          size="sm"
          variant={submitVariant}
          disabled={disabled || executing}
          data-testid={submitTestId ?? 'plugin-execute-btn'}
        >
          {executing ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
          )}
          {submitLabel ?? t('plugins.execute')}
        </Button>
      </div>
    </form>
  );
};
