import React from 'react';

import type { SiteConfigController } from '@/components/site-config/useSiteConfigController';
import { Field, FieldError, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { RadioGroup, RadioOption } from '@/components/ui/radio-group';
import { useI18n, type I18nKey } from '@/lib/i18n';
import { getRuntimeMeta, RUNTIME_ORDER } from '@/lib/runtimeMeta';
import type { RuntimeType } from '@/types';

const RUNTIME_DESC_KEYS: Record<RuntimeType, I18nKey> = {
  java: 'wizard.runtime_java_desc',
  dotnet: 'wizard.runtime_dotnet_desc',
  nodejs: 'wizard.runtime_nodejs_desc',
  php: 'wizard.runtime_php_desc',
  asp: 'wizard.runtime_asp_desc',
};

interface Props {
  controller: SiteConfigController;
  showNameError: boolean;
  onNameChange?: () => void;
  nameInputRef?: React.RefObject<HTMLInputElement | null>;
}

export const StepRuntimeBasics: React.FC<Props> = ({
  controller: c,
  showNameError,
  onNameChange,
  nameInputRef,
}) => {
  const { t } = useI18n();
  const runtimeMeta = getRuntimeMeta(c.runtime, t);
  const nameInvalid = showNameError && !c.name.trim();

  return (
    <div className="flex flex-col gap-6" data-testid="wizard-panel-runtime">
      <div className="flex flex-col gap-3">
        <h3
          id="wizard-runtime-heading"
          className="font-heading text-sm font-semibold text-foreground"
        >
          {t('wizard.runtime_heading')}
        </h3>

        <RadioGroup
          aria-labelledby="wizard-runtime-heading"
          value={c.runtime}
          onValueChange={(next) => c.selectRuntimeForCreate(next)}
          className="grid-cols-1 gap-3 sm:grid-cols-2"
        >
          {RUNTIME_ORDER.map((rt) => {
            const meta = getRuntimeMeta(rt, t);
            return (
              <RadioOption
                key={rt}
                variant="card"
                value={rt}
                testId={`wizard-runtime-card-${rt}`}
                label={meta.optionLabel}
                description={t(RUNTIME_DESC_KEYS[rt])}
                badge={
                  <span className="shrink-0 whitespace-nowrap rounded-sm bg-muted px-2 py-1 font-mono text-[10px] leading-none text-muted-foreground">
                    {meta.scriptFilename}
                  </span>
                }
              />
            );
          })}
        </RadioGroup>
      </div>

      <FieldGroup className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Field>
          <FieldLabel htmlFor="create-site-name-input">
            {t('modal.site_name')}
            <span className="text-destructive" aria-hidden="true">
              *
            </span>
          </FieldLabel>
          <Input
            ref={nameInputRef}
            id="create-site-name-input"
            size="sm"
            data-testid="create-site-name"
            autoFocus
            aria-invalid={nameInvalid || undefined}
            value={c.name}
            onChange={(e) => {
              c.setName(e.target.value);
              onNameChange?.();
            }}
            placeholder={runtimeMeta.namePlaceholder}
            required
          />
          {nameInvalid && (
            <FieldError data-testid="create-site-name-error">{t('modal.name_required')}</FieldError>
          )}
        </Field>

        <Field>
          <FieldLabel htmlFor="create-site-group-select">{t('modal.group')}</FieldLabel>
          <NativeSelect
            id="create-site-group-select"
            size="sm"
            className="w-full"
            data-testid="create-site-group"
            value={c.groupId}
            onChange={(e) => c.setGroupId(e.target.value)}
          >
            {c.groupOptions.map((opt) => (
              <NativeSelectOption key={opt.id} value={opt.id}>
                {opt.pathLabel}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </Field>
      </FieldGroup>
    </div>
  );
};
