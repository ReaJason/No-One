import React, { useEffect, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { CheckmarkCircle02Icon, Copy01Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Button } from '@/components/ui/button';
import { ScrollArea } from '@/components/ui/scroll-area';
import { pushToast } from '@/components/ui/toast';
import { TooltipLabel } from '@/components/ui/tooltip';
import {
  localizeGuideFieldLabel,
  localizeGuideHeading,
  localizeGuideText,
} from '@/components/site-config/guideLocalization';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';

const FIELD_LINE_RE = /^([A-Za-z][A-Za-z0-9 ]{0,24}):\s+(.+)$/;
const STEP_LINE_RE = /^(\d+)\.\s+(.*)$/;
const HEADING_LINE_RE = /^(#{2,6})\s+(.+)$/;
const NON_COPYABLE_FIELDS = new Set(['target', 'packer', 'deploy']);

type GuideLine =
  | { kind: 'codeblock'; lang: string; code: string }
  | { kind: 'heading'; level: number; text: string }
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
  const rawLines = text.replace(/\r\n/g, '\n').split('\n');
  const parsed: GuideLine[] = [];
  let inCodeFence = false;
  let fenceLang = '';
  let fenceLines: string[] = [];

  for (const rawLine of rawLines) {
    const trimmed = rawLine.trim();
    if (inCodeFence) {
      if (trimmed.startsWith('```')) {
        parsed.push({ kind: 'codeblock', lang: fenceLang, code: fenceLines.join('\n') });
        inCodeFence = false;
        fenceLang = '';
        fenceLines = [];
      } else {
        fenceLines.push(rawLine);
      }
      continue;
    }

    if (!trimmed) continue;

    if (trimmed.startsWith('```')) {
      inCodeFence = true;
      fenceLang = trimmed.slice(3).trim();
      fenceLines = [];
      continue;
    }
    const headingMatch = trimmed.match(HEADING_LINE_RE);
    if (headingMatch) {
      parsed.push({
        kind: 'heading',
        level: headingMatch[1].length,
        text: headingMatch[2].trim(),
      });
      continue;
    }
    const stepMatch = trimmed.match(STEP_LINE_RE);
    if (stepMatch) {
      parsed.push({ kind: 'step', number: stepMatch[1], text: stepMatch[2] });
      continue;
    }
    const fieldMatch = trimmed.match(FIELD_LINE_RE);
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
    parsed.push({ kind: 'text', text: trimmed });
  }

  if (inCodeFence && fenceLines.length > 0) {
    parsed.push({ kind: 'codeblock', lang: fenceLang, code: fenceLines.join('\n') });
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
            className="cursor-pointer rounded-sm bg-muted px-2 py-1 font-mono text-2xs text-foreground transition-colors hover:bg-primary/15 hover:text-primary focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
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
  const { t, locale } = useI18n();
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const copiedTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    return () => {
      if (copiedTimerRef.current) {
        clearTimeout(copiedTimerRef.current);
      }
    };
  }, []);

  async function handleCopyField(value: string, label: string, key = label) {
    const ok = await copyText(value);
    if (!ok) {
      pushToast(t('common.copy_failed'), 'error');
      return;
    }
    setCopiedKey(key);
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
        if (item.kind === 'codeblock') {
          const codeKey = `code-${idx}`;
          const isCopied = copiedKey === codeKey;
          return (
            <div
              key={idx}
              data-testid={`${testId}-codeblock-${idx}`}
              className="overflow-hidden rounded-lg border border-border/70 bg-background/80"
            >
              <div className="flex items-center justify-between gap-2 border-b border-border/50 bg-muted/30 px-3 py-1">
                <span className="font-mono text-3xs uppercase text-muted-foreground">
                  {item.lang || t('common.code')}
                </span>
                <TooltipLabel content={clickToCopyTitle}>
                  <Button
                    type="button"
                    size="xs"
                    variant="ghost"
                    className="h-6 gap-1 px-2 text-2xs text-muted-foreground hover:text-foreground"
                    aria-label={t('common.copy')}
                    data-testid={`${testId}-copy-code-${idx}`}
                    onClick={() =>
                      void handleCopyField(item.code, item.lang || t('common.code'), codeKey)
                    }
                  >
                    <HugeiconsIcon
                      icon={isCopied ? CheckmarkCircle02Icon : Copy01Icon}
                      strokeWidth={2}
                      className={cn('size-3', isCopied && 'text-status-ok')}
                    />
                    <span>{t('common.copy')}</span>
                  </Button>
                </TooltipLabel>
              </div>
              <ScrollArea orientation="horizontal" variant="compact" padContent={false}>
                <pre className="p-3 font-mono text-2xs leading-relaxed text-foreground">
                  <code>{item.code}</code>
                </pre>
              </ScrollArea>
            </div>
          );
        }
        if (item.kind === 'heading') {
          const localizedHeading = localizeGuideHeading(item.text, locale);
          return (
            <h4
              key={idx}
              className={cn(
                'font-heading font-semibold text-foreground',
                item.level >= 4 ? 'mt-1 text-2xs' : 'text-xs'
              )}
            >
              {renderInlineCode(
                localizedHeading,
                copiedSnippetMsg,
                copyFailedMsg,
                clickToCopyTitle
              )}
            </h4>
          );
        }
        if (item.kind === 'step') {
          const localizedStep = localizeGuideText(item.text, locale);
          return (
            <div key={idx} className="flex items-start gap-3">
              <span className="flex size-4 shrink-0 items-center justify-center rounded-full bg-primary/15 font-mono text-3xs font-semibold text-primary">
                {item.number}
              </span>
              <p className="min-w-0 flex-1 text-xs leading-relaxed text-muted-foreground">
                {renderInlineCode(localizedStep, copiedSnippetMsg, copyFailedMsg, clickToCopyTitle)}
              </p>
            </div>
          );
        }
        if (item.kind === 'field') {
          const displayLabel = localizeGuideFieldLabel(item.label, locale);
          const displayValue = item.prose ? localizeGuideText(item.value, locale) : item.value;
          const isCopied = copiedKey === item.label;
          return (
            <div key={idx} className="flex items-start justify-between gap-2">
              <p className="min-w-0 flex-1 text-xs leading-relaxed text-muted-foreground">
                <span className="font-medium text-foreground">{displayLabel}: </span>
                <span className={item.prose ? undefined : 'font-mono wrap-anywhere'}>
                  {renderInlineCode(
                    displayValue,
                    copiedSnippetMsg,
                    copyFailedMsg,
                    clickToCopyTitle
                  )}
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
                    onClick={() => void handleCopyField(item.value, displayLabel, item.label)}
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
            {renderInlineCode(
              localizeGuideText(item.text, locale),
              copiedSnippetMsg,
              copyFailedMsg,
              clickToCopyTitle
            )}
          </p>
        );
      })}
    </ScrollArea>
  );
};
