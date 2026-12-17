import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { ComputerIcon } from '@hugeicons/core-free-icons';

import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { TooltipLabel } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';

export const LocaleSwitcher: React.FC = () => {
  const { locale, localePreference, setLocale, t } = useI18n();

  return (
    <SegmentedControl
      size="xs"
      value={localePreference}
      onValueChange={(next) => {
        if (next === 'system' || next === 'en' || next === 'zh') setLocale(next);
      }}
      aria-label={t('nav.language_aria')}
      data-testid="locale-switcher"
      data-locale={locale}
      data-locale-mode={localePreference}
      className="window-no-drag"
    >
      <TooltipLabel content={t('nav.language_system')} side="bottom">
        <SegmentedControlItem
          value="system"
          aria-label={t('nav.language_system')}
          data-testid="locale-option-system"
          className="px-2"
        >
          <HugeiconsIcon icon={ComputerIcon} strokeWidth={2} className="size-3.5" />
        </SegmentedControlItem>
      </TooltipLabel>
      <SegmentedControlItem
        value="en"
        data-testid="locale-option-en"
        className="px-2 font-mono text-[11px]"
      >
        EN
      </SegmentedControlItem>
      <SegmentedControlItem value="zh" data-testid="locale-option-zh" className="px-2 text-[11px]">
        中文
      </SegmentedControlItem>
    </SegmentedControl>
  );
};
