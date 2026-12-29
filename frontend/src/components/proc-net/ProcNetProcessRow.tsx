import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  CheckmarkCircle02Icon,
  Copy01Icon,
  Link01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { isPlatformHelperProcess } from '@/components/proc-net/procNetHelpers';
import { Badge } from '@/components/ui/badge';
import { TableCell, TableRow } from '@/components/ui/table';
import { TooltipLabel } from '@/components/ui/tooltip';
import type { LocaleMode, TranslateFn } from '@/lib/i18n';
import {
  formatProcessHeuristic,
  highestHeuristicSeverity,
  isImportantSignatureCategory,
  localizedSignatureDesc,
  localizedSignatureName,
  localizedSignatureVendor,
  type ProcessIdentification,
} from '@/lib/process/processSignatures';
import {
  formatProcessTagRuleLabel,
  processTagBadgeClass,
  processTagDotClass,
  processTagRowAccentClass,
  type ProcessTagRule,
} from '@/lib/process/processTagRules';
import type { ProcessEntry } from '@/types';

export type ProcRowItem =
  | { kind: 'active'; rowKey: string; proc: ProcessEntry }
  | { kind: 'exited'; rowKey: string; proc: ProcessEntry };

interface ProcNetProcessRowProps {
  item: ProcRowItem;
  rowIndex: number;
  isSelected: boolean;
  isFocused: boolean;
  isCopied: boolean;
  isAdded: boolean;
  ident?: ProcessIdentification;
  procTags: readonly ProcessTagRule[];
  locale: LocaleMode;
  t: TranslateFn;
  registerRowRef: (rowKey: string, el: HTMLTableRowElement | null) => void;
  onFocusRow: (rowKey: string) => void;
  onSelectActive: (pid: number, forceJumpToPorts?: boolean) => void;
  onSelectExited: (proc: ProcessEntry) => void;
  onCopyCommand: (proc: ProcessEntry) => void;
  onRowKeyDown: (
    ev: React.KeyboardEvent<HTMLTableRowElement>,
    rowIndex: number,
    item: ProcRowItem
  ) => void;
}

export const ProcNetProcessRow = React.memo(function ProcNetProcessRow({
  item,
  rowIndex,
  isSelected,
  isFocused,
  isCopied,
  isAdded,
  ident,
  procTags,
  locale,
  t,
  registerRowRef,
  onFocusRow,
  onSelectActive,
  onSelectExited,
  onCopyCommand,
  onRowKeyDown,
}: ProcNetProcessRowProps) {
  const { proc, rowKey } = item;

  if (item.kind === 'exited') {
    const exitedCommand = proc.command?.trim() || '';
    return (
      <TableRow
        ref={(el) => registerRowRef(rowKey, el)}
        data-vrow-id={rowKey}
        tabIndex={isFocused ? 0 : -1}
        aria-selected={isSelected}
        onFocus={() => onFocusRow(rowKey)}
        onClick={() => onSelectExited(proc)}
        onKeyDown={(ev) => onRowKeyDown(ev, rowIndex, item)}
        data-testid={`procnet-proc-diff-exited-${proc.pid}`}
        className={cn(
          'cursor-pointer bg-status-danger-subtle/40 text-muted-foreground transition-colors hover:bg-status-danger-subtle/70 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring',
          isSelected && 'bg-primary/12 text-foreground'
        )}
      >
        <TableCell
          role="gridcell"
          className="whitespace-nowrap font-mono text-xs line-through tabular-nums"
        >
          {proc.pid}
        </TableCell>
        <TableCell role="gridcell" className="max-w-[340px]">
          <div className="flex flex-wrap items-center gap-1">
            <span className="truncate text-xs line-through">{proc.name || '-'}</span>
            <Badge
              variant="outline"
              className="h-5 shrink-0 border-status-danger-border bg-status-danger-subtle px-2 py-0 font-mono text-2xs leading-none font-medium text-status-danger-fg"
            >
              {t('procnet.diff_badge_exited')}
            </Badge>
          </div>
          {exitedCommand && exitedCommand !== proc.name && (
            <div className="mt-1 inline-flex max-w-full items-center gap-1">
              <div
                className="min-w-0 truncate font-mono text-2xs line-through"
                title={exitedCommand}
              >
                {exitedCommand}
              </div>
              <TooltipLabel content={t('procnet.copy_command')}>
                <button
                  type="button"
                  aria-label={t('procnet.copy_command')}
                  className={cn(
                    'shrink-0 rounded-sm p-1 text-muted-foreground/70 transition-colors hover:bg-muted hover:text-foreground',
                    isCopied && 'text-status-ok-fg hover:text-status-ok-fg'
                  )}
                  onClick={(ev) => {
                    ev.stopPropagation();
                    onCopyCommand(proc);
                  }}
                >
                  <HugeiconsIcon
                    icon={isCopied ? CheckmarkCircle02Icon : Copy01Icon}
                    strokeWidth={2}
                    className="size-3"
                  />
                </button>
              </TooltipLabel>
            </div>
          )}
        </TableCell>
        <TableCell
          role="gridcell"
          className="max-w-[112px] truncate whitespace-nowrap font-mono text-2xs"
          title={proc.user || undefined}
        >
          {proc.user || '-'}
        </TableCell>
        <TableCell role="gridcell" className="whitespace-nowrap text-right font-mono text-2xs">
          -
        </TableCell>
      </TableRow>
    );
  }

  const isPlatformHelper = isPlatformHelperProcess(proc);
  const heuristicSeverity = ident ? highestHeuristicSeverity(ident.heuristics) : null;
  const rowAccent = isSelected ? '' : processTagRowAccentClass(procTags, heuristicSeverity);
  const rowTaggedTone =
    procTags[0]?.tone ??
    (heuristicSeverity === 'high' ? 'danger' : heuristicSeverity === 'warn' ? 'warn' : undefined);
  const identifiedSoftware =
    ident?.signature && isImportantSignatureCategory(ident.signature.cat)
      ? {
          name: localizedSignatureName(ident.signature, locale),
          vendor: localizedSignatureVendor(ident.signature, locale),
          desc: localizedSignatureDesc(ident.signature, locale),
        }
      : null;
  const heuristicSummary =
    ident && ident.heuristics.length > 0
      ? ident.heuristics.map((flag) => formatProcessHeuristic(flag, t)).join(' · ')
      : '';
  const fullCommand = proc.command?.trim() || '';
  const hasSeparateCommand = Boolean(fullCommand && fullCommand !== proc.name);
  const copyCommandButton = fullCommand ? (
    <TooltipLabel content={t('procnet.copy_command')}>
      <button
        type="button"
        aria-label={t('procnet.copy_command')}
        data-testid={`procnet-copy-cmd-${proc.pid}`}
        className={cn(
          'shrink-0 rounded-sm p-1 text-muted-foreground/70 transition-colors hover:bg-muted hover:text-foreground',
          isCopied && 'text-status-ok-fg hover:text-status-ok-fg'
        )}
        onClick={(ev) => {
          ev.stopPropagation();
          onCopyCommand(proc);
        }}
      >
        <HugeiconsIcon
          icon={isCopied ? CheckmarkCircle02Icon : Copy01Icon}
          strokeWidth={2}
          className="size-3"
        />
      </button>
    </TooltipLabel>
  ) : null;

  return (
    <TableRow
      ref={(el) => registerRowRef(rowKey, el)}
      data-vrow-id={rowKey}
      tabIndex={isFocused ? 0 : -1}
      aria-selected={isSelected}
      onFocus={() => onFocusRow(rowKey)}
      onClick={() => onSelectActive(proc.pid)}
      onKeyDown={(ev) => onRowKeyDown(ev, rowIndex, item)}
      data-testid={`procnet-proc-row-${proc.pid}`}
      data-selected={isSelected ? 'true' : 'false'}
      data-tagged={rowTaggedTone}
      className={cn(
        'cursor-pointer transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring',
        rowAccent,
        isSelected && 'bg-primary/12 hover:bg-primary/15'
      )}
    >
      <TableCell
        role="gridcell"
        className="whitespace-nowrap font-mono text-xs font-semibold tabular-nums text-foreground"
      >
        {proc.pid}
      </TableCell>
      <TableCell role="gridcell" className="max-w-[340px]">
        <div className="flex flex-wrap items-center gap-1">
          <div className="min-w-0 truncate text-xs font-medium text-foreground">
            {proc.name || '-'}
          </div>
          {isAdded && (
            <Badge
              variant="outline"
              data-testid={`procnet-proc-diff-new-${proc.pid}`}
              className="h-5 shrink-0 border-status-ok-border bg-status-ok-subtle px-2 py-0 font-mono text-2xs leading-none font-medium text-status-ok-fg"
            >
              {t('procnet.diff_badge_new')}
            </Badge>
          )}
          {isPlatformHelper && (
            <TooltipLabel content={t('procnet.platform_helper_tooltip')}>
              <Badge
                variant="outline"
                data-testid={`procnet-proc-platform-helper-${proc.pid}`}
                className="h-5 shrink-0 border-status-info-border bg-status-info-subtle px-2 py-0 text-2xs leading-none font-medium text-status-info-fg"
              >
                {t('procnet.platform_helper_badge')}
              </Badge>
            </TooltipLabel>
          )}
          {heuristicSeverity && (
            <TooltipLabel content={heuristicSummary}>
              <Badge
                variant="outline"
                data-testid={`procnet-proc-heuristic-${proc.pid}`}
                className={cn(
                  'h-5 shrink-0 gap-1 px-2 py-0 text-2xs leading-none font-medium',
                  processTagBadgeClass(heuristicSeverity === 'high' ? 'danger' : 'warn')
                )}
              >
                <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="size-3 shrink-0" />
                <span>
                  {heuristicSeverity === 'high'
                    ? t('procnet.heuristic_badge_high')
                    : t('procnet.heuristic_badge_warn')}
                </span>
              </Badge>
            </TooltipLabel>
          )}
          {procTags.map((tag) => (
            <Badge
              key={tag.id}
              variant="outline"
              data-testid={`procnet-proc-tag-${proc.pid}-${tag.id}`}
              className={cn(
                'h-5 max-w-full shrink-0 gap-1 px-2 py-0 text-2xs leading-none font-medium',
                processTagBadgeClass(tag.tone)
              )}
            >
              <span className={cn('size-2 shrink-0 rounded-full', processTagDotClass(tag.tone))} />
              <span className="truncate">{formatProcessTagRuleLabel(tag, t)}</span>
            </Badge>
          ))}
          {!hasSeparateCommand && copyCommandButton}
        </div>
        {identifiedSoftware && (
          <div
            className={cn(
              'mt-1 truncate text-2xs',
              rowAccent ? 'text-foreground/75' : 'text-muted-foreground'
            )}
            title={`${identifiedSoftware.name} (${identifiedSoftware.vendor}) — ${identifiedSoftware.desc}`}
            data-testid={`procnet-proc-software-${proc.pid}`}
          >
            {identifiedSoftware.name}
            {identifiedSoftware.vendor && identifiedSoftware.vendor !== identifiedSoftware.name
              ? ` · ${identifiedSoftware.vendor}`
              : ''}
          </div>
        )}
        {hasSeparateCommand && (
          <div className="mt-1 inline-flex max-w-full items-center gap-1">
            <div
              className={cn(
                'min-w-0 truncate font-mono text-2xs',
                rowAccent ? 'text-foreground/75' : 'text-muted-foreground'
              )}
              title={fullCommand}
            >
              {fullCommand}
            </div>
            {copyCommandButton}
          </div>
        )}
      </TableCell>
      <TableCell
        role="gridcell"
        className={cn(
          'max-w-[112px] truncate whitespace-nowrap font-mono text-2xs',
          rowAccent ? 'text-foreground/75' : 'text-muted-foreground'
        )}
        title={proc.user || undefined}
      >
        {proc.user || '-'}
      </TableCell>
      <TableCell role="gridcell" className="whitespace-nowrap text-right">
        {proc.port_count > 0 ? (
          <button
            type="button"
            title={t('procnet.jump_to_ports', { count: proc.port_count })}
            data-testid={`procnet-proc-link-${proc.pid}`}
            onClick={(ev) => {
              ev.stopPropagation();
              onSelectActive(proc.pid, true);
            }}
            className={cn(
              'inline-flex items-center gap-1 rounded-md border px-2 py-1 font-mono text-2xs leading-none transition-colors',
              isSelected
                ? 'border-primary bg-primary text-primary-foreground'
                : 'border-status-info-border bg-status-info-subtle text-status-info-fg hover:bg-primary/20'
            )}
          >
            <HugeiconsIcon icon={Link01Icon} strokeWidth={2} className="size-3" />
            <span>{proc.port_count}</span>
          </button>
        ) : (
          <span className="font-mono text-2xs text-muted-foreground/50">-</span>
        )}
      </TableCell>
    </TableRow>
  );
});
