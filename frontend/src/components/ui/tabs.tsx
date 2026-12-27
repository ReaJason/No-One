'use client';

import * as React from 'react';
import { Tabs as TabsPrimitive } from '@base-ui/react/tabs';
import { cva, type VariantProps } from 'class-variance-authority';
import { cn } from 'cn';

type TabsSize = 'sm' | 'default';

const TabsSizeContext = React.createContext<TabsSize>('sm');

function Tabs({ className, orientation = 'horizontal', ...props }: TabsPrimitive.Root.Props) {
  return (
    <TabsPrimitive.Root
      data-slot="tabs"
      data-orientation={orientation}
      className={cn('group/tabs flex gap-2 data-horizontal:flex-col', className)}
      {...props}
    />
  );
}

const tabsListVariants = cva(
  'group/tabs-list inline-flex w-fit items-center justify-center gap-1 rounded-md p-1 text-muted-foreground group-data-vertical/tabs:h-fit group-data-vertical/tabs:flex-col data-[variant=line]:rounded-none',
  {
    variants: {
      variant: {
        default: 'bg-muted',
        line: 'bg-transparent',
      },
      size: {
        sm: 'group-data-horizontal/tabs:min-h-(--control-h-md)',
        default: 'group-data-horizontal/tabs:min-h-(--control-h-lg)',
      },
    },
    defaultVariants: {
      variant: 'default',
      size: 'sm',
    },
  }
);

const tabsTriggerVariants = cva(
  "relative inline-flex flex-1 items-center justify-center gap-1 rounded-sm border border-transparent font-medium whitespace-nowrap text-foreground/75 transition-colors focus-ring focus-visible:border-ring group-data-vertical/tabs:w-full group-data-vertical/tabs:justify-start group-data-vertical/tabs:py-1 hover:text-foreground disabled:pointer-events-none disabled:opacity-95 has-data-[icon=inline-end]:pr-1 has-data-[icon=inline-start]:pl-1 aria-disabled:pointer-events-none aria-disabled:opacity-95 dark:text-foreground/75 dark:hover:text-foreground [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
  {
    variants: {
      size: {
        sm: 'min-h-(--control-h-xs) px-2 py-0.5 text-2xs',
        default: 'min-h-(--control-h-sm) px-3 py-1 text-xs',
      },
    },
    defaultVariants: {
      size: 'sm',
    },
  }
);

function TabsList({
  className,
  variant = 'default',
  size = 'sm',
  children,
  ...props
}: TabsPrimitive.List.Props & VariantProps<typeof tabsListVariants>) {
  const resolvedSize: TabsSize = size ?? 'sm';
  return (
    <TabsSizeContext.Provider value={resolvedSize}>
      <TabsPrimitive.List
        data-slot="tabs-list"
        data-variant={variant}
        data-size={resolvedSize}
        className={cn(tabsListVariants({ variant, size: resolvedSize }), className)}
        {...props}
      >
        {children}
      </TabsPrimitive.List>
    </TabsSizeContext.Provider>
  );
}

function TabsTrigger({
  className,
  size,
  ...props
}: TabsPrimitive.Tab.Props & VariantProps<typeof tabsTriggerVariants>) {
  const ctxSize = React.useContext(TabsSizeContext);
  const resolvedSize: TabsSize = size ?? ctxSize;
  return (
    <TabsPrimitive.Tab
      data-slot="tabs-trigger"
      data-size={resolvedSize}
      className={cn(
        tabsTriggerVariants({ size: resolvedSize }),
        'group-data-[variant=line]/tabs-list:bg-transparent group-data-[variant=line]/tabs-list:data-active:bg-transparent dark:group-data-[variant=line]/tabs-list:data-active:border-transparent dark:group-data-[variant=line]/tabs-list:data-active:bg-transparent',
        'data-active:bg-background data-active:text-foreground dark:data-active:border-control-border dark:data-active:bg-input/30 dark:data-active:text-foreground',
        'after:absolute after:opacity-0 after:transition-opacity group-data-horizontal/tabs:after:inset-x-0 group-data-horizontal/tabs:after:-bottom-1 group-data-horizontal/tabs:after:border-b-2 group-data-horizontal/tabs:after:border-foreground group-data-vertical/tabs:after:inset-y-0 group-data-vertical/tabs:after:-right-1 group-data-vertical/tabs:after:border-r-2 group-data-vertical/tabs:after:border-foreground group-data-[variant=line]/tabs-list:data-active:after:opacity-100',
        className
      )}
      {...props}
    />
  );
}

function TabsContent({ className, keepMounted, ...props }: TabsPrimitive.Panel.Props) {
  return (
    <TabsPrimitive.Panel
      data-slot="tabs-content"
      keepMounted={keepMounted}
      className={cn('flex-1 text-xs/relaxed outline-none data-hidden:hidden', className)}
      {...props}
    />
  );
}

export { Tabs, TabsList, TabsTrigger, TabsContent, tabsListVariants };
