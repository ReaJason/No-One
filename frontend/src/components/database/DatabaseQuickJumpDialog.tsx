import React, { useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Add01Icon,
  Bookmark01Icon,
  Database02Icon,
  EyeIcon,
  Search01Icon,
  Table01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { getEngineMeta } from '@/components/database/dbUtils';
import { EmptyState } from '@/components/empty/EmptyState';
import { Badge } from '@/components/ui/badge';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group';
import { ScrollArea } from '@/components/ui/scroll-area';
import { useI18n } from '@/lib/i18n';
import type { DatabaseCatalogItem, DatabaseConnection, DatabaseSavedQuery } from '@/types';

interface Props {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  objects: DatabaseCatalogItem[];
  savedQueries: DatabaseSavedQuery[];
  connections: DatabaseConnection[];
  activeConnectionId: string | null;
  onOpenObject: (obj: DatabaseCatalogItem) => void;
  onOpenSavedQuery: (q: DatabaseSavedQuery) => void;
  onSelectConnection: (connId: string) => void;
  onNewQuery: () => void;
}

interface QuickJumpItem {
  key: string;
  group: 'action' | 'object' | 'query' | 'connection';
  label: string;
  sublabel?: string;
  badge?: string;
  icon: typeof Table01Icon;
  run: () => void;
}

export const DatabaseQuickJumpDialog: React.FC<Props> = ({
  open,
  onOpenChange,
  objects,
  savedQueries,
  connections,
  activeConnectionId,
  onOpenObject,
  onOpenSavedQuery,
  onSelectConnection,
  onNewQuery,
}) => {
  const { t } = useI18n();
  const [query, setQuery] = useState('');
  const [activeIndex, setActiveIndex] = useState(0);
  const listRef = useRef<HTMLDivElement | null>(null);
  const searchInputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!open) {
      setQuery('');
      setActiveIndex(0);
    }
  }, [open]);

  const items = useMemo<QuickJumpItem[]>(() => {
    const q = query.trim().toLowerCase();
    const out: QuickJumpItem[] = [];

    const newQueryLabel = t('db.new_query_tab');
    if (!q || newQueryLabel.toLowerCase().includes(q) || 'sql'.includes(q)) {
      out.push({
        key: 'action:new-query',
        group: 'action',
        label: newQueryLabel,
        icon: Add01Icon,
        run: () => {
          onOpenChange(false);
          onNewQuery();
        },
      });
    }

    for (const obj of objects) {
      if (
        q &&
        !obj.name.toLowerCase().includes(q) &&
        !(obj.schema || '').toLowerCase().includes(q)
      ) {
        continue;
      }
      out.push({
        key: `obj:${obj.schema || ''}:${obj.name}`,
        group: 'object',
        label: obj.name,
        sublabel: obj.schema,
        badge: obj.type,
        icon: obj.type === 'view' ? EyeIcon : Table01Icon,
        run: () => {
          onOpenChange(false);
          onOpenObject(obj);
        },
      });
    }

    for (const sq of savedQueries) {
      if (q && !sq.name.toLowerCase().includes(q) && !sq.sql_text.toLowerCase().includes(q)) {
        continue;
      }
      out.push({
        key: `query:${sq.id}`,
        group: 'query',
        label: sq.name,
        sublabel: sq.sql_text.replace(/\s+/g, ' ').trim(),
        icon: Bookmark01Icon,
        run: () => {
          onOpenChange(false);
          onOpenSavedQuery(sq);
        },
      });
    }

    for (const conn of connections) {
      if (conn.id === activeConnectionId) continue;
      if (q && !conn.name.toLowerCase().includes(q) && !conn.engine.toLowerCase().includes(q)) {
        continue;
      }
      out.push({
        key: `conn:${conn.id}`,
        group: 'connection',
        label: conn.name,
        badge: getEngineMeta(conn.engine).shortLabel,
        icon: Database02Icon,
        run: () => {
          onOpenChange(false);
          onSelectConnection(conn.id);
        },
      });
    }

    return out;
  }, [
    activeConnectionId,
    connections,
    objects,
    onNewQuery,
    onOpenChange,
    onOpenObject,
    onOpenSavedQuery,
    onSelectConnection,
    query,
    savedQueries,
    t,
  ]);

  const safeIdx = items.length > 0 ? Math.min(activeIndex, items.length - 1) : 0;

  useEffect(() => {
    if (!open || items.length === 0) return;
    const el = listRef.current?.querySelector<HTMLElement>(
      `[data-testid="db-quick-jump-item-${safeIdx}"]`
    );
    el?.scrollIntoView({ block: 'nearest' });
  }, [open, safeIdx, items.length]);

  const handleKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.nativeEvent.isComposing || e.key === 'Process') return;
    if (items.length === 0) return;
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      setActiveIndex((safeIdx + 1) % items.length);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      setActiveIndex((safeIdx - 1 + items.length) % items.length);
    } else if (e.key === 'Enter') {
      e.preventDefault();
      items[safeIdx]?.run();
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        scrollable={false}
        initialFocus={searchInputRef}
        className="sm:max-w-lg"
        data-testid="db-quick-jump-dialog"
      >
        <DialogHeader>
          <DialogTitle>{t('db.quick_jump_title')}</DialogTitle>
        </DialogHeader>

        <InputGroup size="sm">
          <InputGroupAddon align="inline-start">
            <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
          </InputGroupAddon>
          <InputGroupInput
            ref={searchInputRef}
            value={query}
            onChange={(e) => {
              setQuery(e.target.value);
              setActiveIndex(0);
            }}
            onKeyDown={handleKeyDown}
            aria-label={t('db.quick_jump_placeholder')}
            placeholder={t('db.quick_jump_placeholder')}
            data-testid="db-quick-jump-input"
          />
        </InputGroup>

        <ScrollArea
          className="max-h-72"
          viewportRef={listRef}
          viewportClassName="flex flex-col gap-1 pr-4"
        >
          {items.length === 0 ? (
            <EmptyState
              size="menu"
              announce
              title={t('db.quick_jump_empty', { query })}
              className="px-3 py-2"
            />
          ) : (
            items.map((item, idx) => {
              const active = idx === safeIdx;
              return (
                <button
                  key={item.key}
                  type="button"
                  data-testid={`db-quick-jump-item-${idx}`}
                  onClick={item.run}
                  className={cn(
                    'flex w-full items-center justify-between gap-2 rounded-md px-2 py-2 text-left text-xs transition-colors hover:bg-muted/60',
                    active && 'bg-accent text-accent-foreground'
                  )}
                >
                  <span className="flex min-w-0 items-center gap-2">
                    <HugeiconsIcon
                      icon={item.icon}
                      strokeWidth={2}
                      className="size-4 shrink-0 text-muted-foreground"
                    />
                    <span className="truncate font-mono font-medium text-foreground">
                      {item.label}
                    </span>
                    {item.sublabel && (
                      <span className="truncate font-mono text-3xs text-muted-foreground">
                        {item.sublabel}
                      </span>
                    )}
                  </span>
                  {item.badge && (
                    <Badge variant="outline" className="h-4 px-1 font-mono text-3xs">
                      <span>{item.badge}</span>
                    </Badge>
                  )}
                </button>
              );
            })
          )}
        </ScrollArea>
      </DialogContent>
    </Dialog>
  );
};
