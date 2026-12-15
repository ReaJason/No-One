import React, { useEffect, useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowDown01Icon,
  ArrowRight01Icon,
  Database01Icon,
  HardDriveIcon,
  RefreshIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import type { AppError } from '@/api';
import { EmptyState } from '@/components/empty/EmptyState';
import { FailedState } from '@/components/empty/FailedState';
import type { QuickPathBookmark } from '@/components/SiteWorkspaceWindow';
import { FolderIcon, FolderOpenIcon } from '@/components/file-manager/FileIcons';
import {
  getPathAncestors,
  getPathBaseName,
  getRootPath,
  normalizeRemotePath,
} from '@/components/file-manager/pathUtils';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { TooltipGroup, TooltipLabel } from '@/components/ui/tooltip';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useI18n } from '@/lib/i18n';
import { formatLocalDateTime } from '@/lib/time';
import type { FsListResponse } from '@/types';

interface TreeNode {
  path: string;
  title: string;
  children?: TreeNode[];
  loaded: boolean;
}

interface Props {
  siteId: string;
  currentPath: string;
  listing: FsListResponse | null;
  busy: boolean;
  offlineCachedMode?: boolean;
  quickPaths?: QuickPathBookmark[];
  cachedDirs?: Array<{ path: string; cachedAt: string }>;
  treeError?: AppError | null;
  onRetryTree?: () => void;
  onNavigate: (path: string) => void;
  onReload: () => void;
}

function upsertPathChain(nodes: TreeNode[], chain: string[]): TreeNode[] {
  const [head, ...rest] = chain;
  if (!head) return nodes;

  let matched = false;
  const next = nodes.map((node) => {
    if (node.path !== head) return node;
    matched = true;
    if (rest.length === 0) return node;
    return {
      ...node,
      children: upsertPathChain(node.children || [], rest),
    };
  });

  if (matched) return next;

  return [
    ...next,
    {
      path: head,
      title: getPathBaseName(head),
      loaded: false,
      children: rest.length > 0 ? upsertPathChain([], rest) : undefined,
    },
  ];
}

function updateNodeByPath(
  nodes: TreeNode[],
  targetPath: string,
  updater: (node: TreeNode) => TreeNode
): TreeNode[] {
  return nodes.map((node) => {
    if (node.path === targetPath) return updater(node);
    if (!node.children || node.children.length === 0) return node;
    return {
      ...node,
      children: updateNodeByPath(node.children, targetPath, updater),
    };
  });
}

function findNode(nodes: TreeNode[], targetPath: string): TreeNode | null {
  for (const node of nodes) {
    if (node.path === targetPath) return node;
    if (node.children) {
      const hit = findNode(node.children, targetPath);
      if (hit) return hit;
    }
  }
  return null;
}

export const RemoteFileTree: React.FC<Props> = ({
  siteId,
  currentPath,
  listing,
  busy,
  offlineCachedMode = false,
  quickPaths = [],
  cachedDirs = [],
  treeError = null,
  onRetryTree,
  onNavigate,
  onReload,
}) => {
  const { t } = useI18n();
  const [treeData, setTreeData] = useState<TreeNode[]>([]);
  const [expandedPaths, setExpandedPaths] = useState<Set<string>>(() => new Set());
  const showTreeSpin = useDelayedLoading(busy);

  // Reset tree when switching site
  useEffect(() => {
    setTreeData([]);
    setExpandedPaths(new Set());
  }, [siteId]);

  const normalizedCurrent = useMemo(
    () => (currentPath ? normalizeRemotePath(currentPath) : ''),
    [currentPath]
  );

  // Ensure root & ancestor chain for current path + quick bookmark roots
  useEffect(() => {
    if (!normalizedCurrent) return;
    const chain = getPathAncestors(normalizedCurrent);
    setTreeData((prev) => upsertPathChain(prev, chain));
    setExpandedPaths((prev) => {
      const next = new Set(prev);
      for (const ancestor of chain.slice(0, -1)) {
        next.add(ancestor);
      }
      return next;
    });
  }, [normalizedCurrent]);

  // Incrementally merge directory children whenever a new listing arrives
  useEffect(() => {
    if (!listing?.resolved_path) return;
    const dirPath = normalizeRemotePath(listing.resolved_path);
    const chain = getPathAncestors(dirPath);
    const subDirs = (listing.entries || [])
      .filter((e) => e.type === 'dir' && Boolean(e.path))
      .map((e) => ({
        path: normalizeRemotePath(e.path),
        title: e.name || getPathBaseName(e.path),
      }));

    setTreeData((prev) => {
      const ensured = upsertPathChain(prev, chain);
      return updateNodeByPath(ensured, dirPath, (node) => {
        const existingChildren = new Map((node.children || []).map((c) => [c.path, c]));
        // Only merge on page 1 (or preserve existing children if paginated)
        const mergedMap = new Map<string, TreeNode>();
        if (listing.page > 1) {
          for (const existing of node.children || []) {
            mergedMap.set(existing.path, existing);
          }
        }
        for (const sub of subDirs) {
          const prevChild = existingChildren.get(sub.path);
          mergedMap.set(sub.path, {
            path: sub.path,
            title: sub.title,
            loaded: prevChild?.loaded ?? false,
            children: prevChild?.children,
          });
        }
        const children = Array.from(mergedMap.values()).sort((a, b) =>
          a.title.localeCompare(b.title, undefined, { sensitivity: 'base' })
        );
        return {
          ...node,
          loaded: true,
          children,
        };
      });
    });

    setExpandedPaths((prev) => {
      const next = new Set(prev);
      for (const ancestor of chain.slice(0, -1)) {
        next.add(ancestor);
      }
      if (subDirs.length > 0) {
        next.add(dirPath);
      }
      return next;
    });
  }, [listing]);

  function handleToggleNode(node: TreeNode) {
    const isExpanded = expandedPaths.has(node.path);
    if (isExpanded) {
      setExpandedPaths((prev) => {
        const next = new Set(prev);
        next.delete(node.path);
        return next;
      });
      return;
    }
    setExpandedPaths((prev) => {
      const next = new Set(prev);
      next.add(node.path);
      return next;
    });
    if (!node.loaded && (!node.children || node.children.length === 0) && !offlineCachedMode) {
      onNavigate(node.path);
    }
  }

  function handleReloadTree() {
    const root = normalizedCurrent ? getRootPath(normalizedCurrent) : '/';
    const existingRoot = findNode(treeData, root);
    if (existingRoot) {
      setTreeData([
        {
          path: root,
          title: getPathBaseName(root),
          loaded: false,
          children: undefined,
        },
      ]);
      setExpandedPaths(new Set([root]));
    }
    onReload();
  }

  function renderTreeNode(node: TreeNode, depth: number) {
    const isExpanded = expandedPaths.has(node.path);
    const isSelected = normalizedCurrent === node.path;
    const isRoot = depth === 0;
    const hasChildren = Boolean(node.children && node.children.length > 0);
    const canExpand = !node.loaded || hasChildren;

    return (
      <li
        key={node.path}
        className="relative select-none"
        data-testid={`fs-tree-node-${node.path}`}
      >
        <div
          className={cn(
            'flex h-7 items-center gap-1 rounded-md pr-2 text-xs transition-colors',
            'hover:bg-muted/70 hover:text-foreground',
            isSelected && 'bg-sidebar-primary/12 font-medium text-sidebar-primary'
          )}
          style={{ paddingLeft: `${Math.min(depth, 8) * 10 + 4}px` }}
        >
          <button
            type="button"
            aria-label={
              isExpanded
                ? t('groups.collapse_aria', { name: node.title })
                : t('groups.expand_aria', { name: node.title })
            }
            disabled={!canExpand}
            onClick={(e) => {
              e.stopPropagation();
              if (canExpand) handleToggleNode(node);
            }}
            className={cn(
              'inline-flex size-4 shrink-0 items-center justify-center text-muted-foreground/80 hover:text-foreground',
              !canExpand && 'pointer-events-none opacity-25'
            )}
          >
            <HugeiconsIcon
              icon={isExpanded && hasChildren ? ArrowDown01Icon : ArrowRight01Icon}
              strokeWidth={2}
              className="size-3"
            />
          </button>

          <TooltipLabel content={node.path} side="right">
            <button
              type="button"
              onClick={() => onNavigate(node.path)}
              className="flex min-w-0 flex-1 items-center gap-2 py-1 text-left"
            >
              {isRoot ? (
                <HugeiconsIcon
                  icon={HardDriveIcon}
                  strokeWidth={2}
                  className={cn(
                    'size-3.5 shrink-0',
                    isSelected ? 'text-sidebar-primary' : 'text-muted-foreground'
                  )}
                />
              ) : isExpanded && hasChildren ? (
                <FolderOpenIcon className="size-3.5 shrink-0" />
              ) : (
                <FolderIcon className="size-3.5 shrink-0" />
              )}
              <span className="truncate font-mono text-[11px]">{node.title}</span>
            </button>
          </TooltipLabel>
        </div>

        {isExpanded && hasChildren && (
          <ul className="relative flex flex-col">
            <span
              aria-hidden="true"
              className="pointer-events-none absolute top-0 bottom-1 w-px bg-border/80"
              style={{ left: `${Math.min(depth, 8) * 10 + 11}px` }}
            />
            {node.children!.map((child) => renderTreeNode(child, depth + 1))}
          </ul>
        )}
      </li>
    );
  }

  return (
    <TooltipGroup side="right" sideOffset={4}>
      <div
        className="flex h-full min-h-0 min-w-0 flex-col bg-background"
        data-testid="fs-file-tree"
      >
        <div className="flex shrink-0 items-center justify-between gap-2 px-3 py-2">
          <span className="truncate text-xs font-medium text-muted-foreground">
            {t('fm.directories')}
          </span>
          <TooltipLabel content={t('fm.reload_tree')} side="bottom">
            <Button
              size="icon-xs"
              variant="ghost"
              aria-label={t('fm.reload_tree')}
              data-testid="fs-tree-reload-btn"
              disabled={busy}
              onClick={handleReloadTree}
            >
              <HugeiconsIcon
                icon={RefreshIcon}
                strokeWidth={2}
                className={cn('size-3.5', showTreeSpin && 'animate-spin')}
              />
            </Button>
          </TooltipLabel>
        </div>

        <div className="min-h-0 flex-1 overflow-x-hidden overflow-y-auto py-1">
          {treeData.length === 0 ? (
            busy ? (
              <div className="flex flex-col gap-2 px-3 py-2" aria-busy="true">
                <Skeleton className="h-5 w-32" />
                <Skeleton className="ml-4 h-5 w-28" />
                <Skeleton className="ml-4 h-5 w-24" />
              </div>
            ) : treeError ? (
              <FailedState
                size="card"
                error={treeError}
                title={t('empty.fm_tree_failed')}
                onRetry={onRetryTree ?? onReload}
                retrying={busy}
              />
            ) : (
              <EmptyState size="row" title={t('empty.fm_no_subfolders')} />
            )
          ) : (
            <ul
              role="tree"
              aria-label={t('fm.remote_tree_aria')}
              className="flex w-full flex-col gap-1 px-1"
            >
              {treeData.map((node) => renderTreeNode(node, 0))}
            </ul>
          )}
        </div>

        {/* Quick Jump Locations (from Diagnostics Snapshot) */}
        {!offlineCachedMode && quickPaths.length > 0 && (
          <div className="shrink-0 px-2 pb-2 pt-3">
            <div className="mb-1 px-2 text-[11px] font-medium text-muted-foreground">
              {t('fm.locations')}
            </div>
            <div className="flex flex-col gap-1">
              {quickPaths.map((qp) => {
                const active = normalizedCurrent === normalizeRemotePath(qp.path);
                return (
                  <TooltipLabel key={qp.path} content={qp.path} side="right">
                    <button
                      type="button"
                      onClick={() => onNavigate(qp.path)}
                      className={cn(
                        'flex w-full items-center justify-between gap-2 rounded-md px-2 py-1 text-left text-[11px] transition-colors hover:bg-muted',
                        active && 'bg-sidebar-primary/10 font-medium text-sidebar-primary'
                      )}
                    >
                      <span className="flex min-w-0 items-center gap-2">
                        <FolderIcon className="size-3 shrink-0" />
                        <span className="truncate">{qp.label}</span>
                      </span>
                    </button>
                  </TooltipLabel>
                );
              })}
            </div>
          </div>
        )}

        {/* Offline Cached Directories */}
        {offlineCachedMode && cachedDirs.length > 0 && (
          <div className="shrink-0 px-2 pb-2 pt-3">
            <div className="mb-1 flex items-center gap-1 px-2 text-[11px] font-medium text-muted-foreground">
              <HugeiconsIcon
                icon={Database01Icon}
                strokeWidth={2}
                className="size-3 text-status-warn"
              />
              {t('fm.cached_dirs')}
            </div>
            <div className="flex max-h-36 flex-col gap-1 overflow-y-auto">
              {cachedDirs.map((cd) => {
                const active = normalizedCurrent === normalizeRemotePath(cd.path);
                return (
                  <TooltipLabel
                    key={cd.path}
                    content={t('fm.cached_at_title', { time: formatLocalDateTime(cd.cachedAt) })}
                    side="right"
                  >
                    <button
                      type="button"
                      onClick={() => onNavigate(cd.path)}
                      className={cn(
                        'truncate rounded-md px-2 py-1 text-left font-mono text-[11px] transition-colors hover:bg-muted',
                        active && 'bg-sidebar-primary/10 font-medium text-sidebar-primary'
                      )}
                    >
                      {cd.path}
                    </button>
                  </TooltipLabel>
                );
              })}
            </div>
          </div>
        )}
      </div>
    </TooltipGroup>
  );
};
