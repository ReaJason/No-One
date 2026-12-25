import React, { useMemo, useState } from 'react';

import { ScrollArea } from '@/components/ui/scroll-area';

interface LazyRawJsonDetailsProps {
  data: unknown;
  label: string;
  testId: string;
}

export const LazyRawJsonDetails = React.memo(function LazyRawJsonDetails({
  data,
  label,
  testId,
}: LazyRawJsonDetailsProps) {
  const [open, setOpen] = useState(false);

  const formatted = useMemo(() => (open ? JSON.stringify(data, null, 2) : ''), [data, open]);

  return (
    <details
      open={open}
      onToggle={(ev) => setOpen(ev.currentTarget.open)}
      className="rounded-md border border-border bg-muted/20 p-2"
      data-testid={testId}
    >
      <summary className="cursor-pointer text-xs text-muted-foreground">{label}</summary>
      {open && (
        <ScrollArea
          as="pre"
          className="mt-2 max-h-56"
          viewportClassName="pr-4 font-mono text-caption whitespace-pre-wrap break-all text-foreground select-text"
          padContent={false}
        >
          {formatted}
        </ScrollArea>
      )}
    </details>
  );
});
