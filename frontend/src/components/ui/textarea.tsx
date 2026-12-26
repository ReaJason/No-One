import * as React from 'react';
import { cn } from 'cn';

import { useFieldControl } from '@/components/ui/field';
import { ScrollBarOverlay } from '@/components/ui/scroll-area';

function Textarea({
  className,
  id,
  'aria-describedby': ariaDescribedBy,
  ...props
}: React.ComponentProps<'textarea'>) {
  const { id: resolvedId, describedBy } = useFieldControl({
    id,
    describedBy: ariaDescribedBy,
    mode: 'htmlFor',
  });
  const [el, setEl] = React.useState<HTMLTextAreaElement | null>(null);
  const fillsFlex = typeof className === 'string' && className.includes('flex-1');

  return (
    <div className={cn('noone-scroll-host relative flex w-full', fillsFlex && 'min-h-0 flex-1')}>
      <textarea
        ref={setEl}
        id={resolvedId}
        data-slot="textarea"
        aria-describedby={describedBy}
        className={cn(
          'noone-scroll-viewport flex field-sizing-content min-h-16 w-full rounded-md border border-input bg-transparent py-2 pr-4 pl-3 text-xs transition-colors outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-1 focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:bg-input/50 disabled:opacity-50 aria-invalid:border-destructive aria-invalid:ring-1 aria-invalid:ring-destructive/20 md:text-xs dark:bg-input/30 dark:disabled:bg-input/80 dark:aria-invalid:border-destructive/50 dark:aria-invalid:ring-destructive/40',
          className
        )}
        {...props}
      />
      <ScrollBarOverlay targetElement={el} orientation="vertical" />
    </div>
  );
}

export { Textarea };
