import { cn } from 'cn';
import { HugeiconsIcon } from '@hugeicons/react';
import { Loading03Icon } from '@hugeicons/core-free-icons';
import { useI18n } from '@/lib/i18n';

function Spinner({
  className,
  strokeWidth = 2,
  ...props
}: Omit<React.ComponentProps<'svg'>, 'strokeWidth'> & { strokeWidth?: number }) {
  const { t } = useI18n();
  // Omit fixed size-4 for button inline icons so Button size variants control SVG dimensions uniformly.
  const isInlineIcon = 'data-icon' in props;
  return (
    <HugeiconsIcon
      icon={Loading03Icon}
      strokeWidth={strokeWidth}
      data-slot="spinner"
      role="status"
      aria-label={t('common.loading_label')}
      className={cn(!isInlineIcon && 'size-4', 'animate-spin', className)}
      {...props}
    />
  );
}

export { Spinner };
