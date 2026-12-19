import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { ArrowDown01Icon, ArrowRight01Icon, Copy01Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import type { AppError } from '@/api';
import { Button } from '@/components/ui/button';
import { pushToast } from '@/components/ui/toast';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';

interface Props {
  error: AppError;
  className?: string;
  defaultOpen?: boolean;
}

export const ErrorDetailsDisclosure: React.FC<Props> = ({
  error,
  className,
  defaultOpen = false,
}) => {
  const { t } = useI18n();
  const [open, setOpen] = useState(defaultOpen);

  if (!error.technicalDetail) return null;

  async function handleCopy() {
    const payload = error.technicalDetail || error.code;
    if (!payload) return;
    if (await copyText(payload)) {
      pushToast(t('err.details_copied'), 'success');
    }
  }

  return (
    <div
      className={cn('text-[11px] text-muted-foreground', className)}
      data-testid="connection-error-details"
    >
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        className="inline-flex cursor-pointer items-center gap-1 select-none font-medium transition-colors hover:text-foreground"
      >
        <HugeiconsIcon
          icon={open ? ArrowDown01Icon : ArrowRight01Icon}
          strokeWidth={2}
          className="size-3.5 shrink-0"
        />
        <span>{t('err.technical_details')}</span>
      </button>
      {open && (
        <div className="mt-1 flex flex-col gap-2 rounded-md bg-background/70 p-3 text-left font-mono text-[11px] break-all text-muted-foreground select-text">
          <div className="flex items-center justify-between gap-2">
            <span>
              {t('err.error_code_label')}: <strong className="text-foreground">{error.code}</strong>
            </span>
            <Button
              type="button"
              size="xs"
              variant="ghost"
              className="h-5 px-2 text-[10px]"
              onClick={handleCopy}
            >
              <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
              {t('err.copy_details')}
            </Button>
          </div>
          <div className="whitespace-pre-wrap text-[11px] text-muted-foreground">
            {error.technicalDetail}
          </div>
        </div>
      )}
    </div>
  );
};
