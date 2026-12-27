import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Add01Icon,
  ArrowDown01Icon,
  Cancel01Icon,
  CodeIcon,
  PencilEdit01Icon,
  RefreshIcon,
  Table01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import type { AppError } from '@/api';
import { formatConnectionSummary, getEngineMeta } from '@/components/database/dbUtils';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { ScrollArea } from '@/components/ui/scroll-area';
import { useI18n } from '@/lib/i18n';
import type { DatabaseConnection, DatabaseSession, DatabaseWorkspaceTab } from '@/types';

interface DatabaseTabStripProps {
  tabs: DatabaseWorkspaceTab[];
  activeTabId: string | null;
  dirtyTabIds: ReadonlySet<string>;
  connectionError: AppError | null;
  session: DatabaseSession | null;
  activeConnection: DatabaseConnection | null;
  connecting: boolean;
  offlineCachedMode: boolean;
  onActivateTab: (tab: DatabaseWorkspaceTab) => void;
  onPinTab: (tabId: string) => void;
  onRequestCloseTab: (tabId: string) => void;
  onNewQueryTab: () => void;
  onCloseCleanTabs: (keepTabId?: string | null) => void;
  onReconnectDatabase: () => void;
  onEditConnection: (conn: DatabaseConnection) => void;
}

export const DatabaseTabStrip: React.FC<DatabaseTabStripProps> = ({
  tabs,
  activeTabId,
  dirtyTabIds,
  connectionError,
  session,
  activeConnection,
  connecting,
  offlineCachedMode,
  onActivateTab,
  onPinTab,
  onRequestCloseTab,
  onNewQueryTab,
  onCloseCleanTabs,
  onReconnectDatabase,
  onEditConnection,
}) => {
  const { t } = useI18n();

  return (
    <>
      <ScrollArea
        orientation="horizontal"
        variant="compact"
        data-testid="db-tab-strip"
        className="h-9 shrink-0 border-b border-border bg-muted/20"
        viewportClassName="flex h-full items-center gap-1 px-2"
      >
        {tabs.map((tb) => {
          const isActive = tb.id === activeTabId;
          const isDirty = dirtyTabIds.has(tb.id);
          return (
            <div
              key={tb.id}
              data-testid={`db-workspace-tab-${tb.id}`}
              className={cn(
                'group inline-flex h-7 max-w-48 shrink-0 items-center gap-1 rounded-md border px-2 text-xs transition-colors',
                isActive
                  ? 'border-border bg-background font-medium text-foreground shadow-xs'
                  : 'border-transparent text-muted-foreground hover:bg-muted/60 hover:text-foreground'
              )}
            >
              <button
                type="button"
                className="flex min-w-0 flex-1 items-center gap-1 text-left"
                onClick={() => onActivateTab(tb)}
                onDoubleClick={() => {
                  if (!tb.pinned) {
                    onPinTab(tb.id);
                  }
                }}
              >
                <HugeiconsIcon
                  icon={tb.kind === 'table' ? Table01Icon : CodeIcon}
                  strokeWidth={2}
                  className="size-3 shrink-0 text-muted-foreground"
                />
                <span className={cn('truncate font-mono text-xs', !tb.pinned && 'italic')}>
                  {tb.title}
                </span>
                {isDirty && (
                  <span
                    aria-hidden="true"
                    className="size-2 shrink-0 rounded-full bg-status-warn"
                  />
                )}
              </button>
              <button
                type="button"
                aria-label={t('common.close')}
                data-testid={`db-close-tab-${tb.id}`}
                onClick={() => onRequestCloseTab(tb.id)}
                className="shrink-0 rounded-sm text-muted-foreground hover:text-foreground"
              >
                <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-3" />
              </button>
            </div>
          );
        })}

        <Button
          type="button"
          size="icon-xs"
          variant="ghost"
          aria-label={t('db.new_query_tab')}
          data-testid="db-new-query-tab-btn"
          onClick={onNewQueryTab}
        >
          <HugeiconsIcon icon={Add01Icon} strokeWidth={2} />
        </Button>

        {tabs.length > 0 && (
          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <Button
                  type="button"
                  size="icon-xs"
                  variant="ghost"
                  aria-label={t('db.tabs_actions_aria')}
                  data-testid="db-tabs-actions-btn"
                  className="ml-auto shrink-0"
                />
              }
            >
              <HugeiconsIcon icon={ArrowDown01Icon} strokeWidth={2} />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" data-testid="db-tabs-actions-menu">
              {activeTabId && tabs.length > 1 && (
                <DropdownMenuItem
                  data-testid="db-close-other-tabs-btn"
                  onClick={() => onCloseCleanTabs(activeTabId)}
                >
                  {t('db.close_other_tabs')}
                </DropdownMenuItem>
              )}
              <DropdownMenuItem
                data-testid="db-close-all-tabs-btn"
                onClick={() => onCloseCleanTabs(null)}
              >
                {t('db.close_all_tabs')}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        )}
      </ScrollArea>

      {connectionError && !session && activeConnection && !connecting && !offlineCachedMode && (
        <div
          className="flex shrink-0 flex-col gap-3 border-b border-border bg-background p-4"
          data-testid="db-connection-error-banner"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2 text-xs">
              <Badge variant="secondary" className="h-5 px-2 font-mono text-3xs">
                <span>{getEngineMeta(activeConnection.engine).shortLabel}</span>
              </Badge>
              <span className="font-medium text-foreground">{activeConnection.name}</span>
              <span className="font-mono text-muted-foreground">
                {formatConnectionSummary(activeConnection)}
              </span>
            </div>
            <div className="flex items-center gap-2">
              <Button
                type="button"
                size="xs"
                variant="default"
                data-testid="db-workspace-reconnect-btn"
                onClick={onReconnectDatabase}
              >
                <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                {t('db.reconnect_database')}
              </Button>
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="db-workspace-edit-conn-btn"
                onClick={() => onEditConnection(activeConnection)}
              >
                <HugeiconsIcon icon={PencilEdit01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('db.edit_connection')}
              </Button>
            </div>
          </div>
          <ErrorFeedbackPanel error={connectionError} showTechnicalDetails />
        </div>
      )}
    </>
  );
};
