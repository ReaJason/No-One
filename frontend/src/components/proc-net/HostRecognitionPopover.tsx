import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Cancel01Icon, HelpCircleIcon, Tag01Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { ScrollArea } from '@/components/ui/scroll-area';
import type { LocaleMode, TranslateFn } from '@/lib/i18n';
import {
  formatHostClue,
  localizedCategoryLabel,
  pickLocalizedText,
  signatureCategoryTone,
  type ProcessListAnalysis,
  type SignatureCategory,
} from '@/lib/processSignatures';
import { processTagDotClass } from '@/lib/processTagRules';

interface HostRecognitionPopoverProps {
  hostAnalysis: ProcessListAnalysis;
  activeKeyFindingCategories: readonly SignatureCategory[];
  metaSummary?: string;
  profileOpen: boolean;
  helpOpen: boolean;
  locale: LocaleMode;
  t: TranslateFn;
  onProfileOpenChange: (open: boolean) => void;
  onHelpOpenChange: (open: boolean) => void;
  onSelectSoftware: (processName: string) => void;
  onOpenTagSettings?: () => void;
}

export const HostRecognitionPopover: React.FC<HostRecognitionPopoverProps> = ({
  hostAnalysis,
  activeKeyFindingCategories,
  metaSummary,
  profileOpen,
  helpOpen,
  locale,
  t,
  onProfileOpenChange,
  onHelpOpenChange,
  onSelectSoftware,
  onOpenTagSettings,
}) => {
  const hasHostProfile = activeKeyFindingCategories.length > 0 || hostAnalysis.hostClues.length > 0;

  return (
    <div className="flex items-center gap-1">
      {hasHostProfile && (
        <Popover
          open={profileOpen}
          onOpenChange={(open) => {
            if (open) onHelpOpenChange(false);
            onProfileOpenChange(open);
          }}
        >
          <PopoverTrigger
            render={
              <Button
                type="button"
                size="xs"
                variant="outline"
                aria-expanded={profileOpen}
                data-testid="procnet-host-profile"
                title={metaSummary || undefined}
                className={cn(
                  'shrink-0 font-mono text-caption whitespace-nowrap tabular-nums',
                  profileOpen &&
                    'border-status-info-border bg-status-info-subtle text-status-info-fg'
                )}
              />
            }
          >
            {t('procnet.profile_popover_trigger', {
              identified: hostAnalysis.identifiedCount,
              total: hostAnalysis.totalCount,
              stacks: activeKeyFindingCategories.length,
            })}
          </PopoverTrigger>
          <PopoverContent align="start" className="w-[min(560px,calc(100vw-48px))] p-3">
            <div className="mb-2 flex items-start justify-between gap-2">
              <div className="flex min-w-0 flex-wrap items-center gap-2">
                <span className="text-xs font-semibold text-foreground">
                  {t('procnet.profile_title')}
                </span>
                <Badge variant="secondary" className="font-mono text-caption tabular-nums">
                  {t('procnet.profile_identified_ratio', {
                    identified: hostAnalysis.identifiedCount,
                    total: hostAnalysis.totalCount,
                  })}
                </Badge>
                {metaSummary && (
                  <span className="font-mono text-caption text-muted-foreground">
                    {metaSummary}
                  </span>
                )}
              </div>
              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                aria-label={t('procnet.close_popover')}
                onClick={() => onProfileOpenChange(false)}
                className="shrink-0"
              >
                <HugeiconsIcon icon={Cancel01Icon} size={13} strokeWidth={2} />
              </Button>
            </div>

            {hostAnalysis.hostClues.length > 0 && (
              <div className="mb-2 flex flex-wrap gap-1">
                {hostAnalysis.hostClues.map((clue) => (
                  <Badge
                    key={clue}
                    variant="outline"
                    className="text-caption text-muted-foreground"
                  >
                    {formatHostClue(clue, t)}
                  </Badge>
                ))}
              </div>
            )}

            <ScrollArea
              className="max-h-64"
              variant="menu"
              viewportClassName="grid grid-cols-1 gap-2 sm:grid-cols-2"
              viewportProps={{ 'data-testid': 'procnet-profile-details' }}
            >
              {activeKeyFindingCategories.map((cat) => {
                const items = hostAnalysis.keyFindings[cat] ?? [];
                const tone = signatureCategoryTone(cat);
                return (
                  <div key={cat} className="flex flex-col gap-1 rounded-lg bg-muted/30 p-2">
                    <div className="flex items-center gap-1 text-caption font-medium text-foreground">
                      <span className={cn('size-2 rounded-full', processTagDotClass(tone))} />
                      <span>{localizedCategoryLabel(cat, locale)}</span>
                      <span className="ml-auto font-mono text-muted-foreground tabular-nums">
                        {items.length}
                      </span>
                    </div>
                    <div className="flex flex-wrap gap-1">
                      {items.map((item) => {
                        const label = pickLocalizedText(locale, item.name, item.nameEn);
                        return (
                          <button
                            key={`${item.name}-${item.processName}`}
                            type="button"
                            onClick={() => {
                              onProfileOpenChange(false);
                              onSelectSoftware(item.processName);
                            }}
                            title={`${label} (${pickLocalizedText(locale, item.vendor, item.vendorEn)})`}
                            className="inline-flex max-w-full cursor-pointer items-center gap-1 rounded-sm border border-border/70 bg-background px-2 py-0 text-caption text-foreground transition-colors hover:border-primary/40 hover:text-primary"
                          >
                            <span className="truncate">{label}</span>
                            {item.count > 1 && (
                              <span className="shrink-0 font-mono text-muted-foreground">
                                ×{item.count}
                              </span>
                            )}
                          </button>
                        );
                      })}
                    </div>
                  </div>
                );
              })}
            </ScrollArea>
          </PopoverContent>
        </Popover>
      )}

      <Popover
        open={helpOpen}
        onOpenChange={(open) => {
          if (open) onProfileOpenChange(false);
          onHelpOpenChange(open);
        }}
      >
        <PopoverTrigger
          render={
            <Button
              type="button"
              size="icon-xs"
              variant="ghost"
              aria-label={t('procnet.layers_help_aria')}
              aria-expanded={helpOpen}
              data-testid="procnet-layers-help-btn"
              className={cn('shrink-0', helpOpen && 'bg-status-info-subtle text-status-info-fg')}
            />
          }
        >
          <HugeiconsIcon icon={HelpCircleIcon} size={13} strokeWidth={2} />
        </PopoverTrigger>
        <PopoverContent
          align="start"
          data-testid="procnet-layers-help-popover"
          className="flex w-[min(420px,calc(100vw-48px))] flex-col gap-2 p-3 text-xs"
        >
          <div className="flex items-center justify-between gap-2">
            <span className="font-semibold text-foreground">
              {t('procnet.layers_legend_title')}
            </span>
            <Button
              type="button"
              size="icon-xs"
              variant="ghost"
              aria-label={t('procnet.close_popover')}
              onClick={() => onHelpOpenChange(false)}
              className="shrink-0"
            >
              <HugeiconsIcon icon={Cancel01Icon} size={13} strokeWidth={2} />
            </Button>
          </div>
          <ul className="flex flex-col gap-1 text-foreground/85">
            <li>• {t('procnet.layers_legend_signatures')}</li>
            <li>• {t('procnet.layers_legend_heuristics')}</li>
            <li>• {t('procnet.layers_legend_tags')}</li>
          </ul>
          <div className="border-t border-border/60 pt-2">
            <div className="mb-1 text-caption font-semibold text-muted-foreground">
              {t('procnet.shortcuts_title')}
            </div>
            <div className="font-mono text-caption text-foreground/85">
              {t('procnet.shortcuts_summary')}
            </div>
          </div>
          {onOpenTagSettings && (
            <div className="flex justify-end border-t border-border/60 pt-2">
              <Button
                type="button"
                size="xs"
                variant="outline"
                onClick={() => {
                  onHelpOpenChange(false);
                  onOpenTagSettings();
                }}
              >
                <HugeiconsIcon icon={Tag01Icon} size={12} strokeWidth={2} />
                <span>{t('procnet.tag_rules')}</span>
              </Button>
            </div>
          )}
        </PopoverContent>
      </Popover>
    </div>
  );
};
