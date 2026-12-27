import React from 'react';

import { ScriptPluginParamEditor } from '@/components/plugins/ScriptPluginParamEditor';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { useI18n } from '@/lib/i18n';

import type { JavaExecUiAction, SaveScriptDialogState } from './javaExecUiReducer';

interface JavaExecSaveScriptDialogProps {
  dialog: SaveScriptDialogState;
  dispatch: React.Dispatch<JavaExecUiAction>;
  onSubmit: (e: React.FormEvent) => Promise<void>;
}

export const JavaExecSaveScriptDialog: React.FC<JavaExecSaveScriptDialogProps> = ({
  dialog,
  dispatch,
  onSubmit,
}) => {
  const { t } = useI18n();
  const state = dialog.open ? dialog : null;

  return (
    <Dialog
      open={dialog.open}
      onOpenChange={(open) => {
        if (!open) dispatch({ type: 'CLOSE_SAVE_SCRIPT' });
      }}
    >
      <DialogContent className="sm:max-w-2xl" data-testid="java-exec-save-script-dialog">
        <DialogHeader>
          <DialogTitle>{t('je.save_script_plugin_title')}</DialogTitle>
          <DialogDescription>{t('je.save_script_plugin_desc')}</DialogDescription>
        </DialogHeader>

        <form onSubmit={(e) => void onSubmit(e)} className="flex flex-col gap-4">
          {state?.error && (
            <div
              role="alert"
              className="rounded-md border border-status-danger-border bg-status-danger-subtle px-3 py-2 text-xs text-status-danger-fg"
            >
              {state.error}
            </div>
          )}

          <FieldGroup>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Field>
                <FieldLabel htmlFor="je-script-name">{t('je.script_plugin_name')}</FieldLabel>
                <Input
                  id="je-script-name"
                  size="sm"
                  data-testid="java-exec-script-name-input"
                  value={state?.name ?? ''}
                  onChange={(e) => dispatch({ type: 'SET_SCRIPT_NAME', value: e.target.value })}
                  placeholder={t('je.script_plugin_name_ph')}
                  required
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="je-script-method">{t('je.script_plugin_method')}</FieldLabel>
                <Input
                  id="je-script-method"
                  size="sm"
                  className="font-mono"
                  value={state?.method ?? ''}
                  onChange={(e) => dispatch({ type: 'SET_SCRIPT_METHOD', value: e.target.value })}
                  placeholder={t('je.method_auto_ph')}
                />
              </Field>
            </div>
            <Field>
              <FieldLabel htmlFor="je-script-desc">{t('je.script_plugin_desc')}</FieldLabel>
              <Input
                id="je-script-desc"
                size="sm"
                value={state?.desc ?? ''}
                onChange={(e) => dispatch({ type: 'SET_SCRIPT_DESC', value: e.target.value })}
                placeholder={t('je.script_plugin_desc_ph')}
              />
            </Field>
          </FieldGroup>

          <ScriptPluginParamEditor
            params={state?.params ?? []}
            onChange={(params) => dispatch({ type: 'SET_SCRIPT_PARAMS', params })}
            showEmptyState
            scrollAreaClassName="max-h-52"
            testIds={{
              addButton: 'java-exec-script-add-param-btn',
              rowPrefix: 'java-exec-script-param-row',
              optionsPrefix: 'java-exec-script-param-options',
            }}
          />

          <DialogFooter>
            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={() => dispatch({ type: 'CLOSE_SAVE_SCRIPT' })}
            >
              {t('common.cancel')}
            </Button>
            <Button type="submit" size="sm" data-testid="java-exec-script-save-submit">
              {t('common.save')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
};
