import React from 'react';

import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { useI18n, type LocaleMode } from '@/lib/i18n';

export const LocaleSwitcher: React.FC = () => {
  const { locale, setLocale, t } = useI18n();

  return (
    <SegmentedControl
      size="xs"
      value={locale}
      onValueChange={(next) => {
        if (next === 'en' || next === 'zh') setLocale(next as LocaleMode);
      }}
      aria-label={t('nav.language_aria')}
      data-testid="locale-switcher"
      data-locale={locale}
      className="window-no-drag"
    >
      <SegmentedControlItem
        value="en"
        data-testid="locale-option-en"
        className="px-1.5 font-mono text-[11px]"
      >
        EN
      </SegmentedControlItem>
      <SegmentedControlItem
        value="zh"
        data-testid="locale-option-zh"
        className="px-1.5 text-[11px]"
      >
        中文
      </SegmentedControlItem>
    </SegmentedControl>
  );
};
