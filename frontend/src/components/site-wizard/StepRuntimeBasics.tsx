import React from 'react';
import { cn } from 'cn';

import type { SiteConfigController } from '@/components/site-config/useSiteConfigController';
import { Field, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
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
    <div className="flex flex-col gap-5" data-testid="wizard-panel-runtime">
      <h3 className="font-heading text-sm font-semibold text-foreground">
        {t('wizard.runtime_heading')}
      </h3>

      <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
        {RUNTIME_ORDER.map((rt) => {
          const meta = getRuntimeMeta(rt, t);
          const selected = c.runtime === rt;
          return (
            <button
              key={rt}
              type="button"
              data-testid={`wizard-runtime-card-${rt}`}
              aria-pressed={selected}
              onClick={() => c.selectRuntimeForCreate(rt)}
              className={cn(
                'flex cursor-pointer flex-col gap-1.5 rounded-md border p-3 text-left transition-colors',
                selected
                  ? 'border-primary bg-primary/5 ring-1 ring-primary/30'
                  : 'border-border bg-card hover:border-foreground/25 hover:bg-muted/30'
              )}
            >
              <div className="flex items-center justify-between gap-2">
                <span className="truncate font-heading text-xs font-semibold text-foreground">
                  {meta.optionLabel}
                </span>
                <span className="shrink-0 whitespace-nowrap rounded-sm bg-muted px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground">
                  {meta.scriptFilename}
                </span>
              </div>
              <p className="text-[11px] leading-relaxed text-muted-foreground">
                {t(RUNTIME_DESC_KEYS[rt])}
              </p>
            </button>
          );
        })}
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
            <p className="text-[11px] text-destructive" data-testid="create-site-name-error">
              {t('modal.name_required')}
            </p>
          )}
        </Field>

        <Field>
          <FieldLabel htmlFor="create-site-group-select">{t('modal.group')}</FieldLabel>
          <NativeSelect
            id="create-site-group-select"
            className="w-full"
            data-testid="create-site-group"
            value={c.groupId}
            onChange={(e) => c.setGroupId(e.target.value)}
          >
            {c.groupOptions.map((opt) => (
              <NativeSelectOption key={opt.id} value={opt.id}>
                {opt.label}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </Field>
      </FieldGroup>
    </div>
  );
};
