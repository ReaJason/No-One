import * as React from 'react';
import { cn } from 'cn';

import { StickyHorizontalScrollBar } from '@/components/ui/scroll-area';

type TableDensity = 'default' | 'compact';

interface TableContextValue {
  density: TableDensity;
  fixedLayout: boolean;
}

const TableContext = React.createContext<TableContextValue>({
  density: 'default',
  fixedLayout: false,
});

function Table({
  className,
  containerClassName,
  stickySurface = 'background',
  density = 'default',
  fixedLayout,
  ...props
}: React.ComponentProps<'table'> & {
  containerClassName?: string;
  stickySurface?: 'background' | 'card';
  density?: TableDensity;
  fixedLayout?: boolean;
}) {
  const hostRef = React.useRef<HTMLDivElement | null>(null);
  const [containerEl, setContainerEl] = React.useState<HTMLDivElement | null>(null);
  const managesHorizontalScroll =
    !containerClassName || !containerClassName.includes('overflow-visible');
  const isFixedLayout = fixedLayout ?? Boolean(className?.includes('table-fixed'));
  const contextValue = React.useMemo(
    () => ({ density, fixedLayout: isFixedLayout }),
    [density, isFixedLayout]
  );

  if (!managesHorizontalScroll) {
    return (
      <TableContext.Provider value={contextValue}>
        <div data-slot="table-container" className={cn('relative w-full', containerClassName)}>
          <table
            data-slot="table"
            data-density={density}
            className={cn('w-full caption-bottom text-xs', className)}
            {...props}
          />
        </div>
      </TableContext.Provider>
    );
  }

  return (
    <TableContext.Provider value={contextValue}>
      <div ref={hostRef} data-slot="table-host" className="relative w-full">
        <div
          ref={setContainerEl}
          data-slot="table-container"
          className={cn(
            'noone-scroll-viewport relative w-full overflow-x-auto',
            containerClassName
          )}
        >
          <table
            data-slot="table"
            data-density={density}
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
    </TableContext.Provider>
  );
}

function TableHeader({
  className,
  sticky,
  ...props
}: React.ComponentProps<'thead'> & { sticky?: boolean }) {
  const isSticky = sticky ?? Boolean(className?.split(/\s+/).includes('sticky'));
  return (
    <thead
      data-slot="table-header"
      data-sticky={isSticky ? 'true' : undefined}
      className={cn('[&_tr]:border-b', sticky && 'sticky top-0 z-10', className)}
      {...props}
    />
  );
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

function TableRow({
  className,
  selected,
  onActivate,
  tabIndex,
  onClick,
  onKeyDown,
  'data-state': dataState,
  'aria-selected': ariaSelected,
  ...props
}: React.ComponentProps<'tr'> & {
  selected?: boolean;
  onActivate?: () => void;
  'data-state'?: string;
}) {
  const interactive = typeof onActivate === 'function';
  return (
    <tr
      data-slot="table-row"
      data-state={selected ? 'selected' : dataState}
      aria-selected={selected !== undefined ? selected : ariaSelected}
      tabIndex={tabIndex ?? (interactive ? 0 : undefined)}
      className={cn(
        'border-b transition-colors hover:bg-muted/50 has-aria-expanded:bg-muted/50 data-[state=selected]:bg-muted',
        interactive &&
          'cursor-pointer outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring',
        className
      )}
      onClick={(e) => {
        onClick?.(e);
        if (!e.defaultPrevented && interactive) {
          onActivate();
        }
      }}
      onKeyDown={(e) => {
        onKeyDown?.(e);
        if (
          !e.defaultPrevented &&
          interactive &&
          e.target === e.currentTarget &&
          (e.key === 'Enter' || e.key === ' ')
        ) {
          e.preventDefault();
          onActivate();
        }
      }}
      {...props}
    />
  );
}

type TableAlignment = 'start' | 'center' | 'end';

const tableAlignmentClass: Record<TableAlignment, string> = {
  start: 'text-start',
  center: 'text-center',
  end: 'text-end',
};

function TableHead({
  className,
  align = 'start',
  ...props
}: Omit<React.ComponentProps<'th'>, 'align'> & { align?: TableAlignment }) {
  const { density } = React.useContext(TableContext);
  return (
    <th
      data-slot="table-head"
      className={cn(
        'px-2 align-middle font-medium whitespace-nowrap text-foreground [&:has([role=checkbox])]:pr-0',
        density === 'compact' ? 'h-8' : 'h-10',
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
  const { density, fixedLayout } = React.useContext(TableContext);
  return (
    <td
      data-slot="table-cell"
      className={cn(
        'min-w-0 align-middle [&:has([role=checkbox])]:pr-0',
        fixedLayout
          ? 'whitespace-normal wrap-anywhere'
          : 'whitespace-nowrap has-[.break-all,.break-words,.wrap-anywhere]:whitespace-normal',
        density === 'compact' ? 'px-2 py-1' : 'p-2',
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
