import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Delete02Icon, PlusSignIcon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { useI18n } from '@/lib/i18n';
import {
  createEmptyScriptPluginParamDraft,
  type ScriptPluginParamDraft,
} from '@/lib/java/javaRecipes';
import type { PluginArgType } from '@/types';

export interface ScriptPluginParamEditorTestIds {
  addButton?: string;
  rowPrefix?: string;
  optionsPrefix?: string;
}

export interface ScriptPluginParamEditorProps {
  params: ScriptPluginParamDraft[];
  onChange: (next: ScriptPluginParamDraft[]) => void;
  showEmptyState?: boolean;
  scrollAreaClassName?: string;
  testIds?: ScriptPluginParamEditorTestIds;
}

export const ScriptPluginParamEditor: React.FC<ScriptPluginParamEditorProps> = ({
  params,
  onChange,
  showEmptyState = false,
  scrollAreaClassName = 'max-h-52',
  testIds,
}) => {
  const { t } = useI18n();

  const updateRow = (idx: number, patch: Partial<ScriptPluginParamDraft>) => {
    const next = params.slice();
    next[idx] = { ...params[idx], ...patch };
    onChange(next);
  };

  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center justify-between gap-2">
        <span className="text-xs font-medium text-foreground">
          {t('je.script_plugin_params_title')}
        </span>
        <Button
          type="button"
          size="xs"
          variant="outline"
          data-testid={testIds?.addButton}
          onClick={() => onChange([...params, createEmptyScriptPluginParamDraft()])}
        >
          <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} data-icon="inline-start" />
          <span>{t('je.script_plugin_add_param')}</span>
        </Button>
      </div>

      {params.length === 0 ? (
        showEmptyState ? (
          <p className="rounded-md border border-dashed border-border p-3 text-2xs text-muted-foreground">
            {t('je.script_plugin_params_empty')}
          </p>
        ) : null
      ) : (
        <ScrollArea
          variant="compact"
          className={cn(scrollAreaClassName, 'rounded-md border border-border/70')}
          viewportClassName="flex flex-col gap-2 p-2"
        >
          {params.map((row, idx) => (
            <div
              key={idx}
              data-testid={testIds?.rowPrefix ? `${testIds.rowPrefix}-${idx}` : undefined}
              className="grid grid-cols-1 gap-2 rounded-md border border-border/60 bg-background p-2 sm:grid-cols-[1fr_1fr_104px_1fr_auto_auto]"
            >
              <Input
                size="sm"
                className="font-mono"
                aria-label={t('je.script_plugin_param_key')}
                placeholder={t('je.script_plugin_param_key')}
                value={row.key}
                onChange={(e) => updateRow(idx, { key: e.target.value })}
              />
              <Input
                size="sm"
                aria-label={t('je.script_plugin_param_label')}
                placeholder={t('je.script_plugin_param_label')}
                value={row.label}
                onChange={(e) => updateRow(idx, { label: e.target.value })}
              />
              <NativeSelect
                size="sm"
                aria-label={t('je.script_plugin_param_type')}
                value={row.type}
                onChange={(e) => updateRow(idx, { type: e.target.value as PluginArgType })}
              >
                <NativeSelectOption value="string">
                  {t('je.script_param_type_string')}
                </NativeSelectOption>
                <NativeSelectOption value="textarea">
                  {t('je.script_param_type_textarea')}
                </NativeSelectOption>
                <NativeSelectOption value="number">
                  {t('je.script_param_type_number')}
                </NativeSelectOption>
                <NativeSelectOption value="boolean">
                  {t('je.script_param_type_boolean')}
                </NativeSelectOption>
                <NativeSelectOption value="select">
                  {t('je.script_param_type_select')}
                </NativeSelectOption>
              </NativeSelect>
              <Input
                size="sm"
                className="font-mono"
                aria-label={t('je.script_plugin_param_default')}
                placeholder={t('je.script_plugin_param_default')}
                value={row.defaultValue}
                onChange={(e) => updateRow(idx, { defaultValue: e.target.value })}
              />
              <label className="flex items-center gap-1 px-1 text-2xs text-foreground">
                <Checkbox
                  checked={row.required}
                  onCheckedChange={(checked) => updateRow(idx, { required: checked })}
                />
                <span>{t('je.script_plugin_param_required')}</span>
              </label>
              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                aria-label={t('je.script_plugin_param_remove')}
                onClick={() => onChange(params.filter((_, i) => i !== idx))}
              >
                <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
              </Button>
              {row.type === 'select' && (
                <Input
                  size="sm"
                  className="font-mono sm:col-span-full"
                  aria-label={t('je.script_plugin_param_options')}
                  placeholder={t('je.script_plugin_param_options')}
                  data-testid={
                    testIds?.optionsPrefix ? `${testIds.optionsPrefix}-${idx}` : undefined
                  }
                  value={row.options}
                  onChange={(e) => updateRow(idx, { options: e.target.value })}
                />
              )}
            </div>
          ))}
        </ScrollArea>
      )}
    </div>
  );
};
