import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Copy01Icon, Key01Icon, McpServerIcon, Plug01Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Spinner } from '@/components/ui/spinner';
import { pushToast } from '@/components/ui/toast';
import { TooltipGroup, TooltipLabel } from '@/components/ui/tooltip';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import { formatLocalDateTime, formatRelativeTime } from '@/lib/time';
import type { MCPKeyConfig, MCPStatus } from '@/types';

export type ClientTemplateFormat = 'claude-code' | 'cursor' | 'codex' | 'json';

export function buildClientConfig(
  format: ClientTemplateFormat,
  url: string,
  token: string
): string {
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
}) => {
  const { t, locale } = useI18n();
  const [templateFormat, setTemplateFormat] = useState<ClientTemplateFormat>('claude-code');

  const mcpURL = status.url || `http://${listenAddr}/mcp`;
  const templateSnippet = buildClientConfig(
    templateFormat,
    mcpURL,
    keyConfig.token || '<YOUR_PLATFORM_MCP_KEY>'
  );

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

      {/* Full-width Client Configuration Drawer */}
      {showConfigTemplate && (
        <div
          id="mcp-client-template-panel"
          className="flex flex-col gap-3 border-t border-border/60 bg-muted/15 p-4"
          data-testid="mcp-client-template-panel"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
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
