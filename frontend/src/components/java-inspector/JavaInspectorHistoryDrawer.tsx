import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Cancel01Icon, Copy01Icon, HistoryIcon, RefreshIcon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { PluginRunLogPanel } from '@/components/plugins/PluginRunLogPanel';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { pushToast } from '@/components/ui/toast';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import type { JavaInspectorEnvelope, JavaInspectorHistoryEntry } from '@/types';

interface Props {
  open: boolean;
  entries: JavaInspectorHistoryEntry[];
  loading: boolean;
  activeEnvelope: JavaInspectorEnvelope | null;
  selectedEntryId: string | null;
  onRefresh: () => void;
  onClose: () => void;
  onSelectEntry: (entry: JavaInspectorHistoryEntry) => void;
}

export const JavaInspectorHistoryDrawer: React.FC<Props> = ({
  open,
  entries,
  loading,
  activeEnvelope,
  selectedEntryId,
  onRefresh,
  onClose,
  onSelectEntry,
}) => {
  const { t } = useI18n();
  const [drawerTab, setDrawerTab] = useState<'entries' | 'logs'>('entries');

  if (!open) return null;

  const handleCopyJson = async () => {
    if (!activeEnvelope) return;
    const ok = await copyText(JSON.stringify(activeEnvelope, null, 2));
    if (ok) {
      pushToast(t('ji.copied'), 'success', 1600);
    }
  };

  return (
    <aside
      className="flex min-h-0 w-96 shrink-0 flex-col gap-2 rounded-xl border border-border bg-card p-3 overflow-hidden"
      data-testid="ji-history-drawer"
    >
      <div className="flex items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-2">
          <HugeiconsIcon
            icon={HistoryIcon}
            strokeWidth={2}
            className="size-4 shrink-0 text-muted-foreground"
          />
          <span className="truncate text-xs font-semibold text-foreground">
            {t('ji.history_title')}
          </span>
          <Badge variant="secondary" className="font-mono text-3xs">
            <span>{entries.length}</span>
          </Badge>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <Button
            type="button"
            size="icon-xs"
            variant="ghost"
            aria-label={t('ji.history_refresh')}
            disabled={loading}
            onClick={onRefresh}
          >
            <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} />
          </Button>
          <Button
            type="button"
            size="icon-xs"
            variant="ghost"
            aria-label={t('ji.history_close')}
            onClick={onClose}
          >
            <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} />
          </Button>
        </div>
      </div>

      <Tabs
        value={drawerTab}
        onValueChange={(v) => setDrawerTab(v === 'logs' ? 'logs' : 'entries')}
        className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden"
      >
        <TabsList size="sm" className="w-full">
          <TabsTrigger value="entries" data-testid="ji-history-tab-entries">
            <span>{t('ji.history_tab_entries')}</span>
          </TabsTrigger>
          <TabsTrigger value="logs" data-testid="ji-history-tab-logs">
            <span>{t('ji.history_tab_logs')}</span>
          </TabsTrigger>
        </TabsList>

        <TabsContent value="entries" className="flex min-h-0 flex-1 flex-col overflow-hidden">
          <ScrollArea
            className="min-h-0 flex-1"
            viewportClassName="pe-4"
            data-testid="ji-history-list"
          >
            {entries.length === 0 ? (
              <p className="py-4 text-2xs text-muted-foreground">{t('ji.history_empty')}</p>
            ) : (
              <div className="flex flex-col gap-2">
                {entries.map((entry) => {
                  const isSelected =
                    selectedEntryId === entry.id ||
                    (activeEnvelope?.entry_id !== undefined &&
                      activeEnvelope.entry_id === entry.id);
                  return (
                    <div
                      key={entry.id}
                      className={cn(
                        'flex flex-col gap-1 rounded-md border border-border/60 bg-background p-2 transition-colors hover:bg-muted/60',
                        isSelected && 'border-primary/50 bg-muted/60'
                      )}
                    >
                      <button
                        type="button"
                        data-testid="ji-history-item"
                        onClick={() => onSelectEntry(entry)}
                        className="flex flex-col gap-1 text-left"
                      >
                        <div className="flex items-center justify-between gap-2">
                          <span className="font-mono text-2xs font-medium text-foreground">
                            {entry.panel}.{entry.action}
                          </span>
                          <Badge
                            variant={entry.status === 'ok' ? 'success' : 'destructive'}
                            className="text-3xs"
                          >
                            <span>{entry.status}</span>
                          </Badge>
                        </div>
                        {entry.target_summary && (
                          <span className="font-mono text-3xs text-muted-foreground break-all">
                            {entry.target_summary}
                          </span>
                        )}
                      </button>
                      <div className="flex items-center justify-between gap-2 font-mono text-3xs text-muted-foreground">
                        <span>{`${entry.duration_ms} ms`}</span>
                        {entry.response?.logs && entry.response.logs.length > 0 && (
                          <button
                            type="button"
                            className="text-primary underline-offset-2 hover:underline"
                            onClick={() => {
                              onSelectEntry(entry);
                              setDrawerTab('logs');
                            }}
                          >
                            {`${entry.response.logs.length} logs`}
                          </button>
                        )}
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
          </ScrollArea>
        </TabsContent>

        <TabsContent value="logs" className="flex min-h-0 flex-1 flex-col overflow-hidden">
          <ScrollArea className="min-h-0 flex-1" viewportClassName="pe-4">
            {activeEnvelope ? (
              <div className="flex flex-col gap-3">
                <div className="flex flex-col gap-1 rounded-lg border border-border bg-background p-3 font-mono text-2xs">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge
                      variant={activeEnvelope.status === 'ok' ? 'success' : 'destructive'}
                      className="text-3xs"
                    >
                      <span>
                        {activeEnvelope.status === 'ok' ? t('ji.status_ok') : t('ji.status_error')}
                      </span>
                    </Badge>
                    <span className="font-medium text-foreground">
                      {activeEnvelope.panel}.{activeEnvelope.action}
                    </span>
                    <span className="text-muted-foreground">{`${activeEnvelope.duration_ms} ms`}</span>
                  </div>
                  <div className="text-3xs text-muted-foreground break-all">
                    {activeEnvelope.plugin_id}
                    {activeEnvelope.layer_id && activeEnvelope.layer_id !== activeEnvelope.plugin_id
                      ? ` (${activeEnvelope.layer_id})`
                      : ''}
                    {activeEnvelope.plugin_ver ? ` v${activeEnvelope.plugin_ver}` : ''}
                  </div>
                  <div className="flex flex-wrap items-center gap-2 text-3xs text-muted-foreground">
                    <span>
                      {t('ji.status_cache_hit', { val: activeEnvelope.cache_hit ? '1' : '0' })}
                    </span>
                    {activeEnvelope.run_id && <span>{`run=${activeEnvelope.run_id}`}</span>}
                    {activeEnvelope.truncated && (
                      <Badge variant="warning" className="text-3xs">
                        <span>
                          {t('ji.status_truncated')}
                          {activeEnvelope.truncated_reason
                            ? `: ${activeEnvelope.truncated_reason}`
                            : ''}
                        </span>
                      </Badge>
                    )}
                  </div>
                </div>

                {activeEnvelope.logs && activeEnvelope.logs.length > 0 && (
                  <PluginRunLogPanel
                    logs={activeEnvelope.logs}
                    status={activeEnvelope.status}
                    runId={activeEnvelope.run_id}
                    startedAt={activeEnvelope.started_at}
                  />
                )}

                <div className="flex flex-col gap-2 rounded-lg border border-border bg-background p-3">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-2xs font-semibold text-foreground">
                      {t('ji.history_raw_json')}
                    </span>
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      onClick={() => void handleCopyJson()}
                    >
                      <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                      <span>{t('ji.copy_btn')}</span>
                    </Button>
                  </div>
                  <pre className="font-mono text-3xs whitespace-pre-wrap break-all text-foreground">
                    {JSON.stringify(activeEnvelope, null, 2)}
                  </pre>
                </div>
              </div>
            ) : (
              <p className="py-4 text-2xs text-muted-foreground">{t('ji.history_logs_empty')}</p>
            )}
          </ScrollArea>
        </TabsContent>
      </Tabs>
    </aside>
  );
};
