import * as React from 'react';
import { cn } from 'cn';

import { useI18n } from '@/lib/i18n';

interface SkipLinkProps extends Omit<React.ComponentProps<'a'>, 'href'> {
  targetId?: string;
  label?: string;
}

export function SkipLink({
  targetId = 'main-content',
  label,
  className,
  onClick,
  ...props
}: SkipLinkProps) {
  const { t } = useI18n();
  const resolvedLabel = label ?? t('nav.skip_to_main');

  const handleClick = (event: React.MouseEvent<HTMLAnchorElement>) => {
    onClick?.(event);
    if (event.defaultPrevented) return;
    const target = document.getElementById(targetId);
    if (target) {
      event.preventDefault();
      target.focus();
    }
  };

  return (
    <a
      href={`#${targetId}`}
      data-testid="skip-link"
      onClick={handleClick}
      className={cn(
        'sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:inline-flex focus:items-center focus:rounded-md focus:bg-primary focus:px-3 focus:py-2 focus:text-xs focus:font-medium focus:text-primary-foreground focus:shadow-md focus:ring-2 focus:ring-ring focus:ring-offset-2 focus:ring-offset-background focus:outline-none',
        className
      )}
      {...props}
    >
      {resolvedLabel}
    </a>
  );
}
