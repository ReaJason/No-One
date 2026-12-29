import React, { useMemo, useState } from 'react';
import { Radio as RadioPrimitive } from '@base-ui/react/radio';
import { RadioGroup as RadioGroupPrimitive } from '@base-ui/react/radio-group';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowLeft01Icon,
  ArrowRight01Icon,
  Cancel01Icon,
  Folder01Icon,
  PencilEdit01Icon,
  PlusSignIcon,
  Search01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { EmptyState } from '@/components/empty/EmptyState';
import { MCPAuthGroupTree } from '@/components/mcp/MCPAuthGroupTree';
import { RuntimeIcon } from '@/components/sites/RuntimeIcon';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from '@/components/ui/input-group';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { TooltipGroup, TooltipLabel, TruncatedTooltip } from '@/components/ui/tooltip';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { type I18nKey, useI18n } from '@/lib/i18n';
import {
  buildMCPGroupAuthTree,
  computeMCPAuthPagination,
  DEFAULT_MCP_AUTH_PAGE_SIZE,
  ensureEffectiveSiteGroups,
  evaluateMCPSiteAuthorizations,
  filterMCPSiteAuthorizations,
  loadStoredMCPAuthPageSize,
  MCP_AUTH_PAGE_SIZE_OPTIONS,
  MCP_AUTH_PAGE_SIZE_STORAGE_KEY,
  normalizeMCPAuthPageSize,
  resolveInitialMCPGroupId,
  saveStoredMCPAuthPageSize,
  type MCPAuthPageSize,
  type MCPAuthStatusFilter,
  type MCPGroupAuthTreeNode,
  type MCPSiteAuthEvaluation,
} from '@/lib/mcpAuthorizations';
import {
  getActiveScopePreset,
  type MCPScopeDefinition,
  type MCPScopePreset,
} from '@/lib/mcpScopes';
import { getRuntimeMeta, RUNTIME_ORDER } from '@/lib/runtimeMeta';
import { getGroupBreadcrumb, getGroupDisplayName } from '@/lib/site/siteGroups';
import { formatLocalDateTime } from '@/lib/time';
import type { MCPSitePermission, RuntimeType, Site, SiteGroup } from '@/types';

interface Props {
  sites: Site[];
  groups: SiteGroup[];
  permissions: Record<string, MCPSitePermission>;
  pluginScopes: readonly MCPScopeDefinition[];
  scopePresets: readonly MCPScopePreset[];
  highRiskScopes: ReadonlySet<string>;
  busy: boolean;
  onCreateSite?: () => void;
  onEditSitePerm: (site: Site) => void;
  onRequestRevokeSitePerm: (site: Site) => void;
}

function collectExpandableIds(
  nodes: MCPGroupAuthTreeNode[],
  out: Set<string> = new Set()
): Set<string> {
  for (const node of nodes) {
    if (node.children.length > 0) {
      out.add(node.group.id);
      collectExpandableIds(node.children, out);
    }
  }
  return out;
}

function resolveSiteStatusMeta(site: Site): { dotClass: string; labelKey: I18nKey } {
  switch (site.status) {
    case 'connected':
      return { dotClass: 'bg-status-ok', labelKey: 'sites.status_connected' };
    case 'offline':
      return { dotClass: 'bg-destructive', labelKey: 'sites.status_offline' };
    case 'archived':
      return { dotClass: 'bg-muted-foreground/40', labelKey: 'sites.status_archived' };
    case 'credential_unbound':
      return { dotClass: 'bg-status-warn', labelKey: 'sites.status_rebind' };
    default:
      return { dotClass: 'bg-primary', labelKey: 'sites.status_pending' };
  }
}

export const MCPSiteAuthorizationsSection: React.FC<Props> = ({
  sites,
  groups,
  permissions,
  pluginScopes,
  scopePresets,
  highRiskScopes,
  busy,
  onCreateSite,
  onEditSitePerm,
  onRequestRevokeSitePerm,
}) => {
  const { t } = useI18n();
  const defaultGroupLabel = t('groups.default_name');

  const [selectedGroupId, setSelectedGroupId] = useState<string | null>(null);
  const [collapsedTreeIds, setCollapsedTreeIds] = useState<Set<string>>(() => new Set());
  const [statusFilter, setStatusFilter] = useState<MCPAuthStatusFilter>('all');
  const [runtimeFilter, setRuntimeFilter] = useState<'' | RuntimeType>('');
  const [searchQuery, setSearchQuery] = useState('');
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState<MCPAuthPageSize>(() =>
    loadStoredMCPAuthPageSize(
      typeof window !== 'undefined' ? window.localStorage : null,
      MCP_AUTH_PAGE_SIZE_STORAGE_KEY,
      DEFAULT_MCP_AUTH_PAGE_SIZE
    )
  );

  const canonicalScopeIds = useMemo(() => pluginScopes.map((sc) => sc.id), [pluginScopes]);
  const scopeDescKeyById = useMemo(
    () => new Map(pluginScopes.map((sc) => [sc.id, sc.descKey])),
    [pluginScopes]
  );
  const presetById = useMemo(() => new Map(scopePresets.map((p) => [p.id, p])), [scopePresets]);

  const effectiveGroups = useMemo(() => ensureEffectiveSiteGroups(groups, sites), [groups, sites]);
  const groupById = useMemo(
    () => new Map(effectiveGroups.map((g) => [g.id, g])),
    [effectiveGroups]
  );

  const { evaluations, bySiteId } = useMemo(
    () => evaluateMCPSiteAuthorizations(sites, permissions, canonicalScopeIds, highRiskScopes),
    [canonicalScopeIds, highRiskScopes, permissions, sites]
  );

  const treeNodes = useMemo(
    () => buildMCPGroupAuthTree(effectiveGroups, sites, bySiteId),
    [bySiteId, effectiveGroups, sites]
  );

  const fallbackGroupId = useMemo(() => resolveInitialMCPGroupId(treeNodes), [treeNodes]);
  const effectiveSelectedGroupId =
    selectedGroupId && groupById.has(selectedGroupId) ? selectedGroupId : fallbackGroupId;

  const allExpandableTreeIds = useMemo(() => collectExpandableIds(treeNodes), [treeNodes]);
  const expandedTreeIds = useMemo(() => {
    const next = new Set<string>();
    for (const id of allExpandableTreeIds) {
      if (!collapsedTreeIds.has(id)) {
        next.add(id);
      }
    }
    return next;
  }, [allExpandableTreeIds, collapsedTreeIds]);

  const { scopedItems, scopedCounts, filteredItems, relativeSubgroupBySiteId } = useMemo(
    () =>
      filterMCPSiteAuthorizations(evaluations, {
        groups: effectiveGroups,
        selectedGroupId: effectiveSelectedGroupId,
        statusFilter,
        runtimeFilter,
        searchQuery,
        defaultLabel: defaultGroupLabel,
      }),
    [
      defaultGroupLabel,
      effectiveGroups,
      effectiveSelectedGroupId,
      evaluations,
      runtimeFilter,
      searchQuery,
      statusFilter,
    ]
  );

  const { currentPage, totalPages, totalItems, pagedItems } = useMemo(
    () => computeMCPAuthPagination(filteredItems, page, pageSize),
    [filteredItems, page, pageSize]
  );

  const breadcrumbGroups = useMemo(
    () => getGroupBreadcrumb(effectiveGroups, effectiveSelectedGroupId),
    [effectiveGroups, effectiveSelectedGroupId]
  );
  const selectedGroup = groupById.get(effectiveSelectedGroupId) ?? null;
  const selectedGroupDisplayName = selectedGroup
    ? getGroupDisplayName(selectedGroup, defaultGroupLabel)
    : defaultGroupLabel;

  const hasActiveFilters =
    statusFilter !== 'all' || runtimeFilter !== '' || searchQuery.trim() !== '';

  function handleSelectGroup(groupId: string) {
    setSelectedGroupId(groupId);
    setPage(1);
  }

  function handleStatusFilterChange(next: MCPAuthStatusFilter) {
    setStatusFilter(next);
    setPage(1);
  }

  function handleRuntimeFilterChange(next: '' | RuntimeType) {
    setRuntimeFilter(next);
    setPage(1);
  }

  function handleSearchQueryChange(next: string) {
    setSearchQuery(next);
    setPage(1);
  }

  function handleResetFilters() {
    setStatusFilter('all');
    setRuntimeFilter('');
    setSearchQuery('');
    setPage(1);
  }

  function handlePageSizeChange(rawValue: string) {
    const nextSize = normalizeMCPAuthPageSize(rawValue, DEFAULT_MCP_AUTH_PAGE_SIZE);
    setPageSize(nextSize);
    setPage(1);
    saveStoredMCPAuthPageSize(
      typeof window !== 'undefined' ? window.localStorage : null,
      nextSize,
      MCP_AUTH_PAGE_SIZE_STORAGE_KEY
    );
  }

  function handleToggleTreeExpand(groupId: string) {
    setCollapsedTreeIds((prev) => {
      const next = new Set(prev);
      if (next.has(groupId)) next.delete(groupId);
      else next.add(groupId);
      return next;
    });
  }

  function handleExpandAllTree() {
    setCollapsedTreeIds(new Set());
  }

  function handleCollapseAllTree() {
    setCollapsedTreeIds(new Set(allExpandableTreeIds));
  }

  const statusMetrics = useMemo(() => {
    const items: Array<{
      id: MCPAuthStatusFilter;
      label: string;
      count: number;
      dotClass?: string;
    }> = [
      { id: 'all', label: t('mcp.filter_all'), count: scopedCounts.all },
      {
        id: 'authorized',
        label: t('mcp.filter_authorized'),
        count: scopedCounts.authorized,
        dotClass: 'bg-status-ok',
      },
      {
        id: 'high_risk',
        label: t('mcp.filter_high_risk'),
        count: scopedCounts.high_risk,
        dotClass: 'bg-destructive',
      },
      {
        id: 'denied',
        label: t('mcp.denied'),
        count: scopedCounts.denied,
        dotClass: 'bg-muted-foreground/40',
      },
    ];
    if (scopedCounts.expired > 0 || statusFilter === 'expired') {
      items.push({
        id: 'expired',
        label: t('mcp.expired'),
        count: scopedCounts.expired,
        dotClass: 'bg-status-warn',
      });
    }
    return items;
  }, [scopedCounts, statusFilter, t]);

  function renderSiteAuthRow(item: MCPSiteAuthEvaluation) {
    const {
      site: st,
      permission: perm,
      scopes,
      allowedRoots: roots,
      hasAuth,
      expired,
      hasFileScope,
      isUnrestrictedRoots,
    } = item;
    const archived = Boolean(st.archived_at);
    const runtimeLabel = getRuntimeMeta(st.runtime, t).label;
    const statusMeta = resolveSiteStatusMeta(st);
    const activePresetId = hasAuth ? getActiveScopePreset(scopePresets, scopes) : null;
    const activePreset = activePresetId ? presetById.get(activePresetId) : undefined;
    const relativeSubgroup = relativeSubgroupBySiteId.get(st.id);

    return (
      <TableRow key={st.id} data-testid={`mcp-site-row-${st.id}`}>
        <TableCell className="w-72 max-w-72 ps-3">
          <div className="flex min-w-0 items-start gap-2">
            <RuntimeIcon runtime={st.runtime} className="mt-1 size-4 shrink-0" />
            <div className="flex min-w-0 flex-1 flex-col gap-1">
              <div className="flex min-w-0 flex-wrap items-center gap-1">
                <TooltipLabel content={t(statusMeta.labelKey)} touchBehavior="none">
                  <span
                    aria-hidden="true"
                    className={cn('size-2 shrink-0 rounded-full', statusMeta.dotClass)}
                  />
                </TooltipLabel>
                <TruncatedTooltip
                  className="max-w-44 font-medium text-foreground"
                  content={st.name}
                >
                  {st.name}
                </TruncatedTooltip>
                <span className="shrink-0 rounded-sm bg-muted px-1 py-0 text-3xs font-medium text-muted-foreground">
                  {runtimeLabel}
                </span>
                {relativeSubgroup && (
                  <button
                    type="button"
                    data-testid={`mcp-site-subgroup-chip-${st.id}`}
                    onClick={() => handleSelectGroup(relativeSubgroup.groupId)}
                    className="focus-ring inline-flex max-w-36 cursor-pointer items-center gap-1 rounded-sm border border-border/70 bg-muted/40 px-1 py-0 text-3xs text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
                  >
                    <HugeiconsIcon
                      icon={Folder01Icon}
                      strokeWidth={2}
                      className="size-3 shrink-0"
                    />
                    <span className="truncate">{relativeSubgroup.label}</span>
                  </button>
                )}
                {archived && (
                  <Badge variant="secondary" className="text-3xs">
                    {t('sites.status_archived')}
                  </Badge>
                )}
              </div>
              {st.endpoint && (
                <TruncatedTooltip
                  className="max-w-60 font-mono text-2xs text-muted-foreground"
                  content={st.endpoint}
                  data-testid={`mcp-site-endpoint-${st.id}`}
                >
                  {st.endpoint}
                </TruncatedTooltip>
              )}
            </div>
          </div>
        </TableCell>

        <TableCell className="min-w-64 whitespace-normal">
          <div className="flex flex-col gap-1" data-testid={`mcp-site-scopes-${st.id}`}>
            {!hasAuth ? (
              <div>
                <span className="inline-flex items-center gap-2 rounded-sm border border-border/60 bg-muted/30 px-2 py-0 text-2xs text-muted-foreground">
                  <span
                    aria-hidden="true"
                    className="size-1 shrink-0 rounded-full bg-muted-foreground/50"
                  />
                  {t('mcp.denied')}
                </span>
              </div>
            ) : (
              <>
                {(expired || activePreset) && (
                  <div className="flex flex-wrap items-center gap-1">
                    {expired && (
                      <Badge variant="destructive" className="text-3xs">
                        {t('mcp.expired')}
                      </Badge>
                    )}
                    {!expired && activePreset && (
                      <Badge
                        variant={
                          activePreset.id === 'read_only_audit'
                            ? 'success'
                            : activePreset.id === 'standard_ops'
                              ? 'warning'
                              : 'destructive'
                        }
                        className="text-3xs"
                      >
                        {t(activePreset.labelKey)}
                      </Badge>
                    )}
                  </div>
                )}
                <div className="flex flex-wrap items-center gap-1">
                  {scopes.map((sc) => {
                    const isRisky = highRiskScopes.has(sc);
                    const descKey = scopeDescKeyById.get(sc);
                    return (
                      <span
                        key={sc}
                        title={descKey ? t(descKey) : undefined}
                        className={cn(
                          'inline-flex items-center rounded-sm border px-1 py-0 font-mono text-2xs',
                          isRisky
                            ? 'border-destructive/25 bg-destructive/10 font-medium text-destructive'
                            : 'border-status-ok/25 bg-status-ok/10 text-status-ok'
                        )}
                      >
                        {sc}
                      </span>
                    );
                  })}
                </div>
              </>
            )}
          </div>
        </TableCell>

        <TableCell className="min-w-36 whitespace-normal text-xs">
          {!hasAuth ? (
            <span className="text-muted-foreground/50">—</span>
          ) : (
            <div className="flex flex-col gap-1">
              {hasFileScope ? (
                isUnrestrictedRoots ? (
                  <div>
                    <span className="inline-flex items-center gap-1 rounded-sm border border-destructive/30 bg-destructive/10 px-1 py-0 font-mono text-2xs font-medium text-destructive">
                      * ({t('mcp.unrestricted_short')})
                    </span>
                  </div>
                ) : (
                  <div className="flex max-w-xs flex-wrap items-center gap-1">
                    {roots.map((rootPath) => (
                      <span
                        key={rootPath}
                        className="inline-flex max-w-48 items-center rounded-sm border border-border/80 bg-muted/40 px-1 py-0 font-mono text-2xs text-foreground"
                      >
                        <TruncatedTooltip content={rootPath} className="min-w-0 truncate">
                          {rootPath}
                        </TruncatedTooltip>
                      </span>
                    ))}
                  </div>
                )
              ) : (
                <span className="text-2xs text-muted-foreground/70">{t('mcp.no_file_scope')}</span>
              )}
              {perm?.expires_at && (
                <div
                  className={cn(
                    'font-mono text-2xs tabular-nums',
                    expired ? 'font-medium text-destructive' : 'text-muted-foreground'
                  )}
                >
                  {t('mcp.expires_prefix')} {formatLocalDateTime(perm.expires_at)}
                </div>
              )}
            </div>
          )}
        </TableCell>

        <TableCell align="end" className="pe-3">
          <div className="flex items-center justify-end gap-1 whitespace-nowrap">
            <Button
              size="xs"
              variant={hasAuth ? 'ghost' : 'outline'}
              data-testid={`edit-mcp-site-perm-${st.id}`}
              onClick={() => onEditSitePerm(st)}
              disabled={busy || archived}
            >
              <HugeiconsIcon icon={PencilEdit01Icon} strokeWidth={2} data-icon="inline-start" />
              {hasAuth ? t('mcp.edit_auth') : t('mcp.authorize')}
            </Button>
            {hasAuth && (
              <Button
                size="xs"
                variant="destructive-ghost"
                data-testid={`revoke-mcp-site-perm-${st.id}`}
                onClick={() => onRequestRevokeSitePerm(st)}
                disabled={busy}
              >
                {t('mcp.revoke')}
              </Button>
            )}
          </div>
        </TableCell>
      </TableRow>
    );
  }

  return (
    <section className="flex flex-col gap-3">
      <div className="flex flex-col gap-1">
        <h2 className="font-heading text-sm font-semibold text-foreground">
          <ZhHeadingText>{t('mcp.site_auths')}</ZhHeadingText>
        </h2>
        <p className="text-2xs text-muted-foreground">{t('mcp.auth_tier_note')}</p>
      </div>

      {sites.length === 0 ? (
        <div className="rounded-xl border border-border/70 bg-card">
          <EmptyState
            size="card"
            data-testid="mcp-empty-sites"
            icon={{ name: 'globe', tone: 'accent' }}
            title={t('empty.mcp_no_sites')}
            actions={
              onCreateSite
                ? [
                    {
                      label: t('sites.new_site'),
                      onClick: onCreateSite,
                      variant: 'ghost',
                      icon: PlusSignIcon,
                      testId: 'mcp-empty-create-site-btn',
                    },
                  ]
                : undefined
            }
          />
        </div>
      ) : (
        <div
          data-testid="mcp-site-auths-workbench"
          className="grid grid-cols-1 rounded-xl border border-border/70 bg-card lg:grid-cols-[236px_minmax(0,1fr)]"
        >
          <MCPAuthGroupTree
            treeNodes={treeNodes}
            selectedGroupId={effectiveSelectedGroupId}
            expandedIds={expandedTreeIds}
            onSelectGroup={handleSelectGroup}
            onToggleExpand={handleToggleTreeExpand}
            onExpandAll={handleExpandAllTree}
            onCollapseAll={handleCollapseAllTree}
          />

          <div
            data-testid="mcp-auth-table-pane"
            className="flex min-w-0 flex-col rounded-b-xl lg:rounded-r-xl lg:rounded-bl-none"
          >
            <div className="flex min-h-11 flex-wrap items-center justify-between gap-2 border-b border-border/60 bg-muted/10 px-3 py-1">
              <RadioGroupPrimitive
                value={statusFilter}
                onValueChange={(next) => handleStatusFilterChange(next)}
                aria-label={t('mcp.filter_status_aria')}
                data-testid="mcp-auth-status-filters"
                className="flex flex-wrap items-center gap-2"
              >
                {statusMetrics.map((metric) => (
                  <RadioPrimitive.Root
                    key={metric.id}
                    value={metric.id}
                    data-slot="segmented-control-item"
                    data-testid={`mcp-auth-filter-${metric.id}`}
                    className={cn(
                      'relative inline-flex h-6 cursor-pointer items-center justify-center gap-2 rounded-sm border border-border bg-background px-2 text-xs whitespace-nowrap transition-colors outline-none select-none after:absolute after:-inset-y-2 after:inset-x-0 hover:bg-muted hover:text-foreground focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/50',
                      'font-normal text-muted-foreground data-checked:border-primary/40 data-checked:bg-primary/10 data-checked:font-medium data-checked:text-foreground data-checked:hover:bg-primary/15 dark:data-checked:border-primary/50 dark:data-checked:bg-primary/15 dark:data-checked:hover:bg-primary/20'
                    )}
                  >
                    {metric.dotClass && (
                      <span
                        aria-hidden="true"
                        className={cn('size-2 shrink-0 rounded-full', metric.dotClass)}
                      />
                    )}
                    <span>{metric.label}</span>
                    <span className="font-mono text-3xs tabular-nums opacity-75">
                      {metric.count}
                    </span>
                  </RadioPrimitive.Root>
                ))}
              </RadioGroupPrimitive>

              <div className="flex flex-wrap items-center gap-2">
                <InputGroup size="sm" className="w-56">
                  <InputGroupAddon align="inline-start">
                    <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
                  </InputGroupAddon>
                  <InputGroupInput
                    aria-label={t('mcp.search_sites_placeholder')}
                    placeholder={t('mcp.search_sites_placeholder')}
                    data-testid="mcp-auth-search-input"
                    value={searchQuery}
                    onChange={(e) => handleSearchQueryChange(e.target.value)}
                  />
                  {searchQuery && (
                    <InputGroupAddon align="inline-end">
                      <InputGroupButton
                        size="icon-xs"
                        aria-label={t('common.clear')}
                        data-testid="mcp-auth-search-clear-btn"
                        onClick={() => handleSearchQueryChange('')}
                      >
                        <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-3" />
                      </InputGroupButton>
                    </InputGroupAddon>
                  )}
                </InputGroup>

                <NativeSelect
                  size="sm"
                  className="w-32"
                  aria-label={t('sites.filter_runtime_aria')}
                  data-testid="mcp-auth-runtime-filter"
                  value={runtimeFilter}
                  onChange={(e) => handleRuntimeFilterChange(e.target.value as '' | RuntimeType)}
                >
                  <NativeSelectOption value="">{t('sites.all_runtimes')}</NativeSelectOption>
                  {RUNTIME_ORDER.map((rt) => (
                    <NativeSelectOption key={rt} value={rt}>
                      {getRuntimeMeta(rt, t).label}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>

                {hasActiveFilters && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="xs"
                    data-testid="mcp-auth-reset-filters-btn"
                    onClick={handleResetFilters}
                  >
                    {t('common.reset_filters')}
                  </Button>
                )}
              </div>
            </div>

            {breadcrumbGroups.length > 1 && (
              <div
                className="flex flex-wrap items-center gap-1 border-b border-border/60 bg-muted/20 px-3 py-1 text-xs text-muted-foreground"
                data-testid="mcp-auth-group-breadcrumb"
              >
                {breadcrumbGroups.map((group, idx) => {
                  const isLast = idx === breadcrumbGroups.length - 1;
                  const label = getGroupDisplayName(group, defaultGroupLabel);
                  return (
                    <React.Fragment key={group.id}>
                      {idx > 0 && (
                        <HugeiconsIcon
                          icon={ArrowRight01Icon}
                          strokeWidth={2}
                          className="size-3 shrink-0 opacity-60"
                        />
                      )}
                      {isLast ? (
                        <span className="font-medium text-foreground">{label}</span>
                      ) : (
                        <Button
                          type="button"
                          variant="ghost"
                          size="xs"
                          onClick={() => handleSelectGroup(group.id)}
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

            {scopedItems.length === 0 ? (
              <div className="flex flex-1 items-center">
                <EmptyState
                  size="card"
                  data-testid="mcp-empty-group-sites"
                  icon={{ name: 'folder', tone: 'neutral' }}
                  title={t('mcp.empty_group_sites')}
                  description={t('mcp.empty_group_sites_desc', {
                    group: selectedGroupDisplayName,
                  })}
                />
              </div>
            ) : filteredItems.length === 0 ? (
              <div className="flex flex-1 items-center">
                <EmptyState
                  size="card"
                  data-testid="mcp-empty-filtered-sites"
                  icon={{ name: 'search', tone: 'neutral' }}
                  title={t('mcp.empty_filtered_sites')}
                  description={t('mcp.empty_filtered_sites_desc')}
                  actions={[
                    {
                      label: t('common.reset_filters'),
                      onClick: handleResetFilters,
                      variant: 'secondary',
                      testId: 'mcp-empty-reset-filters-btn',
                    },
                  ]}
                />
              </div>
            ) : (
              <>
                <div className="flex-1">
                  <TooltipGroup side="top" sideOffset={4}>
                    <Table stickySurface="card" data-testid="mcp-site-perms-table">
                      <TableHeader>
                        <TableRow className="hover:bg-transparent">
                          <TableHead className="w-72 ps-3">{t('mcp.col_site')}</TableHead>
                          <TableHead className="min-w-64">{t('mcp.col_scopes')}</TableHead>
                          <TableHead className="min-w-36">{t('mcp.col_roots')}</TableHead>
                          <TableHead align="end" className="w-1 pe-3">
                            {t('mcp.col_actions')}
                          </TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>{pagedItems.map(renderSiteAuthRow)}</TableBody>
                    </Table>
                  </TooltipGroup>
                </div>

                <div
                  className="mt-auto flex shrink-0 flex-wrap items-center justify-between gap-2 rounded-b-xl border-t border-border/60 bg-muted/10 px-3 py-2 lg:rounded-br-xl lg:rounded-bl-none"
                  data-testid="mcp-auth-pagination"
                >
                  <span
                    className="font-mono text-2xs tabular-nums text-muted-foreground"
                    data-testid="mcp-auth-page-info"
                  >
                    {t('common.page_of_total', {
                      page: currentPage,
                      totalPages,
                      total: totalItems,
                    })}
                  </span>
                  <div className="flex items-center gap-2">
                    <NativeSelect
                      size="sm"
                      className="w-28"
                      aria-label={t('common.records_per_page')}
                      data-testid="mcp-auth-pagesize-select"
                      value={pageSize}
                      onChange={(e) => handlePageSizeChange(e.target.value)}
                    >
                      {MCP_AUTH_PAGE_SIZE_OPTIONS.map((size) => (
                        <NativeSelectOption key={size} value={size}>
                          {t('common.per_page_count', { count: size })}
                        </NativeSelectOption>
                      ))}
                    </NativeSelect>
                    <div className="flex items-center gap-1">
                      <Button
                        size="xs"
                        variant="ghost"
                        data-testid="mcp-auth-prev-page"
                        disabled={currentPage <= 1}
                        onClick={() => setPage(Math.max(1, currentPage - 1))}
                      >
                        <HugeiconsIcon
                          icon={ArrowLeft01Icon}
                          strokeWidth={2}
                          data-icon="inline-start"
                        />
                        {t('common.previous')}
                      </Button>
                      <Button
                        size="xs"
                        variant="ghost"
                        data-testid="mcp-auth-next-page"
                        disabled={currentPage >= totalPages}
                        onClick={() => setPage(Math.min(totalPages, currentPage + 1))}
                      >
                        {t('common.next')}
                        <HugeiconsIcon
                          icon={ArrowRight01Icon}
                          strokeWidth={2}
                          data-icon="inline-end"
                        />
                      </Button>
                    </div>
                  </div>
                </div>
              </>
            )}
          </div>
        </div>
      )}
    </section>
  );
};
