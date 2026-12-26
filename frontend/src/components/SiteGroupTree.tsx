import React, { useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowRight01Icon,
  Delete02Icon,
  Folder01Icon,
  FolderAddIcon,
  FolderOpenIcon,
  Home01Icon,
  InboxIcon,
  MoreHorizontalIcon,
  PencilEdit01Icon,
  PlusSignIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { useI18n } from '@/lib/i18n';
import {
  buildGroupTree,
  getGroupDisplayName,
  MAX_GROUP_DEPTH,
  type SiteGroupTreeNode,
} from '@/lib/siteGroups';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import {
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarMenu,
  SidebarMenuBadge,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarMenuSkeleton,
} from '@/components/ui/sidebar';
import { TooltipLabel, TruncatedTooltip } from '@/components/ui/tooltip';
import type { Site, SiteGroup } from '@/types';

export const SITE_DRAG_MIME = 'application/x-noone-site-id';

interface Props {
  groups: SiteGroup[];
  sites: Site[];
  loading?: boolean;
  isHomeTab: boolean;
  isSitesTab: boolean;
  selectedGroupId: string | null;
  expandedIds: Set<string>;
  onToggleExpand: (groupId: string) => void;
  onSelectHome: () => void;
  onSelectGroup: (groupId: string) => void;
  onCreateGroup: (parentId?: string | null) => void;
  onEditGroup: (group: SiteGroup) => void;
  onDeleteGroup: (node: SiteGroupTreeNode) => void;
  onDropSiteToGroup: (siteId: string, targetGroupId: string) => void;
}

interface VisibleTreeNode {
  id: string;
  parentId: string | null;
  firstChildId: string | null;
  hasSubgroups: boolean;
  label: string;
}

type TreeKeyAction =
  | { type: 'focus'; groupId: string }
  | { type: 'expand'; groupIds: string[] }
  | { type: 'toggle'; groupId: string }
  | { type: 'select'; groupId: string }
  | { type: 'noop' };

function flattenVisibleTreeNodes(
  treeNodes: SiteGroupTreeNode[],
  expandedIds: Set<string>,
  defaultGroupLabel: string
): VisibleTreeNode[] {
  const nodes: VisibleTreeNode[] = [];

  function walk(items: SiteGroupTreeNode[], parentId: string | null) {
    for (const item of items) {
      nodes.push({
        id: item.group.id,
        parentId,
        firstChildId: item.children[0]?.group.id ?? null,
        hasSubgroups: item.children.length > 0,
        label: getGroupDisplayName(item.group, defaultGroupLabel),
      });
      if (expandedIds.has(item.group.id)) {
        walk(item.children, item.group.id);
      }
    }
  }

  walk(treeNodes, null);
  return nodes;
}

function findTypeAheadNodeId(
  visibleNodes: VisibleTreeNode[],
  currentIndex: number,
  key: string
): string | null {
  const query = key.toLowerCase();
  const total = visibleNodes.length;
  for (let offset = 1; offset <= total; offset += 1) {
    const candidate = visibleNodes[(currentIndex + offset) % total];
    if (candidate.label.toLowerCase().startsWith(query)) {
      return candidate.id;
    }
  }
  return null;
}

function resolveHorizontalKeyAction(
  key: 'ArrowLeft' | 'ArrowRight',
  current: VisibleTreeNode,
  expandedIds: Set<string>
): TreeKeyAction {
  const isExpanded = expandedIds.has(current.id);
  if (key === 'ArrowRight') {
    if (!current.hasSubgroups) return { type: 'noop' };
    if (!isExpanded) return { type: 'toggle', groupId: current.id };
    return current.firstChildId
      ? { type: 'focus', groupId: current.firstChildId }
      : { type: 'noop' };
  }
  if (current.hasSubgroups && isExpanded) return { type: 'toggle', groupId: current.id };
  return current.parentId ? { type: 'focus', groupId: current.parentId } : { type: 'noop' };
}

function resolveTreeKeyAction(
  event: Pick<React.KeyboardEvent, 'key' | 'ctrlKey' | 'metaKey' | 'altKey'>,
  currentIndex: number,
  visibleNodes: VisibleTreeNode[],
  expandedIds: Set<string>
): TreeKeyAction | null {
  const current = visibleNodes[currentIndex];
  if (!current) return null;

  const focusTargets: Record<string, VisibleTreeNode | undefined> = {
    ArrowDown: visibleNodes[currentIndex + 1],
    ArrowUp: visibleNodes[currentIndex - 1],
    Home: visibleNodes[0],
    End: visibleNodes[visibleNodes.length - 1],
  };
  if (event.key in focusTargets) {
    const target = focusTargets[event.key];
    return target ? { type: 'focus', groupId: target.id } : { type: 'noop' };
  }

  if (event.key === 'ArrowLeft' || event.key === 'ArrowRight') {
    return resolveHorizontalKeyAction(event.key, current, expandedIds);
  }
  if (event.key === 'Enter' || event.key === ' ') {
    return { type: 'select', groupId: current.id };
  }
  if (event.key === '*') {
    const expandableIds = visibleNodes
      .filter(
        (node) =>
          node.parentId === current.parentId && node.hasSubgroups && !expandedIds.has(node.id)
      )
      .map((node) => node.id);
    return { type: 'expand', groupIds: expandableIds };
  }
  if (event.key.length === 1 && !event.ctrlKey && !event.metaKey && !event.altKey) {
    const matchId = findTypeAheadNodeId(visibleNodes, currentIndex, event.key);
    return matchId ? { type: 'focus', groupId: matchId } : null;
  }
  return null;
}

export const SiteGroupTree: React.FC<Props> = ({
  groups,
  sites,
  loading = false,
  isHomeTab,
  isSitesTab,
  selectedGroupId,
  expandedIds,
  onToggleExpand,
  onSelectHome,
  onSelectGroup,
  onCreateGroup,
  onEditGroup,
  onDeleteGroup,
  onDropSiteToGroup,
}) => {
  const { t } = useI18n();
  const defaultGroupLabel = t('groups.default_name');
  const [dragOverGroupId, setDragOverGroupId] = useState<string | null>(null);
  const [activeGroupId, setActiveGroupId] = useState<string | null>(null);
  const treeItemRefs = useRef(new Map<string, HTMLElement>());

  const treeNodes = useMemo(() => buildGroupTree(groups, sites), [groups, sites]);

  const visibleNodes = useMemo(
    () => flattenVisibleTreeNodes(treeNodes, expandedIds, defaultGroupLabel),
    [defaultGroupLabel, expandedIds, treeNodes]
  );

  const visibleNodeIndexById = useMemo(() => {
    const map = new Map<string, number>();
    visibleNodes.forEach((node, index) => map.set(node.id, index));
    return map;
  }, [visibleNodes]);

  const focusableGroupId = useMemo(() => {
    if (activeGroupId && visibleNodeIndexById.has(activeGroupId)) {
      return activeGroupId;
    }
    if (isSitesTab && selectedGroupId && visibleNodeIndexById.has(selectedGroupId)) {
      return selectedGroupId;
    }
    return visibleNodes[0]?.id ?? null;
  }, [activeGroupId, isSitesTab, selectedGroupId, visibleNodeIndexById, visibleNodes]);

  function focusTreeItem(groupId: string) {
    setActiveGroupId(groupId);
    treeItemRefs.current.get(groupId)?.focus();
  }

  function handleTreeItemKeyDown(event: React.KeyboardEvent<HTMLElement>, groupId: string) {
    if (event.target !== event.currentTarget) {
      const ownerItem = (event.target as HTMLElement).closest('[role="treeitem"]');
      if (ownerItem === event.currentTarget && event.key === 'Escape') {
        event.preventDefault();
        event.stopPropagation();
        focusTreeItem(groupId);
      }
      return;
    }

    const currentIndex = visibleNodeIndexById.get(groupId);
    if (currentIndex === undefined) return;
    const action = resolveTreeKeyAction(event, currentIndex, visibleNodes, expandedIds);
    if (!action) return;

    event.preventDefault();
    event.stopPropagation();

    if (action.type === 'focus') {
      focusTreeItem(action.groupId);
    } else if (action.type === 'toggle') {
      onToggleExpand(action.groupId);
    } else if (action.type === 'select') {
      onSelectGroup(action.groupId);
    } else if (action.type === 'expand') {
      for (const id of action.groupIds) onToggleExpand(id);
    }
  }

  function handleDragOver(e: React.DragEvent, groupId: string) {
    if (
      !e.dataTransfer.types.includes(SITE_DRAG_MIME) &&
      !e.dataTransfer.types.includes('text/plain')
    ) {
      return;
    }
    e.preventDefault();
    e.dataTransfer.dropEffect = 'move';
    if (dragOverGroupId !== groupId) {
      setDragOverGroupId(groupId);
    }
  }

  function handleDrop(e: React.DragEvent, groupId: string) {
    e.preventDefault();
    setDragOverGroupId(null);
    const siteId = e.dataTransfer.getData(SITE_DRAG_MIME) || e.dataTransfer.getData('text/plain');
    if (siteId) {
      onDropSiteToGroup(siteId, groupId);
    }
  }

  function renderNode(node: SiteGroupTreeNode, siblingIndex: number, siblingCount: number) {
    const { group, children, totalSiteCount, depth } = node;
    const displayName = getGroupDisplayName(group, defaultGroupLabel);
    const isSelected = isSitesTab && selectedGroupId === group.id;
    const isExpanded = expandedIds.has(group.id);
    const hasSubgroups = children.length > 0;
    const canAddSubgroup = !group.is_default && depth < MAX_GROUP_DEPTH;
    const isDropTarget = dragOverGroupId === group.id;

    return (
      <li key={group.id} role="none" className="relative select-none">
        <div
          data-sidebar-nav-item="true"
          data-sidebar-nav-active={isSelected ? 'true' : undefined}
          data-sidebar-lamp-row="true"
          data-drop-target={isDropTarget ? 'true' : undefined}
          draggable={false}
          className={cn(
            'group/tree-row relative z-[1] flex h-7 w-full items-center gap-1 rounded-md pr-1 text-xs text-(--sidebar-muted) transition-colors duration-150 ease-(--nav-ease)',
            'hover:bg-sidebar-accent hover:text-sidebar-foreground',
            'has-[[role=treeitem]:focus-visible]:ring-1 has-[[role=treeitem]:focus-visible]:ring-sidebar-ring',
            isSelected &&
              'bg-(--sidebar-hl-bg) font-medium text-sidebar-foreground shadow-(--sidebar-hl-shadow)',
            isDropTarget &&
              'bg-sidebar-primary/15 text-sidebar-primary ring-1 ring-inset ring-sidebar-primary'
          )}
          style={{ paddingLeft: `${(depth - 1) * 14 + 4}px` }}
          onDragOver={(e) => handleDragOver(e, group.id)}
          onDragLeave={() => {
            if (dragOverGroupId === group.id) setDragOverGroupId(null);
          }}
          onDrop={(e) => handleDrop(e, group.id)}
        >
          {/* Sibling role="treeitem" keeps the dropdown button outside treeitem to satisfy ARIA nesting rules. */}
          <div
            ref={(element) => {
              if (element) treeItemRefs.current.set(group.id, element);
              else treeItemRefs.current.delete(group.id);
            }}
            role="treeitem"
            aria-label={displayName}
            aria-level={depth}
            aria-posinset={siblingIndex + 1}
            aria-setsize={siblingCount}
            aria-selected={isSelected}
            aria-expanded={hasSubgroups ? isExpanded : undefined}
            tabIndex={focusableGroupId === group.id ? 0 : -1}
            onFocus={(event) => {
              event.stopPropagation();
              setActiveGroupId(group.id);
            }}
            onKeyDown={(event) => handleTreeItemKeyDown(event, group.id)}
            onClick={() => {
              focusTreeItem(group.id);
              onSelectGroup(group.id);
            }}
            data-testid={`group-tree-node-${group.id}`}
            className="flex min-w-0 flex-1 cursor-pointer items-center gap-1 outline-none"
          >
            <span
              aria-hidden="true"
              data-sidebar-nav-ignore="true"
              data-testid={`group-toggle-${group.id}`}
              data-disabled={!hasSubgroups ? 'true' : undefined}
              onClick={(e) => {
                e.stopPropagation();
                focusTreeItem(group.id);
                if (hasSubgroups) onToggleExpand(group.id);
              }}
              className={cn(
                'inline-flex size-4 shrink-0 cursor-pointer items-center justify-center text-muted-foreground/80 transition-colors hover:text-foreground',
                !hasSubgroups && 'pointer-events-none opacity-0'
              )}
            >
              <HugeiconsIcon
                icon={ArrowRight01Icon}
                strokeWidth={2}
                className={cn(
                  'size-3 transition-transform duration-200 ease-(--nav-ease)',
                  isExpanded && hasSubgroups && 'rotate-90'
                )}
              />
            </span>

            <span
              draggable={false}
              data-testid={`group-select-${group.id}`}
              onClick={(e) => {
                e.stopPropagation();
                focusTreeItem(group.id);
                onSelectGroup(group.id);
              }}
              className="flex min-w-0 flex-1 cursor-pointer select-none items-center gap-2 py-1 text-left"
            >
              <span
                data-sidebar-lamp-icon="true"
                className={cn(
                  'pointer-events-none inline-flex shrink-0 items-center justify-center transition-colors duration-150 ease-(--nav-ease)',
                  isSelected ? 'text-sidebar-foreground' : 'text-muted-foreground'
                )}
              >
                <HugeiconsIcon
                  icon={
                    group.is_default
                      ? InboxIcon
                      : isExpanded && hasSubgroups
                        ? FolderOpenIcon
                        : Folder01Icon
                  }
                  strokeWidth={2}
                  className="size-4 shrink-0"
                />
              </span>
              {group.is_default ? (
                <TooltipLabel
                  content={t('groups.default_group_tooltip', { name: displayName })}
                  side="right"
                  touchBehavior="none"
                >
                  <span data-sidebar-lamp-text="true" className="min-w-0 flex-1 truncate">
                    {displayName}
                  </span>
                </TooltipLabel>
              ) : (
                <TruncatedTooltip
                  focusable={false}
                  content={displayName}
                  side="right"
                  data-sidebar-lamp-text="true"
                  className="min-w-0 flex-1"
                >
                  {displayName}
                </TruncatedTooltip>
              )}
            </span>

            <span
              data-tree-count="true"
              data-testid={`group-count-${group.id}`}
              className={cn(
                'shrink-0 px-1 font-mono text-3xs tabular-nums transition-colors duration-150 ease-(--nav-ease)',
                isSelected ? 'text-sidebar-foreground/80' : 'text-muted-foreground'
              )}
            >
              {totalSiteCount}
            </span>
          </div>

          {!group.is_default && (
            <div
              data-tree-actions="true"
              data-sidebar-nav-ignore="true"
              className="flex shrink-0 items-center"
              onClick={(e) => e.stopPropagation()}
            >
              <DropdownMenu>
                <TooltipLabel content={t('groups.more_actions')} side="right">
                  <DropdownMenuTrigger
                    render={
                      <button
                        type="button"
                        aria-label={t('groups.more_actions_aria', { name: displayName })}
                        data-testid={`group-actions-menu-${group.id}`}
                        className={cn(
                          'inline-flex size-6 cursor-pointer items-center justify-center rounded-sm text-muted-foreground transition-[opacity,color,background-color] hover:bg-sidebar-accent hover:text-foreground focus-visible:opacity-100 focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-sidebar-ring data-popup-open:bg-sidebar-accent data-popup-open:text-foreground data-popup-open:opacity-100',
                          isSelected
                            ? 'opacity-80'
                            : '[@media(hover:hover)]:opacity-45 [@media(hover:hover)]:group-hover/tree-row:opacity-100'
                        )}
                      />
                    }
                  >
                    <HugeiconsIcon icon={MoreHorizontalIcon} strokeWidth={2} className="size-4" />
                  </DropdownMenuTrigger>
                </TooltipLabel>
                <DropdownMenuContent align="end" className="w-40">
                  {canAddSubgroup && (
                    <DropdownMenuItem
                      data-testid={`group-add-child-${group.id}`}
                      onClick={() => onCreateGroup(group.id)}
                    >
                      <HugeiconsIcon icon={FolderAddIcon} strokeWidth={2} />
                      {t('groups.new_subgroup')}
                    </DropdownMenuItem>
                  )}
                  <DropdownMenuItem
                    data-testid={`group-edit-${group.id}`}
                    onClick={() => onEditGroup(group)}
                  >
                    <HugeiconsIcon icon={PencilEdit01Icon} strokeWidth={2} />
                    {t('groups.edit_group')}
                  </DropdownMenuItem>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem
                    variant="destructive"
                    data-testid={`group-delete-${group.id}`}
                    onClick={() => onDeleteGroup(node)}
                  >
                    <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                    {t('groups.delete_group')}
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            </div>
          )}
        </div>

        {isExpanded && hasSubgroups && (
          <ul
            className="noone-tree-children relative flex flex-col gap-1 pt-1"
            role="group"
            data-testid={`group-children-${group.id}`}
          >
            <span
              aria-hidden="true"
              className="pointer-events-none absolute top-1 bottom-1 w-px bg-sidebar-border/80"
              style={{ left: `${(depth - 1) * 14 + 11}px` }}
            />

            {children.map((child, index) => renderNode(child, index, children.length))}
          </ul>
        )}
      </li>
    );
  }

  return (
    <SidebarGroup className="pt-2">
      <SidebarGroupLabel>{t('nav.workspace')}</SidebarGroupLabel>
      <SidebarGroupContent>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton
              isActive={isHomeTab}
              aria-current={isHomeTab ? 'page' : undefined}
              tooltip={t('nav.home')}
              data-testid="nav-home"
              onClick={onSelectHome}
            >
              <HugeiconsIcon icon={Home01Icon} strokeWidth={2} />
              <span>{t('nav.home')}</span>
            </SidebarMenuButton>
            <SidebarMenuBadge>{sites.length}</SidebarMenuBadge>
          </SidebarMenuItem>
        </SidebarMenu>

        {/* Hierarchical Site Groups Tree */}
        <div
          data-scroll-group={t('nav.groups')}
          className="mt-3 pt-1 group-data-[collapsible=icon]:hidden"
        >
          <div className="mb-1 flex items-center justify-between px-2">
            <span className="text-2xs font-medium tracking-[0.02em] text-sidebar-foreground/55">
              {t('nav.groups')}
            </span>
            <TooltipLabel content={t('groups.modal_new')} side="right">
              <button
                type="button"
                aria-label={t('groups.modal_new')}
                onClick={() => onCreateGroup(null)}
                className="inline-flex h-5 cursor-pointer items-center gap-1 rounded-sm px-2 py-0 text-2xs font-medium text-sidebar-foreground/60 transition-colors hover:bg-sidebar-accent hover:text-sidebar-foreground"
                data-testid="create-group-btn"
              >
                <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} className="size-3" />
                <span>{t('nav.new')}</span>
              </button>
            </TooltipLabel>
          </div>
          {loading && groups.length === 0 ? (
            <SidebarMenu aria-busy="true" data-testid="site-group-tree-loading">
              {Array.from({ length: 3 }, (_, index) => (
                <SidebarMenuItem key={index}>
                  <SidebarMenuSkeleton showIcon />
                </SidebarMenuItem>
              ))}
            </SidebarMenu>
          ) : (
            <ul
              className="flex flex-col gap-1"
              role="tree"
              aria-label={t('groups.tree_aria')}
              data-testid="site-group-tree"
            >
              {treeNodes.map((node, index) => renderNode(node, index, treeNodes.length))}
            </ul>
          )}
        </div>
      </SidebarGroupContent>
    </SidebarGroup>
  );
};
