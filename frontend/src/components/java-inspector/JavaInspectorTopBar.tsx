import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  CodeIcon,
  CpuIcon,
  Database01Icon,
  HistoryIcon,
  Search01Icon,
} from '@hugeicons/core-free-icons';

import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Spinner } from '@/components/ui/spinner';
import { useI18n } from '@/lib/i18n';
import type { JavaInspectorPrimaryView } from '@/types';

const NAV_ITEMS: ReadonlyArray<{
  id: JavaInspectorPrimaryView;
  labelKey: 'ji.nav_classes' | 'ji.nav_objects' | 'ji.nav_threads' | 'ji.nav_heap';
  icon: typeof CodeIcon;
}> = [
  { id: 'classes', labelKey: 'ji.nav_classes', icon: CodeIcon },
  { id: 'objects', labelKey: 'ji.nav_objects', icon: Search01Icon },
  { id: 'threads', labelKey: 'ji.nav_threads', icon: CpuIcon },
  { id: 'heap', labelKey: 'ji.nav_heap', icon: Database01Icon },
];

interface Props {
  activeView: JavaInspectorPrimaryView;
  onSelectView: (view: JavaInspectorPrimaryView) => void;
  offlineCachedMode?: boolean;
  historyOpen: boolean;
  historyCount: number;
  isRunning: boolean;
  onToggleHistory: () => void;
}

export const JavaInspectorTopBar: React.FC<Props> = ({
  activeView,
  onSelectView,
  offlineCachedMode = false,
  historyOpen,
  historyCount,
  isRunning,
  onToggleHistory,
}) => {
  const { t } = useI18n();

  return (
    <section className="flex shrink-0 flex-col gap-2 rounded-xl border border-border bg-card p-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <SegmentedControl
          size="sm"
          value={activeView}
          onValueChange={(next) => {
            if (next === 'classes' || next === 'objects' || next === 'threads' || next === 'heap') {
              onSelectView(next);
            }
          }}
          aria-label={t('ji.title')}
        >
          {NAV_ITEMS.map((item) => (
            <SegmentedControlItem
              key={item.id}
              value={item.id}
              data-testid={`java-inspector-nav-${item.id}`}
              aria-current={activeView === item.id ? 'page' : undefined}
            >
              <HugeiconsIcon icon={item.icon} strokeWidth={2} />
              <span>{t(item.labelKey)}</span>
            </SegmentedControlItem>
          ))}
        </SegmentedControl>

        <Button
          type="button"
          size="sm"
          variant={historyOpen ? 'secondary' : 'outline'}
          aria-expanded={historyOpen}
          data-testid="ji-history-drawer-btn"
          onClick={onToggleHistory}
        >
          {isRunning ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <HugeiconsIcon icon={HistoryIcon} strokeWidth={2} data-icon="inline-start" />
          )}
          <span>{t('ji.history_title')}</span>
          <Badge variant="secondary" className="font-mono text-3xs">
            <span className="truncate">{historyCount}</span>
          </Badge>
        </Button>
      </div>

      {offlineCachedMode && (
        <div
          data-testid="ji-offline-banner"
          className="flex items-center gap-2 rounded-md border border-status-warn-border bg-status-warn-subtle px-3 py-2 text-xs text-status-warn-fg"
        >
          <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} className="size-4 shrink-0" />
          <span>{t('ji.offline_banner')}</span>
        </div>
      )}
    </section>
  );
};
