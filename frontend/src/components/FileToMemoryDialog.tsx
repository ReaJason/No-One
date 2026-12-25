import React, { useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { AlertCircleIcon, Upload01Icon } from '@hugeicons/core-free-icons';

import { api, formatErrorHint } from '@/api';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Spinner } from '@/components/ui/spinner';
import { Textarea } from '@/components/ui/textarea';
import { pushToast } from '@/components/ui/toast';
import { useI18n } from '@/lib/i18n';
import { normalizeJavaOptionsForRequest } from '@/lib/javaProbe';
import type { DraftScriptPreview, GeneratedScript, JavaGenOptions } from '@/types';

interface Props {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  javaOpts: JavaGenOptions;
  profileId?: string;
  onConverted: (script: GeneratedScript, preview?: DraftScriptPreview) => void;
}

const PSK_PATTERN = /NN_PSK_HEX\s*=\s*"([0-9a-fA-F]{64})"/;
const SITE_PATTERN = /NN_SITE_BASE_ID_HEX\s*=\s*"([0-9a-fA-F]{24})"/;

export function parseFileShellIdentity(source: string): { psk: string; site: string } | null {
  const psk = source.match(PSK_PATTERN);
  const site = source.match(SITE_PATTERN);
  if (!psk || !site) return null;
  return { psk: psk[1].toLowerCase(), site: site[1].toLowerCase() };
}

export const FileToMemoryDialog: React.FC<Props> = ({
  open,
  onOpenChange,
  javaOpts,
  profileId,
  onConverted,
}) => {
  const { t } = useI18n();
  const [source, setSource] = useState('');
  const [error, setError] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const identity = parseFileShellIdentity(source);

  async function handleFileChange(event: React.ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0];
    event.target.value = '';
    if (!file) return;
    try {
      setSource(await file.text());
      setError('');
    } catch (err) {
      setError(formatErrorHint(err));
    }
  }

  async function handleSubmit(event: React.FormEvent) {
    event.preventDefault();
    if (!source.trim()) {
      setError(t('gen.fileless_source_required'));
      return;
    }
    if (!identity) {
      setError(t('gen.fileless_error_parse'));
      return;
    }
    setSubmitting(true);
    setError('');
    try {
      const res = await api.convertFileToMemory({
        runtime: 'java',
        source_script: source,
        java_options: normalizeJavaOptionsForRequest({ ...javaOpts, shell_tool: 'noone' }),
        ...(profileId ? { traffic_profile_id: profileId } : {}),
      });
      onConverted(res.script, res);
      pushToast(t('gen.fileless_success'), 'success');
      onOpenChange(false);
    } catch (err) {
      setError(formatErrorHint(err));
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className="flex max-h-[88vh] flex-col overflow-hidden sm:max-w-2xl"
        data-testid="fs-file-to-memory-dialog"
      >
        <DialogHeader className="shrink-0">
          <DialogTitle>{t('gen.fileless_title')}</DialogTitle>
          <DialogDescription>{t('gen.fileless_desc')}</DialogDescription>
        </DialogHeader>
        {error && (
          <Alert variant="destructive" className="shrink-0" data-testid="file-to-memory-error">
            <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}
        <form onSubmit={handleSubmit} className="flex min-h-0 flex-1 flex-col gap-3">
          <FieldGroup className="min-h-0 flex-1">
            <Field className="min-h-0 flex-1">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <FieldLabel htmlFor="file-to-memory-source" className="shrink-0">
                  {t('gen.fileless_source_label')}
                </FieldLabel>
                <input
                  ref={fileInputRef}
                  type="file"
                  accept=".jsp,.jspx,.txt,.java"
                  className="hidden"
                  data-testid="file-to-memory-file-input"
                  onChange={(e) => void handleFileChange(e)}
                />
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="file-to-memory-choose-file"
                  onClick={() => fileInputRef.current?.click()}
                >
                  <HugeiconsIcon icon={Upload01Icon} strokeWidth={2} data-icon="inline-start" />
                  {t('gen.fileless_choose_file')}
                </Button>
              </div>
              <Textarea
                id="file-to-memory-source"
                data-testid="file-to-memory-source"
                className="field-sizing-fixed min-h-0 flex-1 resize-none overflow-y-auto font-mono text-xs leading-relaxed"
                spellCheck={false}
                value={source}
                onChange={(e) => {
                  setSource(e.target.value);
                  setError('');
                }}
                placeholder={t('gen.fileless_source_placeholder')}
              />
              <FieldDescription>{t('gen.fileless_parse_hint')}</FieldDescription>
            </Field>
            {identity && (
              <div
                className="flex flex-col gap-1 rounded-lg border border-border bg-muted/20 p-3 text-caption"
                data-testid="file-to-memory-identity"
              >
                <span className="font-semibold text-foreground">{t('gen.fileless_detected')}</span>
                <span className="break-all font-mono text-muted-foreground">
                  {t('gen.fileless_identity_psk')}: {identity.psk}
                </span>
                <span className="break-all font-mono text-muted-foreground">
                  {t('gen.fileless_identity_site')}: {identity.site}
                </span>
              </div>
            )}
            <p className="text-caption text-muted-foreground" data-testid="file-to-memory-target">
              {t('gen.fileless_target', {
                container: javaOpts.container,
                component: javaOpts.component,
                packer: javaOpts.packer,
              })}
            </p>
            <p className="text-caption text-muted-foreground">{t('gen.fileless_options_hint')}</p>
          </FieldGroup>
          <DialogFooter className="shrink-0">
            <Button type="button" variant="outline" size="sm" onClick={() => onOpenChange(false)}>
              {t('common.cancel')}
            </Button>
            <Button
              type="submit"
              size="sm"
              data-testid="file-to-memory-submit"
              disabled={submitting || !identity}
            >
              {submitting && <Spinner data-icon="inline-start" />}
              {t('gen.fileless_submit')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
};
