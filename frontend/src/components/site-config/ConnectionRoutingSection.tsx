import React, { useCallback, useEffect, useImperativeHandle, useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Link01Icon } from '@hugeicons/core-free-icons';

import { api, formatErrorHint } from '@/api';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Spinner } from '@/components/ui/spinner';
import { Textarea } from '@/components/ui/textarea';
import { pushToast } from '@/components/ui/toast';
import { useI18n } from '@/lib/i18n';
import type { SiteConnectionPreferences } from '@/types';

export interface ConnectionRoutingSectionHandle {
  isDirty: () => boolean;
  saveIfDirty: () => Promise<boolean>;
}

interface Props {
  siteId: string;
  primaryEndpoint?: string;
  onDirtyChange?: (dirty: boolean) => void;
}

function splitLines(raw: string): string[] {
  return raw
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean);
}

function serializeConnectionPrefs(
  operationText: string,
  uploadText: string,
  strategy: 'random' | 'round_robin',
  splitKiB: string
): string {
  return JSON.stringify([
    splitLines(operationText),
    splitLines(uploadText),
    strategy,
    splitKiB.trim(),
  ]);
}

export const ConnectionRoutingSection = React.forwardRef<ConnectionRoutingSectionHandle, Props>(
  function ConnectionRoutingSection({ siteId, primaryEndpoint, onDirtyChange }, ref) {
    const { t } = useI18n();
    const [loading, setLoading] = useState(true);
    const [saving, setSaving] = useState(false);
    const [error, setError] = useState('');
    const [operationText, setOperationText] = useState('');
    const [uploadText, setUploadText] = useState('');
    const [strategy, setStrategy] = useState<'random' | 'round_robin'>('random');
    const [splitKiB, setSplitKiB] = useState('0');
    const [savedSnapshot, setSavedSnapshot] = useState('');

    const applyPreferences = useCallback((connection?: SiteConnectionPreferences) => {
      const nextOp = (connection?.operation_urls || []).join('\n');
      const nextUp = (connection?.upload_urls || []).join('\n');
      const nextStrategy: 'random' | 'round_robin' =
        connection?.strategy === 'round_robin' ? 'round_robin' : 'random';
      const nextSplit = String(Math.round((connection?.payload_split_bytes || 0) / 1024));
      setOperationText(nextOp);
      setUploadText(nextUp);
      setStrategy(nextStrategy);
      setSplitKiB(nextSplit);
      setSavedSnapshot(serializeConnectionPrefs(nextOp, nextUp, nextStrategy, nextSplit));
    }, []);

    const load = useCallback(async () => {
      setLoading(true);
      setError('');
      try {
        const res = await api.getSitePreferences(siteId);
        applyPreferences(res.preferences.connection);
      } catch (err) {
        setError(formatErrorHint(err));
      } finally {
        setLoading(false);
      }
    }, [siteId, applyPreferences]);

    useEffect(() => {
      void load();
    }, [load]);

    const savePreferences = useCallback(async (): Promise<boolean> => {
      const splitKiBValue = Number(splitKiB);
      if (!Number.isFinite(splitKiBValue) || splitKiBValue < 0 || splitKiBValue > 1024) {
        setError(t('routing.split_invalid'));
        return false;
      }
      setSaving(true);
      setError('');
      try {
        const connection: SiteConnectionPreferences = {
          operation_urls: splitLines(operationText),
          upload_urls: splitLines(uploadText),
          strategy,
          payload_split_bytes: splitKiBValue > 0 ? Math.round(splitKiBValue * 1024) : 0,
        };
        const res = await api.updateSitePreferences(siteId, { connection });
        applyPreferences(res.preferences.connection);
        pushToast(t('routing.toast_saved'), 'success');
        return true;
      } catch (err) {
        setError(formatErrorHint(err));
        return false;
      } finally {
        setSaving(false);
      }
    }, [applyPreferences, operationText, siteId, splitKiB, strategy, t, uploadText]);

    const handleSave = useCallback(() => {
      void savePreferences();
    }, [savePreferences]);

    const dirty = useMemo(() => {
      if (loading || !savedSnapshot) return false;
      return (
        serializeConnectionPrefs(operationText, uploadText, strategy, splitKiB) !== savedSnapshot
      );
    }, [loading, operationText, savedSnapshot, splitKiB, strategy, uploadText]);

    useEffect(() => {
      onDirtyChange?.(dirty);
    }, [dirty, onDirtyChange]);

    useEffect(() => {
      return () => {
        onDirtyChange?.(false);
      };
    }, [onDirtyChange]);

    useImperativeHandle(
      ref,
      () => ({
        isDirty: () => dirty,
        saveIfDirty: async () => {
          if (loading || !dirty) return true;
          return savePreferences();
        },
      }),
      [dirty, loading, savePreferences]
    );

    return (
      <section
        className="flex flex-col gap-3 rounded-3xl border border-border bg-card p-4"
        data-testid="connection-routing-section"
      >
        <div className="flex items-center gap-2">
          <HugeiconsIcon icon={Link01Icon} strokeWidth={2} className="size-4 text-primary" />
          <span className="text-xs font-semibold text-foreground">{t('routing.title')}</span>
        </div>
        <p className="text-2xs text-muted-foreground">{t('routing.desc')}</p>

        {error && (
          <Alert variant="destructive" data-testid="connection-routing-error">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}
        {loading ? (
          <div className="flex items-center gap-2 text-xs text-muted-foreground">
            <Spinner />
            {t('common.loading')}
          </div>
        ) : (
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="routing-operation-urls">
                {t('routing.operation_urls')}
              </FieldLabel>
              <Textarea
                id="routing-operation-urls"
                data-testid="routing-operation-urls"
                className="min-h-20 font-mono text-xs"
                spellCheck={false}
                placeholder={primaryEndpoint || 'https://host/path/shell.jsp'}
                value={operationText}
                onChange={(e) => setOperationText(e.target.value)}
              />
              <FieldDescription>{t('routing.operation_urls_hint')}</FieldDescription>
            </Field>
            <Field>
              <FieldLabel htmlFor="routing-upload-urls">{t('routing.upload_urls')}</FieldLabel>
              <Textarea
                id="routing-upload-urls"
                data-testid="routing-upload-urls"
                className="min-h-20 font-mono text-xs"
                spellCheck={false}
                placeholder={t('routing.upload_urls_placeholder')}
                value={uploadText}
                onChange={(e) => setUploadText(e.target.value)}
              />
              <FieldDescription>{t('routing.upload_urls_hint')}</FieldDescription>
            </Field>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Field>
                <FieldLabel htmlFor="routing-strategy">{t('routing.strategy')}</FieldLabel>
                <NativeSelect
                  id="routing-strategy"
                  size="sm"
                  data-testid="routing-strategy"
                  value={strategy}
                  onChange={(e) =>
                    setStrategy(e.target.value === 'round_robin' ? 'round_robin' : 'random')
                  }
                >
                  <NativeSelectOption value="random">
                    {t('routing.strategy_random')}
                  </NativeSelectOption>
                  <NativeSelectOption value="round_robin">
                    {t('routing.strategy_round_robin')}
                  </NativeSelectOption>
                </NativeSelect>
                <FieldDescription>{t('routing.strategy_hint')}</FieldDescription>
              </Field>
              <Field>
                <FieldLabel htmlFor="routing-split-kib">{t('routing.split')}</FieldLabel>
                <Input
                  id="routing-split-kib"
                  data-testid="routing-split-kib"
                  type="number"
                  min={0}
                  max={1024}
                  size="sm"
                  value={splitKiB}
                  onChange={(e) => setSplitKiB(e.target.value)}
                />
                <FieldDescription>{t('routing.split_hint')}</FieldDescription>
              </Field>
            </div>
          </FieldGroup>
        )}

        <div className="flex items-center justify-between gap-2">
          <span className="text-2xs text-muted-foreground">{t('routing.deploy_hint')}</span>
          <Button
            type="button"
            size="sm"
            variant="outline"
            data-testid="routing-save-btn"
            disabled={loading || saving}
            onClick={handleSave}
          >
            {saving && <Spinner data-icon="inline-start" />}
            {t('routing.save')}
          </Button>
        </div>
      </section>
    );
  }
);
