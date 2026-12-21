import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { PlayIcon } from '@hugeicons/core-free-icons';

import type { PluginFormSubmitPayload } from '@/components/plugins/EgressProbeForm';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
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

export const MemoryDumpForm: React.FC<Props> = ({ disabled, executing, onExecute }) => {
  const { t } = useI18n();
  const [action, setAction] = useState<'info' | 'dump'>('info');
  const [path, setPath] = useState('');
  const [live, setLive] = useState(true);
  const [overwrite, setOverwrite] = useState(true);

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    const args: Record<string, string> = { action };
    if (action === 'dump') {
      if (path.trim()) {
        args.path = path.trim();
      }
      args.live = live ? '1' : '0';
      args.overwrite = overwrite ? '1' : '0';
    }
    onExecute({ args, timeoutMS: 180000 });
  }

  return (
    <form
      onSubmit={handleSubmit}
      className="flex flex-col gap-4"
      data-testid="plugin-form-java.memory_dump"
    >
      <FieldGroup>
        <Field>
          <FieldLabel>{t('plugins.ext_action')}</FieldLabel>
          <SegmentedControl
            size="sm"
            value={action}
            onValueChange={(v) => setAction(v)}
            data-testid="plugin-memdump-action"
          >
            <SegmentedControlItem value="info" data-testid="plugin-memdump-action-info">
              {t('plugins.ext_memdump_info')}
            </SegmentedControlItem>
            <SegmentedControlItem value="dump" data-testid="plugin-memdump-action-dump">
              {t('plugins.ext_memdump_dump')}
            </SegmentedControlItem>
          </SegmentedControl>
        </Field>

        {action === 'dump' && (
          <>
            <Field>
              <FieldLabel htmlFor="memdump-path">{t('plugins.ext_memdump_path')}</FieldLabel>
              <Input
                id="memdump-path"
                size="sm"
                className="font-mono"
                data-testid="plugin-memdump-path"
                value={path}
                onChange={(e) => setPath(e.target.value)}
                placeholder={t('plugins.ext_memdump_path_placeholder')}
              />
              <FieldDescription>{t('plugins.ext_memdump_path_hint')}</FieldDescription>
            </Field>
            <Field orientation="horizontal">
              <Checkbox
                id="memdump-live"
                data-testid="plugin-memdump-live"
                checked={live}
                onCheckedChange={(checked) => setLive(checked)}
              />
              <FieldLabel htmlFor="memdump-live" className="font-normal">
                {t('plugins.ext_memdump_live')}
              </FieldLabel>
            </Field>
            <Field orientation="horizontal">
              <Checkbox
                id="memdump-overwrite"
                data-testid="plugin-memdump-overwrite"
                checked={overwrite}
                onCheckedChange={(checked) => setOverwrite(checked)}
              />
              <FieldLabel htmlFor="memdump-overwrite" className="font-normal">
                {t('plugins.ext_memdump_overwrite')}
              </FieldLabel>
            </Field>
          </>
        )}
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
