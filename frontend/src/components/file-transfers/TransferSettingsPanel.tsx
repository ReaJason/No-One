import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { ArrowRight01Icon, SlidersHorizontalIcon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { TransferSettingsFields } from '@/components/file-manager/TransferSettingsFields';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { ScrollArea } from '@/components/ui/scroll-area';
import { pushToast } from '@/components/ui/toast';
import type { SiteTransfersController } from '@/hooks/useSiteTransfers';
import { useI18n } from '@/lib/i18n';

interface TransferSettingsPanelProps {
  expanded: boolean;
  onToggleExpanded: () => void;
  activeConfigSummary: string;
  atDefaultSettings: boolean;
  settings: React.ComponentProps<typeof TransferSettingsFields>['settings'];
  onChangeSettings: SiteTransfersController['updateSettings'];
  onResetSettings: SiteTransfersController['resetSettings'];
  activeCarrier?: string;
  siteScopeEnabled?: boolean;
  onToggleSiteScope?: (enabled: boolean) => void;
  payloadSplitBytes?: number;
}

export const TransferSettingsPanel: React.FC<TransferSettingsPanelProps> = ({
  expanded,
  onToggleExpanded,
  activeConfigSummary,
  atDefaultSettings,
  settings,
  onChangeSettings,
  onResetSettings,
  activeCarrier,
  siteScopeEnabled = false,
  onToggleSiteScope,
  payloadSplitBytes = 0,
}) => {
  const { t } = useI18n();

  return (
    <section className="rounded-xl border bg-card" data-testid="xfer-settings-panel">
      <div className="flex flex-wrap items-center justify-between gap-2 px-3 py-2">
        <button
          type="button"
          className="inline-flex cursor-pointer items-center gap-2 rounded-md px-1 py-0 text-xs font-medium text-foreground transition-colors hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          data-testid="xfer-settings-toggle"
          aria-expanded={expanded}
          aria-controls="xfer-settings-body"
          onClick={onToggleExpanded}
        >
          <HugeiconsIcon
            icon={ArrowRight01Icon}
            strokeWidth={2}
            className={cn(
              'size-4 shrink-0 text-muted-foreground transition-transform duration-150',
              expanded && 'rotate-90'
            )}
          />
          <HugeiconsIcon
            icon={SlidersHorizontalIcon}
            strokeWidth={2}
            className="size-4 shrink-0 text-muted-foreground"
          />
          <span>{t('xfer.settings_panel_title')}</span>
          <Badge
            variant="outline"
            className="font-mono text-2xs font-normal text-muted-foreground"
            data-testid="xfer-active-config-badge"
          >
            {activeConfigSummary}
          </Badge>
        </button>

        {expanded && (
          <Button
            type="button"
            size="xs"
            variant="ghost"
            data-testid="xfer-settings-reset-btn"
            disabled={atDefaultSettings}
            onClick={() => {
              onResetSettings();
              pushToast(t('xfer.toast_settings_reset'), 'info');
            }}
          >
            {t('xfer.settings_reset')}
          </Button>
        )}
      </div>
      {expanded && (
        <div id="xfer-settings-body" className="border-t p-3">
          <ScrollArea className="max-h-[min(50vh,28rem)]" viewportClassName="pr-4">
            <TransferSettingsFields
              settings={settings}
              onChange={onChangeSettings}
              compact
              idPrefix="xfer-page"
              activeCarrier={activeCarrier}
              siteScopeEnabled={siteScopeEnabled}
              onToggleSiteScope={onToggleSiteScope}
              payloadSplitBytes={payloadSplitBytes}
            />
          </ScrollArea>
        </div>
      )}
    </section>
  );
};
