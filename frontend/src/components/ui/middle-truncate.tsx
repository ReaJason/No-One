import * as React from 'react';
import { cn } from 'cn';

import { TooltipLabel } from '@/components/ui/tooltip';

interface MiddleTruncateProps extends Omit<React.ComponentProps<'span'>, 'children'> {
  text: string;
  tailChars?: number;
  tooltipSide?: 'top' | 'bottom' | 'left' | 'right';
}

// Preserves start and tail segments for long URLs, paths, and IDs while keeping full text in tooltip on overflow.
function MiddleTruncate({
  text,
  tailChars = 18,
  tooltipSide = 'bottom',
  className,
  ...props
}: MiddleTruncateProps) {
  const headRef = React.useRef<HTMLSpanElement | null>(null);

  const shouldSplit = text.length > tailChars + 8;
  const head = shouldSplit ? text.slice(0, text.length - tailChars) : text;
  const tail = shouldSplit ? text.slice(text.length - tailChars) : '';

  const checkOverflow = React.useCallback(() => {
    const el = headRef.current;
    if (!el) return false;
    return el.scrollWidth > el.clientWidth + 1;
  }, []);

  const node = (
    <span
      data-slot="middle-truncate"
      className={cn('inline-flex min-w-0 max-w-full items-baseline overflow-hidden', className)}
      {...props}
    >
      <span ref={headRef} className="min-w-0 truncate">
        {head}
      </span>
      {tail && <span className="shrink-0 whitespace-pre">{tail}</span>}
    </span>
  );

  return (
    <TooltipLabel content={text} side={tooltipSide} shouldOpen={checkOverflow}>
      {node}
    </TooltipLabel>
  );
}

export { MiddleTruncate };
