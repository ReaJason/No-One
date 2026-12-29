import React, { useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Add01Icon,
  ArrowDown01Icon,
  CheckmarkCircle02Icon,
  Database02Icon,
  Download01Icon,
  PencilEdit01Icon,
  Plug01Icon,
  Radar01Icon,
  RefreshIcon,
  Search01Icon,
  SidebarLeft01Icon,
  SidebarRight01Icon,
  UndoIcon,
  Wrench01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import {
  formatConnectionSummary,
  getEngineMeta,
  isSingleNamespaceDatabaseEngine,
} from '@/components/database/dbUtils';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Separator } from '@/components/ui/separator';
import { Spinner } from '@/components/ui/spinner';
import { TooltipGroup, TooltipLabel } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';
import type { DatabaseCapabilities, DatabaseConnection, DatabaseSession } from '@/types';

interface Props {
  connections: DatabaseConnection[];
  activeConnection: DatabaseConnection | null;
  session: DatabaseSession | null;
  capabilities: DatabaseCapabilities | null;
  connecting: boolean;
  disconnected?: boolean;
  offlineCachedMode: boolean;
  databases: string[];
  schemas: string[];
  activeDatabase: string;
  activeSchema: string;
  sidebarOpen: boolean;
  inspectorOpen: boolean;
  activeExportCount: number;
  txBusy: boolean;
  exportPopoverContent: React.ReactNode;
  exportPopoverOpen: boolean;
  onExportPopoverOpenChange: (open: boolean) => void;
  onSelectConnection: (connId: string) => void;
  onCreateConnection: () => void;
  onEditConnection: (conn: DatabaseConnection) => void;
  onSelectDatabase: (db: string) => void;
  onSelectSchema: (schema: string) => void;
  onRefreshCatalog: () => void;
  onReconnectDatabase?: () => void;
  onToggleSidebar: () => void;
  onToggleInspector: () => void;
  onOpenQuickJump: () => void;
  onOpenSiteInspector: () => void;
  onOpenDiagnostics: () => void;
  onTransactionOp: (op: 'begin' | 'commit' | 'rollback') => void;
}

export const DatabaseContextBar: React.FC<Props> = ({
  connections,
  activeConnection,
  session,
  capabilities,
  connecting,
  disconnected = false,
  offlineCachedMode,
  databases,
  schemas,
  activeDatabase,
  activeSchema,
  sidebarOpen,
  inspectorOpen,
  activeExportCount,
  txBusy,
  exportPopoverContent,
  exportPopoverOpen,
  onExportPopoverOpenChange,
  onSelectConnection,
  onCreateConnection,
  onEditConnection,
  onSelectDatabase,
  onSelectSchema,
  onRefreshCatalog,
  onReconnectDatabase,
  onToggleSidebar,
  onToggleInspector,
  onOpenQuickJump,
  onOpenSiteInspector,
  onOpenDiagnostics,
  onTransactionOp,
}) => {
  const { t } = useI18n();
  const [connSearch, setConnSearch] = useState('');

  const filteredConnections = useMemo(() => {
    const q = connSearch.trim().toLowerCase();
    if (!q) return connections;
    return connections.filter(
      (c) =>
        c.name.toLowerCase().includes(q) ||
        c.engine.toLowerCase().includes(q) ||
        formatConnectionSummary(c).toLowerCase().includes(q)
    );
  }, [connSearch, connections]);

  const engineMeta = activeConnection ? getEngineMeta(activeConnection.engine) : null;
  const isStateful = session?.mode === 'stateful';
  const canInteractiveTx = Boolean(capabilities?.transactions_interactive && isStateful);
  const txFailed = session?.transaction === 'failed';
  const inTx = session?.transaction === 'active' || txFailed;
  const isConnected = Boolean(session);
  const showSchemaSelect = Boolean(
    activeConnection &&
    schemas.length > 0 &&
    !isSingleNamespaceDatabaseEngine(activeConnection.engine)
  );
  const effectiveDatabase =
    databases.length > 0
      ? databases.includes(activeDatabase)
        ? activeDatabase
        : activeConnection?.database && databases.includes(activeConnection.database)
          ? activeConnection.database
          : databases[0]
      : activeDatabase || activeConnection?.database || '';
  const effectiveSchema =
    schemas.length > 0
      ? schemas.includes(activeSchema)
        ? activeSchema
        : schemas[0]
      : activeSchema;

  return (
    <div
      data-testid="db-context-bar"
      className="flex h-9 shrink-0 items-center justify-between gap-2 border-b border-border bg-background/95 px-2"
    >
      <div className="flex min-w-0 items-center gap-2">
        <TooltipGroup side="bottom" sideOffset={4} className="flex items-center gap-1">
          <TooltipLabel content={t('db.toggle_sidebar')}>
            <Button
              type="button"
              size="icon-xs"
              variant={sidebarOpen ? 'secondary' : 'ghost'}
              aria-label={t('db.toggle_sidebar')}
              data-testid="db-toggle-sidebar-btn"
              onClick={onToggleSidebar}
            >
              <HugeiconsIcon icon={SidebarLeft01Icon} strokeWidth={2} />
            </Button>
          </TooltipLabel>
        </TooltipGroup>

        <DropdownMenu
          onOpenChange={(open) => {
            if (!open) setConnSearch('');
          }}
        >
          <DropdownMenuTrigger
            render={
              <Button
                type="button"
                size="sm"
                variant="outline"
                data-testid="db-connection-switcher"
                className="h-7 max-w-64 justify-between gap-2 px-2 font-normal"
              />
            }
          >
            <span className="flex min-w-0 items-center gap-2">
              {connecting ? (
                <Spinner className="size-3 shrink-0" />
              ) : (
                <span
                  aria-hidden="true"
                  className={cn(
                    'size-2 shrink-0 rounded-full',
                    offlineCachedMode
                      ? 'bg-status-warn'
                      : isConnected
                        ? 'bg-status-ok'
                        : activeConnection
                          ? 'bg-muted-foreground/50'
                          : 'bg-border'
                  )}
                />
              )}
              {activeConnection ? (
                <>
                  <Badge variant="secondary" className="h-4 px-1 font-mono text-3xs">
                    <span>{engineMeta?.shortLabel}</span>
                  </Badge>
                  <span className="truncate text-xs font-medium text-foreground">
                    {activeConnection.name}
                  </span>
                  {activeConnection.read_only && (
                    <Badge variant="outline" className="h-4 px-1 font-mono text-3xs">
                      <span>RO</span>
                    </Badge>
                  )}
                </>
              ) : (
                <span className="truncate text-xs text-muted-foreground">
                  {t('db.select_connection')}
                </span>
              )}
            </span>
            <HugeiconsIcon
              icon={ArrowDown01Icon}
              strokeWidth={2}
              className="size-4 shrink-0 text-muted-foreground"
            />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="w-72 p-2" data-testid="db-connection-menu">
            <div className="pb-2">
              <Input
                size="sm"
                value={connSearch}
                onChange={(e) => setConnSearch(e.target.value)}
                aria-label={t('db.search_connections')}
                placeholder={t('db.search_connections')}
                data-testid="db-connection-search-input"
                onKeyDown={(e) => e.stopPropagation()}
              />
            </div>
            <ScrollArea className="max-h-56" variant="menu">
              {filteredConnections.length === 0 ? (
                <div className="px-2 py-2 text-xs text-muted-foreground">
                  {t('db.no_connections_match')}
                </div>
              ) : (
                filteredConnections.map((conn) => {
                  const meta = getEngineMeta(conn.engine);
                  const active = conn.id === activeConnection?.id;
                  return (
                    <DropdownMenuItem
                      key={conn.id}
                      data-testid={`db-connection-option-${conn.id}`}
                      className={cn('justify-between gap-2', active && 'bg-accent')}
                      onClick={() => onSelectConnection(conn.id)}
                    >
                      <span className="flex min-w-0 flex-1 flex-col gap-0">
                        <span className="flex items-center gap-2">
                          <Badge variant="outline" className="h-4 px-1 font-mono text-3xs">
                            <span>{meta.shortLabel}</span>
                          </Badge>
                          <span className="truncate font-medium text-foreground">{conn.name}</span>
                        </span>
                        <span className="truncate font-mono text-3xs text-muted-foreground">
                          {formatConnectionSummary(conn)}
                        </span>
                      </span>
                      <Button
                        type="button"
                        size="icon-xs"
                        variant="ghost"
                        aria-label={t('db.edit_connection')}
                        data-testid={`db-edit-connection-${conn.id}`}
                        onClick={(e) => {
                          e.stopPropagation();
                          onEditConnection(conn);
                        }}
                      >
                        <HugeiconsIcon icon={PencilEdit01Icon} strokeWidth={2} />
                      </Button>
                    </DropdownMenuItem>
                  );
                })
              )}
            </ScrollArea>
            <DropdownMenuSeparator />
            <DropdownMenuItem
              data-testid="db-new-connection-menu-item"
              onClick={onCreateConnection}
            >
              <HugeiconsIcon icon={Add01Icon} strokeWidth={2} className="size-4" />
              <span>{t('db.new_connection')}</span>
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>

        {activeConnection && (
          <>
            <span aria-hidden="true" className="text-muted-foreground/60">
              /
            </span>
            {databases.length > 0 ? (
              <NativeSelect
                size="sm"
                aria-label={t('db.select_database')}
                data-testid="db-database-select"
                value={effectiveDatabase}
                disabled={offlineCachedMode || connecting}
                onChange={(e) => onSelectDatabase(e.target.value)}
                className="w-36 [&_select]:h-7 [&_select]:py-0 [&_select]:text-xs"
              >
                {databases.map((db) => (
                  <NativeSelectOption key={db} value={db}>
                    {db}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            ) : (
              <span
                className="max-w-36 truncate font-mono text-xs text-muted-foreground"
                data-testid="db-database-label"
              >
                {activeDatabase || activeConnection.database || activeConnection.path || '—'}
              </span>
            )}

            {showSchemaSelect && (
              <>
                <span aria-hidden="true" className="text-muted-foreground/60">
                  /
                </span>
                <NativeSelect
                  size="sm"
                  aria-label={t('db.select_schema')}
                  data-testid="db-schema-select"
                  value={effectiveSchema}
                  disabled={offlineCachedMode || connecting}
                  onChange={(e) => onSelectSchema(e.target.value)}
                  className="w-32 [&_select]:h-7 [&_select]:py-0 [&_select]:text-xs"
                >
                  {schemas.map((sc) => (
                    <NativeSelectOption key={sc} value={sc}>
                      {sc}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              </>
            )}

            <TooltipLabel content={t('db.refresh_catalog')} side="bottom">
              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                aria-label={t('db.refresh_catalog')}
                data-testid="db-refresh-catalog-btn"
                disabled={offlineCachedMode || connecting}
                onClick={onRefreshCatalog}
              >
                <HugeiconsIcon
                  icon={RefreshIcon}
                  strokeWidth={2}
                  className={cn(connecting && 'animate-spin')}
                />
              </Button>
            </TooltipLabel>

            {disconnected && !offlineCachedMode && onReconnectDatabase && (
              <Button
                type="button"
                size="xs"
                variant="outline"
                disabled={connecting}
                data-testid="db-reconnect-btn"
                onClick={onReconnectDatabase}
              >
                {connecting ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                )}
                {t('db.reconnect_database')}
              </Button>
            )}
          </>
        )}
      </div>

      <div className="flex shrink-0 items-center gap-2">
        {activeConnection && session && !offlineCachedMode && (
          <div className="flex items-center gap-1" data-testid="db-tx-controls">
            {canInteractiveTx ? (
              inTx ? (
                <>
                  <Badge
                    variant={txFailed ? 'destructive' : 'outline'}
                    className={cn(
                      'h-6 px-2 font-mono text-2xs',
                      txFailed
                        ? 'border-destructive/50 bg-destructive/15 text-destructive'
                        : 'border-status-warn/50 bg-status-warn/10 text-status-warn'
                    )}
                    data-testid="db-tx-active-badge"
                    data-tx-state={session.transaction}
                  >
                    <span>{txFailed ? t('db.tx_failed') : t('db.tx_in_progress')}</span>
                  </Badge>
                  <TooltipLabel
                    content={t('db.tx_failed_commit_disabled')}
                    side="bottom"
                    disabled={!txFailed}
                  >
                    <Button
                      type="button"
                      size="xs"
                      variant="default"
                      data-testid="db-tx-commit-btn"
                      disabled={txBusy || txFailed}
                      onClick={() => onTransactionOp('commit')}
                    >
                      <HugeiconsIcon
                        icon={CheckmarkCircle02Icon}
                        strokeWidth={2}
                        data-icon="inline-start"
                      />
                      {t('db.tx_commit')}
                    </Button>
                  </TooltipLabel>
                  <Button
                    type="button"
                    size="xs"
                    variant={txFailed ? 'destructive' : 'outline'}
                    data-testid="db-tx-rollback-btn"
                    disabled={txBusy}
                    onClick={() => onTransactionOp('rollback')}
                  >
                    <HugeiconsIcon icon={UndoIcon} strokeWidth={2} data-icon="inline-start" />
                    {t('db.tx_rollback')}
                  </Button>
                </>
              ) : (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  data-testid="db-tx-begin-btn"
                  disabled={txBusy}
                  onClick={() => onTransactionOp('begin')}
                >
                  <HugeiconsIcon icon={Plug01Icon} strokeWidth={2} data-icon="inline-start" />
                  {t('db.tx_auto_commit')}
                </Button>
              )
            ) : (
              <Badge
                variant="secondary"
                className="h-6 px-2 font-mono text-2xs"
                data-testid="db-mode-stateless-badge"
              >
                <span>{t('db.mode_stateless')}</span>
              </Badge>
            )}
          </div>
        )}

        <Separator orientation="vertical" className="h-4" />

        <TooltipGroup side="bottom" sideOffset={4} className="flex items-center gap-1">
          <TooltipLabel content={t('db.discover_site_databases_tooltip')}>
            <Button
              type="button"
              size="xs"
              variant="outline"
              disabled={offlineCachedMode}
              aria-label={t('db.discover_site_databases')}
              data-testid="db-toolbar-discover-btn"
              onClick={onOpenSiteInspector}
            >
              <HugeiconsIcon icon={Radar01Icon} strokeWidth={2} data-icon="inline-start" />
              <span className="hidden md:inline">{t('db.discover_site_short')}</span>
            </Button>
          </TooltipLabel>

          <TooltipLabel content={t('db.quick_jump_tooltip')}>
            <Button
              type="button"
              size="xs"
              variant="ghost"
              data-testid="db-quick-jump-btn"
              onClick={onOpenQuickJump}
            >
              <HugeiconsIcon icon={Search01Icon} strokeWidth={2} data-icon="inline-start" />
              <span className="hidden sm:inline">{t('db.quick_jump_short')}</span>
            </Button>
          </TooltipLabel>

          <TooltipLabel content={t('db.diagnostics_tooltip')}>
            <Button
              type="button"
              size="icon-xs"
              variant="ghost"
              aria-label={t('db.diagnostics_tooltip')}
              data-testid="db-open-diagnostics-btn"
              onClick={onOpenDiagnostics}
            >
              <HugeiconsIcon icon={Wrench01Icon} strokeWidth={2} />
            </Button>
          </TooltipLabel>

          <Popover open={exportPopoverOpen} onOpenChange={onExportPopoverOpenChange}>
            <PopoverTrigger
              render={
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  data-testid="db-export-popover-trigger"
                  className="gap-1"
                />
              }
            >
              <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
              <span className="hidden sm:inline">{t('db.exports')}</span>
              {activeExportCount > 0 && (
                <Badge
                  variant="default"
                  className="h-4 px-1 font-mono text-3xs"
                  data-testid="db-export-active-badge"
                >
                  <span>{activeExportCount}</span>
                </Badge>
              )}
            </PopoverTrigger>
            <PopoverContent align="end" className="w-96 p-0" data-testid="db-export-popover">
              {exportPopoverContent}
            </PopoverContent>
          </Popover>

          <TooltipLabel content={t('db.toggle_inspector')}>
            <Button
              type="button"
              size="icon-xs"
              variant={inspectorOpen ? 'secondary' : 'ghost'}
              aria-label={t('db.toggle_inspector')}
              data-testid="db-toggle-inspector-btn"
              onClick={onToggleInspector}
            >
              <HugeiconsIcon icon={SidebarRight01Icon} strokeWidth={2} />
            </Button>
          </TooltipLabel>

          {!activeConnection && (
            <Button
              type="button"
              size="xs"
              variant="default"
              data-testid="db-context-new-conn-btn"
              onClick={onCreateConnection}
            >
              <HugeiconsIcon icon={Database02Icon} strokeWidth={2} data-icon="inline-start" />
              {t('db.new_connection')}
            </Button>
          )}
        </TooltipGroup>
      </div>
    </div>
  );
};
