import React, { memo, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { ArrowDown01Icon, ArrowRight01Icon, Copy01Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import {
  hasJsonTreeDescendantMatch,
  matchesJsonTreeNode,
  resolveJsonTreeNodeExpanded,
  type JsonTreeExpandCommand,
  type JsonTreeNodeOverride,
} from '@/components/http-repeater/jsonTreeState';
import { Button } from '@/components/ui/button';
import {
  ScrollArea,
  collectDomSearchMatches,
  scrollElementIntoViewport,
  type ScrollSearchMatch,
} from '@/components/ui/scroll-area';
import { pushToast } from '@/components/ui/toast';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';

interface JsonTreeViewProps {
  data: unknown;
  searchQuery?: string;
  activeMatchIndex?: number;
  onActiveMatchChange?: (index: number) => void;
  onMatchCountChange?: (count: number) => void;
}

interface NodeProps {
  name?: string;
  value: unknown;
  path: string;
  depth: number;
  expandCommand: JsonTreeExpandCommand;
  searchLower: string;
  copyLabel: string;
  onCopy: (text: string) => void;
}

const JsonTreeNode: React.FC<NodeProps> = memo(function JsonTreeNode({
  name,
  value,
  path,
  depth,
  expandCommand,
  searchLower,
  copyLabel,
  onCopy,
}: NodeProps) {
  const [override, setOverride] = useState<JsonTreeNodeOverride | null>(null);

  const isArray = Array.isArray(value);
  const isObject = value !== null && typeof value === 'object' && !isArray;
  const isContainer = isArray || isObject;
  const isHit = matchesJsonTreeNode(value, name, searchLower);

  const hasDescendantMatch = useMemo(
    () => (isContainer && searchLower ? hasJsonTreeDescendantMatch(value, searchLower) : false),
    [isContainer, searchLower, value]
  );

  const expanded = resolveJsonTreeNodeExpanded({
    depth,
    command: expandCommand,
    searchLower,
    hasDescendantMatch,
    override,
  });

  const entries = useMemo(() => {
    if (isArray) {
      return (value as unknown[]).map((v, idx) => ({
        key: String(idx),
        val: v,
        childPath: `${path}[${idx}]`,
      }));
    }
    if (isObject) {
      return Object.entries(value as Record<string, unknown>).map(([k, v]) => ({
        key: k,
        val: v,
        childPath: path ? `${path}.${k}` : k,
      }));
    }
    return [];
  }, [isArray, isObject, path, value]);

  if (!isContainer) {
    let valueClass = 'text-foreground';
    let formatted: string;
    if (value === null) {
      valueClass = 'text-muted-foreground italic';
      formatted = 'null';
    } else if (typeof value === 'string') {
      valueClass = 'text-status-ok';
      formatted = JSON.stringify(value);
    } else if (typeof value === 'number') {
      valueClass = 'text-primary';
      formatted = String(value);
    } else if (typeof value === 'boolean') {
      valueClass = 'text-status-warn';
      formatted = String(value);
    } else {
      formatted = JSON.stringify(value) ?? '';
    }

    return (
      <div
        data-scroll-match={isHit ? 'true' : undefined}
        data-scroll-match-context={isHit ? 'true' : undefined}
        data-scroll-match-path={path}
        className={cn(
          'group flex items-start gap-2 rounded-sm px-2 py-0 font-mono text-xs leading-6 hover:bg-muted/50',
          isHit && 'bg-status-warn-subtle'
        )}
      >
        {name !== undefined && (
          <span className="shrink-0 text-foreground/80">
            <span className="font-medium text-primary/90">{JSON.stringify(name)}</span>
            <span className="text-muted-foreground">:</span>
          </span>
        )}
        <span className={cn('min-w-0 break-all whitespace-pre-wrap', valueClass)}>{formatted}</span>
        <button
          type="button"
          className="ml-auto shrink-0 rounded-xs text-muted-foreground opacity-0 transition-opacity group-hover:opacity-100 hover:text-foreground focus-visible:opacity-100 focus-visible:ring-1 focus-visible:ring-ring/50 focus-visible:outline-none"
          onClick={() => onCopy(typeof value === 'string' ? value : formatted)}
          aria-label={copyLabel}
        >
          <HugeiconsIcon icon={Copy01Icon} size={12} strokeWidth={2} />
        </button>
      </div>
    );
  }

  const openBracket = isArray ? '[' : '{';
  const closeBracket = isArray ? ']' : '}';

  const toggleExpanded = (nextExpanded: boolean) => {
    setOverride({
      gen: expandCommand.gen,
      searchLower,
      expanded: nextExpanded,
    });
  };

  return (
    <div className="font-mono text-xs leading-6">
      <div
        data-scroll-match={isHit ? 'true' : undefined}
        data-scroll-match-context={isHit ? 'true' : undefined}
        data-scroll-match-path={path}
        className={cn(
          'group flex items-center gap-1 rounded-sm px-1 hover:bg-muted/50',
          isHit && 'bg-status-warn-subtle'
        )}
      >
        <button
          type="button"
          className="inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-xs text-muted-foreground hover:text-foreground"
          onClick={() => toggleExpanded(!expanded)}
          aria-expanded={expanded}
        >
          <HugeiconsIcon
            icon={expanded ? ArrowDown01Icon : ArrowRight01Icon}
            size={12}
            strokeWidth={2}
          />
        </button>
        {name !== undefined && (
          <span className="shrink-0">
            <span className="font-medium text-primary/90">{JSON.stringify(name)}</span>
            <span className="text-muted-foreground">: </span>
          </span>
        )}
        <span className="text-muted-foreground">{openBracket}</span>
        {!expanded && (
          <>
            <button
              type="button"
              className="px-1 text-muted-foreground hover:text-foreground"
              onClick={() => toggleExpanded(true)}
            >
              {isArray ? `${entries.length} items` : `${entries.length} keys`}
            </button>
            <span className="text-muted-foreground">{closeBracket}</span>
          </>
        )}
        <button
          type="button"
          className="ml-auto shrink-0 rounded-xs text-muted-foreground opacity-0 transition-opacity group-hover:opacity-100 hover:text-foreground focus-visible:opacity-100 focus-visible:ring-1 focus-visible:ring-ring/50 focus-visible:outline-none"
          onClick={() => onCopy(JSON.stringify(value, null, 2))}
          aria-label={copyLabel}
        >
          <HugeiconsIcon icon={Copy01Icon} size={12} strokeWidth={2} />
        </button>
      </div>

      {expanded && (
        <div className="ml-4 border-l border-border/60 pl-2">
          {entries.map((entry) => (
            <JsonTreeNode
              key={entry.childPath}
              name={isArray ? undefined : entry.key}
              value={entry.val}
              path={entry.childPath}
              depth={depth + 1}
              expandCommand={expandCommand}
              searchLower={searchLower}
              copyLabel={copyLabel}
              onCopy={onCopy}
            />
          ))}
          <div className="px-1 text-muted-foreground">{closeBracket}</div>
        </div>
      )}
    </div>
  );
});

export const JsonTreeView: React.FC<JsonTreeViewProps> = ({
  data,
  searchQuery = '',
  activeMatchIndex = 0,
  onActiveMatchChange,
  onMatchCountChange,
}) => {
  const { t } = useI18n();
  const searchLower = searchQuery.trim().toLowerCase();
  const viewportRef = useRef<HTMLDivElement | null>(null);
  const [scrollMatches, setScrollMatches] = useState<ScrollSearchMatch[]>([]);
  const [expandCommand, setExpandCommand] = useState<JsonTreeExpandCommand>({
    gen: 0,
    mode: 'default',
    appliedSearch: '',
  });

  useEffect(() => {
    const vp = viewportRef.current;
    if (!vp || !searchLower) {
      setScrollMatches([]);
      onMatchCountChange?.(0);
      return;
    }

    const collect = () => {
      const totalMatches = vp.querySelectorAll('[data-scroll-match="true"]').length;
      const next = collectDomSearchMatches(
        vp,
        '[data-scroll-match="true"]',
        activeMatchIndex,
        (idx) => onActiveMatchChange?.(idx),
        (el) => el.getAttribute('data-scroll-match-path') ?? undefined
      );
      setScrollMatches(next);
      onMatchCountChange?.(totalMatches);
    };

    const rafId = requestAnimationFrame(collect);
    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(collect);
      ro.observe(vp);
      if (vp.firstElementChild) ro.observe(vp.firstElementChild);
    }
    return () => {
      cancelAnimationFrame(rafId);
      ro?.disconnect();
    };
  }, [data, searchLower, expandCommand, activeMatchIndex, onActiveMatchChange, onMatchCountChange]);

  useEffect(() => {
    const vp = viewportRef.current;
    if (!vp || !searchLower) return;
    const hits = vp.querySelectorAll<HTMLElement>('[data-scroll-match="true"]');
    if (hits.length === 0) return;
    const clampedIdx = Math.max(0, Math.min(activeMatchIndex, hits.length - 1));
    scrollElementIntoViewport(vp, hits[clampedIdx], { targetFraction: 0.35, durationMs: 420 });
  }, [activeMatchIndex, searchLower]);

  const handleCopy = (text: string) => {
    void copyText(text).then((ok) => {
      pushToast(ok ? t('common.copied') : t('common.copy_failed'), ok ? 'success' : 'error');
    });
  };

  return (
    <div
      className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden"
      data-testid="http-repeater-json-tree"
    >
      <div className="flex shrink-0 items-center gap-2">
        <Button
          type="button"
          variant="outline"
          size="sm"
          data-testid="http-repeater-json-expand-all"
          onClick={() =>
            setExpandCommand((prev) => ({
              gen: prev.gen + 1,
              mode: 'expand_all',
              appliedSearch: searchLower,
            }))
          }
        >
          {t('repeater.json_expand_all')}
        </Button>
        <Button
          type="button"
          variant="outline"
          size="sm"
          data-testid="http-repeater-json-collapse-all"
          onClick={() =>
            setExpandCommand((prev) => ({
              gen: prev.gen + 1,
              mode: 'collapse_all',
              appliedSearch: searchLower,
            }))
          }
        >
          {t('repeater.json_collapse_all')}
        </Button>
      </div>
      <ScrollArea
        orientation="both"
        className="min-h-0 flex-1 rounded-md border border-border/70 bg-muted/20"
        viewportRef={viewportRef}
        viewportClassName="p-3 pr-4 pb-4 select-text"
        padContent={false}
        searchMatches={scrollMatches}
      >
        <JsonTreeNode
          value={data}
          path="$"
          depth={0}
          expandCommand={expandCommand}
          searchLower={searchLower}
          copyLabel={t('common.copy')}
          onCopy={handleCopy}
        />
      </ScrollArea>
    </div>
  );
};
