import React, { useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Add01Icon,
  AlertCircleIcon,
  ArrowDown01Icon,
  ArrowRight01Icon,
  Bookmark01Icon,
  Clock01Icon,
  CodeIcon,
  Delete02Icon,
  EyeIcon,
  RefreshIcon,
  Search01Icon,
  Table01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import type { AppError } from '@/api';
import { EmptyState } from '@/components/empty/EmptyState';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { HairlineList, HairlineListItem } from '@/components/ui/hairline-list';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Skeleton } from '@/components/ui/skeleton';
import { TooltipLabel } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';
import { formatRelativeTime } from '@/lib/time';
import type { DatabaseCatalogItem, DatabaseHistoryEntry, DatabaseSavedQuery } from '@/types';

interface Props {
  width: number;
  loadingCatalog: boolean;
  catalogError?: AppError | null;
  connectionError?: AppError | null;
  objects: DatabaseCatalogItem[];
  savedQueries: DatabaseSavedQuery[];
  history: DatabaseHistoryEntry[];
  activeObjectName?: string;
  offlineCachedMode: boolean;
  onRetryCatalog?: () => void;
  onOpenObject: (obj: DatabaseCatalogItem, pinned: boolean) => void;
  onNewQuery: () => void;
  onOpenSavedQuery: (query: DatabaseSavedQuery) => void;
  onDeleteSavedQuery: (queryId: string) => void;
  onOpenHistoryEntry: (entry: DatabaseHistoryEntry) => void;
  onDeleteHistoryEntry: (entryId: string) => void;
  onClearHistory: () => void;
}

export const DatabaseSidebar: React.FC<Props> = ({
  width,
  loadingCatalog,
  catalogError = null,
  connectionError = null,
  objects,
  savedQueries,
  history,
  activeObjectName,
  offlineCachedMode,
  onRetryCatalog,
  onOpenObject,
  onNewQuery,
  onOpenSavedQuery,
  onDeleteSavedQuery,
  onOpenHistoryEntry,
  onDeleteHistoryEntry,
  onClearHistory,
}) => {
  const { t, locale } = useI18n();
  const [pane, setPane] = useState<'objects' | 'queries'>('objects');
  const [filter, setFilter] = useState('');
  const [tablesExpanded, setTablesExpanded] = useState(true);
  const [viewsExpanded, setViewsExpanded] = useState(true);
  const [routinesExpanded, setRoutinesExpanded] = useState(false);

  const normalizedFilter = filter.trim().toLowerCase();

  const groupedObjects = useMemo(() => {
    const tables: DatabaseCatalogItem[] = [];
    const views: DatabaseCatalogItem[] = [];
    const routines: DatabaseCatalogItem[] = [];
    for (const item of objects) {
      if (normalizedFilter && !item.name.toLowerCase().includes(normalizedFilter)) {
        continue;
      }
      const kind = (item.type || 'table').toLowerCase();
      if (kind === 'view' || kind === 'system_view') {
        views.push(item);
      } else if (
        kind === 'routine' ||
        kind === 'trigger' ||
        kind === 'sequence' ||
        kind === 'function' ||
        kind === 'procedure'
      ) {
        routines.push(item);
      } else {
        tables.push(item);
      }
    }
    return { tables, views, routines };
  }, [normalizedFilter, objects]);

  const filteredSaved = useMemo(() => {
    if (!normalizedFilter) return savedQueries;
    return savedQueries.filter(
      (q) =>
        q.name.toLowerCase().includes(normalizedFilter) ||
        q.sql_text.toLowerCase().includes(normalizedFilter)
    );
  }, [normalizedFilter, savedQueries]);

  const filteredHistory = useMemo(() => {
    if (!normalizedFilter) return history;
    return history.filter(
      (h) =>
        h.sql_text.toLowerCase().includes(normalizedFilter) ||
        (h.connection_name || '').toLowerCase().includes(normalizedFilter)
    );
  }, [history, normalizedFilter]);

  const renderObjectGroup = (
    groupKey: string,
    label: string,
    items: DatabaseCatalogItem[],
    expanded: boolean,
    onToggle: () => void,
    icon: typeof Table01Icon
  ) => {
    return (
      <div className="flex flex-col gap-1" data-testid={`db-sidebar-group-${groupKey}`}>
        <button
          type="button"
          className="flex items-center justify-between gap-2 rounded-md px-2 py-1 text-left text-2xs font-medium text-muted-foreground hover:bg-muted/50 hover:text-foreground"
          onClick={onToggle}
        >
          <span className="flex items-center gap-1">
            <HugeiconsIcon
              icon={expanded ? ArrowDown01Icon : ArrowRight01Icon}
              strokeWidth={2}
              className="size-3 shrink-0"
            />
            <span>{label}</span>
          </span>
          <span className="font-mono text-3xs tabular-nums">{items.length}</span>
        </button>
        {expanded && items.length > 0 && (
          <HairlineList className="divide-y-0">
            {items.map((item) => {
              const isSelected = activeObjectName === item.name;
              return (
                <HairlineListItem
                  key={`${item.schema || ''}:${item.type}:${item.name}`}
                  selected={isSelected}
                >
                  <button
                    type="button"
                    data-testid={`db-sidebar-object-${item.name}`}
                    onClick={() => onOpenObject(item, false)}
                    onDoubleClick={() => onOpenObject(item, true)}
                    className={cn(
                      'flex w-full items-center justify-between gap-2 rounded-md px-2 py-1 text-left text-xs transition-colors hover:bg-muted/60',
                      isSelected
                        ? 'bg-accent text-accent-foreground font-medium'
                        : 'text-foreground'
                    )}
                  >
                    <span className="flex min-w-0 items-center gap-2">
                      <HugeiconsIcon
                        icon={icon}
                        strokeWidth={2}
                        className="size-4 shrink-0 text-muted-foreground"
                      />
                      <span className="truncate font-mono text-xs">{item.name}</span>
                    </span>
                    {item.has_primary_key && (
                      <Badge variant="outline" className="h-4 px-1 font-mono text-3xs">
                        <span>PK</span>
                      </Badge>
                    )}
                  </button>
                </HairlineListItem>
              );
            })}
          </HairlineList>
        )}
      </div>
    );
  };

  return (
    <aside
      style={{ width }}
      data-testid="db-sidebar"
      className="flex min-h-0 shrink-0 flex-col border-r border-border bg-muted/15"
    >
      <div className="flex shrink-0 flex-col gap-2 border-b border-border/70 p-2">
        <div className="flex items-center justify-between gap-2">
          <SegmentedControl
            size="sm"
            value={pane}
            onValueChange={setPane}
            className="flex-1"
            aria-label={t('db.sidebar_mode_aria')}
          >
            <SegmentedControlItem
              value="objects"
              className="flex-1"
              data-testid="db-sidebar-tab-objects"
            >
              {t('db.sidebar_objects')}
            </SegmentedControlItem>
            <SegmentedControlItem
              value="queries"
              className="flex-1"
              data-testid="db-sidebar-tab-queries"
            >
              {t('db.sidebar_queries')}
            </SegmentedControlItem>
          </SegmentedControl>
          <TooltipLabel content={t('db.new_query_tab')} side="bottom">
            <Button
              type="button"
              size="icon-xs"
              variant="ghost"
              aria-label={t('db.new_query_tab')}
              data-testid="db-sidebar-new-query-btn"
              onClick={onNewQuery}
            >
              <HugeiconsIcon icon={Add01Icon} strokeWidth={2} />
            </Button>
          </TooltipLabel>
        </div>

        <InputGroup size="sm">
          <InputGroupAddon align="inline-start">
            <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
          </InputGroupAddon>
          <InputGroupInput
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
            aria-label={
              pane === 'objects'
                ? t('db.filter_objects_placeholder')
                : t('db.filter_queries_placeholder')
            }
            placeholder={
              pane === 'objects'
                ? t('db.filter_objects_placeholder')
                : t('db.filter_queries_placeholder')
            }
            data-testid="db-sidebar-filter-input"
          />
        </InputGroup>
      </div>

      <ScrollArea className="min-h-0 flex-1" viewportClassName="flex flex-col gap-3 p-2 pr-4">
        {pane === 'objects' ? (
          loadingCatalog ? (
            <div className="flex flex-col gap-2 p-1" data-testid="db-sidebar-loading">
              <Skeleton className="h-5 w-24" />
              <Skeleton className="h-6 w-full" />
              <Skeleton className="h-6 w-5/6" />
              <Skeleton className="h-6 w-full" />
              <Skeleton className="h-6 w-4/5" />
            </div>
          ) : connectionError ? (
            <div
              className="flex flex-col gap-2 rounded-md border border-destructive/30 bg-destructive/5 p-3 text-xs"
              data-testid="db-sidebar-connection-error"
            >
              <div className="flex items-start gap-2 font-medium text-destructive">
                <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} className="size-4 shrink-0" />
                <span>{t('db.sidebar_connection_failed')}</span>
              </div>
              <p className="leading-relaxed text-muted-foreground">{connectionError.title}</p>
            </div>
          ) : catalogError ? (
            <div
              className="flex flex-col gap-2 rounded-md border border-destructive/30 bg-destructive/5 p-3 text-xs"
              data-testid="db-sidebar-catalog-error"
            >
              <div className="flex items-start gap-2 font-medium text-destructive">
                <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} className="size-4 shrink-0" />
                <span>{catalogError.title || t('db.sidebar_catalog_error_title')}</span>
              </div>
              <p className="leading-relaxed text-muted-foreground">{catalogError.summary}</p>
              {catalogError.technicalDetail && (
                <p className="break-all font-mono text-3xs text-muted-foreground/90 select-text">
                  {catalogError.technicalDetail}
                </p>
              )}
              {onRetryCatalog && !offlineCachedMode && (
                <div>
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    data-testid="db-sidebar-retry-catalog-btn"
                    onClick={onRetryCatalog}
                  >
                    <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                    {t('common.retry')}
                  </Button>
                </div>
              )}
            </div>
          ) : groupedObjects.tables.length === 0 &&
            groupedObjects.views.length === 0 &&
            groupedObjects.routines.length === 0 ? (
            <EmptyState
              size="row"
              announce
              data-testid="db-sidebar-objects-empty"
              title={
                normalizedFilter
                  ? t('db.sidebar_objects_no_match', { query: filter.trim() })
                  : t('db.sidebar_objects_empty')
              }
            />
          ) : (
            <div className="flex flex-col gap-2">
              {renderObjectGroup(
                'tables',
                t('db.group_tables'),
                groupedObjects.tables,
                tablesExpanded,
                () => setTablesExpanded((v) => !v),
                Table01Icon
              )}
              {renderObjectGroup(
                'views',
                t('db.group_views'),
                groupedObjects.views,
                viewsExpanded,
                () => setViewsExpanded((v) => !v),
                EyeIcon
              )}
              {groupedObjects.routines.length > 0 &&
                renderObjectGroup(
                  'routines',
                  t('db.group_routines'),
                  groupedObjects.routines,
                  routinesExpanded,
                  () => setRoutinesExpanded((v) => !v),
                  CodeIcon
                )}
            </div>
          )
        ) : (
          <div className="flex flex-col gap-4">
            <div className="flex flex-col gap-1" data-testid="db-saved-queries-section">
              <div className="flex items-center justify-between px-2 py-1 text-2xs font-medium text-muted-foreground">
                <span className="flex items-center gap-1">
                  <HugeiconsIcon icon={Bookmark01Icon} strokeWidth={2} className="size-3" />
                  <span>{t('db.saved_queries')}</span>
                </span>
                <span className="font-mono text-3xs tabular-nums">{filteredSaved.length}</span>
              </div>
              {filteredSaved.length === 0 ? (
                <div className="px-2 py-2 text-xs text-muted-foreground">
                  {t('db.no_saved_queries')}
                </div>
              ) : (
                <HairlineList>
                  {filteredSaved.map((q) => (
                    <HairlineListItem key={q.id}>
                      <div className="group flex items-start justify-between gap-1 rounded-md px-2 py-2 hover:bg-muted/60">
                        <button
                          type="button"
                          data-testid={`db-saved-query-${q.id}`}
                          className="flex min-w-0 flex-1 flex-col gap-0 text-left"
                          onClick={() => onOpenSavedQuery(q)}
                        >
                          <span className="truncate text-xs font-medium text-foreground">
                            {q.name}
                          </span>
                          <span className="truncate font-mono text-3xs text-muted-foreground">
                            {q.sql_text.replace(/\s+/g, ' ').trim()}
                          </span>
                        </button>
                        <Button
                          type="button"
                          size="icon-xs"
                          variant="ghost"
                          aria-label={t('common.delete')}
                          data-testid={`db-delete-saved-query-${q.id}`}
                          className="opacity-0 transition-opacity focus-visible:opacity-100 group-hover:opacity-100"
                          onClick={() => onDeleteSavedQuery(q.id)}
                        >
                          <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                        </Button>
                      </div>
                    </HairlineListItem>
                  ))}
                </HairlineList>
              )}
            </div>

            <div className="flex flex-col gap-1" data-testid="db-history-section">
              <div className="flex items-center justify-between px-2 py-1 text-2xs font-medium text-muted-foreground">
                <span className="flex items-center gap-1">
                  <HugeiconsIcon icon={Clock01Icon} strokeWidth={2} className="size-3" />
                  <span>{t('db.query_history')}</span>
                </span>
                <div className="flex items-center gap-2">
                  <span className="font-mono text-3xs tabular-nums">{filteredHistory.length}</span>
                  {history.length > 0 && !offlineCachedMode && (
                    <button
                      type="button"
                      data-testid="db-clear-history-btn"
                      className="text-3xs text-muted-foreground hover:text-destructive"
                      onClick={onClearHistory}
                    >
                      {t('db.clear_history')}
                    </button>
                  )}
                </div>
              </div>
              {filteredHistory.length === 0 ? (
                <div className="px-2 py-2 text-xs text-muted-foreground">{t('db.no_history')}</div>
              ) : (
                <HairlineList>
                  {filteredHistory.map((entry) => {
                    const isErr = entry.status === 'failed';
                    return (
                      <HairlineListItem key={entry.id}>
                        <div className="group flex items-start justify-between gap-1 rounded-md px-2 py-2 hover:bg-muted/60">
                          <button
                            type="button"
                            data-testid={`db-history-entry-${entry.id}`}
                            className="flex min-w-0 flex-1 flex-col gap-1 text-left"
                            onClick={() => onOpenHistoryEntry(entry)}
                          >
                            <span className="flex items-center gap-1">
                              <span
                                aria-hidden="true"
                                className={cn(
                                  'size-2 shrink-0 rounded-full',
                                  isErr ? 'bg-destructive' : 'bg-status-ok'
                                )}
                              />
                              <span className="truncate font-mono text-2xs text-foreground">
                                {entry.sql_text.replace(/\s+/g, ' ').trim()}
                              </span>
                            </span>
                            <span className="flex items-center gap-2 font-mono text-3xs tabular-nums text-muted-foreground">
                              <span>{entry.elapsed_ms ?? 0} ms</span>
                              {entry.row_count !== undefined && (
                                <span>{t('db.rows_short', { count: entry.row_count })}</span>
                              )}
                              <span className="truncate">
                                {formatRelativeTime(entry.executed_at, locale)}
                              </span>
                            </span>
                          </button>
                          {!offlineCachedMode && (
                            <Button
                              type="button"
                              size="icon-xs"
                              variant="ghost"
                              aria-label={t('common.delete')}
                              data-testid={`db-delete-history-${entry.id}`}
                              className="opacity-0 transition-opacity focus-visible:opacity-100 group-hover:opacity-100"
                              onClick={() => onDeleteHistoryEntry(entry.id)}
                            >
                              <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                            </Button>
                          )}
                        </div>
                      </HairlineListItem>
                    );
                  })}
                </HairlineList>
              )}
            </div>
          </div>
        )}
      </ScrollArea>
    </aside>
  );
};
