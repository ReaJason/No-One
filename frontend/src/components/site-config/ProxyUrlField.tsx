import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Settings01Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { TooltipLabel } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';
import { findMatchingProxyPreset, formatProxyPresetEndpointBadge } from '@/lib/proxyPresets';
import { useSyncedProxyPresets } from '@/lib/windowSync';

interface ProxyUrlFieldProps {
  inputId: string;
  value: string;
  onChange: (next: string) => void;
  onManagePresets?: () => void;
}

export const ProxyUrlField: React.FC<ProxyUrlFieldProps> = ({
  inputId,
  value,
  onChange,
  onManagePresets,
}) => {
  const { t } = useI18n();
  const { presets, loadState } = useSyncedProxyPresets();
  const matchedPreset = findMatchingProxyPreset(value, presets);
  const loadErrorMessage =
    loadState.error === 'partial_invalid'
      ? t('settings.proxy_presets_load_corrupt_partial', { count: loadState.invalidCount })
      : loadState.error === 'invalid_json' || loadState.error === 'invalid_root'
        ? t('settings.proxy_presets_load_corrupt_all')
        : loadState.error === 'storage_unavailable'
          ? t('settings.proxy_presets_load_failed_storage')
          : null;

  return (
    <Field>
      <div className="flex items-center justify-between gap-2">
        <FieldLabel htmlFor={inputId}>{t('modal.proxy')}</FieldLabel>
        {value.trim() && (
          <button
            type="button"
            className="cursor-pointer text-caption text-muted-foreground transition-colors hover:text-foreground"
            data-testid="clear-site-proxy-btn"
            onClick={() => onChange('')}
          >
            {t('common.clear')}
          </button>
        )}
      </div>

      <Input
        id={inputId}
        size="sm"
        type="text"
        className="font-mono"
        data-testid="create-site-proxy"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={t('modal.proxy_placeholder')}
      />

      {(presets.length > 0 || onManagePresets) && (
        <div
          className="flex flex-wrap items-center gap-2 pt-1"
          role="group"
          aria-label={t('modal.proxy_presets_aria')}
          data-testid="proxy-presets"
        >
          <span className="text-caption text-muted-foreground">{t('modal.presets')}</span>
          {presets.map((preset) => {
            const active = matchedPreset?.id === preset.id;
            const endpointBadge = formatProxyPresetEndpointBadge(preset.url);
            return (
              <TooltipLabel key={preset.id} content={preset.url}>
                <button
                  type="button"
                  aria-pressed={active}
                  data-testid={`proxy-preset-${preset.id}`}
                  onClick={() => onChange(preset.url)}
                  className={cn(
                    'inline-flex cursor-pointer items-center gap-1 rounded-md border px-2 py-1 text-caption leading-none transition-colors',
                    active
                      ? 'border-primary/40 bg-primary/10 text-primary'
                      : 'border-border bg-muted/40 text-muted-foreground hover:border-primary/40 hover:text-foreground'
                  )}
                >
                  <span>{preset.name}</span>
                  <span className="font-mono text-2xs opacity-75">{endpointBadge}</span>
                </button>
              </TooltipLabel>
            );
          })}
          {onManagePresets && (
            <button
              type="button"
              data-testid="manage-proxy-presets-btn"
              onClick={onManagePresets}
              className="inline-flex cursor-pointer items-center gap-1 rounded-md px-2 py-1 text-caption leading-none text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
            >
              <HugeiconsIcon icon={Settings01Icon} strokeWidth={2} className="size-3" />
              <span>{t('modal.manage_proxy_presets')}</span>
            </button>
          )}
        </div>
      )}
      {loadErrorMessage && (
        <p
          role="alert"
          className="text-caption leading-snug text-status-warn"
          data-testid="proxy-presets-field-error"
        >
          {loadErrorMessage}
        </p>
      )}
    </Field>
  );
};
