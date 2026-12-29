import type { ReactNode } from 'react';
import { HugeiconsIcon, type IconSvgElement } from '@hugeicons/react';

import { ZhHeadingText } from '@/components/ui/zh-heading-text';

interface ToolPageHeaderProps {
  icon: IconSvgElement;
  title: string;
  subtitle?: string;
  badges?: ReactNode;
  actions?: ReactNode;
}

export function ToolPageHeader({ icon, title, subtitle, badges, actions }: ToolPageHeaderProps) {
  return (
    <div className="flex shrink-0 flex-wrap items-center justify-between gap-2">
      <div className="min-w-0">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <h2 className="flex items-center gap-2 font-heading text-base font-semibold tracking-tight text-foreground">
            <HugeiconsIcon icon={icon} size={16} strokeWidth={2} className="text-primary" />
            <ZhHeadingText>{title}</ZhHeadingText>
          </h2>
          {badges}
        </div>
        {subtitle && (
          <p className="mt-1 max-w-prose text-xs leading-relaxed font-prose text-pretty text-muted-foreground">
            {subtitle}
          </p>
        )}
      </div>
      {actions && (
        <div className="flex shrink-0 flex-wrap items-center justify-end gap-2">{actions}</div>
      )}
    </div>
  );
}
