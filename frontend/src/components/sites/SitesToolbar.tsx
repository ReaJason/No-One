import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowRight01Icon,
  Cancel01Icon,
  Download01Icon,
  FolderAddIcon,
  PlusSignIcon,
  RefreshIcon,
  Search01Icon,
  Wifi01Icon,
} from '@hugeicons/core-free-icons';

import { Button } from '@/components/ui/button';
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from '@/components/ui/input-group';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Spinner } from '@/components/ui/spinner';
import { useI18n } from '@/lib/i18n';
import { getRuntimeMeta, RUNTIME_ORDER } from '@/lib/runtimeMeta';
import { getGroupDisplayName } from '@/lib/site/siteGroups';
import type { RuntimeType, SiteGroup } from '@/types';

export type ActivityFilter = '' | '24h' | '7d' | '30d' | 'none';

interface Props {
  hasScopedSites: boolean;
  breadcrumbGroups: SiteGroup[];
  selectedGroup: SiteGroup | null;
  canCreateSubgroupHere: boolean;
  checkableCount: number;
  checkingAll: boolean;
  showCheckingAllSpinner: boolean;
  hideCreateButton?: boolean;
  searchQuery: string;
  runtimeFilter: '' | RuntimeType;
  activityFilter: ActivityFilter;
  hasActiveFilters?: boolean;
  onChangeSearchQuery: (q: string) => void;
  onChangeRuntimeFilter: (rt: '' | RuntimeType) => void;
  onChangeActivityFilter: (act: ActivityFilter) => void;
  onResetFilters?: () => void;
  onSelectGroup: (groupId: string | null) => void;
  onCreateGroup: (parentId: string) => void;
  onCheckAll: () => void;
  onRefresh: () => void;
  onCreateSite: () => void;
  onImportSite?: () => void;
}

export const SitesToolbar: React.FC<Props> = ({
  hasScopedSites,
  breadcrumbGroups,
  selectedGroup,
  canCreateSubgroupHere,
  checkableCount,
  checkingAll,
  showCheckingAllSpinner,
  hideCreateButton = false,
  searchQuery,
  runtimeFilter,
  activityFilter,
  hasActiveFilters = false,
  onChangeSearchQuery,
  onChangeRuntimeFilter,
  onChangeActivityFilter,
  onResetFilters,
  onSelectGroup,
  onCreateGroup,
  onCheckAll,
  onRefresh,
  onCreateSite,
  onImportSite,
}) => {
  const { t } = useI18n();
  const defaultGroupLabel = t('groups.default_name');

  let checkButtonLabel = t('sites.check_all');
  if (showCheckingAllSpinner) checkButtonLabel = t('sites.checking');
  else if (selectedGroup) checkButtonLabel = t('sites.check_group');

  const anyFilterActive = Boolean(
    hasActiveFilters || searchQuery.trim() || runtimeFilter || activityFilter
  );

  return (
    <div className="flex shrink-0 flex-col gap-3">
      {breadcrumbGroups.length > 0 && (
        <div
          className="flex flex-wrap items-center gap-1 text-xs text-muted-foreground"
          data-testid="sites-group-breadcrumb"
        >
          <Button
            type="button"
            variant="ghost"
            size="xs"
            onClick={() => onSelectGroup(null)}
            className="px-1 font-normal text-muted-foreground hover:text-foreground"
          >
            {t('nav.home')}
          </Button>
          {breadcrumbGroups.map((group, idx) => {
            const isLast = idx === breadcrumbGroups.length - 1;
            const label = getGroupDisplayName(group, defaultGroupLabel);
            return (
              <React.Fragment key={group.id}>
                <HugeiconsIcon
                  icon={ArrowRight01Icon}
                  strokeWidth={2}
                  className="size-3 shrink-0 opacity-60"
                />
                {isLast ? (
                  <span className="font-medium text-foreground">{label}</span>
                ) : (
                  <Button
                    type="button"
                    variant="ghost"
                    size="xs"
                    onClick={() => onSelectGroup(group.id)}
                    className="px-1 font-normal text-muted-foreground hover:text-foreground"
                  >
                    {label}
                  </Button>
                )}
              </React.Fragment>
            );
          })}
        </div>
      )}

      <div className="flex flex-wrap items-center justify-between gap-3">
        {hasScopedSites && (
          <div className="flex flex-wrap items-center gap-2">
            <InputGroup size="sm" className="w-56">
              <InputGroupAddon align="inline-start">
                <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
              </InputGroupAddon>
              <InputGroupInput
                aria-label={t('sites.search_placeholder')}
                placeholder={t('sites.search_placeholder')}
                data-testid="sites-search-input"
                value={searchQuery}
                onChange={(e) => onChangeSearchQuery(e.target.value)}
              />
              {searchQuery && (
                <InputGroupAddon align="inline-end">
                  <InputGroupButton
                    size="icon-xs"
                    aria-label={t('common.clear')}
                    data-testid="sites-search-clear-btn"
                    onClick={() => onChangeSearchQuery('')}
                  >
                    <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-3" />
                  </InputGroupButton>
                </InputGroupAddon>
              )}
            </InputGroup>
            <NativeSelect
              size="sm"
              className="w-36"
              aria-label={t('sites.filter_runtime_aria')}
              data-testid="sites-runtime-filter"
              value={runtimeFilter}
              onChange={(e) => onChangeRuntimeFilter(e.target.value as '' | RuntimeType)}
            >
              <NativeSelectOption value="">{t('sites.all_runtimes')}</NativeSelectOption>
              {RUNTIME_ORDER.map((rt) => (
                <NativeSelectOption key={rt} value={rt}>
                  {getRuntimeMeta(rt, t).label}
                </NativeSelectOption>
              ))}
            </NativeSelect>
            <NativeSelect
              size="sm"
              className="w-44"
              aria-label={t('sites.filter_activity_aria')}
              data-testid="sites-activity-filter"
              value={activityFilter}
              onChange={(e) => onChangeActivityFilter(e.target.value as ActivityFilter)}
            >
              <NativeSelectOption value="">{t('sites.all_activity')}</NativeSelectOption>
              <NativeSelectOption value="24h">{t('sites.activity_24h')}</NativeSelectOption>
              <NativeSelectOption value="7d">{t('sites.activity_7d')}</NativeSelectOption>
              <NativeSelectOption value="30d">{t('sites.activity_30d')}</NativeSelectOption>
              <NativeSelectOption value="none">{t('sites.activity_none')}</NativeSelectOption>
            </NativeSelect>
            {anyFilterActive && (
              <Button
                type="button"
                variant="ghost"
                size="sm"
                data-testid="sites-reset-filters-btn"
                onClick={() => {
                  if (onResetFilters) {
                    onResetFilters();
                  } else {
                    onChangeSearchQuery('');
                    onChangeRuntimeFilter('');
                    onChangeActivityFilter('');
                  }
                }}
              >
                {t('common.reset_filters')}
              </Button>
            )}
          </div>
        )}

        <div className="ml-auto flex flex-wrap items-center gap-2">
          {canCreateSubgroupHere && selectedGroup && (
            <Button
              variant="outline"
              size="sm"
              data-testid="new-subgroup-header-btn"
              onClick={() => onCreateGroup(selectedGroup.id)}
            >
              <HugeiconsIcon icon={FolderAddIcon} strokeWidth={2} data-icon="inline-start" />
              {t('sites.new_subgroup')}
            </Button>
          )}
          {checkableCount > 0 && (
            <Button
              variant="outline"
              size="sm"
              data-testid="check-all-sites-btn"
              onClick={onCheckAll}
              disabled={checkingAll}
            >
              {showCheckingAllSpinner ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <HugeiconsIcon icon={Wifi01Icon} strokeWidth={2} data-icon="inline-start" />
              )}
              {checkButtonLabel}
            </Button>
          )}
          <Button variant="ghost" size="sm" onClick={onRefresh} disabled={checkingAll}>
            <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
            {t('common.refresh')}
          </Button>
          {!hideCreateButton && onImportSite && (
            <Button
              variant="outline"
              size="sm"
              data-testid="open-import-site-btn"
              onClick={onImportSite}
            >
              <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
              {t('import_site.open_btn')}
            </Button>
          )}
          {!hideCreateButton && (
            <Button size="sm" data-testid="open-create-site-btn" onClick={onCreateSite}>
              <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} data-icon="inline-start" />
              {t('sites.new_site')}
            </Button>
          )}
        </div>
      </div>
    </div>
  );
};
