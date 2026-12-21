import React, { useEffect, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { CheckmarkCircle02Icon, Copy01Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Button } from '@/components/ui/button';
import { ScrollArea } from '@/components/ui/scroll-area';
import { pushToast } from '@/components/ui/toast';
import { TooltipLabel } from '@/components/ui/tooltip';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';

const FIELD_LINE_RE = /^([A-Za-z][A-Za-z0-9 ]{0,24}):\s+(.+)$/;
const STEP_LINE_RE = /^(\d+)\.\s+(.*)$/;
const NON_COPYABLE_FIELDS = new Set(['target', 'packer', 'deploy']);

type GuideLine =
  | { kind: 'code'; text: string }
  | { kind: 'heading'; text: string }
  | { kind: 'step'; number: string; text: string }
  | {
      kind: 'field';
      label: string;
      value: string;
      slug: string;
      prose: boolean;
      copyable: boolean;
    }
  | { kind: 'text'; text: string };

function toFieldSlug(label: string): string {
  return label
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-|-$/g, '');
}

function parseGuideLines(text: string): GuideLine[] {
  const rawLines = text
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean);
  const parsed: GuideLine[] = [];
  let inCodeFence = false;

  for (const line of rawLines) {
    if (line.startsWith('```')) {
      inCodeFence = !inCodeFence;
      parsed.push({ kind: 'code', text: line });
      continue;
    }
    if (inCodeFence) {
      parsed.push({ kind: 'code', text: line });
      continue;
    }
    if (line.startsWith('### ')) {
      parsed.push({ kind: 'heading', text: line.slice(4) });
      continue;
    }
    const stepMatch = line.match(STEP_LINE_RE);
    if (stepMatch) {
      parsed.push({ kind: 'step', number: stepMatch[1], text: stepMatch[2] });
      continue;
    }
    const fieldMatch = line.match(FIELD_LINE_RE);
    if (fieldMatch) {
      const [, label, value] = fieldMatch;
      const lower = label.trim().toLowerCase();
      parsed.push({
        kind: 'field',
        label,
        value,
        slug: toFieldSlug(label),
        prose: lower === 'deploy',
        copyable: !NON_COPYABLE_FIELDS.has(lower),
      });
      continue;
    }
    parsed.push({ kind: 'text', text: line });
  }
  return parsed;
}

function renderInlineCode(
  text: string,
  copiedMsg: string,
  copyFailedMsg: string,
  clickToCopyTitle: string
): React.ReactNode {
  const parts = text.split(/(`[^`]+`)/g);
  return parts.map((part, idx) => {
    if (part.startsWith('`') && part.endsWith('`') && part.length >= 2) {
      const code = part.slice(1, -1);
      const onCopySnippet = async () => {
        if (await copyText(code)) {
          pushToast(copiedMsg, 'success');
        } else {
          pushToast(copyFailedMsg, 'error');
        }
      };
      return (
        <TooltipLabel key={idx} content={clickToCopyTitle}>
          <code
            role="button"
            tabIndex={0}
            className="cursor-pointer rounded-sm bg-muted px-2 py-1 font-mono text-[11px] text-foreground transition-colors hover:bg-primary/15 hover:text-primary focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
            onClick={() => void onCopySnippet()}
            onKeyDown={(e) => {
              if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault();
                void onCopySnippet();
              }
            }}
          >
            {code}
          </code>
        </TooltipLabel>
      );
    }
    return <React.Fragment key={idx}>{part}</React.Fragment>;
  });
}

export const GuideStepsBox: React.FC<{
  text: string;
  testId: string;
  maxHeightClass?: string;
  className?: string;
}> = ({ text, testId, maxHeightClass = 'max-h-[60vh]', className }) => {
  const { t } = useI18n();
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const copiedTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    return () => {
      if (copiedTimerRef.current) {
        clearTimeout(copiedTimerRef.current);
      }
    };
  }, []);

  async function handleCopyField(value: string, label: string) {
    const ok = await copyText(value);
    if (!ok) {
      pushToast(t('common.copy_failed'), 'error');
      return;
    }
    setCopiedKey(label);
    if (copiedTimerRef.current) {
      clearTimeout(copiedTimerRef.current);
    }
    copiedTimerRef.current = setTimeout(() => setCopiedKey(null), 1500);
    pushToast(t('common.copied_item', { label }), 'success');
  }

  const lines = parseGuideLines(text);
  const copiedSnippetMsg = t('common.copied_snippet');
  const copyFailedMsg = t('common.copy_failed');
  const clickToCopyTitle = t('common.click_to_copy');

  return (
    <ScrollArea
      orientation="both"
      className={cn('rounded-xl border border-border/60 bg-muted/30', maxHeightClass, className)}
      viewportClassName="flex flex-col gap-2 p-4 text-xs leading-relaxed text-foreground select-text"
      viewportProps={{ 'data-testid': testId }}
      padContent={false}
    >
      {lines.map((item, idx) => {
        if (item.kind === 'code') {
          return (
            <p key={idx} className="font-mono text-xs leading-relaxed text-muted-foreground">
              {item.text}
            </p>
          );
        }
        if (item.kind === 'heading') {
          return (
            <h4 key={idx} className="font-heading text-xs font-semibold text-foreground">
              {item.text}
            </h4>
          );
        }
        if (item.kind === 'step') {
          return (
            <div key={idx} className="flex items-start gap-3">
              <span className="flex size-4 shrink-0 items-center justify-center rounded-full bg-primary/15 font-mono text-[10px] font-semibold text-primary">
                {item.number}
              </span>
              <p className="min-w-0 flex-1 text-xs leading-relaxed text-muted-foreground">
                {renderInlineCode(item.text, copiedSnippetMsg, copyFailedMsg, clickToCopyTitle)}
              </p>
            </div>
          );
        }
        if (item.kind === 'field') {
          const isCopied = copiedKey === item.label;
          return (
            <div key={idx} className="flex items-start justify-between gap-2">
              <p className="min-w-0 flex-1 text-xs leading-relaxed text-muted-foreground">
                <span className="font-medium text-foreground">{item.label}: </span>
                <span className={item.prose ? undefined : 'font-mono wrap-anywhere'}>
                  {renderInlineCode(item.value, copiedSnippetMsg, copyFailedMsg, clickToCopyTitle)}
                </span>
              </p>
              {item.copyable && (
                <TooltipLabel content={clickToCopyTitle}>
                  <Button
                    type="button"
                    size="icon-xs"
                    variant="ghost"
                    className="shrink-0 text-muted-foreground hover:text-foreground"
                    aria-label={t('common.copy')}
                    data-testid={`${testId}-copy-${item.slug}`}
                    onClick={() => void handleCopyField(item.value, item.label)}
                  >
                    <HugeiconsIcon
                      icon={isCopied ? CheckmarkCircle02Icon : Copy01Icon}
                      strokeWidth={2}
                      className={isCopied ? 'text-status-ok' : undefined}
                    />
                  </Button>
                </TooltipLabel>
              )}
            </div>
          );
        }
        return (
          <p key={idx} className="text-xs leading-relaxed text-muted-foreground">
            {renderInlineCode(item.text, copiedSnippetMsg, copyFailedMsg, clickToCopyTitle)}
          </p>
        );
      })}
    </ScrollArea>
  );
};
