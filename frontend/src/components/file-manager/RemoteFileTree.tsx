import React, { useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowDown01Icon,
  ArrowRight01Icon,
  ArrowShrink01Icon,
  Database01Icon,
  Gps01Icon,
  HardDriveIcon,
  RefreshIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import type { AppError } from '@/api';
import { EmptyState } from '@/components/empty/EmptyState';
import { FailedState } from '@/components/empty/FailedState';
import { FolderIcon, FolderOpenIcon } from '@/components/file-manager/FileIcons';
import {
  getPathAncestors,
  getPathBaseName,
  getRootPath,
  isSameRemotePath,
  normalizeRemotePath,
} from '@/components/file-manager/pathUtils';
import { isQuickPathActive, type QuickPathBookmark } from '@/components/file-manager/quickPaths';
import { computeTreeScrollTarget } from '@/components/file-manager/treeScroll';
import {
  findNode,
  mergeFileRoots,
  resetTreeRoots,
  updateNodeByPath,
  upsertPathChain,
  type TreeNode,
} from '@/components/file-manager/treeState';
import { Button } from '@/components/ui/button';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Skeleton } from '@/components/ui/skeleton';
import { TooltipGroup, TooltipLabel } from '@/components/ui/tooltip';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useI18n } from '@/lib/i18n';
import { formatLocalDateTime } from '@/lib/time';
import type { CachedFSFileEntry, FsListResponse } from '@/types';

interface Props {
  siteId: string;
  currentPath: string;
  listing: FsListResponse | null;
  busy: boolean;
  offlineCachedMode?: boolean;
  fileRoots?: string[];
  quickPaths?: QuickPathBookmark[];
  resolvedPathAliases?: Record<string, string>;
  cachedDirs?: Array<{ path: string; cachedAt: string }>;
  cachedFiles?: CachedFSFileEntry[];
  activeFilePath?: string | null;
  treeError?: AppError | null;
  onRetryTree?: () => void;
  onNavigate: (path: string) => void;
  onOpenCachedFile?: (path: string) => void;
  onReload: () => void;
}

export const RemoteFileTree: React.FC<Props> = ({
  siteId,
  currentPath,
  listing,
  busy,
  offlineCachedMode = false,
  fileRoots = [],
  quickPaths = [],
  resolvedPathAliases,
  cachedDirs = [],
  cachedFiles = [],
  activeFilePath = null,
  treeError = null,
  onRetryTree,
  onNavigate,
  onOpenCachedFile,
  onReload,
}) => {
  const { t } = useI18n();
  const [treeData, setTreeData] = useState<TreeNode[]>([]);
  const [expandedPaths, setExpandedPaths] = useState<Set<string>>(() => new Set());
  const [scrollRequestNonce, setScrollRequestNonce] = useState(0);
  const treeScrollRef = useRef<HTMLDivElement | null>(null);
  const selectedRowRef = useRef<HTMLDivElement | null>(null);
  const hasAutoScrolledRef = useRef(false);
  const pendingScrollRef = useRef(false);
  const pendingForceAlignRef = useRef<string | null>(null);
  const showTreeSpin = useDelayedLoading(busy);

  // Reset tree when switching site
  useEffect(() => {
    setTreeData([]);
    setExpandedPaths(new Set());
    hasAutoScrolledRef.current = false;
    pendingScrollRef.current = false;
    pendingForceAlignRef.current = null;
  }, [siteId]);

  // Seed all known filesystem roots (e.g. C:\, D:\, E:\ on Windows) into the directory tree
  useEffect(() => {
    if (offlineCachedMode || fileRoots.length === 0) return;
    setTreeData((prev) => mergeFileRoots(prev, fileRoots));
  }, [siteId, offlineCachedMode, fileRoots]);

  const normalizedCurrent = useMemo(
    () => (currentPath ? normalizeRemotePath(currentPath) : ''),
    [currentPath]
  );

  // Ensure root & ancestor chain for current path and collapse unrelated previous branches
  useEffect(() => {
    if (!normalizedCurrent) return;
    const chain = getPathAncestors(normalizedCurrent);
    setTreeData((prev) => upsertPathChain(prev, chain));
    setExpandedPaths(new Set(chain.slice(0, -1)));
    pendingScrollRef.current = true;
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

    if (!normalizedCurrent || isSameRemotePath(dirPath, normalizedCurrent)) {
      setExpandedPaths(() => {
        const next = new Set(chain.slice(0, -1));
        if (subDirs.length > 0) {
          next.add(dirPath);
        }
        return next;
      });
      pendingScrollRef.current = true;
    }
  }, [listing, normalizedCurrent]);

  // Keep the selected directory row scrolled into view inside the tree container when location changes
  useEffect(() => {
    if (!pendingScrollRef.current || !normalizedCurrent) return;
    const container = treeScrollRef.current;
    const row = selectedRowRef.current;
    if (!container || !row) return;

    const frame = window.requestAnimationFrame(() => {
      const currentContainer = treeScrollRef.current;
      const currentRow = selectedRowRef.current;
      if (!currentContainer || !currentRow) return;

      pendingScrollRef.current = false;
      const pendingTarget = pendingForceAlignRef.current;
      const matchesPending = Boolean(
        pendingTarget && isQuickPathActive(normalizedCurrent, pendingTarget, resolvedPathAliases)
      );
      const listingMatchesCurrent = Boolean(
        listing?.resolved_path && isSameRemotePath(listing.resolved_path, normalizedCurrent)
      );
      if (matchesPending && listingMatchesCurrent) {
        pendingForceAlignRef.current = null;
      }

      const containerRect = currentContainer.getBoundingClientRect();
      const rowRect = currentRow.getBoundingClientRect();
      const scaleY =
        currentContainer.clientHeight > 0
          ? containerRect.height / currentContainer.clientHeight
          : 1;
      const safeScale = Number.isFinite(scaleY) && scaleY > 0 ? scaleY : 1;
      const rowOffsetTop =
        (rowRect.top - containerRect.top) / safeScale + currentContainer.scrollTop;
      const rowHeight = rowRect.height / safeScale;

      const targetTop = computeTreeScrollTarget({
        containerScrollTop: currentContainer.scrollTop,
        containerClientHeight: currentContainer.clientHeight,
        containerScrollHeight: currentContainer.scrollHeight,
        rowOffsetTop,
        rowHeight,
        forceAlign: matchesPending,
      });
      if (targetTop !== null) {
        const reduceMotion =
          typeof window.matchMedia === 'function' &&
          window.matchMedia('(prefers-reduced-motion: reduce)').matches;
        const behavior: ScrollBehavior =
          !hasAutoScrolledRef.current || reduceMotion ? 'auto' : 'smooth';
        if (typeof currentContainer.scrollTo === 'function') {
          currentContainer.scrollTo({ top: targetTop, behavior });
        } else {
          currentContainer.scrollTop = targetTop;
        }
      }
      hasAutoScrolledRef.current = true;
    });

    return () => window.cancelAnimationFrame(frame);
  }, [
    normalizedCurrent,
    listing,
    expandedPaths,
    treeData,
    resolvedPathAliases,
    scrollRequestNonce,
  ]);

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

  function handleCollapseAll() {
    setExpandedPaths(new Set());
  }

  function handleLocateCurrent() {
    if (!normalizedCurrent) return;
    const chain = getPathAncestors(normalizedCurrent);
    setTreeData((prev) => upsertPathChain(prev, chain));
    setExpandedPaths(new Set(chain));
    pendingForceAlignRef.current = normalizedCurrent;
    pendingScrollRef.current = true;
    setScrollRequestNonce((n) => n + 1);
  }

  function handleNavigateLocation(targetPath: string) {
    pendingForceAlignRef.current = targetPath;
    pendingScrollRef.current = true;
    if (isQuickPathActive(normalizedCurrent, targetPath, resolvedPathAliases)) {
      const chain = getPathAncestors(normalizedCurrent);
      setTreeData((prev) => upsertPathChain(prev, chain));
      setExpandedPaths((prev) => {
        const next = new Set(prev);
        for (const ancestor of chain.slice(0, -1)) {
          next.add(ancestor);
        }
        return next;
      });
      setScrollRequestNonce((n) => n + 1);
    }
    onNavigate(targetPath);
  }

  function handleReloadTree() {
    const root = normalizedCurrent ? getRootPath(normalizedCurrent) : '/';
    const existingRoot = findNode(treeData, root);
    if (existingRoot || fileRoots.length > 0) {
      setTreeData(resetTreeRoots(normalizedCurrent, offlineCachedMode ? [] : fileRoots));
      setExpandedPaths(new Set(normalizedCurrent ? [root] : []));
    }
    onReload();
  }

  function renderTreeNode(node: TreeNode, depth: number) {
    const isExpanded = expandedPaths.has(node.path);
    const isSelected = isSameRemotePath(normalizedCurrent, node.path);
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
          ref={isSelected ? selectedRowRef : undefined}
          data-selected={isSelected ? 'true' : 'false'}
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
          <div className="flex items-center gap-1">
            <TooltipLabel content={t('fm.locate_current_dir')} side="bottom">
              <Button
                size="icon-xs"
                variant="ghost"
                aria-label={t('fm.locate_current_dir')}
                data-testid="fs-tree-locate-btn"
                disabled={!normalizedCurrent}
                onClick={handleLocateCurrent}
              >
                <HugeiconsIcon icon={Gps01Icon} strokeWidth={2} className="size-3.5" />
              </Button>
            </TooltipLabel>
            <TooltipLabel content={t('fm.collapse_all_dirs')} side="bottom">
              <Button
                size="icon-xs"
                variant="ghost"
                aria-label={t('fm.collapse_all_dirs')}
                data-testid="fs-tree-collapse-all-btn"
                onClick={handleCollapseAll}
              >
                <HugeiconsIcon icon={ArrowShrink01Icon} strokeWidth={2} className="size-3.5" />
              </Button>
            </TooltipLabel>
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
        </div>

        <ScrollArea
          className="min-h-0 flex-1"
          viewportRef={treeScrollRef}
          viewportClassName="py-1 pr-4"
          viewportProps={{ 'data-testid': 'fs-tree-scroll' }}
        >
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
        </ScrollArea>

        {/* Quick Jump Locations (from Diagnostics Snapshot) */}
        {!offlineCachedMode && quickPaths.length > 0 && (
          <div className="shrink-0 px-2 pb-2 pt-3">
            <div className="mb-1 px-2 text-[11px] font-medium text-muted-foreground">
              {t('fm.locations')}
            </div>
            <div className="flex flex-col gap-1">
              {quickPaths.map((qp) => {
                const active = isQuickPathActive(normalizedCurrent, qp.path, resolvedPathAliases);
                return (
                  <TooltipLabel key={`${qp.id}:${qp.path}`} content={qp.path} side="right">
                    <button
                      type="button"
                      data-testid={`fs-quick-path-${qp.id}`}
                      data-active={active ? 'true' : 'false'}
                      aria-current={active ? 'location' : undefined}
                      onClick={() => handleNavigateLocation(qp.path)}
                      className={cn(
                        'flex w-full items-center justify-between gap-2 rounded-md px-2 py-1 text-left text-[11px] transition-colors hover:bg-muted',
                        active && 'bg-sidebar-primary/12 font-medium text-sidebar-primary'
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
          <div className="shrink-0 px-2 pb-2 pt-3" data-testid="fs-cached-dirs-list">
            <div className="mb-1 flex items-center gap-1 px-2 text-[11px] font-medium text-muted-foreground">
              <HugeiconsIcon
                icon={Database01Icon}
                strokeWidth={2}
                className="size-3 text-status-warn"
              />
              {t('fm.cached_dirs')}
            </div>
            <ScrollArea className="max-h-36" viewportClassName="pr-4">
              <div className="flex min-w-0 flex-col gap-1">
                {cachedDirs.map((cd) => {
                  const active = isSameRemotePath(normalizedCurrent, cd.path);
                  return (
                    <TooltipLabel
                      key={cd.path}
                      content={t('fm.cached_at_title', { time: formatLocalDateTime(cd.cachedAt) })}
                      side="right"
                    >
                      <button
                        type="button"
                        data-active={active ? 'true' : 'false'}
                        aria-current={active ? 'location' : undefined}
                        onClick={() => handleNavigateLocation(cd.path)}
                        className={cn(
                          'w-full shrink-0 truncate rounded-md px-2 py-1 text-left font-mono text-[11px] transition-colors hover:bg-muted',
                          active && 'bg-sidebar-primary/12 font-medium text-sidebar-primary'
                        )}
                      >
                        {cd.path}
                      </button>
                    </TooltipLabel>
                  );
                })}
              </div>
            </ScrollArea>
          </div>
        )}

        {/* Offline Cached Files */}
        {offlineCachedMode && cachedFiles.length > 0 && onOpenCachedFile && (
          <div
            className="shrink-0 border-t border-border/60 px-2 pb-2 pt-3"
            data-testid="fs-cached-files-list"
          >
            <div className="mb-1 flex items-center gap-1 px-2 text-[11px] font-medium text-muted-foreground">
              <HugeiconsIcon
                icon={Database01Icon}
                strokeWidth={2}
                className="size-3 text-primary"
              />
              {t('fm.cached_files_section')}
            </div>
            <ScrollArea className="max-h-36" viewportClassName="pr-4">
              <div className="flex min-w-0 flex-col gap-1">
                {cachedFiles.map((cf) => {
                  const active = Boolean(
                    activeFilePath && isSameRemotePath(activeFilePath, cf.resolved_path)
                  );
                  return (
                    <TooltipLabel
                      key={cf.id}
                      content={`${cf.resolved_path} · ${formatLocalDateTime(cf.cached_at)}`}
                      side="right"
                    >
                      <button
                        type="button"
                        data-testid={`fs-cached-file-shortcut-${cf.path_key}`}
                        data-active={active ? 'true' : 'false'}
                        onClick={() => onOpenCachedFile(cf.resolved_path)}
                        className={cn(
                          'w-full shrink-0 truncate rounded-md px-2 py-1 text-left font-mono text-[11px] transition-colors hover:bg-muted',
                          active && 'bg-sidebar-primary/12 font-medium text-sidebar-primary'
                        )}
                      >
                        {cf.resolved_path}
                      </button>
                    </TooltipLabel>
                  );
                })}
              </div>
            </ScrollArea>
          </div>
        )}
      </div>
    </TooltipGroup>
  );
};
