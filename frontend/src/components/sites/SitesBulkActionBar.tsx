import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArchiveIcon,
  Delete02Icon,
  Download01Icon,
  Wifi01Icon,
} from '@hugeicons/core-free-icons';

import { Button } from '@/components/ui/button';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { useI18n } from '@/lib/i18n';
import type { GroupSelectOption } from '@/lib/siteGroups';

interface Props {
  selectedCount: number;
  hasArchivedSelected: boolean;
  bulkBusy: boolean;
  bulkGroupId: string;
  groupOptions: GroupSelectOption[];
  onArchive: () => void;
  onUnarchive: () => void;
  onRetest: () => void;
  onExport: () => void;
  onMoveGroup: (groupId: string) => void;
  onRequestDelete: () => void;
  onClearSelection: () => void;
}

export const SitesBulkActionBar: React.FC<Props> = ({
  selectedCount,
  hasArchivedSelected,
  bulkBusy,
  bulkGroupId,
  groupOptions,
  onArchive,
  onUnarchive,
  onRetest,
  onExport,
  onMoveGroup,
  onRequestDelete,
  onClearSelection,
}) => {
  const { t } = useI18n();

  if (selectedCount === 0) return null;

  return (
    <div
      className="flex flex-wrap items-center gap-2 rounded-md border border-primary/30 bg-primary/5 px-3 py-2"
      data-testid="sites-bulk-toolbar"
    >
      <span className="text-xs font-medium text-foreground">
        {t('sites.bulk_selected', { count: selectedCount })}
      </span>
      <Button size="xs" variant="outline" disabled={bulkBusy} onClick={onArchive}>
        <HugeiconsIcon icon={ArchiveIcon} strokeWidth={2} data-icon="inline-start" />
        {t('sites.bulk_archive')}
      </Button>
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
      <Button size="xs" variant="outline" disabled={bulkBusy} onClick={onExport}>
        <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
        {t('sites.bulk_export')}
      </Button>
      <NativeSelect
        size="sm"
        className="w-44"
        aria-label={t('sites.bulk_group_aria')}
        value={bulkGroupId}
        disabled={bulkBusy}
        onChange={(event) => {
          const groupId = event.target.value;
          if (groupId) onMoveGroup(groupId);
        }}
      >
        <NativeSelectOption value="">{t('sites.bulk_group_placeholder')}</NativeSelectOption>
        {groupOptions.map((option) => (
          <NativeSelectOption key={option.id} value={option.id}>
            {option.label}
          </NativeSelectOption>
        ))}
      </NativeSelect>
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
