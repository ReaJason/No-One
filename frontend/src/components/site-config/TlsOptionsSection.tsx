import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { ArrowDown01Icon, ArrowRight01Icon } from '@hugeicons/core-free-icons';

import { Checkbox } from '@/components/ui/checkbox';
import { Field, FieldLabel } from '@/components/ui/field';
import { Textarea } from '@/components/ui/textarea';
import { useI18n } from '@/lib/i18n';

interface Props {
  expanded: boolean;
  onToggleExpanded: () => void;
  tlsVerify: boolean;
  onChangeTlsVerify: (checked: boolean) => void;
  caCertPem: string;
  onChangeCaCertPem: (val: string) => void;
}

export const TlsOptionsSection: React.FC<Props> = ({
  expanded,
  onToggleExpanded,
  tlsVerify,
  onChangeTlsVerify,
  caCertPem,
  onChangeCaCertPem,
}) => {
  const { t } = useI18n();
  const hasCustomTls = tlsVerify || Boolean(caCertPem.trim());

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
            ]
              .filter(Boolean)
              .join(' + ')}
          </span>
        )}
      </button>

      {expanded && (
        <div className="flex flex-col gap-3 pt-1">
          <Field orientation="horizontal">
            <Checkbox
              id="create-site-tls-verify-check"
              data-testid="create-site-tls-verify"
              checked={tlsVerify}
              onCheckedChange={(checked) => onChangeTlsVerify(Boolean(checked))}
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
