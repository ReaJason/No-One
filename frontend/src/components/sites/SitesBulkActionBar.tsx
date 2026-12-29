import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArchiveIcon,
  ArrowDown01Icon,
  Delete02Icon,
  Download01Icon,
  Folder01Icon,
  Link01Icon,
  Wifi01Icon,
} from '@hugeicons/core-free-icons';

import { Button } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { DisabledTooltipWrapper } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';
import type { GroupSelectOption } from '@/lib/site/siteGroups';

interface Props {
  selectedCount: number;
  hiddenSelectedCount: number;
  hasArchivedSelected: boolean;
  allArchivedSelected?: boolean;
  bulkBusy: boolean;
  bulkGroupId?: string;
  groupOptions: GroupSelectOption[];
  onArchive: () => void;
  onUnarchive: () => void;
  onRetest: () => void;
  onShare: () => void;
  onExport: () => void;
  onMoveGroup: (groupId: string) => void;
  onRequestDelete: () => void;
  onClearHiddenSelection: () => void;
  onClearSelection: () => void;
}

export const SitesBulkActionBar: React.FC<Props> = ({
  selectedCount,
  hiddenSelectedCount,
  hasArchivedSelected,
  allArchivedSelected = false,
  bulkBusy,
  groupOptions,
  onArchive,
  onUnarchive,
  onRetest,
  onShare,
  onExport,
  onMoveGroup,
  onRequestDelete,
  onClearHiddenSelection,
  onClearSelection,
}) => {
  const { t } = useI18n();

  if (selectedCount === 0) return null;

  return (
    <div
      className="flex shrink-0 flex-wrap items-center gap-2 rounded-xl border border-primary/30 bg-primary/5 p-2"
      data-testid="sites-bulk-toolbar"
    >
      <span className="text-xs font-medium text-foreground">
        {t('sites.bulk_selected', { count: selectedCount })}
      </span>
      {hiddenSelectedCount > 0 && (
        <span
          className="inline-flex items-center gap-1 rounded-md bg-status-warn-subtle px-2 py-1 text-2xs font-medium text-status-warn-fg"
          data-testid="sites-bulk-hidden-count"
        >
          <span>{t('sites.bulk_hidden_count', { count: hiddenSelectedCount })}</span>
          <button
            type="button"
            disabled={bulkBusy}
            data-testid="sites-bulk-clear-hidden"
            onClick={onClearHiddenSelection}
            className="underline decoration-current underline-offset-2 hover:opacity-80 disabled:opacity-50"
          >
            {t('sites.bulk_clear_hidden')}
          </button>
        </span>
      )}
      <DisabledTooltipWrapper
        reason={
          allArchivedSelected
            ? t('sites.bulk_all_archived_tip')
            : bulkBusy
              ? t('sites.bulk_busy_hint')
              : undefined
        }
      >
        <Button
          size="xs"
          variant="outline"
          disabled={bulkBusy || allArchivedSelected}
          onClick={onArchive}
        >
          <HugeiconsIcon icon={ArchiveIcon} strokeWidth={2} data-icon="inline-start" />
          {t('sites.bulk_archive')}
        </Button>
      </DisabledTooltipWrapper>
      {hasArchivedSelected && (
        <Button size="xs" variant="outline" disabled={bulkBusy} onClick={onUnarchive}>
          <HugeiconsIcon icon={ArchiveIcon} strokeWidth={2} data-icon="inline-start" />
          {t('sites.bulk_unarchive')}
        </Button>
      )}
      <Button size="xs" variant="outline" disabled={bulkBusy} onClick={onRetest}>
        <HugeiconsIcon icon={Wifi01Icon} strokeWidth={2} data-icon="inline-start" />
        {t('sites.bulk_retest')}
      </Button>
      <Button
        size="xs"
        variant="outline"
        disabled={bulkBusy}
        data-testid="sites-bulk-share-btn"
        onClick={onShare}
      >
        <HugeiconsIcon icon={Link01Icon} strokeWidth={2} data-icon="inline-start" />
        {t('share.bulk_copy_links')}
      </Button>
      <Button
        size="xs"
        variant="outline"
        disabled={bulkBusy}
        data-testid="sites-bulk-export-btn"
        onClick={onExport}
      >
        <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
        {t('sites.bulk_export')}
      </Button>
      <DropdownMenu>
        <DisabledTooltipWrapper reason={bulkBusy ? t('sites.bulk_busy_hint') : undefined}>
          <DropdownMenuTrigger
            render={
              <Button
                type="button"
                size="xs"
                variant="outline"
                disabled={bulkBusy}
                aria-label={t('sites.bulk_group_aria')}
                data-testid="sites-bulk-group-menu"
              />
            }
          >
            <HugeiconsIcon icon={Folder01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('sites.bulk_group_placeholder')}
            <HugeiconsIcon icon={ArrowDown01Icon} strokeWidth={2} data-icon="inline-end" />
          </DropdownMenuTrigger>
        </DisabledTooltipWrapper>
        <DropdownMenuContent align="start" className="min-w-48 p-1">
          {groupOptions.map((option) => (
            <DropdownMenuItem
              key={option.id}
              data-testid={`sites-bulk-group-option-${option.id}`}
              onClick={() => onMoveGroup(option.id)}
            >
              <span className="truncate">{option.pathLabel}</span>
            </DropdownMenuItem>
          ))}
        </DropdownMenuContent>
      </DropdownMenu>
      <Button size="xs" variant="destructive" disabled={bulkBusy} onClick={onRequestDelete}>
        <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} data-icon="inline-start" />
        {t('sites.bulk_delete')}
      </Button>
      <Button size="xs" variant="ghost" disabled={bulkBusy} onClick={onClearSelection}>
        {t('sites.bulk_clear')}
      </Button>
    </div>
  );
};
