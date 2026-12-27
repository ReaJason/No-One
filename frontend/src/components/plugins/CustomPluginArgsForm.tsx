import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Add01Icon, Delete02Icon, PlayIcon } from '@hugeicons/core-free-icons';

import { EmptyState } from '@/components/empty/EmptyState';
import type { PluginFormSubmitPayload } from '@/components/plugins/pluginForm';
import { Button } from '@/components/ui/button';
import { Field, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Spinner } from '@/components/ui/spinner';
import { useI18n } from '@/lib/i18n';

interface Props {
  disabled: boolean;
  executing: boolean;
  onExecute: (payload: PluginFormSubmitPayload) => void;
}

interface ArgRow {
  id: number;
  key: string;
  value: string;
}

export const CustomPluginArgsForm: React.FC<Props> = ({ disabled, executing, onExecute }) => {
  const { t } = useI18n();
  const [rows, setRows] = useState<ArgRow[]>([{ id: 1, key: '', value: '' }]);
  const [timeoutMs, setTimeoutMs] = useState('');

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    const args: Record<string, string> = {};
    for (const row of rows) {
      const k = row.key.trim();
      if (k) args[k] = row.value;
    }
    const parsedTimeout = Number(timeoutMs.trim());
    onExecute({
      args,
      timeoutMS:
        Number.isFinite(parsedTimeout) && parsedTimeout > 0 ? Math.round(parsedTimeout) : undefined,
    });
  }

  return (
    <form onSubmit={handleSubmit} className="flex flex-col gap-4" data-testid="plugin-form-custom">
      <div className="flex flex-col gap-2">
        <div className="flex items-center justify-between text-xs text-muted-foreground">
          <span>{t('plugins.kv_args')}</span>
          <button
            type="button"
            className="inline-flex items-center gap-1 text-primary hover:underline"
            data-testid="plugin-custom-add-arg"
            onClick={() =>
              setRows((prev) => [...prev, { id: Date.now() + prev.length, key: '', value: '' }])
            }
          >
            <HugeiconsIcon icon={Add01Icon} strokeWidth={2} className="size-3" />
            {t('plugins.add_arg')}
          </button>
        </div>

        {rows.length === 0 ? (
          <EmptyState size="row" title={t('empty.plugin_args')} />
        ) : (
          rows.map((row, idx) => (
            <div key={row.id} className="flex items-center gap-2">
              <Input
                size="sm"
                className="w-40 font-mono text-xs"
                data-testid={`plugin-custom-arg-key-${idx}`}
                aria-label={t('plugins.arg_key_placeholder')}
                placeholder={t('plugins.arg_key_placeholder')}
                value={row.key}
                onChange={(e) =>
                  setRows((prev) =>
                    prev.map((item) =>
                      item.id === row.id ? { ...item, key: e.target.value } : item
                    )
                  )
                }
              />
              <Input
                size="sm"
                className="min-w-0 flex-1 font-mono text-xs"
                data-testid={`plugin-custom-arg-val-${idx}`}
                aria-label={t('plugins.arg_value_placeholder')}
                placeholder={t('plugins.arg_value_placeholder')}
                value={row.value}
                onChange={(e) =>
                  setRows((prev) =>
                    prev.map((item) =>
                      item.id === row.id ? { ...item, value: e.target.value } : item
                    )
                  )
                }
              />
              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                aria-label={t('common.delete')}
                onClick={() => setRows((prev) => prev.filter((item) => item.id !== row.id))}
              >
                <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} className="size-4" />
              </Button>
            </div>
          ))
        )}
      </div>

      <FieldGroup>
        <Field className="max-w-44">
          <FieldLabel htmlFor="custom-plugin-timeout">{t('plugins.ext_timeout_ms')}</FieldLabel>
          <Input
            id="custom-plugin-timeout"
            size="sm"
            type="number"
            min={1000}
            max={180000}
            className="font-mono"
            value={timeoutMs}
            onChange={(e) => setTimeoutMs(e.target.value)}
            placeholder="10000"
          />
        </Field>
      </FieldGroup>

      <div className="flex justify-end">
        <Button
          type="submit"
          size="sm"
          disabled={disabled || executing}
          data-testid="plugin-execute-btn"
        >
          {executing ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
          )}
          {t('plugins.execute')}
        </Button>
      </div>
    </form>
  );
};
