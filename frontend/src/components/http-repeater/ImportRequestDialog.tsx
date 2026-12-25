import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Alert02Icon, Download01Icon } from '@hugeicons/core-free-icons';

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
import { Field, FieldLabel } from '@/components/ui/field';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Textarea } from '@/components/ui/textarea';
import {
  parseBurpRawRequest,
  parseCurlCommand,
  type RepeaterDraft,
  type RepeaterImportErrorCode,
} from '@/lib/httpRepeaterParsers';
import { useI18n } from '@/lib/i18n';

interface ImportRequestDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onImport: (draft: RepeaterDraft) => void;
}

type ImportMode = 'curl' | 'burp';

export const ImportRequestDialog: React.FC<ImportRequestDialogProps> = ({
  open,
  onOpenChange,
  onImport,
}) => {
  const { t } = useI18n();
  const [mode, setMode] = useState<ImportMode>('curl');
  const [scheme, setScheme] = useState<'http' | 'https'>('http');
  const [rawInput, setRawInput] = useState('');
  const [errorCode, setErrorCode] = useState<RepeaterImportErrorCode | 'parse_failed' | ''>('');
  const [invalidMethod, setInvalidMethod] = useState('');

  const handleImport = () => {
    setErrorCode('');
    setInvalidMethod('');
    const result =
      mode === 'curl' ? parseCurlCommand(rawInput) : parseBurpRawRequest(rawInput, scheme);
    if (result.error || !result.draft) {
      setErrorCode(result.error || 'parse_failed');
      setInvalidMethod(result.invalidMethod ?? '');
      return;
    }
    onImport(result.draft);
    setRawInput('');
    setErrorCode('');
    setInvalidMethod('');
    onOpenChange(false);
  };

  const errorMessage =
    errorCode === 'empty_input'
      ? t('repeater.import_err_empty')
      : errorCode === 'missing_url'
        ? t('repeater.import_err_missing_url')
        : errorCode === 'missing_host'
          ? t('repeater.import_err_missing_host')
          : errorCode === 'unsupported_method'
            ? invalidMethod
              ? t('repeater.import_err_unsupported_method', { method: invalidMethod })
              : t('repeater.import_err_missing_method')
            : errorCode
              ? t('repeater.import_err_invalid')
              : '';

  const handleOpenChange = (nextOpen: boolean) => {
    if (!nextOpen) {
      setErrorCode('');
      setInvalidMethod('');
    }
    onOpenChange(nextOpen);
  };

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent
        className="max-h-[88vh] sm:max-w-3xl"
        data-testid="http-repeater-import-dialog"
      >
        <DialogHeader>
          <DialogTitle>{t('repeater.import_title')}</DialogTitle>
          <DialogDescription>{t('repeater.import_desc')}</DialogDescription>
        </DialogHeader>

        <div className="flex flex-col gap-4">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <SegmentedControl
              size="sm"
              value={mode}
              onValueChange={(v) => {
                setMode(v);
                setErrorCode('');
                setInvalidMethod('');
              }}
            >
              <SegmentedControlItem value="curl" data-testid="import-mode-curl">
                {t('repeater.import_tab_curl')}
              </SegmentedControlItem>
              <SegmentedControlItem value="burp" data-testid="import-mode-burp">
                {t('repeater.import_tab_burp')}
              </SegmentedControlItem>
            </SegmentedControl>

            {mode === 'burp' && (
              <div className="flex items-center gap-2">
                <span className="text-xs text-muted-foreground">
                  {t('repeater.import_default_scheme')}
                </span>
                <SegmentedControl size="sm" value={scheme} onValueChange={(v) => setScheme(v)}>
                  <SegmentedControlItem value="http">HTTP</SegmentedControlItem>
                  <SegmentedControlItem value="https">HTTPS</SegmentedControlItem>
                </SegmentedControl>
              </div>
            )}
          </div>

          <Field>
            <FieldLabel htmlFor="repeater-import-textarea">
              {mode === 'curl' ? t('repeater.import_curl_label') : t('repeater.import_burp_label')}
            </FieldLabel>
            <Textarea
              id="repeater-import-textarea"
              data-testid="http-repeater-import-textarea"
              rows={14}
              className="min-h-64 resize-y font-mono text-xs leading-relaxed"
              value={rawInput}
              onChange={(e) => {
                setRawInput(e.target.value);
                if (errorCode) {
                  setErrorCode('');
                  setInvalidMethod('');
                }
              }}
              placeholder={
                mode === 'curl'
                  ? t('repeater.import_curl_placeholder')
                  : t('repeater.import_burp_placeholder')
              }
            />
          </Field>

          {errorMessage && (
            <Alert variant="destructive" data-testid="http-repeater-import-error">
              <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
              <AlertDescription>{errorMessage}</AlertDescription>
            </Alert>
          )}
        </div>

        <DialogFooter>
          <Button type="button" variant="outline" size="sm" onClick={() => onOpenChange(false)}>
            {t('common.cancel')}
          </Button>
          <Button
            type="button"
            size="sm"
            onClick={handleImport}
            disabled={!rawInput.trim()}
            data-testid="http-repeater-import-confirm-btn"
          >
            <HugeiconsIcon icon={Download01Icon} strokeWidth={2} />
            {t('repeater.import_apply')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
};
