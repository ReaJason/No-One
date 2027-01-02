import React, { useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  Copy01Icon,
  Delete02Icon,
  Key01Icon,
  PencilEdit01Icon,
  PlusSignIcon,
  RefreshIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { formatErrorHint } from '@/api';
import { EmptyState } from '@/components/empty/EmptyState';
import { buildClientConfig, resolveClientTemplateUrl } from '@/components/mcp/mcpNetworkHelpers';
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
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {
  Field,
  FieldContent,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import { Switch } from '@/components/ui/switch';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { pushToast } from '@/components/ui/toast';
import { TooltipLabel } from '@/components/ui/tooltip';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { copyText } from '@/lib/clipboard';
import { type I18nKey, useI18n } from '@/lib/i18n';
import { ensureEffectiveSiteGroups } from '@/lib/mcpAuthorizations';
import type { MCPScopeDefinition } from '@/lib/mcpScopes';
import { buildGroupPathMap } from '@/lib/site/siteGroups';
import { formatLocalDateTime, formatRelativeTime, utcIsoToLocalDatetimeInput } from '@/lib/time';
import type {
  CreateMCPTokenPayload,
  MCPGrantMode,
  MCPNetworkSettings,
  MCPSiteScope,
  MCPStatus,
  MCPTokenRecord,
  Site,
  SiteGroup,
  UpdateMCPTokenPayload,
} from '@/types';

export interface MCPControlScopeDefinition {
  id: string;
  label: string;
  descKey: I18nKey;
  highRisk: boolean;
}

export const MCP_CONTROL_SCOPES: readonly MCPControlScopeDefinition[] = [
  {
    id: 'site:read',
    label: 'site:read',
    descKey: 'mcp.control_scope_site_read_desc',
    highRisk: false,
  },
  {
    id: 'site:connect',
    label: 'site:connect',
    descKey: 'mcp.control_scope_site_connect_desc',
    highRisk: false,
  },
  {
    id: 'site:manage',
    label: 'site:manage',
    descKey: 'mcp.control_scope_site_manage_desc',
    highRisk: true,
  },
  {
    id: 'site:share',
    label: 'site:share',
    descKey: 'mcp.control_scope_site_share_desc',
    highRisk: true,
  },
  {
    id: 'traffic:read',
    label: 'traffic:read',
    descKey: 'mcp.control_scope_traffic_read_desc',
    highRisk: false,
  },
  {
    id: 'tunnel:manage',
    label: 'tunnel:manage',
    descKey: 'mcp.control_scope_tunnel_manage_desc',
    highRisk: true,
  },
  {
    id: 'mcp:token_issue',
    label: 'mcp:token_issue',
    descKey: 'mcp.control_scope_token_issue_desc',
    highRisk: true,
  },
];

interface Props {
  tokens: MCPTokenRecord[];
  sites: Site[];
  groups: SiteGroup[];
  status: MCPStatus;
  listenAddr: string;
  networkSettings: MCPNetworkSettings;
  pluginScopes: readonly MCPScopeDefinition[];
  onCreateToken: (body: CreateMCPTokenPayload) => Promise<MCPTokenRecord>;
  onUpdateToken: (tokenId: string, body: UpdateMCPTokenPayload) => Promise<MCPTokenRecord>;
  onRotateToken: (tokenId: string) => Promise<MCPTokenRecord>;
  onRevokeToken: (tokenId: string) => Promise<void>;
}

interface TokenTreeRow {
  token: MCPTokenRecord;
  isChild: boolean;
  parentName?: string;
}

export const MCPClientTokensSection: React.FC<Props> = ({
  tokens,
  sites,
  groups,
  status,
  listenAddr,
  networkSettings,
  pluginScopes,
  onCreateToken,
  onUpdateToken,
  onRotateToken,
  onRevokeToken,
}) => {
  const { t, locale } = useI18n();

  const [dialogOpen, setDialogOpen] = useState(false);
  const [editingToken, setEditingToken] = useState<MCPTokenRecord | null>(null);
  const [draftName, setDraftName] = useState('');
  const [draftGrantMode, setDraftGrantMode] = useState<MCPGrantMode>('token_direct');
  const [draftSiteScope, setDraftSiteScope] = useState<MCPSiteScope>('sites');
  const [draftGroupIds, setDraftGroupIds] = useState<string[]>([]);
  const [draftSiteIds, setDraftSiteIds] = useState<string[]>([]);
  const [draftDefaultGroupId, setDraftDefaultGroupId] = useState('');
  const [draftAutoBind, setDraftAutoBind] = useState(true);
  const [draftControlScopes, setDraftControlScopes] = useState<string[]>([
    'site:connect',
    'mcp:token_issue',
  ]);
  const [draftPluginScopes, setDraftPluginScopes] = useState<string[]>([]);
  const [draftAllowedRoots, setDraftAllowedRoots] = useState('');
  const [draftExpiresAt, setDraftExpiresAt] = useState('');
  const [formError, setFormError] = useState('');
  const [submitting, setSubmitting] = useState(false);

  const [busyTokenId, setBusyTokenId] = useState<string | null>(null);
  const [confirmAction, setConfirmAction] = useState<{
    kind: 'rotate' | 'revoke';
    token: MCPTokenRecord;
  } | null>(null);

  const effectiveGroups = useMemo(() => ensureEffectiveSiteGroups(groups, sites), [groups, sites]);
  const groupPathMap = useMemo(
    () => buildGroupPathMap(effectiveGroups, t('groups.default_name')),
    [effectiveGroups, t]
  );

  const namedAndSubTokens = useMemo(() => tokens.filter((tok) => !tok.is_primary), [tokens]);

  const orderedRows = useMemo<TokenTreeRow[]>(() => {
    const byId = new Map<string, MCPTokenRecord>();
    for (const tok of tokens) {
      byId.set(tok.id, tok);
    }
    const childrenByParent = new Map<string, MCPTokenRecord[]>();
    const roots: MCPTokenRecord[] = [];
    for (const tok of namedAndSubTokens) {
      const pid = tok.parent_token_id?.trim();
      if (pid && byId.has(pid) && !byId.get(pid)?.is_primary) {
        const list = childrenByParent.get(pid) ?? [];
        list.push(tok);
        childrenByParent.set(pid, list);
      } else {
        roots.push(tok);
      }
    }
    const rows: TokenTreeRow[] = [];
    for (const root of roots) {
      const pid = root.parent_token_id?.trim();
      const parentObj = pid ? byId.get(pid) : undefined;
      rows.push({
        token: root,
        isChild: Boolean(pid),
        parentName: parentObj?.name,
      });
      const kids = childrenByParent.get(root.id) ?? [];
      for (const child of kids) {
        rows.push({
          token: child,
          isChild: true,
          parentName: root.name,
        });
      }
    }
    return rows;
  }, [namedAndSubTokens, tokens]);

  const templateUrl = useMemo(() => {
    const target =
      networkSettings.allow_container_hosts && !status.url.includes('127.0.0.1')
        ? 'docker'
        : 'localhost';
    return resolveClientTemplateUrl(target, status.url, listenAddr);
  }, [listenAddr, networkSettings.allow_container_hosts, status.url]);

  function openCreateDialog() {
    setEditingToken(null);
    setDraftName('');
    setDraftGrantMode('token_direct');
    setDraftSiteScope(sites.length > 0 ? 'sites' : 'all');
    setDraftGroupIds([]);
    setDraftSiteIds([]);
    setDraftDefaultGroupId('');
    setDraftAutoBind(true);
    setDraftControlScopes(['site:connect', 'site:manage', 'mcp:token_issue']);
    setDraftPluginScopes(['diag:read', 'file:read', 'cmd:exec']);
    setDraftAllowedRoots('');
    setDraftExpiresAt('');
    setFormError('');
    setDialogOpen(true);
  }

  function openEditDialog(tok: MCPTokenRecord) {
    setEditingToken(tok);
    setDraftName(tok.name);
    setDraftGrantMode(tok.grant_mode);
    setDraftSiteScope(tok.site_scope);
    setDraftGroupIds([...(tok.allowed_group_ids || [])]);
    setDraftSiteIds([...(tok.allowed_site_ids || [])]);
    setDraftDefaultGroupId(tok.default_group_id || '');
    setDraftAutoBind(tok.auto_bind_created_sites);
    setDraftControlScopes([...(tok.control_scopes || [])]);
    setDraftPluginScopes([...(tok.plugin_scopes || [])]);
    setDraftAllowedRoots((tok.allowed_roots || []).join(', '));
    setDraftExpiresAt(utcIsoToLocalDatetimeInput(tok.expires_at ?? undefined));
    setFormError('');
    setDialogOpen(true);
  }

  function closeDialog() {
    if (submitting) return;
    setDialogOpen(false);
    setEditingToken(null);
    setFormError('');
  }

  function applyRolePreset(preset: 'orchestrator' | 'worker' | 'readonly') {
    if (preset === 'orchestrator') {
      setDraftGrantMode('token_direct');
      setDraftAutoBind(true);
      setDraftControlScopes([
        'site:read',
        'site:connect',
        'site:manage',
        'traffic:read',
        'mcp:token_issue',
      ]);
      setDraftPluginScopes(['diag:read', 'file:read', 'file:write', 'cmd:exec', 'http:send']);
    } else if (preset === 'worker') {
      setDraftGrantMode('token_direct');
      setDraftAutoBind(false);
      setDraftControlScopes(['site:connect']);
      setDraftPluginScopes(['file:read', 'cmd:exec']);
    } else {
      setDraftGrantMode('site_policy');
      setDraftAutoBind(false);
      setDraftControlScopes(['site:read', 'traffic:read']);
      setDraftPluginScopes(['diag:read', 'proc:read', 'file:read', 'db:read']);
    }
  }

  function toggleStringInList(list: string[], id: string, checked: boolean): string[] {
    if (checked) {
      return list.includes(id) ? list : [...list, id];
    }
    return list.filter((item) => item !== id);
  }

  function setExpiryPresetHours(hours: number | null) {
    if (hours === null) {
      setDraftExpiresAt('');
      return;
    }
    const iso = new Date(Date.now() + hours * 3600 * 1000).toISOString();
    setDraftExpiresAt(utcIsoToLocalDatetimeInput(iso));
  }

  const expiresAtInPast = Boolean(draftExpiresAt && Date.parse(draftExpiresAt) <= Date.now());

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    const trimmedName = draftName.trim();
    if (!trimmedName) {
      setFormError(t('mcp.tokens_field_name'));
      return;
    }
    if (expiresAtInPast) {
      return;
    }
    setSubmitting(true);
    setFormError('');
    const parsedRoots = draftAllowedRoots
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean);
    const expiresIso = draftExpiresAt ? new Date(draftExpiresAt).toISOString() : undefined;

    try {
      if (editingToken) {
        await onUpdateToken(editingToken.id, {
          name: trimmedName,
          grant_mode: draftGrantMode,
          site_scope: draftSiteScope,
          allowed_group_ids: draftSiteScope === 'groups' ? draftGroupIds : [],
          allowed_site_ids: draftSiteScope === 'sites' ? draftSiteIds : [],
          default_group_id: draftDefaultGroupId,
          auto_bind_created_sites: draftAutoBind,
          control_scopes: draftControlScopes,
          plugin_scopes: draftPluginScopes,
          allowed_roots: parsedRoots,
          expires_at: expiresIso,
          clear_expires_at: !draftExpiresAt,
        });
        pushToast(t('mcp.toast_token_updated', { name: trimmedName }), 'success');
      } else {
        await onCreateToken({
          name: trimmedName,
          grant_mode: draftGrantMode,
          site_scope: draftSiteScope,
          allowed_group_ids: draftSiteScope === 'groups' ? draftGroupIds : [],
          allowed_site_ids: draftSiteScope === 'sites' ? draftSiteIds : [],
          default_group_id: draftDefaultGroupId || undefined,
          auto_bind_created_sites: draftAutoBind,
          control_scopes: draftControlScopes,
          plugin_scopes: draftPluginScopes,
          allowed_roots: parsedRoots,
          expires_at: expiresIso,
        });
        pushToast(t('mcp.toast_token_created', { name: trimmedName }), 'success');
      }
      setDialogOpen(false);
      setEditingToken(null);
    } catch (err) {
      setFormError(formatErrorHint(err));
    } finally {
      setSubmitting(false);
    }
  }

  async function handleToggleStatus(tok: MCPTokenRecord) {
    setBusyTokenId(tok.id);
    try {
      const nextStatus = tok.status === 'active' ? 'disabled' : 'active';
      await onUpdateToken(tok.id, { status: nextStatus });
      pushToast(
        nextStatus === 'active'
          ? t('mcp.toast_token_enabled', { name: tok.name })
          : t('mcp.toast_token_disabled', { name: tok.name }),
        nextStatus === 'active' ? 'success' : 'info'
      );
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusyTokenId(null);
    }
  }

  async function handleConfirmAction() {
    if (!confirmAction) return;
    const { kind, token } = confirmAction;
    setBusyTokenId(token.id);
    try {
      if (kind === 'rotate') {
        await onRotateToken(token.id);
        pushToast(t('mcp.toast_token_rotated', { name: token.name }), 'success');
      } else {
        await onRevokeToken(token.id);
        pushToast(t('mcp.toast_token_revoked', { name: token.name }), 'info');
      }
      setConfirmAction(null);
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusyTokenId(null);
    }
  }

  async function copyPlaintext(
    text: string,
    msgKey: 'mcp.toast_copied_token' | 'mcp.toast_copied_setup'
  ) {
    const ok = await copyText(text);
    if (!ok) {
      pushToast(t('common.copy_failed'), 'error');
      return;
    }
    pushToast(t(msgKey), 'success');
  }

  return (
    <section
      className="rounded-xl border border-border/70 bg-card"
      data-testid="mcp-client-tokens-section"
    >
      <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3">
        <div className="flex flex-col gap-1">
          <div className="flex flex-wrap items-center gap-2">
            <HugeiconsIcon
              icon={Key01Icon}
              strokeWidth={2}
              className="size-4 shrink-0 text-muted-foreground"
            />
            <h2 className="font-heading text-sm font-semibold text-foreground">
              <ZhHeadingText>{t('mcp.tokens_section_title')}</ZhHeadingText>
            </h2>
            <Badge variant="secondary" className="font-mono text-3xs tabular-nums">
              {t('mcp.tokens_count', { count: orderedRows.length })}
            </Badge>
          </div>
          <p className="text-2xs text-muted-foreground">{t('mcp.tokens_section_desc')}</p>
        </div>

        <Button
          type="button"
          size="sm"
          data-testid="mcp-create-token-btn"
          onClick={openCreateDialog}
        >
          <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} data-icon="inline-start" />
          {t('mcp.tokens_create_btn')}
        </Button>
      </div>

      <div className="border-t border-border/60">
        {orderedRows.length === 0 ? (
          <div className="p-4">
            <EmptyState
              size="row"
              data-testid="mcp-client-tokens-empty"
              title={t('mcp.tokens_empty_title')}
              description={t('mcp.tokens_empty_desc')}
              actions={[
                {
                  label: t('mcp.tokens_create_btn'),
                  onClick: openCreateDialog,
                  variant: 'secondary',
                },
              ]}
            />
          </div>
        ) : (
          <Table stickySurface="card">
            <TableHeader>
              <TableRow>
                <TableHead>{t('mcp.tokens_col_name')}</TableHead>
                <TableHead>{t('mcp.tokens_col_token')}</TableHead>
                <TableHead>{t('mcp.tokens_col_mode')}</TableHead>
                <TableHead>{t('mcp.tokens_col_site_scope')}</TableHead>
                <TableHead>{t('mcp.tokens_col_scopes')}</TableHead>
                <TableHead>{t('mcp.tokens_col_status')}</TableHead>
                <TableHead className="text-right">{t('mcp.tokens_col_actions')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {orderedRows.map(({ token: tok, isChild, parentName }) => {
                const isExpired = Boolean(
                  tok.expires_at && Date.parse(tok.expires_at) <= Date.now()
                );
                const isBusy = busyTokenId === tok.id;
                const snippet = buildClientConfig(
                  'claude-code',
                  templateUrl,
                  tok.token || '<TOKEN>'
                );
                return (
                  <TableRow
                    key={tok.id}
                    data-testid={`mcp-token-row-${tok.id}`}
                    className={cn(isChild && 'bg-muted/15')}
                  >
                    <TableCell>
                      <div className={cn('flex flex-col gap-1', isChild && 'pl-4')}>
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="text-xs font-medium text-foreground">{tok.name}</span>
                          {isChild && (
                            <Badge variant="outline" className="text-3xs">
                              {t('mcp.tokens_badge_subtoken')}
                            </Badge>
                          )}
                          {tok.auto_bind_created_sites && (
                            <Badge variant="secondary" className="text-3xs">
                              {t('mcp.tokens_auto_bind_badge')}
                            </Badge>
                          )}
                        </div>
                        <div className="flex flex-wrap items-center gap-2 text-2xs text-muted-foreground">
                          <code className="font-mono">{tok.id}</code>
                          {parentName && <span>← {parentName}</span>}
                          {tok.last_used_at && (
                            <TooltipLabel content={formatLocalDateTime(tok.last_used_at)}>
                              <span>
                                {t('mcp.last_used_at', {
                                  time: formatRelativeTime(tok.last_used_at, locale),
                                })}
                              </span>
                            </TooltipLabel>
                          )}
                        </div>
                      </div>
                    </TableCell>

                    <TableCell>
                      <div className="flex items-center gap-2">
                        <code
                          className="min-w-56 max-w-72 font-mono text-2xs leading-relaxed break-all text-foreground select-all"
                          data-testid={`mcp-token-plaintext-${tok.id}`}
                        >
                          {tok.token || '-'}
                        </code>
                        {tok.token && (
                          <div className="flex shrink-0 items-center gap-1">
                            <TooltipLabel content={t('mcp.copy_token')}>
                              <Button
                                type="button"
                                size="icon-xs"
                                variant="ghost"
                                aria-label={t('mcp.copy_token')}
                                data-testid={`mcp-token-copy-${tok.id}`}
                                onClick={() =>
                                  tok.token &&
                                  void copyPlaintext(tok.token, 'mcp.toast_copied_token')
                                }
                              >
                                <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                              </Button>
                            </TooltipLabel>
                            <Button
                              type="button"
                              size="xs"
                              variant="outline"
                              data-testid={`mcp-token-copy-setup-${tok.id}`}
                              onClick={() => void copyPlaintext(snippet, 'mcp.toast_copied_setup')}
                            >
                              {t('mcp.copy_setup')}
                            </Button>
                          </div>
                        )}
                      </div>
                    </TableCell>

                    <TableCell>
                      <Badge
                        variant={tok.grant_mode === 'token_direct' ? 'default' : 'secondary'}
                        className="text-3xs"
                      >
                        {tok.grant_mode === 'token_direct'
                          ? t('mcp.tokens_mode_token_direct')
                          : t('mcp.tokens_mode_site_policy')}
                      </Badge>
                    </TableCell>

                    <TableCell>
                      <Badge variant="outline" className="font-mono text-3xs tabular-nums">
                        {tok.site_scope === 'all'
                          ? t('mcp.tokens_scope_all')
                          : tok.site_scope === 'groups'
                            ? t('mcp.tokens_scope_groups', {
                                count: tok.allowed_group_ids?.length || 0,
                              })
                            : t('mcp.tokens_scope_sites', {
                                count: tok.allowed_site_ids?.length || 0,
                              })}
                      </Badge>
                    </TableCell>

                    <TableCell>
                      <div className="flex flex-col gap-1">
                        <div className="flex flex-wrap items-center gap-1">
                          <Badge variant="secondary" className="font-mono text-3xs tabular-nums">
                            {t('mcp.tokens_control_scopes_count', {
                              count: tok.control_scopes?.length || 0,
                            })}
                          </Badge>
                          <Badge variant="secondary" className="font-mono text-3xs tabular-nums">
                            {tok.grant_mode === 'site_policy' &&
                            (tok.plugin_scopes?.length || 0) === 0
                              ? t('mcp.tokens_plugin_scopes_site_policy_all')
                              : t('mcp.tokens_plugin_scopes_count', {
                                  count: tok.plugin_scopes?.length || 0,
                                })}
                          </Badge>
                        </div>
                        {(tok.allowed_roots?.length || 0) > 0 && (
                          <code className="min-w-36 max-w-56 font-mono text-2xs break-all text-muted-foreground">
                            {tok.allowed_roots.join(', ')}
                          </code>
                        )}
                      </div>
                    </TableCell>

                    <TableCell>
                      <div className="flex flex-col gap-1">
                        <Badge
                          variant={tok.status !== 'active' || isExpired ? 'destructive' : 'success'}
                          className="w-fit text-3xs"
                        >
                          {isExpired
                            ? t('mcp.expired')
                            : tok.status === 'active'
                              ? t('mcp.key_active')
                              : t('mcp.key_disabled')}
                        </Badge>
                        {tok.expires_at && (
                          <span className="text-2xs tabular-nums text-muted-foreground">
                            {t('mcp.expires_prefix')} {formatLocalDateTime(tok.expires_at)}
                          </span>
                        )}
                      </div>
                    </TableCell>

                    <TableCell className="text-right">
                      <div className="flex items-center justify-end gap-1">
                        {!isChild && (
                          <Button
                            type="button"
                            size="xs"
                            variant="ghost"
                            disabled={isBusy}
                            data-testid={`mcp-token-edit-${tok.id}`}
                            onClick={() => openEditDialog(tok)}
                          >
                            <HugeiconsIcon
                              icon={PencilEdit01Icon}
                              strokeWidth={2}
                              data-icon="inline-start"
                            />
                            {t('mcp.edit_auth')}
                          </Button>
                        )}
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          disabled={isBusy}
                          data-testid={`mcp-token-toggle-${tok.id}`}
                          onClick={() => void handleToggleStatus(tok)}
                        >
                          {tok.status === 'active' ? t('mcp.disable_key') : t('mcp.enable_key')}
                        </Button>
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          disabled={isBusy}
                          data-testid={`mcp-token-rotate-${tok.id}`}
                          onClick={() => setConfirmAction({ kind: 'rotate', token: tok })}
                        >
                          <HugeiconsIcon
                            icon={RefreshIcon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          {t('mcp.rotate_key')}
                        </Button>
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          className="text-destructive hover:text-destructive"
                          disabled={isBusy}
                          data-testid={`mcp-token-revoke-${tok.id}`}
                          onClick={() => setConfirmAction({ kind: 'revoke', token: tok })}
                        >
                          <HugeiconsIcon
                            icon={Delete02Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          {t('mcp.revoke')}
                        </Button>
                      </div>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </div>

      {/* Create / Edit Token Dialog */}
      <Dialog
        open={dialogOpen}
        onOpenChange={(open) => {
          if (!open) closeDialog();
        }}
      >
        <DialogContent className="max-h-[90vh] sm:max-w-2xl" data-testid="mcp-token-dialog">
          <DialogHeader>
            <DialogTitle>
              {editingToken
                ? t('mcp.tokens_dialog_edit_title', { name: editingToken.name })
                : t('mcp.tokens_dialog_create_title')}
            </DialogTitle>
            <DialogDescription>{t('mcp.tokens_dialog_desc')}</DialogDescription>
          </DialogHeader>

          <form onSubmit={handleSubmit} className="flex flex-col gap-4">
            <ScrollArea className="max-h-[65vh]" viewportClassName="pr-4">
              <div className="flex flex-col gap-4">
                {formError && (
                  <Alert variant="destructive" data-testid="mcp-token-form-error">
                    <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                    <AlertDescription>{formError}</AlertDescription>
                  </Alert>
                )}

                <div className="flex flex-wrap items-center gap-2">
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    data-testid="mcp-token-preset-orchestrator"
                    onClick={() => applyRolePreset('orchestrator')}
                  >
                    {t('mcp.tokens_preset_orchestrator')}
                  </Button>
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    data-testid="mcp-token-preset-worker"
                    onClick={() => applyRolePreset('worker')}
                  >
                    {t('mcp.tokens_preset_worker')}
                  </Button>
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    data-testid="mcp-token-preset-readonly"
                    onClick={() => applyRolePreset('readonly')}
                  >
                    {t('mcp.tokens_preset_readonly')}
                  </Button>
                </div>

                <FieldGroup>
                  <Field>
                    <FieldLabel htmlFor="mcp-token-name-input">
                      {t('mcp.tokens_field_name')}
                    </FieldLabel>
                    <Input
                      id="mcp-token-name-input"
                      size="sm"
                      data-testid="mcp-token-name-input"
                      placeholder={t('mcp.tokens_field_name_placeholder')}
                      value={draftName}
                      onChange={(e) => setDraftName(e.target.value)}
                      required
                    />
                  </Field>

                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                    <Field>
                      <FieldLabel htmlFor="mcp-token-grant-mode-select">
                        {t('mcp.tokens_field_grant_mode')}
                      </FieldLabel>
                      <NativeSelect
                        id="mcp-token-grant-mode-select"
                        size="sm"
                        className="w-full"
                        data-testid="mcp-token-grant-mode-select"
                        value={draftGrantMode}
                        onChange={(e) => setDraftGrantMode(e.target.value as MCPGrantMode)}
                      >
                        <NativeSelectOption value="token_direct">
                          {t('mcp.tokens_mode_token_direct')}
                        </NativeSelectOption>
                        <NativeSelectOption value="site_policy">
                          {t('mcp.tokens_mode_site_policy')}
                        </NativeSelectOption>
                      </NativeSelect>
                      <FieldDescription className="text-2xs">
                        {draftGrantMode === 'token_direct'
                          ? t('mcp.tokens_mode_token_direct_desc')
                          : t('mcp.tokens_mode_site_policy_desc')}
                      </FieldDescription>
                    </Field>

                    <Field>
                      <FieldLabel htmlFor="mcp-token-site-scope-select">
                        {t('mcp.tokens_field_site_scope')}
                      </FieldLabel>
                      <NativeSelect
                        id="mcp-token-site-scope-select"
                        size="sm"
                        className="w-full"
                        data-testid="mcp-token-site-scope-select"
                        value={draftSiteScope}
                        onChange={(e) => setDraftSiteScope(e.target.value as MCPSiteScope)}
                      >
                        <NativeSelectOption value="all">
                          {t('mcp.tokens_scope_opt_all')}
                        </NativeSelectOption>
                        <NativeSelectOption value="groups">
                          {t('mcp.tokens_scope_opt_groups')}
                        </NativeSelectOption>
                        <NativeSelectOption value="sites">
                          {t('mcp.tokens_scope_opt_sites')}
                        </NativeSelectOption>
                      </NativeSelect>
                    </Field>
                  </div>

                  {draftSiteScope === 'groups' && (
                    <FieldSet>
                      <FieldLegend variant="label">
                        {t('mcp.tokens_field_allowed_groups')}
                      </FieldLegend>
                      <div className="grid grid-cols-1 gap-2 rounded-lg border border-border/70 bg-muted/20 p-3 sm:grid-cols-2">
                        {effectiveGroups.map((grp) => (
                          <div key={grp.id} className="flex items-center gap-2">
                            <Checkbox
                              id={`mcp-token-grp-${grp.id}`}
                              data-testid={`mcp-token-group-${grp.id}`}
                              checked={draftGroupIds.includes(grp.id)}
                              onCheckedChange={(checked) =>
                                setDraftGroupIds((prev) =>
                                  toggleStringInList(prev, grp.id, checked)
                                )
                              }
                            />
                            <FieldLabel
                              htmlFor={`mcp-token-grp-${grp.id}`}
                              className="cursor-pointer text-xs font-normal"
                            >
                              {groupPathMap.get(grp.id) || grp.name}
                            </FieldLabel>
                          </div>
                        ))}
                      </div>
                    </FieldSet>
                  )}

                  {draftSiteScope === 'sites' && sites.length > 0 && (
                    <FieldSet>
                      <FieldLegend variant="label">
                        {t('mcp.tokens_field_allowed_sites')}
                      </FieldLegend>
                      <div className="grid grid-cols-1 gap-2 rounded-lg border border-border/70 bg-muted/20 p-3 sm:grid-cols-2">
                        {sites.map((site) => (
                          <div key={site.id} className="flex items-center gap-2">
                            <Checkbox
                              id={`mcp-token-site-${site.id}`}
                              data-testid={`mcp-token-site-${site.id}`}
                              checked={draftSiteIds.includes(site.id)}
                              onCheckedChange={(checked) =>
                                setDraftSiteIds((prev) =>
                                  toggleStringInList(prev, site.id, checked)
                                )
                              }
                            />
                            <FieldLabel
                              htmlFor={`mcp-token-site-${site.id}`}
                              className="cursor-pointer text-xs font-normal"
                            >
                              {site.name}{' '}
                              <span className="font-mono text-2xs text-muted-foreground">
                                ({site.runtime})
                              </span>
                            </FieldLabel>
                          </div>
                        ))}
                      </div>
                    </FieldSet>
                  )}

                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                    <Field>
                      <FieldLabel htmlFor="mcp-token-default-group-select">
                        {t('mcp.tokens_field_default_group')}
                      </FieldLabel>
                      <NativeSelect
                        id="mcp-token-default-group-select"
                        size="sm"
                        className="w-full"
                        data-testid="mcp-token-default-group-select"
                        value={draftDefaultGroupId}
                        onChange={(e) => setDraftDefaultGroupId(e.target.value)}
                      >
                        <NativeSelectOption value="">
                          {t('mcp.tokens_field_default_group_none')}
                        </NativeSelectOption>
                        {effectiveGroups.map((grp) => (
                          <NativeSelectOption key={grp.id} value={grp.id}>
                            {groupPathMap.get(grp.id) || grp.name}
                          </NativeSelectOption>
                        ))}
                      </NativeSelect>
                    </Field>

                    <Field
                      orientation="horizontal"
                      className="justify-between rounded-md border border-border/60 bg-muted/20 px-3 py-2"
                    >
                      <FieldContent>
                        <FieldLabel className="cursor-pointer text-xs font-medium text-foreground">
                          {t('mcp.tokens_field_auto_bind')}
                        </FieldLabel>
                        <FieldDescription className="text-2xs">
                          {t('mcp.tokens_field_auto_bind_desc')}
                        </FieldDescription>
                      </FieldContent>
                      <Switch
                        data-testid="mcp-token-auto-bind-switch"
                        checked={draftAutoBind}
                        onCheckedChange={setDraftAutoBind}
                      />
                    </Field>
                  </div>

                  {/* Control-Plane Scopes */}
                  <FieldSet>
                    <FieldLegend variant="label">
                      {t('mcp.tokens_field_control_scopes')}
                    </FieldLegend>
                    <div className="grid grid-cols-1 gap-2 rounded-lg border border-border/70 bg-muted/20 p-3 sm:grid-cols-2">
                      {MCP_CONTROL_SCOPES.map((sc) => (
                        <div key={sc.id} className="flex items-center gap-2" title={t(sc.descKey)}>
                          <Checkbox
                            id={`mcp-token-ctrl-${sc.id}`}
                            data-testid={`mcp-token-control-scope-${sc.id}`}
                            checked={draftControlScopes.includes(sc.id)}
                            onCheckedChange={(checked) =>
                              setDraftControlScopes((prev) =>
                                toggleStringInList(prev, sc.id, checked)
                              )
                            }
                          />
                          <FieldLabel
                            htmlFor={`mcp-token-ctrl-${sc.id}`}
                            className={cn(
                              'cursor-pointer font-mono text-2xs font-normal',
                              sc.highRisk && 'font-medium text-destructive'
                            )}
                          >
                            {sc.label}
                          </FieldLabel>
                        </div>
                      ))}
                    </div>
                  </FieldSet>

                  {/* Remote Plugin Scopes */}
                  <FieldSet>
                    <div className="flex flex-col gap-1">
                      <FieldLegend variant="label" className="mb-0">
                        {t('mcp.tokens_field_plugin_scopes')}
                      </FieldLegend>
                      <p className="text-2xs text-muted-foreground">
                        {draftGrantMode === 'token_direct'
                          ? t('mcp.tokens_field_plugin_scopes_direct_hint')
                          : t('mcp.tokens_field_plugin_scopes_ceiling_hint')}
                      </p>
                    </div>
                    <div className="grid grid-cols-2 gap-2 rounded-lg border border-border/70 bg-muted/20 p-3 sm:grid-cols-3">
                      {pluginScopes.map((sc) => (
                        <div key={sc.id} className="flex items-center gap-2" title={t(sc.descKey)}>
                          <Checkbox
                            id={`mcp-token-plug-${sc.id}`}
                            data-testid={`mcp-token-plugin-scope-${sc.id}`}
                            checked={draftPluginScopes.includes(sc.id)}
                            onCheckedChange={(checked) =>
                              setDraftPluginScopes((prev) =>
                                toggleStringInList(prev, sc.id, checked)
                              )
                            }
                          />
                          <FieldLabel
                            htmlFor={`mcp-token-plug-${sc.id}`}
                            className={cn(
                              'cursor-pointer font-mono text-2xs font-normal',
                              sc.highRisk && 'font-medium text-destructive'
                            )}
                          >
                            {sc.label}
                          </FieldLabel>
                        </div>
                      ))}
                    </div>
                  </FieldSet>

                  <Field>
                    <FieldLabel htmlFor="mcp-token-allowed-roots-input">
                      {t('mcp.allowed_roots')}
                    </FieldLabel>
                    <Input
                      id="mcp-token-allowed-roots-input"
                      size="sm"
                      className="font-mono"
                      data-testid="mcp-token-allowed-roots-input"
                      placeholder="/var/www/html, /tmp"
                      value={draftAllowedRoots}
                      onChange={(e) => setDraftAllowedRoots(e.target.value)}
                    />
                  </Field>

                  <Field>
                    <FieldLabel htmlFor="mcp-token-expires-at-input">
                      {t('mcp.expires_at')}
                    </FieldLabel>
                    <Input
                      id="mcp-token-expires-at-input"
                      size="sm"
                      type="datetime-local"
                      aria-invalid={expiresAtInPast}
                      data-testid="mcp-token-expires-at-input"
                      value={draftExpiresAt}
                      onChange={(e) => setDraftExpiresAt(e.target.value)}
                    />
                    {expiresAtInPast && <FieldError>{t('mcp.expired')}</FieldError>}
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
                          className="font-mono text-3xs text-muted-foreground hover:text-foreground"
                          onClick={() => setExpiryPresetHours(preset.hours)}
                        >
                          {preset.label}
                        </Button>
                      ))}
                    </div>
                  </Field>
                </FieldGroup>
              </div>
            </ScrollArea>

            <DialogFooter>
              <Button type="button" size="sm" variant="outline" onClick={closeDialog}>
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                data-testid="mcp-token-submit-btn"
                disabled={submitting}
              >
                {submitting && <Spinner data-icon="inline-start" />}
                {t('common.save')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Rotate / Revoke Confirmation Dialog */}
      <AlertDialog
        open={confirmAction !== null}
        onOpenChange={(open) => {
          if (!open) setConfirmAction(null);
        }}
      >
        <AlertDialogContent data-testid="mcp-token-confirm-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {confirmAction?.kind === 'rotate'
                ? t('mcp.tokens_rotate_confirm_title', { name: confirmAction.token.name })
                : t('mcp.tokens_revoke_confirm_title', {
                    name: confirmAction?.token.name || '',
                  })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {confirmAction?.kind === 'rotate'
                ? t('mcp.tokens_rotate_confirm_desc', { name: confirmAction.token.name })
                : t('mcp.tokens_revoke_confirm_desc', {
                    name: confirmAction?.token.name || '',
                  })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel size="sm">{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              size="sm"
              variant={confirmAction?.kind === 'revoke' ? 'destructive' : 'default'}
              data-testid="mcp-token-confirm-btn"
              onClick={() => void handleConfirmAction()}
            >
              {confirmAction?.kind === 'rotate' ? t('mcp.rotate_key') : t('mcp.revoke')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </section>
  );
};
