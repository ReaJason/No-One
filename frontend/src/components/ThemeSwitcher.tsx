import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Moon02Icon, Sun03Icon } from '@hugeicons/core-free-icons';

import { Button } from '@/components/ui/button';
import { TooltipLabel } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';
import type { ThemeMode } from '@/lib/windowSync';

interface Props {
  resolvedDark: boolean;
  onChange: (mode: ThemeMode) => void;
}

export const ThemeSwitcher: React.FC<Props> = ({ resolvedDark, onChange }) => {
  const { t } = useI18n();
  const label = resolvedDark ? t('nav.theme_light') : t('nav.theme_dark');

  return (
    <TooltipLabel content={label} side="bottom">
      <Button
        type="button"
        variant="ghost"
        size="icon-sm"
        aria-label={label}
        aria-pressed={resolvedDark}
        data-testid="theme-switcher"
        data-theme={resolvedDark ? 'dark' : 'light'}
        className="window-no-drag text-muted-foreground hover:text-foreground"
        onClick={() => onChange(resolvedDark ? 'light' : 'dark')}
      >
        <HugeiconsIcon
          icon={resolvedDark ? Sun03Icon : Moon02Icon}
          strokeWidth={2}
          className="size-4"
        />
      </Button>
    </TooltipLabel>
  );
};
