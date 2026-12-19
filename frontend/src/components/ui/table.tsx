import * as React from 'react';
import { cn } from 'cn';

import { StickyHorizontalScrollBar } from '@/components/ui/scroll-area';

function Table({
  className,
  containerClassName,
  stickySurface = 'background',
  ...props
}: React.ComponentProps<'table'> & {
  containerClassName?: string;
  stickySurface?: 'background' | 'card';
}) {
  const hostRef = React.useRef<HTMLDivElement | null>(null);
  const [containerEl, setContainerEl] = React.useState<HTMLDivElement | null>(null);
  const managesHorizontalScroll =
    !containerClassName || !containerClassName.includes('overflow-visible');

  if (!managesHorizontalScroll) {
    return (
      <div
        data-slot="table-container"
        className={cn('relative w-full overflow-x-auto', containerClassName)}
      >
        <table
          data-slot="table"
          className={cn('w-full caption-bottom text-xs', className)}
          {...props}
        />
      </div>
    );
  }

  return (
    <div ref={hostRef} data-slot="table-host" className="relative w-full">
      <div
        ref={setContainerEl}
        data-slot="table-container"
        className={cn('noone-scroll-viewport relative w-full overflow-x-auto', containerClassName)}
      >
        <table
          data-slot="table"
          className={cn('w-full caption-bottom text-xs', className)}
          {...props}
        />
      </div>
      <StickyHorizontalScrollBar
        targetElement={containerEl}
        hostRef={hostRef}
        surface={stickySurface}
      />
    </div>
  );
}

function TableHeader({ className, ...props }: React.ComponentProps<'thead'>) {
  return <thead data-slot="table-header" className={cn('[&_tr]:border-b', className)} {...props} />;
}

function TableBody({ className, ...props }: React.ComponentProps<'tbody'>) {
  return (
    <tbody
      data-slot="table-body"
      className={cn('[&_tr:last-child]:border-0', className)}
      {...props}
    />
  );
}

function TableFooter({ className, ...props }: React.ComponentProps<'tfoot'>) {
  return (
    <tfoot
      data-slot="table-footer"
      className={cn('border-t bg-muted/50 font-medium [&>tr]:last:border-b-0', className)}
      {...props}
    />
  );
}

function TableRow({ className, ...props }: React.ComponentProps<'tr'>) {
  return (
    <tr
      data-slot="table-row"
      className={cn(
        'border-b transition-colors hover:bg-muted/50 has-aria-expanded:bg-muted/50 data-[state=selected]:bg-muted',
        className
      )}
      {...props}
    />
  );
}

type TableAlignment = 'start' | 'end';

const tableAlignmentClass: Record<TableAlignment, string> = {
  start: 'text-start',
  end: 'text-end',
};

function TableHead({
  className,
  align = 'start',
  ...props
}: Omit<React.ComponentProps<'th'>, 'align'> & { align?: TableAlignment }) {
  return (
    <th
      data-slot="table-head"
      className={cn(
        'h-10 px-2 align-middle font-medium whitespace-nowrap text-foreground [&:has([role=checkbox])]:pr-0',
        tableAlignmentClass[align],
        className
      )}
      {...props}
    />
  );
}

function TableCell({
  className,
  align = 'start',
  ...props
}: Omit<React.ComponentProps<'td'>, 'align'> & { align?: TableAlignment }) {
  return (
    <td
      data-slot="table-cell"
      className={cn(
        'p-2 align-middle whitespace-nowrap [&:has([role=checkbox])]:pr-0',
        tableAlignmentClass[align],
        className
      )}
      {...props}
    />
  );
}

function TableCaption({ className, ...props }: React.ComponentProps<'caption'>) {
  return (
    <caption
      data-slot="table-caption"
      className={cn('mt-4 text-xs text-muted-foreground', className)}
      {...props}
    />
  );
}

export { Table, TableHeader, TableBody, TableFooter, TableHead, TableRow, TableCell, TableCaption };
