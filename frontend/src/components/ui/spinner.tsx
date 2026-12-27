import { cn } from 'cn';
import { HugeiconsIcon } from '@hugeicons/react';
import { Loading03Icon } from '@hugeicons/core-free-icons';
import { useI18n } from '@/lib/i18n';

function Spinner({
  className,
  strokeWidth = 2,
  decorative,
  ...props
}: Omit<React.ComponentProps<'svg'>, 'strokeWidth'> & {
  strokeWidth?: number;
  decorative?: boolean;
}) {
  const { t } = useI18n();
  // Omit fixed size-4 for button inline icons so Button size variants control SVG dimensions uniformly.
  const isInlineIcon = 'data-icon' in props;
  const isDecorative = decorative ?? isInlineIcon;
  return (
    <HugeiconsIcon
      icon={Loading03Icon}
      strokeWidth={strokeWidth}
      data-slot="spinner"
      role={isDecorative ? undefined : 'status'}
      aria-label={isDecorative ? undefined : t('common.loading_label')}
      aria-hidden={isDecorative ? true : undefined}
      className={cn(!isInlineIcon && 'size-4', 'animate-spin', className)}
      {...props}
    />
  );
}

export { Spinner };
