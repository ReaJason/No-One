import React, { useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowRight01Icon,
  Folder01Icon,
  FolderOpenIcon,
  InboxIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Button } from '@/components/ui/button';
import { ScrollArea } from '@/components/ui/scroll-area';
import { TooltipLabel, TruncatedTooltip } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';
import type { MCPGroupAuthTreeNode } from '@/lib/mcpAuthorizations';
import { getGroupDisplayName, isDefaultGroup } from '@/lib/site/siteGroups';

interface Props {
  treeNodes: MCPGroupAuthTreeNode[];
  selectedGroupId: string;
  expandedIds: Set<string>;
  onSelectGroup: (groupId: string) => void;
  onToggleExpand: (groupId: string) => void;
  onExpandAll: () => void;
  onCollapseAll: () => void;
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
  | { type: 'toggle'; groupId: string }
  | { type: 'select'; groupId: string }
  | { type: 'noop' };

function flattenVisibleTreeNodes(
  treeNodes: MCPGroupAuthTreeNode[],
  expandedIds: Set<string>,
  defaultGroupLabel: string
): VisibleTreeNode[] {
  const nodes: VisibleTreeNode[] = [];

  function walk(items: MCPGroupAuthTreeNode[], parentId: string | null) {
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

function resolveTreeKeyAction(
  key: string,
  currentIndex: number,
  visibleNodes: VisibleTreeNode[],
  expandedIds: Set<string>
): TreeKeyAction | null {
  const current = visibleNodes[currentIndex];
  if (!current) return null;

  if (key === 'ArrowDown') {
    const target = visibleNodes[currentIndex + 1];
    return target ? { type: 'focus', groupId: target.id } : { type: 'noop' };
  }
  if (key === 'ArrowUp') {
    const target = visibleNodes[currentIndex - 1];
    return target ? { type: 'focus', groupId: target.id } : { type: 'noop' };
  }
  if (key === 'Home') {
    return visibleNodes[0] ? { type: 'focus', groupId: visibleNodes[0].id } : { type: 'noop' };
  }
  if (key === 'End') {
    const last = visibleNodes[visibleNodes.length - 1];
    return last ? { type: 'focus', groupId: last.id } : { type: 'noop' };
  }
  if (key === 'ArrowRight') {
    if (!current.hasSubgroups) return { type: 'noop' };
    if (!expandedIds.has(current.id)) return { type: 'toggle', groupId: current.id };
    return current.firstChildId
      ? { type: 'focus', groupId: current.firstChildId }
      : { type: 'noop' };
  }
  if (key === 'ArrowLeft') {
    if (current.hasSubgroups && expandedIds.has(current.id)) {
      return { type: 'toggle', groupId: current.id };
    }
    return current.parentId ? { type: 'focus', groupId: current.parentId } : { type: 'noop' };
  }
  if (key === 'Enter' || key === ' ') {
    return { type: 'select', groupId: current.id };
  }
  return null;
}

function collectExpandableGroupIds(nodes: MCPGroupAuthTreeNode[], out: string[] = []): string[] {
  for (const node of nodes) {
    if (node.children.length > 0) {
      out.push(node.group.id);
      collectExpandableGroupIds(node.children, out);
    }
  }
  return out;
}

export const MCPAuthGroupTree: React.FC<Props> = ({
  treeNodes,
  selectedGroupId,
  expandedIds,
  onSelectGroup,
  onToggleExpand,
  onExpandAll,
  onCollapseAll,
}) => {
  const { t } = useI18n();
  const defaultGroupLabel = t('groups.default_name');
  const [activeGroupId, setActiveGroupId] = useState<string | null>(null);
  const treeItemRefs = useRef(new Map<string, HTMLElement>());

  const visibleNodes = useMemo(
    () => flattenVisibleTreeNodes(treeNodes, expandedIds, defaultGroupLabel),
    [defaultGroupLabel, expandedIds, treeNodes]
  );

  const visibleNodeIndexById = useMemo(() => {
    const map = new Map<string, number>();
    visibleNodes.forEach((node, index) => map.set(node.id, index));
    return map;
  }, [visibleNodes]);

  const expandableIds = useMemo(() => collectExpandableGroupIds(treeNodes), [treeNodes]);
  const hasNestedGroups = expandableIds.length > 0;
  const allExpanded = hasNestedGroups && expandableIds.every((id) => expandedIds.has(id));

  const focusableGroupId = useMemo(() => {
    if (activeGroupId && visibleNodeIndexById.has(activeGroupId)) {
      return activeGroupId;
    }
    if (selectedGroupId && visibleNodeIndexById.has(selectedGroupId)) {
      return selectedGroupId;
    }
    return visibleNodes[0]?.id ?? null;
  }, [activeGroupId, selectedGroupId, visibleNodeIndexById, visibleNodes]);

  function focusTreeItem(groupId: string) {
    setActiveGroupId(groupId);
    treeItemRefs.current.get(groupId)?.focus();
  }

  function handleTreeItemKeyDown(event: React.KeyboardEvent<HTMLElement>, groupId: string) {
    if (event.target !== event.currentTarget) return;
    const currentIndex = visibleNodeIndexById.get(groupId);
    if (currentIndex === undefined) return;
    const action = resolveTreeKeyAction(event.key, currentIndex, visibleNodes, expandedIds);
    if (!action) return;

    event.preventDefault();
    event.stopPropagation();

    if (action.type === 'focus') {
      focusTreeItem(action.groupId);
    } else if (action.type === 'toggle') {
      onToggleExpand(action.groupId);
    } else if (action.type === 'select') {
      onSelectGroup(action.groupId);
    }
  }

  function renderCountBadge(
    totalSiteCount: number,
    authorizedCount: number,
    highRiskCount: number,
    expiredCount: number,
    isSelected: boolean,
    testId: string
  ) {
    return (
      <span
        data-testid={testId}
        className={cn(
          'inline-flex shrink-0 items-center gap-1 px-1 font-mono text-3xs tabular-nums',
          isSelected ? 'text-foreground' : 'text-muted-foreground'
        )}
      >
        {highRiskCount > 0 && (
          <span aria-hidden="true" className="size-1 shrink-0 rounded-full bg-destructive" />
        )}
        {authorizedCount > 0 ? (
          <>
            <span className="font-medium text-status-ok">{authorizedCount}</span>
            <span className="opacity-45">/</span>
            <span>{totalSiteCount}</span>
          </>
        ) : expiredCount > 0 ? (
          <>
            <span className="font-medium text-status-warn">{expiredCount}</span>
            <span className="opacity-45">/</span>
            <span>{totalSiteCount}</span>
          </>
        ) : (
          <span>{totalSiteCount}</span>
        )}
      </span>
    );
  }

  function renderNode(node: MCPGroupAuthTreeNode, siblingIndex: number, siblingCount: number) {
    const { group, children, totalSiteCount, authorizedCount, highRiskCount, expiredCount, depth } =
      node;
    const displayName = getGroupDisplayName(group, defaultGroupLabel);
    const isDefault = isDefaultGroup(group);
    const isSelected = selectedGroupId === group.id;
    const isExpanded = expandedIds.has(group.id);
    const hasSubgroups = children.length > 0;

    return (
      <li key={group.id} role="none" className="relative select-none">
        <div
          ref={(element) => {
            if (element) treeItemRefs.current.set(group.id, element);
            else treeItemRefs.current.delete(group.id);
          }}
          role="treeitem"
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
          data-testid={`mcp-group-node-${group.id}`}
          style={{ paddingLeft: `${(depth - 1) * 12 + 4}px` }}
          className={cn(
            'focus-ring flex h-7 w-full cursor-pointer items-center gap-1 rounded-md pr-1 text-xs transition-colors',
            isSelected
              ? 'bg-primary/10 font-medium text-foreground'
              : 'text-muted-foreground hover:bg-muted/70 hover:text-foreground'
          )}
        >
          <span
            aria-hidden="true"
            data-testid={`mcp-group-toggle-${group.id}`}
            onClick={(event) => {
              event.stopPropagation();
              focusTreeItem(group.id);
              if (hasSubgroups) onToggleExpand(group.id);
            }}
            className={cn(
              'inline-flex size-6 shrink-0 items-center justify-center text-muted-foreground/80 transition-colors hover:text-foreground',
              !hasSubgroups && 'pointer-events-none opacity-0'
            )}
          >
            <HugeiconsIcon
              icon={ArrowRight01Icon}
              strokeWidth={2}
              className={cn(
                'size-3 transition-transform duration-150',
                isExpanded && hasSubgroups && 'rotate-90'
              )}
            />
          </span>

          <span
            aria-hidden="true"
            className={cn(
              'inline-flex shrink-0 items-center justify-center',
              isSelected ? 'text-primary' : 'text-muted-foreground'
            )}
          >
            <HugeiconsIcon
              icon={
                isDefault ? InboxIcon : isExpanded && hasSubgroups ? FolderOpenIcon : Folder01Icon
              }
              strokeWidth={2}
              className="size-4 shrink-0"
            />
          </span>

          {isDefault ? (
            <TooltipLabel
              content={t('groups.default_group_tooltip', { name: displayName })}
              side="right"
              touchBehavior="none"
            >
              <span className="min-w-0 flex-1 truncate">{displayName}</span>
            </TooltipLabel>
          ) : (
            <TruncatedTooltip
              focusable={false}
              content={displayName}
              side="right"
              className="min-w-0 flex-1"
            >
              {displayName}
            </TruncatedTooltip>
          )}

          {renderCountBadge(
            totalSiteCount,
            authorizedCount,
            highRiskCount,
            expiredCount,
            isSelected,
            `mcp-group-count-${group.id}`
          )}
        </div>

        {isExpanded && hasSubgroups && (
          <ul
            role="group"
            data-testid={`mcp-group-children-${group.id}`}
            className="noone-tree-children relative flex flex-col gap-1 pt-1"
          >
            <span
              aria-hidden="true"
              className="pointer-events-none absolute top-1 bottom-1 w-px bg-border/70"
              style={{ left: `${(depth - 1) * 12 + 12}px` }}
            />
            {children.map((child, index) => renderNode(child, index, children.length))}
          </ul>
        )}
      </li>
    );
  }

  return (
    <aside
      data-testid="mcp-auth-group-panel"
      className="flex flex-col rounded-t-xl border-b border-border/60 bg-muted/15 lg:rounded-l-xl lg:rounded-tr-none lg:border-r lg:border-b-0"
    >
      <div className="flex min-h-11 shrink-0 items-center justify-between gap-2 border-b border-border/60 px-3 py-1">
        <span className="text-xs font-medium text-foreground">{t('nav.groups')}</span>
        {hasNestedGroups && (
          <Button
            type="button"
            size="xs"
            variant="ghost"
            aria-label={allExpanded ? t('mcp.collapse_subgroups') : t('mcp.expand_subgroups')}
            data-testid="mcp-group-tree-expand-toggle"
            className="h-6 px-1 text-3xs text-muted-foreground hover:text-foreground"
            onClick={allExpanded ? onCollapseAll : onExpandAll}
          >
            {allExpanded ? t('mcp.collapse_subgroups') : t('mcp.expand_subgroups')}
          </Button>
        )}
      </div>

      <div className="flex flex-col p-2 lg:sticky lg:top-14">
        <ScrollArea variant="compact" className="max-h-64 lg:max-h-[calc(100vh-12rem)]">
          <ul
            role="tree"
            aria-label={t('groups.tree_aria')}
            data-testid="mcp-group-tree"
            className="flex flex-col gap-1"
          >
            {treeNodes.map((node, index) => renderNode(node, index, treeNodes.length))}
          </ul>
        </ScrollArea>
      </div>
    </aside>
  );
};
