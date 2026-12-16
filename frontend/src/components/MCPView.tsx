import React, { useEffect, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  Copy01Icon,
  Key01Icon,
  McpServerIcon,
  PencilEdit01Icon,
  Plug01Icon,
  PlusSignIcon,
  RefreshIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError, formatErrorHint, type AppError } from '@/api';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { EmptyState } from '@/components/empty/EmptyState';
import { FailedState } from '@/components/empty/FailedState';
import type { SysInfoSnapshotData } from '@/components/diagnostics/formatters';
import { useDelayedAction } from '@/hooks/useDelayedLoading';
import { copySensitiveText, copyText } from '@/lib/clipboard';
import { type TranslateFn, useI18n } from '@/lib/i18n';
import { formatLocalDateTime, formatRelativeTime, utcIsoToLocalDatetimeInput } from '@/lib/time';
import { Alert, AlertDescription } from '@/components/ui/alert';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { pushToast } from '@/components/ui/toast';
import { DisabledTooltipWrapper, TooltipGroup, TooltipLabel } from '@/components/ui/tooltip';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {
  Field,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { TruncatedTooltip } from '@/components/ui/tooltip';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import type {
  IssuedMCPKey,
  MCPKeyConfig,
  MCPSitePermission,
  MCPStatus,
  MCPToolInfo,
  Site,
} from '@/types';

interface Props {
  sites: Site[];
  initialStatus?: MCPStatus;
  onRefreshSites?: () => Promise<void>;
  onCreateSite?: () => void;
}

type MCPBusyAction =
  | 'none'
  | 'toggle-server'
  | 'rotate-key'
  | 'toggle-key'
  | 'save-perm'
  | 'revoke-perm';

function resolveListenAddr(st?: MCPStatus): string {
  if (st?.running && st.address) return st.address;
  if (st?.configured_addr) return st.configured_addr;
  if (st?.address) return st.address;
  return '127.0.0.1:18765';
}

const PLUGIN_SCOPES = [
  {
    id: 'file:read',
    label: 'file:read',
    highRisk: false,
  },
  {
    id: 'file:write',
    label: 'file:write',
    highRisk: true,
  },
];

type ClientTemplateFormat = 'claude-code' | 'cursor' | 'codex' | 'json';

const MASKED_MCP_TOKEN = 'noone_••••••••••••••••••••••••••••••••';

function buildClientConfig(format: ClientTemplateFormat, url: string, token: string): string {
  switch (format) {
    case 'claude-code':
      return `claude mcp add --transport http noone ${url} \\\n  --header "Authorization: Bearer ${token}"`;
    case 'codex':
      return `[mcp_servers.noone]\nurl = "${url}"\nhttp_headers = { Authorization = "Bearer ${token}" }`;
    case 'cursor':
      return JSON.stringify(
        {
          mcpServers: {
            noone: {
              url,
              headers: {
                Authorization: `Bearer ${token}`,
              },
            },
          },
        },
        null,
        2
      );
    case 'json':
    default:
      return JSON.stringify(
        {
          mcpServers: {
            noone: {
              type: 'streamable-http',
              url,
              headers: {
                Authorization: `Bearer ${token}`,
              },
            },
          },
        },
        null,
        2
      );
  }
}

const FALLBACK_MCP_TOOLS: MCPToolInfo[] = [
  { name: 'list_sites', description: 'List active sites and plugin scopes' },
  { name: 'get_site', description: 'Inspect single site metadata & permissions' },
  { name: 'create_site', description: 'Create a site with isolated secret-store PSK' },
  { name: 'update_site', description: 'Update endpoint URL, proxy, or TLS settings' },
  { name: 'download_script', description: 'Save inline-PSK connector script locally' },
  {
    name: 'confirm_deployment',
    description: 'Confirm deployed traffic profile contract hash for a site',
  },
  { name: 'connect_site', description: 'Ping and auto-collect initial diagnostics' },
  { name: 'check_connection', description: 'Lightweight authenticated NNEP health ping' },
  { name: 'collect_snapshot', description: 'Run live diag.sys_info probe on target' },
  { name: 'list_snapshots', description: 'List stored diagnostic snapshot history' },
  { name: 'get_snapshot', description: 'Fetch compact AI summary or full snapshot JSON' },
  { name: 'list_traffic_profiles', description: 'List built-in and custom HTTP traffic profiles' },
  {
    name: 'preview_traffic_profile',
    description: 'Preview encoded HTTP wire exchange and contract hash',
  },
  { name: 'file_list', description: 'Paginated remote directory listing within allowed roots' },
  { name: 'file_read', description: 'Read text or binary file chunks (bytes/lines)' },
  { name: 'file_download', description: 'Chunked SHA-256 verified download to workspace' },
  { name: 'file_write', description: 'Write UTF-8 text files within allowed roots' },
  { name: 'file_upload', description: 'Chunked SHA-256 verified file upload' },
  { name: 'file_delete', description: 'Delete files or directories within allowed roots' },
];

const FILE_READ_TOOLS = new Set(['file_list', 'file_read', 'file_download']);
const FILE_WRITE_TOOLS = new Set(['file_write', 'file_upload', 'file_delete']);

function groupMcpTools(
  tools: MCPToolInfo[],
  t: TranslateFn
): Array<{ group: string; badge: string; tools: MCPToolInfo[] }> {
  const base: MCPToolInfo[] = [];
  const fileRead: MCPToolInfo[] = [];
  const fileWrite: MCPToolInfo[] = [];
  for (const tool of tools) {
    if (FILE_READ_TOOLS.has(tool.name)) fileRead.push(tool);
    else if (FILE_WRITE_TOOLS.has(tool.name)) fileWrite.push(tool);
    else base.push(tool);
  }
  const groups: Array<{ group: string; badge: string; tools: MCPToolInfo[] }> = [];
  if (base.length > 0) groups.push({ group: t('mcp.group_base'), badge: 'Base', tools: base });
  if (fileRead.length > 0) {
    groups.push({ group: t('mcp.group_file_read'), badge: 'file:read', tools: fileRead });
  }
  if (fileWrite.length > 0) {
    groups.push({ group: t('mcp.group_file_write'), badge: 'file:write', tools: fileWrite });
  }
  return groups;
}

function isExpired(expiresAt?: string | null): boolean {
  if (!expiresAt) return false;
  const t = Date.parse(expiresAt);
  return Number.isNaN(t) || Date.now() > t;
}

export const MCPView: React.FC<Props> = ({
  sites,
  initialStatus,
  onRefreshSites,
  onCreateSite,
}) => {
  const { t, locale } = useI18n();
  const [status, setStatus] = useState<MCPStatus>(
    () =>
      initialStatus ?? {
        running: false,
        address: '127.0.0.1:18765',
        url: '',
      }
  );
  const [listenAddr, setListenAddr] = useState(() => resolveListenAddr(initialStatus));
  const [keyConfig, setKeyConfig] = useState<MCPKeyConfig>({
    configured: false,
    status: 'disabled',
  });
  const [initialLoading, setInitialLoading] = useState(true);
  const [retrying, setRetrying] = useState(false);
  const [loadedOnce, setLoadedOnce] = useState(false);
  const [initialError, setInitialError] = useState<AppError | null>(null);
  const [issuedKey, setIssuedKey] = useState<IssuedMCPKey | null>(null);
  const [hasCopiedIssuedKey, setHasCopiedIssuedKey] = useState(false);
  const [dismissKeyConfirmOpen, setDismissKeyConfirmOpen] = useState(false);
  const [keyActionConfirm, setKeyActionConfirm] = useState<'rotate' | 'disable' | null>(null);
  const [revokePermTarget, setRevokePermTarget] = useState<Site | null>(null);
  const [permissions, setPermissions] = useState<Record<string, MCPSitePermission>>({});

  const [editingSite, setEditingSite] = useState<Site | null>(null);
  const [selectedScopes, setSelectedScopes] = useState<string[]>([]);
  const [allowedRootsInput, setAllowedRootsInput] = useState('');
  const [allowUnrestrictedRoots, setAllowUnrestrictedRoots] = useState(false);
  const [suggestedRoots, setSuggestedRoots] = useState<string[]>([]);
  const [expiresAt, setExpiresAt] = useState('');
  const [permSaveError, setPermSaveError] = useState('');
  const [permSubmitted, setPermSubmitted] = useState(false);
  const [showConfigTemplate, setShowConfigTemplate] = useState(false);

  const [busyAction, setBusyAction] = useState<MCPBusyAction>('none');
  const spinnerAction = useDelayedAction<MCPBusyAction>(busyAction, 'none');

  async function loadAll(refreshSites = false) {
    if (!loadedOnce && !initialError) {
      setInitialLoading(true);
    } else {
      setRetrying(true);
    }
    try {
      const tasks: Promise<unknown>[] = [
        api.mcpStatus(),
        api.getMCPKey(),
        api.listMCPPermissions(),
      ];
      if (refreshSites && onRefreshSites) {
        tasks.push(onRefreshSites());
      }
      const [st, keyRes, permRes] = (await Promise.all(tasks)) as [
        MCPStatus,
        { key: MCPKeyConfig },
        { permissions: MCPSitePermission[] },
      ];
      setStatus(st);
      setListenAddr(resolveListenAddr(st));
      setKeyConfig(keyRes.key);
      const map: Record<string, MCPSitePermission> = {};
      for (const p of permRes.permissions || []) {
        map[p.site_id] = p;
      }
      setPermissions(map);
      setInitialError(null);
      setLoadedOnce(true);
    } catch (err) {
      setInitialError(classifyError(err, locale));
    } finally {
      setInitialLoading(false);
      setRetrying(false);
    }
  }

  const loadAllRef = useRef(loadAll);
  loadAllRef.current = loadAll;

  useEffect(() => {
    void loadAllRef.current(true);
  }, []);

  useEffect(() => {
    if (!issuedKey || hasCopiedIssuedKey) return;
    const handleBeforeUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault();
      e.returnValue = '';
    };
    window.addEventListener('beforeunload', handleBeforeUnload);
    return () => window.removeEventListener('beforeunload', handleBeforeUnload);
  }, [issuedKey, hasCopiedIssuedKey]);

  async function handleToggleServer() {
    setBusyAction('toggle-server');
    try {
      if (status.running) {
        const st = await api.mcpStop();
        setStatus(st);
        pushToast(t('mcp.toast_stopped'), 'info');
      } else {
        const st = await api.mcpStart(listenAddr);
        setStatus(st);
        pushToast(t('mcp.toast_started', { url: st.url }), 'success');
      }
      if (onRefreshSites) {
        await onRefreshSites();
      }
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusyAction('none');
    }
  }

  async function handleRotateKey() {
    setBusyAction('rotate-key');
    try {
      const hadKey = keyConfig.configured;
      const res = await api.rotateMCPKey();
      setIssuedKey(res);
      setHasCopiedIssuedKey(false);
      setDismissKeyConfirmOpen(false);
      setKeyConfig(res.key);
      pushToast(
        hadKey ? t('mcp.toast_key_rotated') : t('mcp.toast_key_generated'),
        'success',
        4500
      );
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusyAction('none');
    }
  }

  async function handleToggleKeyStatus() {
    setBusyAction('toggle-key');
    try {
      const next = keyConfig.status === 'active' ? 'disabled' : 'active';
      const res = await api.setMCPKeyStatus(next);
      setKeyConfig(res.key);
      pushToast(
        next === 'active' ? t('mcp.toast_key_enabled') : t('mcp.toast_key_disabled'),
        next === 'active' ? 'success' : 'info'
      );
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusyAction('none');
    }
  }

  function openSitePermModal(site: Site) {
    const existing = permissions[site.id];
    setEditingSite(site);
    setSelectedScopes([...(existing?.scopes || [])]);
    setAllowedRootsInput((existing?.allowed_roots || []).join(', '));
    setAllowUnrestrictedRoots(false);
    setExpiresAt(utcIsoToLocalDatetimeInput(existing?.expires_at));
    setSuggestedRoots([]);
    setPermSaveError('');
    setPermSubmitted(false);
    if (site.snapshot_count > 0) {
      api
        .listSnapshots(site.id)
        .then((res) => {
          const latest = res.snapshots?.[0];
          if (!latest) return;
          return api.getSnapshot(site.id, latest.run_id);
        })
        .then((snapRes) => {
          if (!snapRes?.snapshot?.body_json) return;
          const parsed = JSON.parse(snapRes.snapshot.body_json) as SysInfoSnapshotData;
          const candidates = [
            parsed.filesystem?.app_root,
            parsed.filesystem?.working_dir,
            parsed.filesystem?.temp_dir,
            ...(parsed.filesystem?.known_log_dirs || []),
          ]
            .map((p) => p?.trim())
            .filter((p): p is string => Boolean(p));
          setSuggestedRoots(Array.from(new Set(candidates)));
        })
        .catch(() => {});
    }
  }

  function appendSuggestedRoot(rootPath: string) {
    const existing = allowedRootsInput
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean);
    if (!existing.includes(rootPath)) {
      setAllowedRootsInput([...existing, rootPath].join(', '));
    }
  }

  function closeSitePermModal() {
    setEditingSite(null);
    setSelectedScopes([]);
    setAllowedRootsInput('');
    setAllowUnrestrictedRoots(false);
    setSuggestedRoots([]);
    setExpiresAt('');
    setPermSaveError('');
    setPermSubmitted(false);
  }

  function setScopeChecked(sc: string, checked: boolean) {
    setSelectedScopes((prev) =>
      checked ? (prev.includes(sc) ? prev : [...prev, sc]) : prev.filter((x) => x !== sc)
    );
  }

  const parsedAllowedRoots = allowedRootsInput
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean);
  const needsFileRoots =
    selectedScopes.includes('file:read') || selectedScopes.includes('file:write');
  const isUnrestrictedRootsBlocked =
    needsFileRoots && parsedAllowedRoots.length === 0 && !allowUnrestrictedRoots;
  const expiresAtInPast = Boolean(expiresAt && Date.parse(expiresAt) <= Date.now());

  async function handleSaveSitePerm(e: React.FormEvent) {
    e.preventDefault();
    if (!editingSite) return;
    setPermSubmitted(true);
    setPermSaveError('');
    if (isUnrestrictedRootsBlocked || expiresAtInPast) {
      return;
    }
    setBusyAction('save-perm');
    try {
      const roots = parsedAllowedRoots;
      await api.setMCPSitePermission(editingSite.id, {
        scopes: selectedScopes,
        allowed_roots: roots,
        expires_at: expiresAt ? new Date(expiresAt).toISOString() : undefined,
        clear_expires_at: !expiresAt,
      });
      const siteName = editingSite.name;
      closeSitePermModal();
      pushToast(
        selectedScopes.length > 0
          ? t('mcp.toast_perm_updated', { name: siteName })
          : t('mcp.toast_perm_cleared', { name: siteName }),
        'success'
      );
      await loadAll();
    } catch (err) {
      setPermSaveError(formatErrorHint(err));
    } finally {
      setBusyAction('none');
    }
  }

  async function handleRevokeSitePerm(site: Site) {
    setBusyAction('revoke-perm');
    try {
      await api.revokeMCPSitePermission(site.id);
      pushToast(t('mcp.toast_perm_revoked', { name: site.name }), 'info');
      await loadAll();
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusyAction('none');
    }
  }

  const [templateFormat, setTemplateFormat] = useState<ClientTemplateFormat>('claude-code');
  const [showToolsCatalog, setShowToolsCatalog] = useState(false);

  const mcpURL = status.url || `http://${listenAddr}/mcp`;
  const templateSnippet = buildClientConfig(templateFormat, mcpURL, '<YOUR_PLATFORM_MCP_KEY>');
  const mcpSnippet = issuedKey ? buildClientConfig(templateFormat, mcpURL, issuedKey.token) : '';
  const maskedMcpSnippet = issuedKey
    ? buildClientConfig(templateFormat, mcpURL, MASKED_MCP_TOKEN)
    : '';
  const activeTools = status.tools && status.tools.length > 0 ? status.tools : FALLBACK_MCP_TOOLS;
  const toolGroups = groupMcpTools(activeTools, t);

  async function handleCopyIssuedToken() {
    if (!issuedKey) return;
    await copySensitiveText(issuedKey.token);
    setHasCopiedIssuedKey(true);
    pushToast(t('mcp.toast_copied_token'), 'success');
  }

  async function handleCopyIssuedConfig() {
    if (!issuedKey) return;
    await copySensitiveText(mcpSnippet);
    setHasCopiedIssuedKey(true);
    pushToast(t('mcp.toast_copied_setup'), 'success');
  }

  function handleDismissIssuedKey() {
    if (hasCopiedIssuedKey) {
      setIssuedKey(null);
      setHasCopiedIssuedKey(false);
      return;
    }
    setDismissKeyConfirmOpen(true);
  }

  function setExpiryPresetHours(hours: number | null) {
    if (hours === null) {
      setExpiresAt('');
      return;
    }
    const target = new Date(Date.now() + hours * 3600 * 1000).toISOString();
    setExpiresAt(utcIsoToLocalDatetimeInput(target));
  }

  if (initialLoading) {
    return (
      <div className="flex flex-col gap-6" data-testid="mcp-loading">
        <div className="grid grid-cols-1 gap-8 lg:grid-cols-2">
          <Skeleton className="h-28 w-full rounded-md" />
          <Skeleton className="h-28 w-full rounded-md" />
        </div>
        <Skeleton className="h-56 w-full rounded-md" />
      </div>
    );
  }

  if (initialError && !loadedOnce) {
    return (
      <FailedState
        size="page"
        data-testid="mcp-error"
        error={initialError}
        title={t('empty.mcp_failed')}
        onRetry={() => void loadAll(true)}
        retrying={initialLoading || retrying}
      />
    );
  }

  return (
    <div className="flex flex-col gap-8" data-testid="mcp-view">
      {initialError && loadedOnce && (
        <div className="flex flex-col gap-2" data-testid="mcp-refresh-error">
          <ErrorFeedbackPanel error={initialError} compact />
          <div className="flex justify-end">
            <Button type="button" size="xs" variant="outline" onClick={() => void loadAll(false)}>
              <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
              {t('common.retry')}
            </Button>
          </div>
        </div>
      )}
      {/* Server & Platform Key aligned two-column top band */}
      <div className="grid grid-cols-1 gap-8 lg:grid-cols-2">
        <section className="flex flex-col gap-3">
          <div className="flex items-center justify-between gap-3">
            <h2 className="flex items-center gap-2 font-heading text-sm font-semibold text-foreground">
              <HugeiconsIcon
                icon={McpServerIcon}
                strokeWidth={2}
                className="size-4 shrink-0 text-muted-foreground"
              />
              <ZhHeadingText>{t('mcp.server')}</ZhHeadingText>
            </h2>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <Input
              className="w-60 font-mono"
              data-testid="mcp-listen-addr"
              value={listenAddr}
              onChange={(e) => setListenAddr(e.target.value)}
              disabled={status.running}
            />
            <Button
              size="sm"
              variant={status.running ? 'destructive' : 'default'}
              data-testid="mcp-toggle-btn"
              onClick={handleToggleServer}
              disabled={busyAction === 'toggle-server'}
            >
              {spinnerAction === 'toggle-server' ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <HugeiconsIcon icon={Plug01Icon} strokeWidth={2} data-icon="inline-start" />
              )}
              {status.running ? t('mcp.stop') : t('mcp.start')}
            </Button>
          </div>
        </section>

        <section className="flex flex-col gap-3" data-testid="mcp-platform-key-card">
          <div className="flex items-center justify-between gap-3">
            <h2 className="flex items-center gap-2 font-heading text-sm font-semibold text-foreground">
              <HugeiconsIcon
                icon={Key01Icon}
                strokeWidth={2}
                className="size-4 shrink-0 text-muted-foreground"
              />
              <ZhHeadingText>{t('mcp.platform_key')}</ZhHeadingText>
            </h2>
            <span
              className={cn(
                'inline-flex items-center gap-2 text-xs font-medium',
                !keyConfig.configured
                  ? 'text-muted-foreground'
                  : keyConfig.status === 'active'
                    ? 'text-status-ok'
                    : 'text-destructive'
              )}
              data-testid="mcp-key-status"
            >
              {!keyConfig.configured
                ? t('mcp.key_not_generated')
                : keyConfig.status === 'active'
                  ? t('mcp.key_active')
                  : t('mcp.key_disabled')}
            </span>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-2">
              <Button
                size="sm"
                data-testid="mcp-rotate-key-btn"
                onClick={() => {
                  if (keyConfig.configured) {
                    setKeyActionConfirm('rotate');
                  } else {
                    void handleRotateKey();
                  }
                }}
                disabled={busyAction === 'rotate-key' || busyAction === 'toggle-key'}
              >
                {spinnerAction === 'rotate-key' ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <HugeiconsIcon icon={Key01Icon} strokeWidth={2} data-icon="inline-start" />
                )}
                {keyConfig.configured ? t('mcp.rotate_key') : t('mcp.generate_key')}
              </Button>
              {keyConfig.configured && (
                <Button
                  size="sm"
                  variant="outline"
                  data-testid="mcp-key-toggle-btn"
                  onClick={() => {
                    if (keyConfig.status === 'active') {
                      setKeyActionConfirm('disable');
                    } else {
                      void handleToggleKeyStatus();
                    }
                  }}
                  disabled={busyAction === 'rotate-key' || busyAction === 'toggle-key'}
                >
                  {keyConfig.status === 'active' ? t('mcp.disable_key') : t('mcp.enable_key')}
                </Button>
              )}
              {!issuedKey && (
                <Button
                  size="sm"
                  variant="ghost"
                  data-testid="mcp-template-toggle-btn"
                  onClick={() => setShowConfigTemplate((v) => !v)}
                >
                  {showConfigTemplate ? t('mcp.hide_template') : t('mcp.client_template')}
                </Button>
              )}
            </div>
          </div>

          {keyConfig.configured && (
            <TooltipGroup
              side="top"
              sideOffset={4}
              className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] tabular-nums text-muted-foreground"
            >
              <TooltipLabel content={formatLocalDateTime(keyConfig.created_at)} touchBehavior="tap">
                <span
                  tabIndex={0}
                  className="rounded-sm outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                >
                  {t('mcp.created_at')} {formatRelativeTime(keyConfig.created_at, locale)}
                </span>
              </TooltipLabel>
              {keyConfig.rotated_at && (
                <TooltipLabel
                  content={formatLocalDateTime(keyConfig.rotated_at)}
                  touchBehavior="tap"
                >
                  <span
                    tabIndex={0}
                    className="rounded-sm outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                  >
                    · {t('mcp.rotated_at')} {formatRelativeTime(keyConfig.rotated_at, locale)}
                  </span>
                </TooltipLabel>
              )}
              {keyConfig.last_used_at && (
                <TooltipLabel
                  content={formatLocalDateTime(keyConfig.last_used_at)}
                  touchBehavior="tap"
                >
                  <span
                    tabIndex={0}
                    className="rounded-sm outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                  >
                    · {t('mcp.last_used_at')} {formatRelativeTime(keyConfig.last_used_at, locale)}
                  </span>
                </TooltipLabel>
              )}
            </TooltipGroup>
          )}

          {!issuedKey && showConfigTemplate && (
            <div className="flex flex-col gap-2 pt-1" data-testid="mcp-client-template-panel">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <SegmentedControl
                  size="xs"
                  aria-label={t('mcp.template_format_aria')}
                  value={templateFormat}
                  onValueChange={(v) => setTemplateFormat(v)}
                >
                  <SegmentedControlItem value="claude-code">Claude Code</SegmentedControlItem>
                  <SegmentedControlItem value="cursor">Cursor</SegmentedControlItem>
                  <SegmentedControlItem value="codex">Codex</SegmentedControlItem>
                  <SegmentedControlItem value="json">JSON</SegmentedControlItem>
                </SegmentedControl>
                <Button
                  size="xs"
                  variant="ghost"
                  onClick={async () => {
                    if (await copyText(templateSnippet)) {
                      pushToast(t('mcp.toast_copied_template'), 'success');
                    }
                  }}
                >
                  <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                  {t('common.copy')}
                </Button>
              </div>
              <pre className="max-h-56 overflow-auto rounded-md bg-muted/40 p-3 font-mono text-xs leading-relaxed text-foreground">
                {templateSnippet}
              </pre>
            </div>
          )}
        </section>
      </div>

      {/* Newly generated/rotated token panel (masked display, copy-only) */}
      {issuedKey && (
        <section
          className="flex flex-col gap-3 rounded-3xl bg-muted/30 p-4"
          data-testid="mcp-token-card"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h2 className="flex items-center gap-2 font-heading text-sm font-semibold text-foreground">
              <HugeiconsIcon icon={Key01Icon} strokeWidth={2} className="size-4 text-status-ok" />
              {t('mcp.new_key_title')}
            </h2>
            <div className="flex flex-wrap items-center gap-2">
              <Button
                size="xs"
                data-testid="copy-mcp-token-btn"
                onClick={() => void handleCopyIssuedToken()}
              >
                <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('mcp.copy_token')}
              </Button>
              <Button
                size="xs"
                variant="outline"
                data-testid="copy-mcp-config-btn"
                onClick={() => void handleCopyIssuedConfig()}
              >
                {t('mcp.copy_setup')}
              </Button>
              <Button
                size="xs"
                variant="ghost"
                data-testid="dismiss-mcp-key-btn"
                onClick={handleDismissIssuedKey}
              >
                {t('common.dismiss')}
              </Button>
            </div>
          </div>

          <div
            className="flex flex-col gap-1 rounded-md border border-border/70 bg-background p-3"
            data-testid="mcp-token-masked"
          >
            <span className="font-mono text-xs tracking-wider text-foreground">
              {MASKED_MCP_TOKEN}
            </span>
            <span className="text-[11px] text-muted-foreground">{t('mcp.token_hidden_hint')}</span>
          </div>
          <div className="flex flex-col gap-2">
            <SegmentedControl
              size="xs"
              aria-label={t('mcp.template_format_aria')}
              value={templateFormat}
              onValueChange={(v) => setTemplateFormat(v)}
            >
              <SegmentedControlItem value="claude-code">Claude Code</SegmentedControlItem>
              <SegmentedControlItem value="cursor">Cursor</SegmentedControlItem>
              <SegmentedControlItem value="codex">Codex</SegmentedControlItem>
              <SegmentedControlItem value="json">JSON</SegmentedControlItem>
            </SegmentedControl>
            <pre
              className="max-h-64 overflow-auto rounded-md bg-background p-3 font-mono text-xs leading-relaxed text-foreground"
              data-testid="mcp-setup-preview"
            >
              {maskedMcpSnippet}
            </pre>
          </div>
        </section>
      )}

      {/* Per-Site Plugin Authorizations */}
      <section className="flex flex-col gap-3">
        <div className="flex items-center justify-between gap-3">
          <div className="flex flex-col gap-1">
            <h2 className="font-heading text-sm font-semibold text-foreground">
              <ZhHeadingText>{t('mcp.site_auths')}</ZhHeadingText>
            </h2>
            <p className="text-[11px] text-muted-foreground">{t('mcp.auth_tier_note')}</p>
          </div>
          <Button
            size="sm"
            variant="ghost"
            data-testid="mcp-refresh-perms-btn"
            onClick={() => loadAll(true)}
            disabled={busyAction !== 'none'}
          >
            <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
            {t('common.refresh')}
          </Button>
        </div>

        {sites.length === 0 ? (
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
        ) : (
          <Table data-testid="mcp-site-perms-table">
            <TableHeader>
              <TableRow className="hover:bg-transparent">
                <TableHead className="pl-2">{t('mcp.col_site')}</TableHead>
                <TableHead>{t('mcp.col_scopes')}</TableHead>
                <TableHead>{t('mcp.col_roots')}</TableHead>
                <TableHead className="pr-2 text-right">{t('mcp.col_actions')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {sites.map((st) => {
                const perm = permissions[st.id];
                const scopes = perm?.scopes || [];
                const roots = perm?.allowed_roots || [];
                const expired = isExpired(perm?.expires_at);
                const hasAuth = scopes.length > 0;
                const archived = Boolean(st.archived_at);

                return (
                  <TableRow key={st.id} data-testid={`mcp-site-row-${st.id}`}>
                    <TableCell className="pl-2">
                      <div className="flex min-w-0 items-center gap-2">
                        <TruncatedTooltip
                          className="max-w-56 font-medium text-foreground"
                          content={st.name}
                        >
                          {st.name}
                        </TruncatedTooltip>
                        <span className="font-mono text-[11px] text-muted-foreground">
                          {st.runtime}
                        </span>
                        {archived && (
                          <span className="text-[11px] text-muted-foreground">
                            {t('sites.status_archived')}
                          </span>
                        )}
                      </div>
                    </TableCell>
                    <TableCell>
                      <div
                        className="flex flex-wrap items-center gap-2 font-mono text-xs"
                        data-testid={`mcp-site-scopes-${st.id}`}
                      >
                        {!hasAuth ? (
                          <span className="font-sans text-muted-foreground">{t('mcp.denied')}</span>
                        ) : (
                          <>
                            {scopes.map((sc) => (
                              <span
                                key={sc}
                                className={cn(
                                  sc === 'file:write'
                                    ? 'font-medium text-destructive'
                                    : 'text-status-ok'
                                )}
                              >
                                {sc}
                              </span>
                            ))}
                            {expired && (
                              <span className="font-sans text-destructive">{t('mcp.expired')}</span>
                            )}
                          </>
                        )}
                      </div>
                    </TableCell>
                    <TableCell className="font-mono text-xs">
                      {hasAuth ? (
                        <div className="flex flex-col gap-1">
                          <div>{roots.length > 0 ? roots.join(', ') : '*'}</div>
                          {perm?.expires_at && (
                            <div
                              className={cn(
                                'text-[11px]',
                                expired ? 'text-destructive' : 'text-muted-foreground'
                              )}
                            >
                              {t('mcp.expires_prefix')} {formatLocalDateTime(perm.expires_at)}
                            </div>
                          )}
                        </div>
                      ) : (
                        <span className="text-muted-foreground">-</span>
                      )}
                    </TableCell>
                    <TableCell className="pr-2 text-right">
                      <div className="flex flex-wrap items-center justify-end gap-2">
                        <Button
                          size="xs"
                          variant="outline"
                          data-testid={`edit-mcp-site-perm-${st.id}`}
                          onClick={() => openSitePermModal(st)}
                          disabled={
                            busyAction === 'save-perm' || busyAction === 'revoke-perm' || archived
                          }
                        >
                          <HugeiconsIcon
                            icon={PencilEdit01Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          {t('mcp.authorize')}
                        </Button>
                        {hasAuth && (
                          <Button
                            size="xs"
                            variant="ghost"
                            className="text-destructive hover:bg-destructive/10 hover:text-destructive"
                            data-testid={`revoke-mcp-site-perm-${st.id}`}
                            onClick={() => setRevokePermTarget(st)}
                            disabled={busyAction === 'save-perm' || busyAction === 'revoke-perm'}
                          >
                            {t('mcp.revoke')}
                          </Button>
                        )}
                      </div>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </section>

      {/* Available MCP Tools Reference */}
      <section className="flex flex-col gap-3 border-t border-border/60 pt-4">
        <div className="flex items-center justify-between gap-3">
          <div className="flex items-baseline gap-3">
            <h2 className="font-heading text-sm font-semibold text-foreground">
              <ZhHeadingText>{t('mcp.available_tools')}</ZhHeadingText>
            </h2>
            <span
              className="font-mono text-[11px] tabular-nums text-muted-foreground"
              data-testid="mcp-tools-count"
            >
              {t('mcp.tools_count', { count: activeTools.length })}
            </span>
          </div>
          <Button
            size="xs"
            variant="ghost"
            data-testid="mcp-tools-catalog-toggle"
            onClick={() => setShowToolsCatalog((v) => !v)}
          >
            {showToolsCatalog ? t('mcp.hide_tools') : t('mcp.show_tools')}
          </Button>
        </div>

        {showToolsCatalog && (
          <div className="grid grid-cols-1 gap-4 lg:grid-cols-3" data-testid="mcp-tools-catalog">
            {toolGroups.map((cat) => (
              <div
                key={cat.group}
                className="flex flex-col gap-2 rounded-xl border border-border/60 bg-muted/20 p-3"
              >
                <div className="flex items-center justify-between gap-2">
                  <span className="text-xs font-semibold text-foreground">{cat.group}</span>
                  <span
                    className={cn(
                      'shrink-0 rounded-sm px-2 py-1 font-mono text-[10px]',
                      cat.badge === 'file:write'
                        ? 'bg-destructive/15 text-destructive'
                        : cat.badge === 'file:read'
                          ? 'bg-status-ok/15 text-status-ok'
                          : 'bg-primary/15 text-primary'
                    )}
                  >
                    {cat.badge}
                  </span>
                </div>
                <div className="flex flex-col gap-2">
                  {cat.tools.map((tool) => (
                    <div key={tool.name} className="flex flex-col gap-1 text-[11px]">
                      <code className="font-mono font-medium text-foreground">{tool.name}</code>
                      <span className="text-muted-foreground">{tool.description}</span>
                    </div>
                  ))}
                </div>
              </div>
            ))}
          </div>
        )}
      </section>

      {/* Per-Site Plugin Authorization Dialog */}
      <Dialog
        open={Boolean(editingSite)}
        onOpenChange={(open) => {
          if (!open) closeSitePermModal();
        }}
      >
        <DialogContent
          className="max-h-[90vh] overflow-y-auto sm:max-w-lg"
          data-testid="mcp-site-perm-modal"
        >
          <DialogHeader>
            <DialogTitle>
              {t('mcp.perm_modal_title', { name: editingSite?.name || '' })}
            </DialogTitle>
          </DialogHeader>

          <form onSubmit={handleSaveSitePerm} className="flex flex-col gap-4">
            {permSaveError && (
              <Alert variant="destructive" data-testid="mcp-site-perm-error">
                <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                <AlertDescription>{permSaveError}</AlertDescription>
              </Alert>
            )}
            <FieldGroup>
              <FieldSet>
                <FieldLegend variant="label">{t('mcp.col_scopes')}</FieldLegend>
                <FieldGroup className="gap-3">
                  {PLUGIN_SCOPES.map((sc) => {
                    const scopeDescId = `mcp-scope-desc-${sc.id}`;
                    return (
                      <div key={sc.id} className="flex items-start gap-2">
                        <Checkbox
                          id={`mcp-scope-check-${sc.id}`}
                          data-testid={`mcp-scope-${sc.id}`}
                          aria-describedby={scopeDescId}
                          checked={selectedScopes.includes(sc.id)}
                          onCheckedChange={(checked) => setScopeChecked(sc.id, checked)}
                        />
                        <div className="flex min-w-0 flex-1 flex-col gap-1">
                          <FieldLabel
                            htmlFor={`mcp-scope-check-${sc.id}`}
                            className={cn(
                              'font-mono font-normal',
                              sc.highRisk && 'font-medium text-destructive'
                            )}
                          >
                            {sc.label}
                          </FieldLabel>
                          <span
                            id={scopeDescId}
                            className="text-[11px] leading-relaxed text-muted-foreground"
                          >
                            {sc.id === 'file:write'
                              ? t('mcp.scope_file_write_desc')
                              : t('mcp.scope_file_read_desc')}
                          </span>
                        </div>
                      </div>
                    );
                  })}
                </FieldGroup>
                {selectedScopes.includes('file:write') && (
                  <Alert variant="destructive" data-testid="file-write-risk-warning">
                    <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                    <AlertDescription>{t('mcp.file_write_warning')}</AlertDescription>
                  </Alert>
                )}
              </FieldSet>

              <Field>
                <FieldLabel htmlFor="mcp-site-allowed-roots-input">
                  {t('mcp.allowed_roots')}
                </FieldLabel>
                <Input
                  id="mcp-site-allowed-roots-input"
                  className="font-mono"
                  data-testid="mcp-site-allowed-roots"
                  value={allowedRootsInput}
                  onChange={(e) => {
                    setAllowedRootsInput(e.target.value);
                    if (e.target.value.trim()) setAllowUnrestrictedRoots(false);
                  }}
                  placeholder={suggestedRoots[0] || '/var/www/html, /tmp'}
                />
                {needsFileRoots && parsedAllowedRoots.length === 0 && (
                  <div className="mt-2 flex flex-col gap-2">
                    <Alert
                      id="mcp-unrestricted-roots-warning"
                      variant="destructive"
                      data-testid="mcp-unrestricted-roots-warning"
                    >
                      <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                      <AlertDescription>{t('mcp.unrestricted_roots_warning')}</AlertDescription>
                    </Alert>
                    <Field orientation="horizontal">
                      <Checkbox
                        id="mcp-allow-all-roots-check"
                        data-testid="mcp-allow-all-roots"
                        aria-describedby="mcp-unrestricted-roots-warning"
                        checked={allowUnrestrictedRoots}
                        onCheckedChange={(checked) => setAllowUnrestrictedRoots(checked)}
                      />
                      <FieldLabel
                        htmlFor="mcp-allow-all-roots-check"
                        className="font-normal text-destructive"
                      >
                        {t('mcp.allow_unrestricted_roots_confirm')}
                      </FieldLabel>
                    </Field>
                    {permSubmitted && isUnrestrictedRootsBlocked && (
                      <FieldError data-testid="mcp-roots-field-error">
                        {t('mcp.roots_required_toast')}
                      </FieldError>
                    )}
                  </div>
                )}
                {suggestedRoots.length > 0 && (
                  <div className="flex flex-wrap items-center gap-1 pt-1">
                    {suggestedRoots.map((r) => (
                      <Button
                        key={r}
                        type="button"
                        size="xs"
                        variant="ghost"
                        className="h-5 font-mono text-[10px] text-muted-foreground hover:text-foreground"
                        onClick={() => appendSuggestedRoot(r)}
                      >
                        + {r}
                      </Button>
                    ))}
                  </div>
                )}
              </Field>

              <Field>
                <FieldLabel htmlFor="mcp-site-expires-input">{t('mcp.expires_at')}</FieldLabel>
                <Input
                  id="mcp-site-expires-input"
                  type="datetime-local"
                  aria-invalid={expiresAtInPast}
                  data-testid="mcp-site-expires-at"
                  value={expiresAt}
                  onChange={(e) => setExpiresAt(e.target.value)}
                />
                {expiresAtInPast && (
                  <FieldError data-testid="mcp-expires-field-error">{t('mcp.expired')}</FieldError>
                )}
                <div className="flex flex-wrap items-center gap-1 pt-1">
                  {[
                    { label: '+1h', hours: 1 },
                    { label: '+24h', hours: 24 },
                    { label: '+7d', hours: 24 * 7 },
                    { label: t('mcp.no_expiry'), hours: null },
                  ].map((preset) => (
                    <Button
                      key={preset.label}
                      type="button"
                      size="xs"
                      variant="ghost"
                      className="h-5 font-mono text-[10px] text-muted-foreground hover:text-foreground"
                      onClick={() => setExpiryPresetHours(preset.hours)}
                    >
                      {preset.label}
                    </Button>
                  ))}
                </div>
              </Field>
            </FieldGroup>

            <DialogFooter>
              <Button type="button" variant="outline" onClick={closeSitePermModal}>
                {t('common.cancel')}
              </Button>
              <DisabledTooltipWrapper
                reason={
                  isUnrestrictedRootsBlocked ? t('mcp.unrestricted_roots_blocked_hint') : undefined
                }
              >
                <Button
                  type="submit"
                  data-testid="mcp-site-perm-submit"
                  disabled={busyAction === 'save-perm' || isUnrestrictedRootsBlocked}
                >
                  {spinnerAction === 'save-perm' && <Spinner data-icon="inline-start" />}
                  {t('mcp.save_auth')}
                </Button>
              </DisabledTooltipWrapper>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <AlertDialog
        open={keyActionConfirm !== null}
        onOpenChange={(open) => {
          if (!open) setKeyActionConfirm(null);
        }}
      >
        <AlertDialogContent data-testid="mcp-key-action-confirm-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {keyActionConfirm === 'rotate'
                ? t('mcp.rotate_key_confirm_title')
                : t('mcp.disable_key_confirm_title')}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {keyActionConfirm === 'rotate'
                ? t('mcp.rotate_key_confirm_desc')
                : t('mcp.disable_key_confirm_desc')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel onClick={() => setKeyActionConfirm(null)}>
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="mcp-key-action-confirm-btn"
              onClick={() => {
                const action = keyActionConfirm;
                setKeyActionConfirm(null);
                if (action === 'rotate') {
                  void handleRotateKey();
                } else if (action === 'disable') {
                  void handleToggleKeyStatus();
                }
              }}
            >
              {keyActionConfirm === 'rotate' ? t('mcp.rotate_key') : t('mcp.disable_key')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog
        open={Boolean(revokePermTarget)}
        onOpenChange={(open) => {
          if (!open && busyAction !== 'revoke-perm') setRevokePermTarget(null);
        }}
      >
        <AlertDialogContent data-testid="mcp-revoke-site-perm-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('mcp.revoke_perm_title', { name: revokePermTarget?.name || '' })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t('mcp.revoke_perm_desc', { name: revokePermTarget?.name || '' })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel
              disabled={busyAction === 'revoke-perm'}
              onClick={() => setRevokePermTarget(null)}
            >
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={busyAction === 'revoke-perm'}
              data-testid="mcp-confirm-revoke-site-perm-btn"
              onClick={async () => {
                if (!revokePermTarget) return;
                const target = revokePermTarget;
                await handleRevokeSitePerm(target);
                setRevokePermTarget(null);
              }}
            >
              {busyAction === 'revoke-perm' && <Spinner data-icon="inline-start" />}
              {t('mcp.revoke')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={dismissKeyConfirmOpen} onOpenChange={setDismissKeyConfirmOpen}>
        <AlertDialogContent data-testid="mcp-dismiss-key-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('mcp.dismiss_uncopied_title')}</AlertDialogTitle>
            <AlertDialogDescription>{t('mcp.dismiss_uncopied_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel onClick={() => setDismissKeyConfirmOpen(false)}>
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="confirm-dismiss-mcp-key-btn"
              onClick={() => {
                setDismissKeyConfirmOpen(false);
                setIssuedKey(null);
                setHasCopiedIssuedKey(false);
              }}
            >
              {t('mcp.dismiss_uncopied_confirm')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
};
