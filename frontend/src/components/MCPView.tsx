import React, { useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { McpServerIcon, RefreshIcon } from '@hugeicons/core-free-icons';

import { api, classifyError, formatErrorHint, type AppError } from '@/api';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { FailedState } from '@/components/empty/FailedState';
import { MCPClientTokensSection } from '@/components/mcp/MCPClientTokensSection';
import { MCPControlPlaneCard } from '@/components/mcp/MCPControlPlaneCard';
import { DEFAULT_MCP_NETWORK_SETTINGS } from '@/components/mcp/mcpNetworkHelpers';
import { MCPSiteAuthorizationsSection } from '@/components/mcp/MCPSiteAuthorizationsSection';
import { MCPSitePermissionDialogs } from '@/components/mcp/MCPSitePermissionDialogs';
import { MCPToolsCatalogSection } from '@/components/mcp/MCPToolsCatalogSection';
import { FALLBACK_MCP_TOOLS } from '@/components/mcp/mcpToolCatalog';
import type { SysInfoSnapshotData } from '@/components/diagnostics/formatters';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { pushToast } from '@/components/ui/toast';
import { ToolPageHeader } from '@/components/ui/tool-page-header';
import { useDelayedAction } from '@/hooks/useDelayedLoading';
import { useI18n } from '@/lib/i18n';
import { ensureEffectiveSiteGroups, resolveSiteGroupId } from '@/lib/mcpAuthorizations';
import {
  HIGH_RISK_SCOPES,
  PLUGIN_SCOPES,
  buildScopePresets,
  groupPluginScopes,
} from '@/lib/mcpScopes';
import { buildGroupPathMap } from '@/lib/site/siteGroups';
import { utcIsoToLocalDatetimeInput } from '@/lib/time';
import type {
  CreateMCPTokenPayload,
  MCPKeyConfig,
  MCPNetworkSettings,
  MCPSitePermission,
  MCPStatus,
  MCPTokenRecord,
  Site,
  SiteGroup,
  UpdateMCPTokenPayload,
} from '@/types';

interface Props {
  sites: Site[];
  groups?: SiteGroup[];
  initialStatus?: MCPStatus;
  onRefreshSites?: () => Promise<void>;
  onCreateSite?: () => void;
}

type MCPBusyAction =
  | 'none'
  | 'toggle-server'
  | 'save-mcp-settings'
  | 'rotate-key'
  | 'toggle-key'
  | 'save-perm'
  | 'revoke-perm';

function resolveListenAddr(st?: MCPStatus, netCfg?: MCPNetworkSettings): string {
  if (st?.running && st.address) return st.address;
  if (st?.configured_addr) return st.configured_addr;
  if (netCfg?.listen_addr) return netCfg.listen_addr;
  if (st?.network_settings?.listen_addr) return st.network_settings.listen_addr;
  if (st?.address) return st.address;
  return '127.0.0.1:18765';
}

const MCP_SCOPE_GROUPS = groupPluginScopes(PLUGIN_SCOPES);
const MCP_SCOPE_PRESETS = buildScopePresets(PLUGIN_SCOPES);

const ALL_HIGH_RISK_MCP_SCOPES = new Set([
  ...HIGH_RISK_SCOPES,
  'site:manage',
  'site:share',
  'tunnel:manage',
  'mcp:token_issue',
]);
export const MCPView: React.FC<Props> = ({
  sites,
  groups = [],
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
  const [networkSettings, setNetworkSettings] = useState<MCPNetworkSettings>(
    () => initialStatus?.network_settings ?? DEFAULT_MCP_NETWORK_SETTINGS
  );
  const [keyConfig, setKeyConfig] = useState<MCPKeyConfig>({
    configured: false,
    status: 'disabled',
  });
  const [initialLoading, setInitialLoading] = useState(true);
  const [retrying, setRetrying] = useState(false);
  const [loadedOnce, setLoadedOnce] = useState(false);
  const [initialError, setInitialError] = useState<AppError | null>(null);
  const [keyActionConfirm, setKeyActionConfirm] = useState<'rotate' | 'disable' | null>(null);
  const [revokePermTarget, setRevokePermTarget] = useState<Site | null>(null);
  const [permissions, setPermissions] = useState<Record<string, MCPSitePermission>>({});
  const [clientTokens, setClientTokens] = useState<MCPTokenRecord[]>([]);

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
  const permModalSeqRef = useRef(0);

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
        api.getMCPSettings(),
        api.listMCPTokens(),
      ];
      if (refreshSites && onRefreshSites) {
        tasks.push(onRefreshSites());
      }
      const [st, keyRes, permRes, netSettings, tokensRes] = (await Promise.all(tasks)) as [
        MCPStatus,
        { key: MCPKeyConfig },
        { permissions: MCPSitePermission[] },
        MCPNetworkSettings,
        { tokens: MCPTokenRecord[] },
      ];
      setStatus(st);
      setNetworkSettings(netSettings ?? st.network_settings ?? DEFAULT_MCP_NETWORK_SETTINGS);
      setListenAddr(resolveListenAddr(st, netSettings));
      setKeyConfig(keyRes.key);
      setClientTokens(tokensRes?.tokens || []);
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
        if (st.network_settings) {
          setNetworkSettings(st.network_settings);
        }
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

  async function handleUpdateNetworkSettings(
    next: MCPNetworkSettings
  ): Promise<MCPNetworkSettings> {
    setBusyAction('save-mcp-settings');
    try {
      const saved = await api.updateMCPSettings(next);
      setNetworkSettings(saved);
      setStatus((prev) => ({
        ...prev,
        network_settings: saved,
        ...(!prev.running ? { configured_addr: saved.listen_addr } : {}),
      }));
      if (!status.running) {
        setListenAddr(saved.listen_addr);
      }
      return saved;
    } finally {
      setBusyAction('none');
    }
  }

  async function handleRotateKey() {
    setBusyAction('rotate-key');
    try {
      const hadKey = keyConfig.configured;
      const res = await api.rotateMCPKey();
      setKeyConfig({
        ...res.key,
        token: res.key.token || res.token,
      });
      if (api.listMCPTokens) {
        const tokList = await api.listMCPTokens().catch(() => ({ tokens: [] }));
        setClientTokens(tokList.tokens || []);
      }
      setShowConfigTemplate(true);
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
      if (api.listMCPTokens) {
        const tokList = await api.listMCPTokens().catch(() => ({ tokens: [] }));
        setClientTokens(tokList.tokens || []);
      }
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
    const seq = ++permModalSeqRef.current;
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
          if (seq !== permModalSeqRef.current) return;
          const latest = res.snapshots?.[0];
          if (!latest) return;
          return api.getSnapshot(site.id, latest.run_id);
        })
        .then((snapRes) => {
          if (seq !== permModalSeqRef.current) return;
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
    permModalSeqRef.current++;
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

  async function handleCreateClientToken(body: CreateMCPTokenPayload): Promise<MCPTokenRecord> {
    const res = await api.createMCPToken(body);
    await loadAll(false);
    return res.token;
  }

  async function handleUpdateClientToken(
    tokenId: string,
    body: UpdateMCPTokenPayload
  ): Promise<MCPTokenRecord> {
    const res = await api.updateMCPToken(tokenId, body);
    await loadAll(false);
    return res.token;
  }

  async function handleRotateClientToken(tokenId: string): Promise<MCPTokenRecord> {
    const res = await api.rotateMCPToken(tokenId);
    await loadAll(false);
    return res.token;
  }

  async function handleRevokeClientToken(tokenId: string): Promise<void> {
    await api.revokeMCPToken(tokenId);
    await loadAll(false);
  }

  const activeTools = status.tools && status.tools.length > 0 ? status.tools : FALLBACK_MCP_TOOLS;

  const editingSiteGroupLabel = useMemo(() => {
    if (!editingSite) return undefined;
    const effectiveGroups = ensureEffectiveSiteGroups(groups, sites);
    const knownIds = new Set(effectiveGroups.map((g) => g.id));
    const defaultLabel = t('groups.default_name');
    const pathMap = buildGroupPathMap(effectiveGroups, defaultLabel);
    const gid = resolveSiteGroupId(editingSite, knownIds);
    return pathMap.get(gid) || defaultLabel;
  }, [editingSite, groups, sites, t]);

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
        <Skeleton className="h-32 w-full rounded-xl" />
        <Skeleton className="h-72 w-full rounded-xl" />
        <Skeleton className="h-12 w-full rounded-xl" />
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
    <div className="flex flex-col gap-6" data-testid="mcp-view">
      <ToolPageHeader
        icon={McpServerIcon}
        title={t('nav.mcp')}
        badges={
          <Badge variant={status.running ? 'success' : 'secondary'}>
            {status.running ? t('nav.mcp_running') : t('nav.mcp_stopped')}
          </Badge>
        }
        actions={
          <Button
            size="sm"
            variant="outline"
            data-testid="mcp-refresh-perms-btn"
            onClick={() => void loadAll(true)}
            disabled={busyAction !== 'none'}
          >
            <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
            {t('common.refresh')}
          </Button>
        }
      />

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

      {/* Unified equal-height Server & Platform Key Control Plane */}
      <MCPControlPlaneCard
        status={status}
        listenAddr={listenAddr}
        onChangeListenAddr={setListenAddr}
        keyConfig={keyConfig}
        showConfigTemplate={showConfigTemplate}
        onToggleConfigTemplate={() => setShowConfigTemplate((v) => !v)}
        togglingServer={busyAction === 'toggle-server'}
        showServerSpinner={spinnerAction === 'toggle-server'}
        keyBusy={busyAction === 'rotate-key' || busyAction === 'toggle-key'}
        showRotateSpinner={spinnerAction === 'rotate-key'}
        onToggleServer={() => void handleToggleServer()}
        networkSettings={networkSettings}
        savingNetworkSettings={busyAction === 'save-mcp-settings'}
        onUpdateNetworkSettings={handleUpdateNetworkSettings}
        onRotateKeyAction={() => {
          if (keyConfig.configured) {
            setKeyActionConfirm('rotate');
          } else {
            void handleRotateKey();
          }
        }}
        onToggleKeyStatusAction={() => {
          if (keyConfig.status === 'active') {
            setKeyActionConfirm('disable');
          } else {
            void handleToggleKeyStatus();
          }
        }}
      />

      {/* Named Client / Orchestrator Tokens & Attenuated Sub-Tokens */}
      <MCPClientTokensSection
        tokens={clientTokens}
        sites={sites}
        groups={groups}
        status={status}
        listenAddr={listenAddr}
        networkSettings={networkSettings}
        pluginScopes={PLUGIN_SCOPES}
        onCreateToken={handleCreateClientToken}
        onUpdateToken={handleUpdateClientToken}
        onRotateToken={handleRotateClientToken}
        onRevokeToken={handleRevokeClientToken}
      />

      {/* Per-Site Plugin Authorizations Workbench */}
      <MCPSiteAuthorizationsSection
        sites={sites}
        groups={groups}
        permissions={permissions}
        pluginScopes={PLUGIN_SCOPES}
        scopePresets={MCP_SCOPE_PRESETS}
        highRiskScopes={HIGH_RISK_SCOPES}
        busy={busyAction === 'save-perm' || busyAction === 'revoke-perm'}
        onCreateSite={onCreateSite}
        onEditSitePerm={openSitePermModal}
        onRequestRevokeSitePerm={setRevokePermTarget}
      />

      {/* Searchable Available MCP Tools Reference */}
      <MCPToolsCatalogSection
        tools={activeTools}
        fallbackTools={FALLBACK_MCP_TOOLS}
        highRiskScopes={ALL_HIGH_RISK_MCP_SCOPES}
      />

      {/* Authorization & Confirmation Dialogs */}
      <MCPSitePermissionDialogs
        editingSite={editingSite}
        editingSiteGroupLabel={editingSiteGroupLabel}
        selectedScopes={selectedScopes}
        allowedRootsInput={allowedRootsInput}
        allowUnrestrictedRoots={allowUnrestrictedRoots}
        suggestedRoots={suggestedRoots}
        expiresAt={expiresAt}
        permSaveError={permSaveError}
        permSubmitted={permSubmitted}
        needsFileRoots={needsFileRoots}
        parsedAllowedRoots={parsedAllowedRoots}
        isUnrestrictedRootsBlocked={isUnrestrictedRootsBlocked}
        expiresAtInPast={expiresAtInPast}
        savingPerm={busyAction === 'save-perm'}
        showSaveSpinner={spinnerAction === 'save-perm'}
        pluginScopes={PLUGIN_SCOPES}
        scopeGroups={MCP_SCOPE_GROUPS}
        scopePresets={MCP_SCOPE_PRESETS}
        onClosePermModal={closeSitePermModal}
        onChangeSelectedScopes={setSelectedScopes}
        onSetScopeChecked={setScopeChecked}
        onChangeAllowedRootsInput={(val) => {
          setAllowedRootsInput(val);
          if (val.trim()) setAllowUnrestrictedRoots(false);
        }}
        onChangeAllowUnrestrictedRoots={setAllowUnrestrictedRoots}
        onAppendSuggestedRoot={appendSuggestedRoot}
        onChangeExpiresAt={setExpiresAt}
        onSetExpiryPresetHours={setExpiryPresetHours}
        onSubmitPerm={handleSaveSitePerm}
        keyActionConfirm={keyActionConfirm}
        onCloseKeyConfirm={() => setKeyActionConfirm(null)}
        onConfirmKeyAction={(action) => {
          setKeyActionConfirm(null);
          if (action === 'rotate') {
            void handleRotateKey();
          } else {
            void handleToggleKeyStatus();
          }
        }}
        revokePermTarget={revokePermTarget}
        revokingPerm={busyAction === 'revoke-perm'}
        onCloseRevokeConfirm={() => setRevokePermTarget(null)}
        onConfirmRevokePerm={async (target) => {
          await handleRevokeSitePerm(target);
          setRevokePermTarget(null);
        }}
      />
    </div>
  );
};
