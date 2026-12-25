import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { PlayIcon, RefreshIcon } from '@hugeicons/core-free-icons';

import type { PluginFormSubmitPayload } from '@/components/plugins/pluginForm';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { Button } from '@/components/ui/button';
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Spinner } from '@/components/ui/spinner';
import { useI18n } from '@/lib/i18n';

interface Props {
  disabled: boolean;
  executing: boolean;
  onExecute: (payload: PluginFormSubmitPayload) => void;
}

function generateRandomAes128Base64(): string {
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  let bin = '';
  for (let i = 0; i < bytes.length; i++) {
    bin += String.fromCharCode(bytes[i]);
  }
  return btoa(bin);
}

export const ShiroKeyForm: React.FC<Props> = ({ disabled, executing, onExecute }) => {
  const { t } = useI18n();
  const [action, setAction] = useState<'show' | 'set'>('show');
  const [keyInput, setKeyInput] = useState('');
  const [confirmOpen, setConfirmOpen] = useState(false);

  function executeNow(nextAction: 'show' | 'set') {
    const args: Record<string, string> = { action: nextAction };
    if (nextAction === 'set') {
      args.key = keyInput.trim();
    }
    onExecute({ args, timeoutMS: 15000 });
  }

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (action === 'set') {
      setConfirmOpen(true);
      return;
    }
    executeNow('show');
  }

  const canSubmit = !disabled && !executing && (action === 'show' || keyInput.trim().length > 0);

  return (
    <>
      <form
        onSubmit={handleSubmit}
        className="flex flex-col gap-4"
        data-testid="plugin-form-java.shiro_key"
      >
        <FieldGroup>
          <Field>
            <FieldLabel>{t('plugins.ext_action')}</FieldLabel>
            <SegmentedControl
              size="sm"
              value={action}
              onValueChange={(v) => setAction(v)}
              data-testid="plugin-shiro-action"
            >
              <SegmentedControlItem value="show" data-testid="plugin-shiro-action-show">
                {t('plugins.ext_shiro_show')}
              </SegmentedControlItem>
              <SegmentedControlItem value="set" data-testid="plugin-shiro-action-set">
                {t('plugins.ext_shiro_set')}
              </SegmentedControlItem>
            </SegmentedControl>
          </Field>

          {action === 'set' && (
            <Field>
              <div className="flex items-center justify-between gap-2">
                <FieldLabel htmlFor="shiro-key-input">
                  {t('plugins.ext_shiro_key_input')}
                </FieldLabel>
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  data-testid="plugin-shiro-generate-btn"
                  onClick={() => setKeyInput(generateRandomAes128Base64())}
                >
                  <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                  {t('plugins.ext_shiro_generate')}
                </Button>
              </div>
              <Input
                id="shiro-key-input"
                size="sm"
                className="font-mono"
                data-testid="plugin-shiro-key"
                value={keyInput}
                onChange={(e) => setKeyInput(e.target.value)}
                placeholder={t('plugins.ext_shiro_key_placeholder')}
                required
              />
              <FieldDescription>{t('plugins.ext_shiro_key_hint')}</FieldDescription>
            </Field>
          )}
        </FieldGroup>

        <div className="flex justify-end">
          <Button type="submit" size="sm" disabled={!canSubmit} data-testid="plugin-execute-btn">
            {executing ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
            )}
            {t('plugins.execute')}
          </Button>
        </div>
      </form>

      <AlertDialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <AlertDialogContent data-testid="plugin-shiro-set-confirm-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('plugins.shiro_set_confirm_title')}</AlertDialogTitle>
            <AlertDialogDescription>{t('plugins.shiro_set_confirm_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={executing}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={!canSubmit}
              data-testid="plugin-shiro-set-confirm-btn"
              onClick={() => {
                setConfirmOpen(false);
                executeNow('set');
              }}
            >
              {t('plugins.shiro_set_confirm_action')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
};
