import { HugeiconsIcon } from '@hugeicons/react';
import { Copy01Icon } from '@hugeicons/core-free-icons';

import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';

export function ContainerDetailRow({
  label,
  value,
  onCopy,
  copyLabel,
}: {
  label: string;
  value: string;
  onCopy?: () => void;
  copyLabel?: string;
}) {
  return (
    <div className="flex flex-col gap-1 border-b border-border/60 pb-2">
      <div className="flex items-center justify-between gap-2">
        <span className="text-xs text-muted-foreground">{label}</span>
        {onCopy && (
          <Button size="icon-sm" variant="ghost" aria-label={copyLabel} onClick={onCopy}>
            <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-3" />
          </Button>
        )}
      </div>
      <span className="break-all font-mono text-xs text-foreground select-text">{value}</span>
    </div>
  );
}

export function ContainerDetailList({ label, items }: { label: string; items: readonly string[] }) {
  return (
    <div className="flex flex-col gap-1 border-b border-border/60 pb-2">
      <span className="text-xs text-muted-foreground">{label}</span>
      <div className="flex flex-wrap gap-1">
        {items.map((item) => (
          <Badge
            key={item}
            variant="outline"
            className="h-auto min-h-5 max-w-full py-1 font-mono text-xs break-all whitespace-normal select-text"
          >
            {item}
          </Badge>
        ))}
      </div>
    </div>
  );
}
