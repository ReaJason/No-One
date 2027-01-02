import React, { useEffect, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  Copy01Icon,
  Key01Icon,
  McpServerIcon,
  Plug01Icon,
  Settings01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, formatErrorHint } from '@/api';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Field, FieldContent, FieldDescription, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Spinner } from '@/components/ui/spinner';
import { Switch } from '@/components/ui/switch';
import { pushToast } from '@/components/ui/toast';
import { TooltipGroup, TooltipLabel } from '@/components/ui/tooltip';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import { formatLocalDateTime, formatRelativeTime } from '@/lib/time';
import type { MCPKeyConfig, MCPNetworkSettings, MCPStatus } from '@/types';

import {
  buildClientConfig,
  type ClientHostTarget,
  type ClientTemplateFormat,
  DEFAULT_MCP_NETWORK_SETTINGS,
  parseCommaSeparatedEntries,
  resolveClientTemplateUrl,
} from './mcpNetworkHelpers';

export { buildClientConfig, type ClientHostTarget, type ClientTemplateFormat };

interface Props {
  status: MCPStatus;
  listenAddr: string;
  onChangeListenAddr: (addr: string) => void;
  keyConfig: MCPKeyConfig;
  showConfigTemplate: boolean;
  onToggleConfigTemplate: () => void;
  togglingServer: boolean;
  showServerSpinner: boolean;
  keyBusy: boolean;
  showRotateSpinner: boolean;
  onToggleServer: () => void;
  onRotateKeyAction: () => void;
  onToggleKeyStatusAction: () => void;
  networkSettings?: MCPNetworkSettings;
  savingNetworkSettings?: boolean;
  onUpdateNetworkSettings?: (next: MCPNetworkSettings) => Promise<MCPNetworkSettings>;
}

export const MCPControlPlaneCard: React.FC<Props> = ({
  status,
  listenAddr,
  onChangeListenAddr,
  keyConfig,
  showConfigTemplate,
  onToggleConfigTemplate,
  togglingServer,
  showServerSpinner,
  keyBusy,
  showRotateSpinner,
  onToggleServer,
  onRotateKeyAction,
  onToggleKeyStatusAction,
  networkSettings,
  savingNetworkSettings = false,
  onUpdateNetworkSettings,
}) => {
  const { t, locale } = useI18n();
  const [templateFormat, setTemplateFormat] = useState<ClientTemplateFormat>('claude-code');
  const [hostTarget, setHostTarget] = useState<ClientHostTarget>('localhost');
  const [showNetworkSettings, setShowNetworkSettings] = useState(false);
  const [localSaving, setLocalSaving] = useState(false);

  const effectiveNetSettings =
    networkSettings ?? status.network_settings ?? DEFAULT_MCP_NETWORK_SETTINGS;

  const [draftAutoStart, setDraftAutoStart] = useState(effectiveNetSettings.auto_start);
  const [draftAllowNonLoopback, setDraftAllowNonLoopback] = useState(
    effectiveNetSettings.allow_non_loopback_bind
  );
  const [draftAllowedHosts, setDraftAllowedHosts] = useState(() =>
    (effectiveNetSettings.allowed_hosts || []).join(', ')
  );
  const [draftAllowedOrigins, setDraftAllowedOrigins] = useState(() =>
    (effectiveNetSettings.allowed_origins || []).join(', ')
  );

  useEffect(() => {
    setDraftAutoStart(effectiveNetSettings.auto_start);
    setDraftAllowNonLoopback(effectiveNetSettings.allow_non_loopback_bind);
    setDraftAllowedHosts((effectiveNetSettings.allowed_hosts || []).join(', '));
    setDraftAllowedOrigins((effectiveNetSettings.allowed_origins || []).join(', '));
  }, [effectiveNetSettings]);

  const isSavingSettings = savingNetworkSettings || localSaving;
  const showHostTargetSelector =
    effectiveNetSettings.allow_container_hosts ||
    (effectiveNetSettings.allowed_hosts || []).length > 0;
  const effectiveHostTarget: ClientHostTarget = showHostTargetSelector ? hostTarget : 'localhost';

  const mcpURL = status.url || `http://${listenAddr}/mcp`;
  const templateURL = resolveClientTemplateUrl(effectiveHostTarget, status.url, listenAddr);
  const templateSnippet = buildClientConfig(
    templateFormat,
    templateURL,
    keyConfig.token || '<YOUR_PLATFORM_MCP_KEY>'
  );

  async function persistNetworkSettings(next: MCPNetworkSettings) {
    setLocalSaving(true);
    try {
      const saved = onUpdateNetworkSettings
        ? await onUpdateNetworkSettings(next)
        : await api.updateMCPSettings(next);
      setDraftAutoStart(saved.auto_start);
      setDraftAllowNonLoopback(saved.allow_non_loopback_bind);
      setDraftAllowedHosts((saved.allowed_hosts || []).join(', '));
      setDraftAllowedOrigins((saved.allowed_origins || []).join(', '));
      pushToast(t('mcp.toast_network_settings_saved'), 'success');
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setLocalSaving(false);
    }
  }

  async function handleToggleContainerHosts(checked: boolean) {
    await persistNetworkSettings({
      ...effectiveNetSettings,
      allow_container_hosts: checked,
    });
  }

  async function handleSaveNetworkPanel() {
    const resolvedListenAddr =
      !status.running && listenAddr.trim()
        ? listenAddr.trim()
        : effectiveNetSettings.listen_addr || listenAddr.trim() || '127.0.0.1:18765';
    await persistNetworkSettings({
      listen_addr: resolvedListenAddr,
      auto_start: draftAutoStart,
      allow_container_hosts: effectiveNetSettings.allow_container_hosts,
      allowed_hosts: parseCommaSeparatedEntries(draftAllowedHosts),
      allowed_origins: parseCommaSeparatedEntries(draftAllowedOrigins),
      allow_non_loopback_bind: draftAllowNonLoopback,
    });
  }

  async function copyPlatformText(
    text: string,
    successKey: 'mcp.toast_copied_token' | 'mcp.toast_copied_setup' | 'mcp.toast_copied_url'
  ) {
    const ok = await copyText(text);
    if (!ok) {
      pushToast(t('common.copy_failed'), 'error');
      return;
    }
    pushToast(t(successKey), 'success');
  }

  return (
    <div className="rounded-xl border border-border/70 bg-card">
      <div className="grid grid-cols-1 divide-y divide-border/60 lg:grid-cols-[minmax(300px,5fr)_minmax(0,7fr)] lg:divide-x lg:divide-y-0">
        {/* Left cell: MCP Server */}
        <section className="flex flex-col justify-between gap-3 p-4">
          <div className="flex items-center justify-between gap-2">
            <h2 className="flex items-center gap-2 font-heading text-sm font-semibold text-foreground">
              <HugeiconsIcon
                icon={McpServerIcon}
                strokeWidth={2}
                className="size-4 shrink-0 text-muted-foreground"
              />
              <ZhHeadingText>{t('mcp.server')}</ZhHeadingText>
            </h2>
            <Button
              type="button"
              size="xs"
              variant="ghost"
              aria-expanded={showNetworkSettings}
              aria-controls="mcp-network-settings-panel"
              data-testid="mcp-network-settings-toggle"
              onClick={() => setShowNetworkSettings((prev) => !prev)}
            >
              <HugeiconsIcon icon={Settings01Icon} strokeWidth={2} data-icon="inline-start" />
              {showNetworkSettings
                ? t('mcp.hide_network_settings_btn')
                : t('mcp.network_settings_btn')}
            </Button>
          </div>

          <div className="flex flex-wrap items-end gap-2">
            <Field className="min-w-44 flex-1">
              <FieldLabel>{t('mcp.listen_addr')}</FieldLabel>
              <Input
                size="sm"
                className="font-mono"
                data-testid="mcp-listen-addr"
                value={listenAddr}
                onChange={(e) => onChangeListenAddr(e.target.value)}
                disabled={status.running}
              />
            </Field>
            <Button
              size="sm"
              variant={status.running ? 'destructive' : 'default'}
              data-testid="mcp-toggle-btn"
              onClick={onToggleServer}
              disabled={togglingServer}
            >
              {showServerSpinner ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <HugeiconsIcon icon={Plug01Icon} strokeWidth={2} data-icon="inline-start" />
              )}
              {status.running ? t('mcp.stop') : t('mcp.start')}
            </Button>
          </div>

          <Field
            orientation="horizontal"
            className="justify-between rounded-md border border-border/60 bg-muted/20 px-3 py-2"
          >
            <FieldContent>
              <FieldLabel className="cursor-pointer text-xs font-medium text-foreground">
                {t('mcp.allow_container_hosts')}
              </FieldLabel>
              <FieldDescription className="text-2xs">
                {t('mcp.allow_container_hosts_hint')}
              </FieldDescription>
            </FieldContent>
            <Switch
              data-testid="mcp-allow-container-hosts"
              checked={effectiveNetSettings.allow_container_hosts}
              disabled={isSavingSettings}
              onCheckedChange={(checked) => void handleToggleContainerHosts(checked)}
            />
          </Field>

          <div className="flex min-w-0 items-center justify-between gap-2 pt-1 text-2xs text-muted-foreground">
            <div className="flex min-w-0 items-center gap-2">
              <span className="shrink-0">{t('mcp.endpoint_url')}</span>
              <code className="min-w-0 truncate font-mono text-foreground/85 select-all">
                {mcpURL}
              </code>
            </div>
            <TooltipLabel content={t('common.copy')}>
              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                aria-label={t('mcp.endpoint_url')}
                data-testid="copy-mcp-url-btn"
                onClick={() => void copyPlatformText(mcpURL, 'mcp.toast_copied_url')}
              >
                <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
              </Button>
            </TooltipLabel>
          </div>
        </section>

        {/* Right cell: Platform Key */}
        <section
          className="flex flex-col justify-between gap-3 p-4"
          data-testid="mcp-platform-key-card"
        >
          <div className="flex items-center justify-between gap-3">
            <h2 className="flex items-center gap-2 font-heading text-sm font-semibold text-foreground">
              <HugeiconsIcon
                icon={Key01Icon}
                strokeWidth={2}
                className="size-4 shrink-0 text-muted-foreground"
              />
              <ZhHeadingText>{t('mcp.platform_key')}</ZhHeadingText>
            </h2>
            <Badge
              variant={
                !keyConfig.configured
                  ? 'secondary'
                  : keyConfig.status === 'active'
                    ? 'success'
                    : 'destructive'
              }
              data-testid="mcp-key-status"
            >
              {keyConfig.configured && (
                <span
                  aria-hidden="true"
                  className={cn(
                    'size-2 rounded-full',
                    keyConfig.status === 'active' ? 'bg-status-ok' : 'bg-destructive'
                  )}
                />
              )}
              {!keyConfig.configured
                ? t('mcp.key_not_generated')
                : keyConfig.status === 'active'
                  ? t('mcp.key_active')
                  : t('mcp.key_disabled')}
            </Badge>
          </div>

          {keyConfig.configured && keyConfig.token ? (
            <div className="flex flex-wrap items-center gap-2" data-testid="mcp-token-card">
              <div
                className="flex min-h-(--control-h-sm) min-w-0 flex-1 items-center rounded-md border border-border bg-muted/35 px-3 py-1 select-all"
                data-testid="mcp-token-value"
              >
                <span className="font-mono text-xs break-all text-foreground">
                  {keyConfig.token}
                </span>
              </div>
              <Button
                size="sm"
                data-testid="copy-mcp-token-btn"
                onClick={() =>
                  keyConfig.token &&
                  void copyPlatformText(keyConfig.token, 'mcp.toast_copied_token')
                }
              >
                <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('mcp.copy_token')}
              </Button>
              <Button
                size="sm"
                variant="outline"
                data-testid="copy-mcp-config-btn"
                onClick={() =>
                  keyConfig.configured &&
                  keyConfig.token &&
                  void copyPlatformText(templateSnippet, 'mcp.toast_copied_setup')
                }
              >
                {t('mcp.copy_setup')}
              </Button>
            </div>
          ) : (
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-md border border-dashed border-border/80 bg-muted/20 px-3 py-2">
              <span className="text-xs text-muted-foreground">
                {t('mcp.key_unconfigured_hint')}
              </span>
              <div className="flex items-center gap-2">
                <Button
                  size="sm"
                  data-testid="mcp-rotate-key-btn"
                  onClick={onRotateKeyAction}
                  disabled={keyBusy}
                >
                  {showRotateSpinner ? (
                    <Spinner data-icon="inline-start" />
                  ) : (
                    <HugeiconsIcon icon={Key01Icon} strokeWidth={2} data-icon="inline-start" />
                  )}
                  {t('mcp.generate_key')}
                </Button>
                <Button
                  size="sm"
                  variant="ghost"
                  aria-expanded={showConfigTemplate}
                  aria-controls="mcp-client-template-panel"
                  data-testid="mcp-template-toggle-btn"
                  onClick={onToggleConfigTemplate}
                >
                  {showConfigTemplate ? t('mcp.hide_template') : t('mcp.client_template')}
                </Button>
              </div>
            </div>
          )}

          {keyConfig.configured && (
            <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
              <TooltipGroup
                side="top"
                sideOffset={4}
                className="flex flex-wrap items-center gap-x-2 gap-y-1 text-2xs tabular-nums text-muted-foreground"
              >
                <TooltipLabel
                  content={formatLocalDateTime(keyConfig.created_at)}
                  touchBehavior="tap"
                >
                  <span
                    tabIndex={0}
                    className="rounded-sm outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                  >
                    {t('mcp.created_at', {
                      time: formatRelativeTime(keyConfig.created_at, locale),
                    })}
                  </span>
                </TooltipLabel>
                {keyConfig.rotated_at && (
                  <>
                    <span aria-hidden="true">·</span>
                    <TooltipLabel
                      content={formatLocalDateTime(keyConfig.rotated_at)}
                      touchBehavior="tap"
                    >
                      <span
                        tabIndex={0}
                        className="rounded-sm outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                      >
                        {t('mcp.rotated_at', {
                          time: formatRelativeTime(keyConfig.rotated_at, locale),
                        })}
                      </span>
                    </TooltipLabel>
                  </>
                )}
                {keyConfig.last_used_at && (
                  <>
                    <span aria-hidden="true">·</span>
                    <TooltipLabel
                      content={formatLocalDateTime(keyConfig.last_used_at)}
                      touchBehavior="tap"
                    >
                      <span
                        tabIndex={0}
                        className="rounded-sm outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                      >
                        {t('mcp.last_used_at', {
                          time: formatRelativeTime(keyConfig.last_used_at, locale),
                        })}
                      </span>
                    </TooltipLabel>
                  </>
                )}
              </TooltipGroup>

              <div className="flex flex-wrap items-center gap-1">
                <Button
                  size="xs"
                  variant="ghost"
                  data-testid="mcp-rotate-key-btn"
                  onClick={onRotateKeyAction}
                  disabled={keyBusy}
                >
                  {showRotateSpinner ? (
                    <Spinner data-icon="inline-start" />
                  ) : (
                    <HugeiconsIcon icon={Key01Icon} strokeWidth={2} data-icon="inline-start" />
                  )}
                  {t('mcp.rotate_key')}
                </Button>
                <Button
                  size="xs"
                  variant="ghost"
                  data-testid="mcp-key-toggle-btn"
                  onClick={onToggleKeyStatusAction}
                  disabled={keyBusy}
                >
                  {keyConfig.status === 'active' ? t('mcp.disable_key') : t('mcp.enable_key')}
                </Button>
                <Button
                  size="xs"
                  variant="ghost"
                  aria-expanded={showConfigTemplate}
                  aria-controls="mcp-client-template-panel"
                  data-testid="mcp-template-toggle-btn"
                  onClick={onToggleConfigTemplate}
                >
                  {showConfigTemplate ? t('mcp.hide_template') : t('mcp.client_template')}
                </Button>
              </div>
            </div>
          )}
        </section>
      </div>

      {/* Expandable Network & Bridge Settings Panel */}
      {showNetworkSettings && (
        <div
          id="mcp-network-settings-panel"
          className="flex flex-col gap-3 border-t border-border/60 bg-muted/15 p-4"
          data-testid="mcp-network-settings-panel"
        >
          <div className="flex items-center justify-between gap-2">
            <h3 className="font-heading text-xs font-semibold text-foreground">
              <ZhHeadingText>{t('mcp.network_settings_title')}</ZhHeadingText>
            </h3>
          </div>

          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            <Field
              orientation="horizontal"
              className="justify-between rounded-md border border-border/60 bg-background/70 px-3 py-2"
            >
              <FieldContent>
                <FieldLabel className="cursor-pointer text-xs font-medium text-foreground">
                  {t('mcp.auto_start_label')}
                </FieldLabel>
                <FieldDescription className="text-2xs">{t('mcp.auto_start_desc')}</FieldDescription>
              </FieldContent>
              <Switch
                data-testid="mcp-auto-start-toggle"
                checked={draftAutoStart}
                disabled={isSavingSettings}
                onCheckedChange={setDraftAutoStart}
              />
            </Field>

            <Field
              orientation="horizontal"
              className="justify-between rounded-md border border-border/60 bg-background/70 px-3 py-2"
            >
              <FieldContent>
                <FieldLabel className="cursor-pointer text-xs font-medium text-foreground">
                  {t('mcp.allow_non_loopback_label')}
                </FieldLabel>
                <FieldDescription className="text-2xs">
                  {t('mcp.allow_non_loopback_desc')}
                </FieldDescription>
              </FieldContent>
              <Switch
                data-testid="mcp-allow-non-loopback"
                checked={draftAllowNonLoopback}
                disabled={isSavingSettings}
                onCheckedChange={setDraftAllowNonLoopback}
              />
            </Field>
          </div>

          {draftAllowNonLoopback && (
            <Alert variant="warning" data-testid="mcp-non-loopback-warning">
              <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
              <AlertTitle>{t('mcp.non_loopback_warning_title')}</AlertTitle>
              <AlertDescription>{t('mcp.non_loopback_warning_desc')}</AlertDescription>
            </Alert>
          )}

          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            <Field>
              <FieldLabel>{t('mcp.allowed_hosts_label')}</FieldLabel>
              <Input
                size="sm"
                className="font-mono"
                data-testid="mcp-allowed-hosts-input"
                placeholder={t('mcp.allowed_hosts_placeholder')}
                value={draftAllowedHosts}
                onChange={(e) => setDraftAllowedHosts(e.target.value)}
                disabled={isSavingSettings}
              />
              <FieldDescription className="text-2xs">
                {t('mcp.allowed_hosts_desc')}
              </FieldDescription>
            </Field>

            <Field>
              <FieldLabel>{t('mcp.allowed_origins_label')}</FieldLabel>
              <Input
                size="sm"
                className="font-mono"
                data-testid="mcp-allowed-origins-input"
                placeholder={t('mcp.allowed_origins_placeholder')}
                value={draftAllowedOrigins}
                onChange={(e) => setDraftAllowedOrigins(e.target.value)}
                disabled={isSavingSettings}
              />
              <FieldDescription className="text-2xs">
                {t('mcp.allowed_origins_desc')}
              </FieldDescription>
            </Field>
          </div>

          <div className="flex justify-end">
            <Button
              type="button"
              size="sm"
              data-testid="mcp-network-settings-save"
              disabled={isSavingSettings}
              onClick={() => void handleSaveNetworkPanel()}
            >
              {isSavingSettings && <Spinner data-icon="inline-start" />}
              {t('mcp.save_network_settings')}
            </Button>
          </div>
        </div>
      )}

      {/* Full-width Client Configuration Drawer */}
      {showConfigTemplate && (
        <div
          id="mcp-client-template-panel"
          className="flex flex-col gap-3 border-t border-border/60 bg-muted/15 p-4"
          data-testid="mcp-client-template-panel"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <SegmentedControl
                size="sm"
                aria-label={t('mcp.template_format_aria')}
                value={templateFormat}
                onValueChange={(v) => setTemplateFormat(v)}
              >
                <SegmentedControlItem value="claude-code">Claude Code</SegmentedControlItem>
                <SegmentedControlItem value="cursor">Cursor</SegmentedControlItem>
                <SegmentedControlItem value="codex">Codex</SegmentedControlItem>
                <SegmentedControlItem value="json">JSON</SegmentedControlItem>
              </SegmentedControl>

              {showHostTargetSelector && (
                <SegmentedControl
                  size="sm"
                  aria-label={t('mcp.target_host_aria')}
                  data-testid="mcp-template-host-target"
                  value={effectiveHostTarget}
                  onValueChange={(v) => setHostTarget(v)}
                >
                  <SegmentedControlItem value="localhost">
                    {t('mcp.target_host_localhost')}
                  </SegmentedControlItem>
                  <SegmentedControlItem value="docker">
                    {t('mcp.target_host_docker')}
                  </SegmentedControlItem>
                </SegmentedControl>
              )}
            </div>

            <Button
              size="xs"
              variant="outline"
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
          <ScrollArea
            as="pre"
            orientation="both"
            className="max-h-56 rounded-md border border-border/60 bg-background/80"
            viewportClassName="p-3 pr-4 pb-4 font-mono text-xs leading-relaxed text-foreground"
            viewportProps={{ 'data-testid': 'mcp-setup-preview' }}
            padContent={false}
          >
            {templateSnippet}
          </ScrollArea>
        </div>
      )}
    </div>
  );
};
