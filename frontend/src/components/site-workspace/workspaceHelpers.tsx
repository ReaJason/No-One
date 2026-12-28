import { lazy, memo, useEffect, useRef, type ReactNode } from 'react';

import type { ErrorCategory } from '@/api';
import { Kbd } from '@/components/ui/kbd';
import { usePageScrollRegistry } from '@/components/ui/page-scroll-context';
import { PageScrollBar } from '@/components/ui/scroll-area';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { useI18n, type TranslateFn } from '@/lib/i18n';
import type { FileManagerSubView, Site, SiteTab } from '@/types';

export type GateState = 'none' | 'probing' | 'connected' | 'failed' | 'cached';

export const CONFIG_ERROR_CATEGORIES: ReadonlySet<ErrorCategory> = new Set([
  'invalid_config',
  'auth_failed',
  'credential_rebind',
  'tls_failed',
  'proxy_failed',
  'script_not_deployed',
  'runtime_mismatch',
]);

const loadFileManagerView = () => import('@/components/FileManagerView');
const loadPortScanView = () => import('@/components/PortScanView');
const loadProcNetView = () => import('@/components/ProcNetView');
const loadHttpRepeaterView = () => import('@/components/HttpRepeaterView');
const loadJavaContainerView = () => import('@/components/JavaContainerView');
const loadDotNetContainerView = () => import('@/components/DotNetContainerView');
const loadDotNetExecView = () => import('@/components/DotNetExecView');
const loadJavaExecView = () => import('@/components/JavaExecView');
const loadJavaInspectorView = () => import('@/components/JavaInspectorView');
const loadPluginsView = () => import('@/components/PluginsView');
const loadDatabaseView = () => import('@/components/database/DatabaseView');
const loadReconView = () => import('@/components/ReconView');

export const FileManagerView = lazy(() =>
  loadFileManagerView().then((module) => ({ default: module.FileManagerView }))
);
export const PortScanView = lazy(() =>
  loadPortScanView().then((module) => ({ default: module.PortScanView }))
);
export const ProcNetView = lazy(() =>
  loadProcNetView().then((module) => ({ default: module.ProcNetView }))
);
export const HttpRepeaterView = lazy(() =>
  loadHttpRepeaterView().then((module) => ({ default: module.HttpRepeaterView }))
);
export const JavaContainerView = lazy(() =>
  loadJavaContainerView().then((module) => ({ default: module.JavaContainerView }))
);
export const DotNetContainerView = lazy(() =>
  loadDotNetContainerView().then((module) => ({ default: module.DotNetContainerView }))
);
export const DotNetExecView = lazy(() =>
  loadDotNetExecView().then((module) => ({ default: module.DotNetExecView }))
);
export const JavaExecView = lazy(() =>
  loadJavaExecView().then((module) => ({ default: module.JavaExecView }))
);
export const JavaInspectorView = lazy(() =>
  loadJavaInspectorView().then((module) => ({ default: module.JavaInspectorView }))
);
export const PluginsView = lazy(() =>
  loadPluginsView().then((module) => ({ default: module.PluginsView }))
);
export const DatabaseView = lazy(() =>
  loadDatabaseView().then((module) => ({ default: module.DatabaseView }))
);
export const ReconView = lazy(() =>
  loadReconView().then((module) => ({ default: module.ReconView }))
);

export function warmWorkspaceViews(runtime: Site['runtime'] | undefined): void {
  const containerLoader =
    runtime === 'java'
      ? loadJavaContainerView
      : runtime === 'dotnet'
        ? loadDotNetContainerView
        : null;
  void Promise.allSettled([
    loadFileManagerView(),
    loadPortScanView(),
    loadProcNetView(),
    loadHttpRepeaterView(),
    ...(containerLoader ? [containerLoader()] : []),
    ...(runtime === 'dotnet' ? [loadDotNetExecView()] : []),
    ...(runtime === 'java' ? [loadJavaExecView(), loadJavaInspectorView()] : []),
    loadPluginsView(),
    loadDatabaseView(),
    loadReconView(),
  ]);
}

export const KeepAliveTabPanel = memo(
  function KeepAliveTabPanel({
    active,
    viewportLocked,
    children,
  }: {
    active: boolean;
    viewportLocked: boolean;
    children: ReactNode;
  }) {
    const ref = useRef<HTMLDivElement | null>(null);
    useEffect(() => {
      const el = ref.current;
      if (!el) return;
      if (active) {
        el.removeAttribute('inert');
      } else {
        el.setAttribute('inert', '');
      }
    }, [active]);

    let panelClassName = 'hidden';
    if (viewportLocked) {
      panelClassName = active
        ? 'absolute inset-0 flex min-h-0 min-w-0 flex-col gap-6 overflow-hidden'
        : 'hidden';
    } else if (active) {
      panelClassName = 'flex min-w-0 flex-1 flex-col gap-6';
    }

    return (
      <div ref={ref} aria-hidden={!active || undefined} className={panelClassName}>
        {children}
      </div>
    );
  },
  (prev, next) => !prev.active && !next.active
);

export function WorkspacePageScrollBar({ enabled }: { enabled: boolean }) {
  const registry = usePageScrollRegistry();
  return (
    <PageScrollBar
      enabled={enabled}
      topOffset={48}
      landmarks={registry?.landmarks}
      searchMatches={registry?.searchMatches}
    />
  );
}

export function WorkspaceViewLoading() {
  const { t } = useI18n();
  return (
    <div
      role="status"
      aria-busy="true"
      data-testid="workspace-view-loading"
      className="flex min-h-0 flex-1 flex-col gap-4"
    >
      <div className="flex items-center gap-2 text-xs text-muted-foreground">
        <Spinner className="size-4" />
        <span>{t('ws.loading_view')}</span>
      </div>
      <Skeleton className="h-8 w-48" />
      <Skeleton className="h-24 w-full rounded-2xl" />
      <Skeleton className="h-64 w-full rounded-2xl" />
    </div>
  );
}

export function canUseFileManager(site: Site | null, cachedMode: boolean): boolean {
  if (!site) return false;
  if (site.runtime === 'asp') return false;
  if (cachedMode) return true;
  if (site.archived_at) return false;
  if (!site.endpoint || !site.credential_bound) return false;
  if (site.status === 'pending_deploy') return false;
  return true;
}

export function fileManagerDisabledReason(
  site: Site | null,
  cachedMode: boolean,
  t: TranslateFn
): string {
  if (!site) return t('ws.fm_loading');
  if (site.runtime === 'asp') return t('ws.fm_asp_unsupported');
  if (cachedMode) return t('ws.fm_cached_title');
  if (site.archived_at) return t('ws.fm_archived');
  if (!site.credential_bound) return t('ws.fm_need_rebind');
  if (!site.endpoint || site.status === 'pending_deploy') {
    return t('ws.fm_need_connect');
  }
  return t('nav.files');
}

export function canUseLiveTools(site: Site | null, cachedMode: boolean): boolean {
  if (!site) return false;
  if (cachedMode) return true;
  if (site.archived_at) return false;
  if (!site.endpoint || !site.credential_bound) return false;
  if (site.status === 'pending_deploy') return false;
  return true;
}

export function canUseSiteTab(site: Site | null, tab: SiteTab, cachedMode: boolean): boolean {
  if (tab === 'diagnostics') return true;
  if (tab === 'files') return canUseFileManager(site, cachedMode);
  const toolsOk = canUseLiveTools(site, cachedMode);
  if (tab === 'terminal') return toolsOk && site?.runtime !== 'asp';
  if (tab === 'container')
    return toolsOk && (site?.runtime === 'java' || site?.runtime === 'dotnet');
  if (tab === 'dotnet_exec') return toolsOk && site?.runtime === 'dotnet';
  if (tab === 'java_exec' || tab === 'java_inspector') return toolsOk && site?.runtime === 'java';
  return toolsOk;
}

export function canRenderSiteTab(site: Site | null, tab: SiteTab, cachedMode: boolean): boolean {
  return (
    canUseSiteTab(site, tab, cachedMode) ||
    (tab === 'java_inspector' && Boolean(site) && site?.runtime !== 'java')
  );
}

export interface InitialSiteRoute {
  tab: SiteTab;
  filesView: FileManagerSubView;
  mode?: 'cached';
}

export function parseInitialRoute(): InitialSiteRoute | null {
  const params = new URLSearchParams(window.location.search);
  const raw = params.get('tab');
  const mode = params.get('mode') === 'cached' ? 'cached' : undefined;
  if (raw === 'transfers') {
    return { tab: 'files', filesView: 'transfers', mode };
  }
  if (raw === 'files') {
    const view = params.get('view');
    return { tab: 'files', filesView: view === 'transfers' ? 'transfers' : 'browser', mode };
  }
  if (
    raw === 'diagnostics' ||
    raw === 'terminal' ||
    raw === 'portscan' ||
    raw === 'procnet' ||
    raw === 'http_repeater' ||
    raw === 'container' ||
    raw === 'dotnet_exec' ||
    raw === 'java_exec' ||
    raw === 'java_inspector' ||
    raw === 'plugins' ||
    raw === 'database' ||
    raw === 'recon'
  ) {
    return { tab: raw, filesView: 'browser', mode };
  }
  if (mode) {
    return { tab: 'diagnostics', filesView: 'browser', mode };
  }
  return null;
}

export const WORKSPACE_TAB_ORDER: readonly SiteTab[] = [
  'diagnostics',
  'files',
  'terminal',
  'database',
  'portscan',
  'procnet',
  'http_repeater',
  'recon',
  'container',
  'dotnet_exec',
  'java_exec',
  'java_inspector',
  'plugins',
];

export const MAX_WORKSPACE_NUMERIC_SHORTCUT = 9;

export function getRenderedWorkspaceTabs(runtime: Site['runtime'] | undefined): readonly SiteTab[] {
  if (runtime === 'java') {
    return WORKSPACE_TAB_ORDER.filter((t) => t !== 'dotnet_exec');
  }
  if (runtime === 'dotnet') {
    return WORKSPACE_TAB_ORDER.filter((t) => t !== 'java_exec' && t !== 'java_inspector');
  }
  return WORKSPACE_TAB_ORDER.filter(
    (t) => t !== 'container' && t !== 'dotnet_exec' && t !== 'java_exec' && t !== 'java_inspector'
  );
}

export function getWorkspaceTabShortcutNumber(
  runtime: Site['runtime'] | undefined,
  tab: SiteTab
): number | null {
  const index = getRenderedWorkspaceTabs(runtime).indexOf(tab);
  if (index < 0 || index >= MAX_WORKSPACE_NUMERIC_SHORTCUT) return null;
  return index + 1;
}

export const SHORTCUT_HOLD_DELAY_MS = 800;

export function renderShortcutKeys(shortcut: string) {
  if (shortcut.startsWith('⌘') && shortcut.length > 1) {
    return (
      <span className="inline-flex items-center gap-1">
        <span>⌘</span>
        <span>{shortcut.slice(1)}</span>
      </span>
    );
  }
  return shortcut;
}

export function renderShortcutTooltip(label: string, shortcut?: string) {
  if (!shortcut) return label;
  return (
    <span className="inline-flex items-center gap-2">
      <span>{label}</span>
      <Kbd className="h-4 min-w-4 border-border/80 bg-muted/60 text-2xs leading-none">
        {renderShortcutKeys(shortcut)}
      </Kbd>
    </span>
  );
}
