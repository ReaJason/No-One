import React from 'react';

import { Button } from '@/components/ui/button';
import { TooltipLabel } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';

export const LocaleSwitcher: React.FC = () => {
  const { locale, toggleLocale, t } = useI18n();
  const label = locale === 'en' ? '中文' : 'EN';
  const tip = t('nav.switch_locale');

  return (
    <TooltipLabel content={tip} side="bottom">
      <Button
        type="button"
        size="xs"
        variant="ghost"
        className="h-7 px-2 font-mono text-[11px] text-muted-foreground hover:text-foreground"
        data-testid="locale-switcher"
        aria-label={tip}
        onClick={toggleLocale}
      >
        {label}
      </Button>
    </TooltipLabel>
  );
};
