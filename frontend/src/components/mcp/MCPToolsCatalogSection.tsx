import React, { useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Cancel01Icon, Search01Icon } from '@hugeicons/core-free-icons';

import { EmptyState } from '@/components/empty/EmptyState';
import { resolveMcpToolDescription } from '@/components/mcp/mcpToolCatalog';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from '@/components/ui/input-group';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { type I18nKey, type TranslateFn, useI18n } from '@/lib/i18n';
import type { MCPToolInfo } from '@/types';

type ToolTierFilter = 'all' | 'base' | 'ok' | 'danger';

interface ToolGroupBucket {
  id: string;
  group: string;
  badge: string;
  tone: 'base' | 'ok' | 'danger';
  tools: MCPToolInfo[];
}

const TOOL_GROUP_ORDER: Array<{
  id: string;
  scope: string;
  labelKey: I18nKey;
  badgeKey?: I18nKey;
  badge?: string;
  tone: 'base' | 'ok' | 'danger';
}> = [
  {
    id: 'Base',
    scope: '',
    labelKey: 'mcp.group_base',
    badgeKey: 'mcp.badge_base',
    tone: 'base',
  },
  {
    id: 'site:read',
    scope: 'site:read',
    labelKey: 'mcp.group_site_read',
    badge: 'site:read',
    tone: 'ok',
  },
  {
    id: 'site:connect',
    scope: 'site:connect',
    labelKey: 'mcp.group_site_connect',
    badge: 'site:connect',
    tone: 'ok',
  },
  {
    id: 'site:manage',
    scope: 'site:manage',
    labelKey: 'mcp.group_site_manage',
    badge: 'site:manage',
    tone: 'danger',
  },
  {
    id: 'site:share',
    scope: 'site:share',
    labelKey: 'mcp.group_site_share',
    badge: 'site:share',
    tone: 'danger',
  },
  {
    id: 'traffic:read',
    scope: 'traffic:read',
    labelKey: 'mcp.group_traffic_read',
    badge: 'traffic:read',
    tone: 'ok',
  },
  {
    id: 'tunnel:manage',
    scope: 'tunnel:manage',
    labelKey: 'mcp.group_tunnel_manage',
    badge: 'tunnel:manage',
    tone: 'danger',
  },
  {
    id: 'mcp:token_issue',
    scope: 'mcp:token_issue',
    labelKey: 'mcp.group_mcp_token_issue',
    badge: 'mcp:token_issue',
    tone: 'danger',
  },
  {
    id: 'diag:read',
    scope: 'diag:read',
    labelKey: 'mcp.group_diag_read',
    badge: 'diag:read',
    tone: 'ok',
  },
  {
    id: 'port:scan',
    scope: 'port:scan',
    labelKey: 'mcp.group_port_scan',
    badge: 'port:scan',
    tone: 'ok',
  },
  {
    id: 'proc:read',
    scope: 'proc:read',
    labelKey: 'mcp.group_proc_read',
    badge: 'proc:read',
    tone: 'ok',
  },
  {
    id: 'http:send',
    scope: 'http:send',
    labelKey: 'mcp.group_http_send',
    badge: 'http:send',
    tone: 'danger',
  },
  {
    id: 'container:read',
    scope: 'container:read',
    labelKey: 'mcp.group_container_read',
    badge: 'container:read',
    tone: 'ok',
  },
  {
    id: 'container:manage',
    scope: 'container:manage',
    labelKey: 'mcp.group_container_manage',
    badge: 'container:manage',
    tone: 'danger',
  },
  {
    id: 'codeexec:read',
    scope: 'codeexec:read',
    labelKey: 'mcp.group_codeexec_read',
    badge: 'codeexec:read',
    tone: 'ok',
  },
  {
    id: 'codeexec:manage',
    scope: 'codeexec:manage',
    labelKey: 'mcp.group_codeexec_manage',
    badge: 'codeexec:manage',
    tone: 'danger',
  },
  {
    id: 'native:execute',
    scope: 'native:execute',
    labelKey: 'mcp.group_native_execute',
    badge: 'native:execute',
    tone: 'danger',
  },
  {
    id: 'inspector:read',
    scope: 'inspector:read',
    labelKey: 'mcp.group_inspector_read',
    badge: 'inspector:read',
    tone: 'ok',
  },
  {
    id: 'inspector:manage',
    scope: 'inspector:manage',
    labelKey: 'mcp.group_inspector_manage',
    badge: 'inspector:manage',
    tone: 'danger',
  },
  {
    id: 'file:read',
    scope: 'file:read',
    labelKey: 'mcp.group_file_read',
    badge: 'file:read',
    tone: 'ok',
  },
  {
    id: 'file:write',
    scope: 'file:write',
    labelKey: 'mcp.group_file_write',
    badge: 'file:write',
    tone: 'danger',
  },
  {
    id: 'cmd:exec',
    scope: 'cmd:exec',
    labelKey: 'mcp.group_cmd_exec',
    badge: 'cmd:exec',
    tone: 'danger',
  },
  {
    id: 'priv:read',
    scope: 'priv:read',
    labelKey: 'mcp.group_priv_read',
    badge: 'priv:read',
    tone: 'ok',
  },
  {
    id: 'priv:manage',
    scope: 'priv:manage',
    labelKey: 'mcp.group_priv_manage',
    badge: 'priv:manage',
    tone: 'danger',
  },
  {
    id: 'plugin:manage',
    scope: 'plugin:manage',
    labelKey: 'mcp.group_plugin_manage',
    badge: 'plugin:manage',
    tone: 'danger',
  },
  {
    id: 'db:read',
    scope: 'db:read',
    labelKey: 'mcp.group_db_read',
    badge: 'db:read',
    tone: 'ok',
  },
  {
    id: 'db:write',
    scope: 'db:write',
    labelKey: 'mcp.group_db_write',
    badge: 'db:write',
    tone: 'danger',
  },
];

function groupMcpTools(
  tools: readonly MCPToolInfo[],
  fallbackScopeByTool: ReadonlyMap<string, string>,
  highRiskScopes: ReadonlySet<string>,
  t: TranslateFn
): ToolGroupBucket[] {
  const buckets = new Map<string, MCPToolInfo[]>();
  for (const tool of tools) {
    const scope = tool.required_scope ?? fallbackScopeByTool.get(tool.name) ?? '';
    const list = buckets.get(scope);
    if (list) list.push(tool);
    else buckets.set(scope, [tool]);
  }
  const groups: ToolGroupBucket[] = [];
  for (const def of TOOL_GROUP_ORDER) {
    const list = buckets.get(def.scope);
    if (list && list.length > 0) {
      groups.push({
        id: def.id,
        group: t(def.labelKey),
        badge: def.badgeKey ? t(def.badgeKey) : (def.badge ?? def.scope),
        tone: def.tone,
        tools: list,
      });
      buckets.delete(def.scope);
    }
  }
  for (const [scope, list] of buckets.entries()) {
    if (list.length > 0) {
      groups.push({
        id: scope || 'Base',
        group: scope || t('mcp.group_base'),
        badge: scope || t('mcp.badge_base'),
        tone: highRiskScopes.has(scope) ? 'danger' : scope ? 'ok' : 'base',
        tools: list,
      });
    }
  }
  return groups;
}

interface Props {
  tools: readonly MCPToolInfo[];
  fallbackTools: readonly MCPToolInfo[];
  highRiskScopes: ReadonlySet<string>;
}

export const MCPToolsCatalogSection: React.FC<Props> = ({
  tools,
  fallbackTools,
  highRiskScopes,
}) => {
  const { t } = useI18n();
  const [showToolsCatalog, setShowToolsCatalog] = useState(false);
  const [searchQuery, setSearchQuery] = useState('');
  const [tierFilter, setTierFilter] = useState<ToolTierFilter>('all');

  const fallbackScopeByTool = useMemo(
    () =>
      new Map<string, string>(
        fallbackTools
          .filter((item) => item.required_scope)
          .map((item) => [item.name, item.required_scope as string])
      ),
    [fallbackTools]
  );

  const allGroups = useMemo(
    () => groupMcpTools(tools, fallbackScopeByTool, highRiskScopes, t),
    [fallbackScopeByTool, highRiskScopes, t, tools]
  );

  const tierBreakdown = useMemo(() => {
    let base = 0;
    let readonly = 0;
    let highRisk = 0;
    for (const cat of allGroups) {
      if (cat.tone === 'base') base += cat.tools.length;
      else if (cat.tone === 'ok') readonly += cat.tools.length;
      else highRisk += cat.tools.length;
    }
    return { base, readonly, highRisk };
  }, [allGroups]);

  const filteredGroups = useMemo(() => {
    const query = searchQuery.trim().toLowerCase();
    return allGroups
      .filter((cat) => tierFilter === 'all' || cat.tone === tierFilter)
      .map((cat) => {
        if (!query) return cat;
        const catMatches =
          cat.group.toLowerCase().includes(query) || cat.badge.toLowerCase().includes(query);
        if (catMatches) return cat;
        const matchingTools = cat.tools.filter((tool) => {
          const desc = resolveMcpToolDescription(tool, t).toLowerCase();
          return tool.name.toLowerCase().includes(query) || desc.includes(query);
        });
        return { ...cat, tools: matchingTools };
      })
      .filter((cat) => cat.tools.length > 0);
  }, [allGroups, searchQuery, t, tierFilter]);

  const hasToolFilters = searchQuery.trim() !== '' || tierFilter !== 'all';

  return (
    <section className="rounded-xl border border-border/70 bg-card">
      <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="font-heading text-sm font-semibold text-foreground">
            <ZhHeadingText>{t('mcp.available_tools')}</ZhHeadingText>
          </h2>
          <Badge
            variant="secondary"
            className="font-mono text-3xs tabular-nums"
            data-testid="mcp-tools-count"
          >
            {t('mcp.tools_count', { count: tools.length })}
          </Badge>
          <span className="text-2xs tabular-nums text-muted-foreground">
            {t('mcp.tools_summary_breakdown', {
              base: tierBreakdown.base,
              readonly: tierBreakdown.readonly,
              highRisk: tierBreakdown.highRisk,
            })}
          </span>
        </div>
        <Button
          size="xs"
          variant="outline"
          aria-expanded={showToolsCatalog}
          aria-controls="mcp-tools-catalog"
          data-testid="mcp-tools-catalog-toggle"
          onClick={() => setShowToolsCatalog((v) => !v)}
        >
          {showToolsCatalog ? t('mcp.hide_tools') : t('mcp.show_tools')}
        </Button>
      </div>

      {showToolsCatalog && (
        <div
          id="mcp-tools-catalog"
          className="flex flex-col gap-3 border-t border-border/60 p-4"
          data-testid="mcp-tools-catalog"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <InputGroup size="sm" className="w-72 max-w-full">
              <InputGroupAddon align="inline-start">
                <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
              </InputGroupAddon>
              <InputGroupInput
                aria-label={t('mcp.search_tools_placeholder')}
                placeholder={t('mcp.search_tools_placeholder')}
                data-testid="mcp-tools-search-input"
                value={searchQuery}
                onChange={(e) => setSearchQuery(e.target.value)}
              />
              {searchQuery && (
                <InputGroupAddon align="inline-end">
                  <InputGroupButton
                    size="icon-xs"
                    aria-label={t('common.clear')}
                    data-testid="mcp-tools-search-clear-btn"
                    onClick={() => setSearchQuery('')}
                  >
                    <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-3" />
                  </InputGroupButton>
                </InputGroupAddon>
              )}
            </InputGroup>

            <SegmentedControl
              size="sm"
              aria-label={t('mcp.tools_filter_aria')}
              value={tierFilter}
              onValueChange={(next) => setTierFilter(next)}
            >
              <SegmentedControlItem value="all">{t('mcp.filter_all')}</SegmentedControlItem>
              <SegmentedControlItem value="base">{t('mcp.tools_tier_base')}</SegmentedControlItem>
              <SegmentedControlItem value="ok">{t('mcp.tools_tier_readonly')}</SegmentedControlItem>
              <SegmentedControlItem value="danger">
                {t('mcp.filter_high_risk')}
              </SegmentedControlItem>
            </SegmentedControl>
          </div>

          {filteredGroups.length === 0 ? (
            <EmptyState
              size="row"
              data-testid="mcp-tools-empty-filtered"
              title={t('mcp.empty_filtered_tools')}
              actions={
                hasToolFilters
                  ? [
                      {
                        label: t('common.reset_filters'),
                        onClick: () => {
                          setSearchQuery('');
                          setTierFilter('all');
                        },
                        variant: 'secondary',
                      },
                    ]
                  : undefined
              }
            />
          ) : (
            <div className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
              {filteredGroups.map((cat) => (
                <div
                  key={cat.id}
                  data-testid={`mcp-tools-group-${cat.id}`}
                  className="flex flex-col gap-2 rounded-lg border border-border/60 bg-muted/15 p-3"
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-xs font-semibold text-foreground">{cat.group}</span>
                    <Badge
                      variant={
                        cat.tone === 'danger'
                          ? 'destructive'
                          : cat.tone === 'ok'
                            ? 'success'
                            : 'info'
                      }
                      className="font-mono text-3xs"
                    >
                      {cat.badge}
                    </Badge>
                  </div>
                  <div className="flex flex-col divide-y divide-border/50">
                    {cat.tools.map((tool) => (
                      <div
                        key={tool.name}
                        className="flex flex-col gap-1 py-2 first:pt-0 last:pb-0 text-2xs"
                      >
                        <code className="font-mono font-medium text-foreground">{tool.name}</code>
                        <span className="text-muted-foreground">
                          {resolveMcpToolDescription(tool, t)}
                        </span>
                      </div>
                    ))}
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      )}
    </section>
  );
};
