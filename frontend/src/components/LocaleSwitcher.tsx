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
      size="sm"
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
          <HugeiconsIcon icon={ComputerIcon} strokeWidth={2} className="size-4" />
        </SegmentedControlItem>
      </TooltipLabel>
      <SegmentedControlItem
        value="en"
        lang="en"
        data-testid="locale-option-en"
        className="px-2 font-mono text-2xs"
      >
        EN
      </SegmentedControlItem>
      <SegmentedControlItem
        value="zh"
        lang="zh-CN"
        data-testid="locale-option-zh"
        className="px-2 font-sans text-2xs"
      >
        中文
      </SegmentedControlItem>
    </SegmentedControl>
  );
};
