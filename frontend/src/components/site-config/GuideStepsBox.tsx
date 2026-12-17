import React from 'react';

import { ScrollArea } from '@/components/ui/scroll-area';
import { pushToast } from '@/components/ui/toast';
import { TooltipLabel } from '@/components/ui/tooltip';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';

function renderInlineCode(
  text: string,
  copiedMsg: string,
  clickToCopyTitle: string
): React.ReactNode {
  const parts = text.split(/(`[^`]+`)/g);
  return parts.map((part, idx) => {
    if (part.startsWith('`') && part.endsWith('`') && part.length >= 2) {
      const code = part.slice(1, -1);
      return (
        <TooltipLabel key={idx} content={clickToCopyTitle}>
          <code
            role="button"
            tabIndex={0}
            className="cursor-pointer rounded-sm bg-muted px-2 py-1 font-mono text-[11px] text-foreground transition-colors hover:bg-primary/15 hover:text-primary focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
            onClick={async () => {
              if (await copyText(code)) {
                pushToast(copiedMsg, 'success');
              }
            }}
            onKeyDown={async (e) => {
              if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault();
                if (await copyText(code)) {
                  pushToast(copiedMsg, 'success');
                }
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
}> = ({ text, testId, maxHeightClass = 'max-h-[60vh]' }) => {
  const { t } = useI18n();
  const lines = text
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean);

  return (
    <ScrollArea
      orientation="both"
      className={`rounded-xl border border-border/60 bg-muted/30 ${maxHeightClass}`}
      viewportClassName="flex flex-col gap-3 p-4 text-xs leading-relaxed text-foreground"
      viewportProps={{ 'data-testid': testId }}
      padContent={false}
    >
      {lines.map((line, idx) => {
        if (line.startsWith('### ')) {
          return (
            <h4 key={idx} className="font-heading text-xs font-semibold text-foreground">
              {line.slice(4)}
            </h4>
          );
        }
        const stepMatch = line.match(/^(\d+)\.\s+(.*)$/);
        if (stepMatch) {
          return (
            <div key={idx} className="flex items-start gap-3">
              <span className="flex size-4 shrink-0 items-center justify-center rounded-full bg-primary/15 font-mono text-[10px] font-semibold text-primary">
                {stepMatch[1]}
              </span>
              <p className="min-w-0 flex-1 text-xs leading-relaxed text-muted-foreground">
                {renderInlineCode(
                  stepMatch[2],
                  t('common.copied_snippet'),
                  t('common.click_to_copy')
                )}
              </p>
            </div>
          );
        }
        return (
          <p key={idx} className="text-xs leading-relaxed text-muted-foreground">
            {renderInlineCode(line, t('common.copied_snippet'), t('common.click_to_copy'))}
          </p>
        );
      })}
    </ScrollArea>
  );
};
