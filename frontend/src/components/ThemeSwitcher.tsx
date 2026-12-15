import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { ComputerIcon, Moon02Icon, Sun03Icon } from '@hugeicons/core-free-icons';

import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { TooltipLabel } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';
import type { ThemeMode } from '@/lib/windowSync';

interface Props {
  themeMode: ThemeMode;
  resolvedDark: boolean;
  onChange: (mode: ThemeMode) => void;
}

export const ThemeSwitcher: React.FC<Props> = ({ themeMode, resolvedDark, onChange }) => {
  const { t } = useI18n();

  return (
    <SegmentedControl
      size="xs"
      value={themeMode}
      onValueChange={(next) => {
        if (next === 'system' || next === 'light' || next === 'dark') {
          onChange(next);
        }
      }}
      aria-label={t('nav.theme_aria')}
      data-testid="theme-switcher"
      data-theme={resolvedDark ? 'dark' : 'light'}
      data-theme-mode={themeMode}
      className="window-no-drag"
    >
      <TooltipLabel content={t('nav.theme_system')} side="bottom">
        <SegmentedControlItem
          value="system"
          aria-label={t('nav.theme_system')}
          data-testid="theme-option-system"
          className="px-1.5"
        >
          <HugeiconsIcon icon={ComputerIcon} strokeWidth={2} className="size-3.5" />
        </SegmentedControlItem>
      </TooltipLabel>
      <TooltipLabel content={t('nav.theme_light_mode')} side="bottom">
        <SegmentedControlItem
          value="light"
          aria-label={t('nav.theme_light_mode')}
          data-testid="theme-option-light"
          className="px-1.5"
        >
          <HugeiconsIcon icon={Sun03Icon} strokeWidth={2} className="size-3.5" />
        </SegmentedControlItem>
      </TooltipLabel>
      <TooltipLabel content={t('nav.theme_dark_mode')} side="bottom">
        <SegmentedControlItem
          value="dark"
          aria-label={t('nav.theme_dark_mode')}
          data-testid="theme-option-dark"
          className="px-1.5"
        >
          <HugeiconsIcon icon={Moon02Icon} strokeWidth={2} className="size-3.5" />
        </SegmentedControlItem>
      </TooltipLabel>
    </SegmentedControl>
  );
};
