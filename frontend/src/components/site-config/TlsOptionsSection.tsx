import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { ArrowDown01Icon, ArrowRight01Icon } from '@hugeicons/core-free-icons';

import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Field, FieldDescription, FieldError, FieldLabel } from '@/components/ui/field';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Textarea } from '@/components/ui/textarea';
import { useI18n, type TranslateFn } from '@/lib/i18n';
import {
  JA3_BROWSER_TEMPLATES,
  TLS_FINGERPRINT_PRESETS,
  validateJA3Input,
  type JA3ValidationCode,
} from '@/lib/tlsFingerprint';

interface Props {
  expanded: boolean;
  onToggleExpanded: () => void;
  tlsVerify: boolean;
  onChangeTlsVerify: (checked: boolean) => void;
  caCertPem: string;
  onChangeCaCertPem: (val: string) => void;
  tlsFingerprint: string;
  onChangeTlsFingerprint: (val: string) => void;
  tlsJa3: string;
  onChangeTlsJa3: (val: string) => void;
}

function ja3ErrorMessage(code: JA3ValidationCode, t: TranslateFn): string {
  switch (code) {
    case 'empty':
      return t('modal.tls_ja3_err_empty');
    case 'md5_only':
      return t('modal.tls_ja3_err_md5_only');
    case 'field_count':
      return t('modal.tls_ja3_err_field_count');
    case 'invalid_version':
      return t('modal.tls_ja3_err_invalid_version');
    case 'empty_ciphers':
      return t('modal.tls_ja3_err_empty_ciphers');
    case 'invalid_number':
      return t('modal.tls_ja3_err_invalid_number');
    case 'too_many_grease':
      return t('modal.tls_ja3_err_too_many_grease');
    default:
      return '';
  }
}

export const TlsOptionsSection: React.FC<Props> = ({
  expanded,
  onToggleExpanded,
  tlsVerify,
  onChangeTlsVerify,
  caCertPem,
  onChangeCaCertPem,
  tlsFingerprint,
  onChangeTlsFingerprint,
  tlsJa3,
  onChangeTlsJa3,
}) => {
  const { t } = useI18n();
  const fpTrim = tlsFingerprint.trim().toLowerCase();
  const ja3Err = fpTrim === 'custom' ? validateJA3Input(tlsJa3) : null;
  const hasCustomTls =
    tlsVerify || Boolean(caCertPem.trim()) || Boolean(fpTrim) || Boolean(tlsJa3.trim());

  const presetLabel = (val: string, fallback: string) => {
    if (val === '') return t('modal.tls_fp_inherit');
    if (val === 'random') return t('modal.tls_fp_random');
    if (val === 'randomized') return t('modal.tls_fp_randomized');
    if (val === 'custom') return t('modal.tls_fp_custom');
    return fallback;
  };

  return (
    <div className="flex flex-col gap-2 border-t border-border/60 pt-3">
      <button
        type="button"
        className="flex cursor-pointer items-center justify-between gap-2 text-left text-xs font-medium text-muted-foreground transition-colors hover:text-foreground"
        onClick={onToggleExpanded}
        aria-expanded={expanded}
        data-testid="toggle-tls-options-btn"
      >
        <span className="flex items-center gap-2">
          <HugeiconsIcon
            icon={expanded ? ArrowDown01Icon : ArrowRight01Icon}
            strokeWidth={2}
            className="size-3.5 shrink-0 text-muted-foreground"
          />
          <span>{t('modal.tls_ca')}</span>
        </span>
        {hasCustomTls && (
          <span className="rounded-sm bg-primary/15 px-2 py-1 font-mono text-[10px] text-primary">
            {[
              tlsVerify ? t('modal.tls_badge_strict') : '',
              caCertPem.trim() ? t('modal.tls_badge_ca') : '',
              fpTrim === 'custom'
                ? t('modal.tls_badge_ja3')
                : fpTrim
                  ? `${t('modal.tls_badge_fp')}:${fpTrim}`
                  : '',
            ]
              .filter(Boolean)
              .join(' + ')}
          </span>
        )}
      </button>

      {expanded && (
        <div className="flex flex-col gap-3 pt-1">
          <Field>
            <FieldLabel htmlFor="create-site-tls-fp-select">{t('modal.tls_fp_label')}</FieldLabel>
            <NativeSelect
              id="create-site-tls-fp-select"
              size="sm"
              className="w-full"
              data-testid="create-site-tls-fingerprint"
              value={tlsFingerprint}
              onChange={(e) => onChangeTlsFingerprint(e.target.value)}
            >
              {TLS_FINGERPRINT_PRESETS.map((preset) => (
                <NativeSelectOption key={preset.value || 'inherit'} value={preset.value}>
                  {presetLabel(preset.value, preset.label)}
                </NativeSelectOption>
              ))}
            </NativeSelect>
            <FieldDescription>{t('modal.tls_fp_hint')}</FieldDescription>
          </Field>

          {fpTrim === 'custom' && (
            <Field>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <FieldLabel htmlFor="create-site-tls-ja3-input">
                  {t('modal.tls_ja3_label')}
                </FieldLabel>
                <div className="flex flex-wrap items-center gap-1">
                  {JA3_BROWSER_TEMPLATES.map((tpl) => (
                    <Button
                      key={tpl.id}
                      type="button"
                      size="xs"
                      variant="outline"
                      data-testid={`tls-ja3-tpl-${tpl.id}`}
                      onClick={() => onChangeTlsJa3(tpl.ja3)}
                    >
                      {tpl.label}
                    </Button>
                  ))}
                </div>
              </div>
              <Textarea
                id="create-site-tls-ja3-input"
                className="min-h-16 font-mono text-[11px]"
                data-testid="create-site-tls-ja3"
                aria-invalid={Boolean(ja3Err) || undefined}
                value={tlsJa3}
                onChange={(e) => onChangeTlsJa3(e.target.value)}
                placeholder={t('modal.tls_ja3_placeholder')}
              />
              {ja3Err && (
                <FieldError data-testid="create-site-tls-ja3-error">
                  {ja3ErrorMessage(ja3Err, t)}
                </FieldError>
              )}
            </Field>
          )}

          <Field orientation="horizontal">
            <Checkbox
              id="create-site-tls-verify-check"
              data-testid="create-site-tls-verify"
              checked={tlsVerify}
              onCheckedChange={(checked) => onChangeTlsVerify(checked)}
            />
            <FieldLabel htmlFor="create-site-tls-verify-check" className="font-normal">
              {t('modal.tls_strict')}
            </FieldLabel>
          </Field>

          <Field>
            <FieldLabel htmlFor="create-site-ca-pem-input">{t('modal.ca_cert_label')}</FieldLabel>
            <Textarea
              id="create-site-ca-pem-input"
              className="min-h-20 font-mono text-[11px]"
              data-testid="create-site-ca-pem"
              value={caCertPem}
              onChange={(e) => onChangeCaCertPem(e.target.value)}
              placeholder={'-----BEGIN CERTIFICATE-----\n...\n-----END CERTIFICATE-----'}
            />
          </Field>
        </div>
      )}
    </div>
  );
};
