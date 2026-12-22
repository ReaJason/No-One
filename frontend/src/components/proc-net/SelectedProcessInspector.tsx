import React, { useCallback, useEffect, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  ArrowLeft01Icon,
  Cancel01Icon,
  CheckmarkCircle02Icon,
  Copy01Icon,
  CpuIcon,
  Link01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import {
  clampInspectorHeight,
  describeProcessState,
  formatPortCountLabel,
} from '@/components/proc-net/procNetState';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { PropertyItem, PropertyList } from '@/components/ui/property-list';
import { ScrollArea } from '@/components/ui/scroll-area';
import { TooltipLabel } from '@/components/ui/tooltip';
import type { LocaleMode, TranslateFn } from '@/lib/i18n';
import {
  formatProcessHeuristic,
  formatSignatureMatchType,
  highestHeuristicSeverity,
  localizedCategoryLabel,
  localizedCmdKeywordDesc,
  localizedCmdKeywordName,
  localizedSignatureDesc,
  localizedSignatureName,
  localizedSignatureVendor,
  type ProcessIdentification,
} from '@/lib/processSignatures';
import {
  formatProcessTagRuleLabel,
  processTagDotClass,
  type ProcessTagMatchDetail,
  type ProcessTagRule,
} from '@/lib/processTagRules';
import type { PortEntry, ProcessEntry } from '@/types';

function formatSocketEndpoint(addr?: string, port?: number): string {
  if (!addr && (!port || port <= 0)) return '-';
  const host = addr || '*';
  const bracketed = host.includes(':') && !host.startsWith('[') ? `[${host}]` : host;
  if (!port || port <= 0) return bracketed;
  return `${bracketed}:${port}`;
}

function socketStateClass(state: string): string {
  switch (state) {
    case 'LISTEN':
      return 'text-emerald-800 dark:text-emerald-300';
    case 'ESTABLISHED':
      return 'text-sky-800 dark:text-sky-300';
    case 'UNCONN':
      return 'text-amber-800 dark:text-amber-300';
    default:
      return 'text-muted-foreground';
  }
}

export interface InspectorHistoryBackEntry {
  pid: number;
  name: string;
}

interface SelectedProcessInspectorProps {
  selectedPid: number;
  proc: ProcessEntry | null;
  isExitedSnapshotProc?: boolean;
  parentProc: ProcessEntry | null;
  childProcs: readonly ProcessEntry[];
  linkedPorts: readonly PortEntry[];
  siteEndpointPort: number | null;
  previousPidEntry: InspectorHistoryBackEntry | null;
  ident: ProcessIdentification | undefined;
  tags: readonly ProcessTagRule[];
  matchedTagDetails: readonly ProcessTagMatchDetail[];
  filterProcByLinked: boolean;
  filterPortByLinked: boolean;
  copiedPid: number | null;
  height: number;
  locale: LocaleMode;
  t: TranslateFn;
  onHeightChange: (nextHeight: number) => void;
  onSelectPid: (pid: number) => void;
  onJumpBack: () => void;
  onToggleFilterProcByLinked: () => void;
  onToggleFilterPortByLinked: () => void;
  onCopyCommand: (proc: ProcessEntry) => void;
  onClose: () => void;
}

export const SelectedProcessInspector: React.FC<SelectedProcessInspectorProps> = ({
  selectedPid,
  proc,
  isExitedSnapshotProc = false,
  parentProc,
  childProcs,
  linkedPorts,
  siteEndpointPort,
  previousPidEntry,
  ident,
  tags,
  matchedTagDetails,
  filterProcByLinked,
  filterPortByLinked,
  copiedPid,
  height,
  locale,
  t,
  onHeightChange,
  onSelectPid,
  onJumpBack,
  onToggleFilterProcByLinked,
  onToggleFilterPortByLinked,
  onCopyCommand,
  onClose,
}) => {
  const dragRef = useRef<{
    pointerId: number;
    startY: number;
    startHeight: number;
    target: HTMLDivElement;
  } | null>(null);
  const bodyScrollRef = useRef<HTMLElement | null>(null);
  const [canScrollDown, setCanScrollDown] = useState(false);

  const syncScrollCue = useCallback(() => {
    const el = bodyScrollRef.current;
    if (!el) return;
    setCanScrollDown(el.scrollHeight - el.clientHeight - el.scrollTop > 4);
  }, []);

  useEffect(() => {
    syncScrollCue();
    const el = bodyScrollRef.current;
    if (!el) return;
    const ro = new ResizeObserver(() => syncScrollCue());
    ro.observe(el);
    return () => ro.disconnect();
  }, [
    childProcs.length,
    height,
    ident,
    linkedPorts.length,
    matchedTagDetails.length,
    proc,
    syncScrollCue,
  ]);

  const endDrag = useCallback(() => {
    const active = dragRef.current;
    if (!active) return;
    if (active.target.hasPointerCapture(active.pointerId)) {
      active.target.releasePointerCapture(active.pointerId);
    }
    dragRef.current = null;
  }, []);

  useEffect(() => {
    window.addEventListener('blur', endDrag);
    return () => {
      window.removeEventListener('blur', endDrag);
      endDrag();
    };
  }, [endDrag]);

  const linkedPortCount = linkedPorts.length;

  if (!proc) {
    return (
      <section
        className="flex shrink-0 items-start justify-between gap-2 rounded-lg border border-primary/30 bg-card px-3 py-1"
        data-testid="procnet-selected-proc-card"
      >
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <span className="font-mono text-xs font-semibold tabular-nums">PID {selectedPid}</span>
          <span className="font-mono text-xs text-muted-foreground">
            {formatPortCountLabel(linkedPortCount, t)}
          </span>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          {linkedPortCount > 0 && (
            <Button
              type="button"
              size="xs"
              variant="ghost"
              aria-pressed={filterPortByLinked}
              className={cn(
                'shrink-0 whitespace-nowrap',
                filterPortByLinked && 'bg-primary/10 font-medium text-primary'
              )}
              onClick={onToggleFilterPortByLinked}
              data-testid="procnet-filter-port-linked-btn"
            >
              <HugeiconsIcon icon={Link01Icon} size={12} strokeWidth={2} />
              <span>{t('procnet.isolate_ports', { count: linkedPortCount })}</span>
            </Button>
          )}
          <Button
            type="button"
            size="icon-xs"
            variant="ghost"
            aria-label={t('procnet.clear_link')}
            title={t('procnet.clear_link')}
            onClick={onClose}
            data-testid="procnet-selected-close-btn"
          >
            <HugeiconsIcon icon={Cancel01Icon} size={13} strokeWidth={2} />
          </Button>
        </div>
      </section>
    );
  }

  const hasHeuristics = Boolean(ident && ident.heuristics.length > 0);
  const topHeuristicSeverity = ident ? highestHeuristicSeverity(ident.heuristics) : null;
  const highSignalRuleMatches = matchedTagDetails.filter(
    (entry) =>
      entry.rule.category === 'suspicious' ||
      entry.rule.category === 'tool' ||
      entry.rule.tone === 'danger'
  );
  const hasFingerprint = Boolean(
    ident && (ident.signature || ident.cmdKeywords.length > 0 || ident.heuristics.length > 0)
  );
  const fullCommand = proc.command?.trim() || '';
  const hasLineageBar = !isExitedSnapshotProc && (proc.ppid > 0 || childProcs.length > 0);

  return (
    <section
      style={{ height: `${height}px` }}
      className="flex max-h-[42vh] min-h-[120px] shrink-0 flex-col overflow-hidden rounded-lg border border-primary/35 bg-card"
      data-testid="procnet-selected-proc-card"
    >
      <div
        role="separator"
        aria-orientation="horizontal"
        aria-label={t('procnet.resize_inspector')}
        aria-valuemin={120}
        aria-valuemax={420}
        aria-valuenow={height}
        tabIndex={0}
        data-testid="procnet-inspector-resize-handle"
        onPointerDown={(ev) => {
          if (dragRef.current) return;
          ev.preventDefault();
          ev.currentTarget.setPointerCapture(ev.pointerId);
          dragRef.current = {
            pointerId: ev.pointerId,
            startY: ev.clientY,
            startHeight: height,
            target: ev.currentTarget,
          };
        }}
        onPointerMove={(ev) => {
          const active = dragRef.current;
          if (!active || ev.pointerId !== active.pointerId) return;
          const delta = active.startY - ev.clientY;
          onHeightChange(clampInspectorHeight(active.startHeight + delta));
        }}
        onPointerUp={endDrag}
        onPointerCancel={endDrag}
        onLostPointerCapture={endDrag}
        onKeyDown={(ev) => {
          if (ev.key === 'ArrowUp') {
            ev.preventDefault();
            onHeightChange(clampInspectorHeight(height + 24));
          } else if (ev.key === 'ArrowDown') {
            ev.preventDefault();
            onHeightChange(clampInspectorHeight(height - 24));
          }
        }}
        className="group flex h-2 shrink-0 cursor-row-resize touch-none items-center justify-center border-b border-border/60 bg-muted/20 transition-colors hover:bg-primary/10 focus-visible:bg-primary/15 focus-visible:outline-none"
      >
        <span className="h-1 w-8 rounded-full bg-border transition-colors group-hover:bg-primary/60" />
      </div>

      <div className="flex shrink-0 flex-col gap-2 border-b border-border/70 px-3 py-2 sm:flex-row sm:items-start sm:justify-between sm:py-1">
        <div className="flex min-w-0 flex-wrap items-center gap-2 sm:flex-1">
          {previousPidEntry && (
            <TooltipLabel
              content={t('procnet.inspector_back_to_pid', {
                pid: previousPidEntry.pid,
                name: previousPidEntry.name || '-',
              })}
            >
              <Button
                type="button"
                size="xs"
                variant="ghost"
                data-testid="procnet-inspector-back-btn"
                onClick={onJumpBack}
                className="shrink-0 font-mono whitespace-nowrap"
              >
                <HugeiconsIcon icon={ArrowLeft01Icon} size={11} strokeWidth={2} />
                <span>{previousPidEntry.pid}</span>
              </Button>
            </TooltipLabel>
          )}
          <span className="font-mono text-xs font-semibold tabular-nums">PID {proc.pid}</span>
          {isExitedSnapshotProc && (
            <Badge
              variant="outline"
              data-testid="procnet-inspector-exited-badge"
              className="border-destructive/35 bg-destructive/10 text-[11px] font-medium whitespace-nowrap text-red-800 dark:text-red-300"
            >
              {t('procnet.inspector_exited_badge')}
            </Badge>
          )}
          <span className="text-xs font-semibold text-foreground">{proc.name || '-'}</span>
          {proc.user && (
            <span className="font-mono text-[11px] text-muted-foreground">{proc.user}</span>
          )}
          {proc.state && (
            <TooltipLabel content={describeProcessState(proc.state, t)}>
              <span
                data-testid="procnet-selected-state-badge"
                className="cursor-help font-mono text-[11px] text-muted-foreground"
              >
                {proc.state}
              </span>
            </TooltipLabel>
          )}
          {linkedPortCount > 0 && (
            <span className="font-mono text-[11px] tabular-nums text-primary">
              {formatPortCountLabel(linkedPortCount, t)}
            </span>
          )}
          {tags.map((tag) => (
            <span
              key={tag.id}
              className="inline-flex items-center gap-1 text-[11px] font-medium whitespace-nowrap text-foreground"
            >
              <span className={cn('size-1.5 rounded-full', processTagDotClass(tag.tone))} />
              <span>{formatProcessTagRuleLabel(tag, t)}</span>
            </span>
          ))}
        </div>

        <div className="flex w-full min-w-0 items-start gap-1 sm:w-auto sm:shrink-0">
          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1 sm:justify-end">
            {!isExitedSnapshotProc && (
              <Button
                type="button"
                size="xs"
                variant="ghost"
                aria-pressed={filterProcByLinked}
                className={cn(
                  'shrink-0 whitespace-nowrap',
                  filterProcByLinked && 'bg-primary/10 font-medium text-primary'
                )}
                onClick={onToggleFilterProcByLinked}
                data-testid="procnet-filter-proc-linked-btn"
              >
                <HugeiconsIcon icon={CpuIcon} size={12} strokeWidth={2} />
                <span>{t('procnet.isolate_proc')}</span>
              </Button>
            )}
            {!isExitedSnapshotProc && linkedPortCount > 0 && (
              <Button
                type="button"
                size="xs"
                variant="ghost"
                aria-pressed={filterPortByLinked}
                className={cn(
                  'shrink-0 whitespace-nowrap',
                  filterPortByLinked && 'bg-primary/10 font-medium text-primary'
                )}
                onClick={onToggleFilterPortByLinked}
                data-testid="procnet-filter-port-linked-btn"
              >
                <HugeiconsIcon icon={Link01Icon} size={12} strokeWidth={2} />
                <span>{t('procnet.isolate_ports', { count: linkedPortCount })}</span>
              </Button>
            )}
            {fullCommand && (
              <Button
                type="button"
                size="xs"
                variant="ghost"
                className="shrink-0 whitespace-nowrap"
                onClick={() => onCopyCommand(proc)}
                data-testid="procnet-selected-copy-cmd-btn"
              >
                <HugeiconsIcon
                  icon={copiedPid === proc.pid ? CheckmarkCircle02Icon : Copy01Icon}
                  size={12}
                  strokeWidth={2}
                />
                <span>
                  {copiedPid === proc.pid ? t('procnet.copied_command') : t('procnet.copy_command')}
                </span>
              </Button>
            )}
          </div>
          <Button
            type="button"
            size="icon-xs"
            variant="ghost"
            aria-label={t('procnet.clear_link')}
            title={t('procnet.clear_link')}
            onClick={onClose}
            data-testid="procnet-selected-close-btn"
            className="shrink-0"
          >
            <HugeiconsIcon icon={Cancel01Icon} size={13} strokeWidth={2} />
          </Button>
        </div>
      </div>

      {hasLineageBar && (
        <div
          className="flex shrink-0 flex-wrap items-center gap-2 border-b border-border/50 bg-muted/15 px-3 py-1"
          data-testid="procnet-selected-lineage-bar"
        >
          {proc.ppid > 0 &&
            (parentProc ? (
              <TooltipLabel
                content={t('procnet.jump_to_parent', {
                  pid: parentProc.pid,
                  name: parentProc.name || '-',
                })}
              >
                <button
                  type="button"
                  data-testid="procnet-selected-ppid-btn"
                  onClick={() => onSelectPid(parentProc.pid)}
                  className="inline-flex shrink-0 cursor-pointer items-center gap-1 rounded-sm px-1 py-0 font-mono text-[11px] whitespace-nowrap text-foreground transition-colors hover:bg-muted hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                >
                  <span>{t('procnet.ppid_label', { ppid: parentProc.pid })}</span>
                  {parentProc.name && (
                    <span className="max-w-[140px] truncate text-muted-foreground">
                      · {parentProc.name}
                    </span>
                  )}
                </button>
              </TooltipLabel>
            ) : (
              <span className="font-mono text-[11px] text-muted-foreground">
                {t('procnet.ppid_label', { ppid: proc.ppid })}
              </span>
            ))}

          {childProcs.length > 0 && (
            <div
              className="flex flex-wrap items-center gap-1"
              data-testid="procnet-selected-children"
            >
              <span className="text-[11px] font-medium text-muted-foreground">
                {t('procnet.children_section', { count: childProcs.length })}
              </span>
              {childProcs.map((child) => (
                <TooltipLabel
                  key={child.pid}
                  content={t('procnet.jump_to_child', {
                    pid: child.pid,
                    name: child.name || '-',
                  })}
                >
                  <button
                    type="button"
                    data-testid={`procnet-selected-child-${child.pid}`}
                    onClick={() => onSelectPid(child.pid)}
                    className="inline-flex cursor-pointer items-center gap-1 rounded-sm px-1 py-0 font-mono text-[11px] text-foreground transition-colors hover:bg-muted hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  >
                    <span className="tabular-nums">{child.pid}</span>
                    {child.name && (
                      <span className="max-w-[140px] truncate text-muted-foreground">
                        · {child.name}
                      </span>
                    )}
                  </button>
                </TooltipLabel>
              ))}
            </div>
          )}
        </div>
      )}

      <div className="relative min-h-0 flex-1">
        <ScrollArea
          className="h-full"
          viewportRef={bodyScrollRef}
          viewportProps={{ onScroll: syncScrollCue }}
          viewportClassName="flex flex-col gap-2 py-2 pr-4 pl-3"
        >
          {(hasHeuristics || highSignalRuleMatches.length > 0) && (
            <div className="flex flex-col gap-2">
              {highSignalRuleMatches.length > 0 && (
                <div
                  className={cn(
                    'flex flex-col gap-1 rounded-lg px-3 py-2',
                    highSignalRuleMatches.some((m) => m.rule.tone === 'danger')
                      ? 'bg-destructive/8'
                      : 'bg-status-warn/12'
                  )}
                  data-testid="procnet-selected-rule-matches"
                >
                  <span
                    className={cn(
                      'text-[11px] font-semibold',
                      highSignalRuleMatches.some((m) => m.rule.tone === 'danger')
                        ? 'text-red-800 dark:text-red-300'
                        : 'text-amber-800 dark:text-amber-300'
                    )}
                  >
                    {t('procnet.inspector_matched_rules_title')}
                  </span>
                  {highSignalRuleMatches.map(({ rule, matchedText }) => (
                    <div
                      key={rule.id}
                      className={cn(
                        'flex flex-wrap items-center gap-2 text-xs',
                        rule.tone === 'danger'
                          ? 'text-red-800 dark:text-red-300'
                          : 'text-amber-800 dark:text-amber-300'
                      )}
                    >
                      <HugeiconsIcon
                        icon={Alert02Icon}
                        size={12}
                        strokeWidth={2}
                        className="shrink-0"
                      />
                      <span className="font-medium">{formatProcessTagRuleLabel(rule, t)}</span>
                      {matchedText && (
                        <code className="rounded bg-background/70 px-1 font-mono text-[11px] break-all text-foreground">
                          {matchedText}
                        </code>
                      )}
                    </div>
                  ))}
                </div>
              )}

              {hasHeuristics && ident && (
                <div
                  className={cn(
                    'flex flex-col gap-1 rounded-lg px-3 py-2',
                    topHeuristicSeverity === 'high' ? 'bg-destructive/8' : 'bg-status-warn/12'
                  )}
                  data-testid="procnet-selected-heuristics"
                >
                  <span
                    className={cn(
                      'text-[11px] font-semibold',
                      topHeuristicSeverity === 'high'
                        ? 'text-red-800 dark:text-red-300'
                        : 'text-amber-800 dark:text-amber-300'
                    )}
                  >
                    {t('procnet.fingerprint_heuristics')}
                  </span>
                  {ident.heuristics.map((flag, idx) => (
                    <div
                      key={`${flag.code}-${idx}`}
                      className={cn(
                        'flex items-center gap-2 text-xs',
                        flag.severity === 'high'
                          ? 'text-red-800 dark:text-red-300'
                          : 'text-amber-800 dark:text-amber-300'
                      )}
                    >
                      <HugeiconsIcon
                        icon={Alert02Icon}
                        size={12}
                        strokeWidth={2}
                        className="shrink-0"
                      />
                      <span>{formatProcessHeuristic(flag, t)}</span>
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}

          <div className="flex flex-col gap-1">
            <div className="text-[11px] font-medium text-muted-foreground">
              {t('procnet.command_line_label')}
            </div>
            {fullCommand ? (
              <pre
                className="rounded-lg bg-muted/40 p-2 font-mono text-xs leading-relaxed break-all whitespace-pre-wrap text-foreground select-text"
                data-testid="procnet-selected-command"
              >
                {fullCommand}
              </pre>
            ) : (
              <div
                className="rounded-lg bg-muted/20 px-3 py-2 text-xs text-muted-foreground"
                data-testid="procnet-selected-command-empty"
              >
                {t('procnet.no_command')}
              </div>
            )}
          </div>

          {linkedPorts.length > 0 && (
            <div
              className="flex flex-col gap-1 border-t border-border/60 pt-2"
              data-testid="procnet-selected-endpoints"
            >
              <span className="text-[11px] font-medium text-muted-foreground">
                {t('procnet.inspector_endpoints_title', { count: linkedPorts.length })}
              </span>
              <ul>
                {linkedPorts.map((pt) => {
                  const localEp = formatSocketEndpoint(pt.local_addr, pt.local_port);
                  const remoteEp = formatSocketEndpoint(pt.remote_addr, pt.remote_port);
                  const isSiteEp = siteEndpointPort !== null && pt.local_port === siteEndpointPort;
                  return (
                    <li
                      key={pt.id}
                      className="flex flex-wrap items-center gap-x-2 gap-y-1 border-t border-border/40 py-2 font-mono text-xs text-foreground first:border-t-0 first:pt-1 last:pb-0"
                    >
                      <span className="text-[11px] uppercase text-muted-foreground">
                        {pt.protocol}
                      </span>
                      <span className="font-medium select-text">{localEp}</span>
                      {remoteEp !== '-' && remoteEp !== '0.0.0.0' && remoteEp !== '[::]' && (
                        <>
                          <span aria-hidden="true" className="text-muted-foreground">
                            →
                          </span>
                          <span className="select-text">{remoteEp}</span>
                        </>
                      )}
                      <span className={cn('text-[11px] font-medium', socketStateClass(pt.state))}>
                        {pt.state}
                      </span>
                      {isSiteEp && (
                        <span className="font-sans text-[11px] font-medium text-primary">
                          {t('procnet.endpoint_port_badge')}
                        </span>
                      )}
                    </li>
                  );
                })}
              </ul>
            </div>
          )}

          {hasFingerprint && ident && (
            <div
              className="flex flex-col gap-3 border-t border-border/60 pt-2 text-xs"
              data-testid="procnet-selected-fingerprint"
            >
              {ident.signature && (
                <div className="flex flex-col gap-2">
                  <span className="text-[11px] font-medium text-muted-foreground">
                    {t('procnet.fingerprint_section_title')}
                  </span>
                  <div className="flex flex-wrap items-baseline gap-2">
                    <span className="font-semibold text-foreground">
                      {localizedSignatureName(ident.signature, locale)}
                    </span>
                    {ident.matchType && (
                      <span className="font-mono text-[11px] text-muted-foreground">
                        {formatSignatureMatchType(ident.matchType, t)}
                      </span>
                    )}
                  </div>
                  <PropertyList className="sm:grid-cols-2">
                    <PropertyItem
                      label={t('procnet.fingerprint_category')}
                      className="grid-cols-[minmax(6rem,auto)_minmax(0,1fr)]"
                    >
                      {localizedCategoryLabel(ident.signature.cat, locale)}
                    </PropertyItem>
                    <PropertyItem
                      label={t('procnet.fingerprint_vendor')}
                      className="grid-cols-[minmax(6rem,auto)_minmax(0,1fr)]"
                      valueClassName="font-mono text-[11px]"
                    >
                      {localizedSignatureVendor(ident.signature, locale)}
                    </PropertyItem>
                  </PropertyList>
                  <p className="text-[11px] leading-relaxed text-pretty text-muted-foreground">
                    {localizedSignatureDesc(ident.signature, locale)}
                  </p>
                </div>
              )}

              {ident.cmdKeywords.length > 0 && (
                <div className="flex flex-col gap-2">
                  <span className="text-[11px] font-medium text-muted-foreground">
                    {t('settings.proc_tags_tester_cmd_tool')}
                  </span>
                  <ul className="flex flex-wrap gap-x-3 gap-y-1">
                    {ident.cmdKeywords.map((kw) => (
                      <li
                        key={kw.name}
                        className="text-xs font-medium text-foreground"
                        title={localizedCmdKeywordDesc(kw, locale)}
                      >
                        {localizedCmdKeywordName(kw, locale)}
                      </li>
                    ))}
                  </ul>
                </div>
              )}
            </div>
          )}
        </ScrollArea>

        {canScrollDown && (
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-x-0 bottom-0 h-4 bg-gradient-to-t from-card to-transparent"
          />
        )}
      </div>
    </section>
  );
};
