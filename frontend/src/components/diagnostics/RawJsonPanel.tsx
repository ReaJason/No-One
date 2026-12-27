import React, { memo, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Cancel01Icon, Copy01Icon, Search01Icon } from '@hugeicons/core-free-icons';

import { Button } from '@/components/ui/button';
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from '@/components/ui/input-group';
import { ScrollArea } from '@/components/ui/scroll-area';
import { useI18n } from '@/lib/i18n';

interface RawJsonPanelProps {
  schemaVersion: string;
  prettyJson: string;
  onCopyJson: () => void;
  searchInputRef?: React.RefObject<HTMLInputElement | null>;
}

const SECTION_ORDER = [
  'meta',
  'identity',
  'runtime',
  'host',
  'process',
  'container',
  'memory',
  'capabilities',
  'filesystem',
  'network',
  'extensions',
  'env',
  'properties',
  'security_context',
];

export const RawJsonPanel = memo(function RawJsonPanel({
  schemaVersion,
  prettyJson,
  onCopyJson,
  searchInputRef,
}: RawJsonPanelProps) {
  const { t } = useI18n();
  const [query, setQuery] = useState('');
  const preRef = useRef<HTMLDivElement | null>(null);

  const lines = useMemo(() => prettyJson.split('\n'), [prettyJson]);

  const sections = useMemo(() => {
    const found: Array<{ name: string; lineIndex: number }> = [];
    const seen = new Set<string>();
    for (let i = 0; i < lines.length; i += 1) {
      const m = /^ {2}"([a-zA-Z0-9_]+)":/.exec(lines[i]);
      if (m && !seen.has(m[1])) {
        seen.add(m[1]);
        found.push({ name: m[1], lineIndex: i });
      }
    }
    return found.sort((a, b) => {
      const ia = SECTION_ORDER.indexOf(a.name);
      const ib = SECTION_ORDER.indexOf(b.name);
      if (ia !== -1 && ib !== -1) return ia - ib;
      if (ia !== -1) return -1;
      if (ib !== -1) return 1;
      return a.name.localeCompare(b.name);
    });
  }, [lines]);

  const trimmedQuery = query.trim().toLowerCase();
  const visibleLines = useMemo(() => {
    if (!trimmedQuery) {
      return lines.map((text, index) => ({ text, lineNumber: index + 1 }));
    }
    const matched: Array<{ text: string; lineNumber: number }> = [];
    for (let i = 0; i < lines.length; i += 1) {
      if (lines[i].toLowerCase().includes(trimmedQuery)) {
        matched.push({ text: lines[i], lineNumber: i + 1 });
      }
    }
    return matched;
  }, [lines, trimmedQuery]);

  function jumpToSection(lineIndex: number) {
    if (trimmedQuery) {
      setQuery('');
    }
    requestAnimationFrame(() => {
      const el = preRef.current?.querySelector<HTMLElement>(`[data-json-line="${lineIndex + 1}"]`);
      el?.scrollIntoView({ block: 'start', behavior: 'smooth' });
    });
  }

  return (
    <div className="flex flex-col gap-3 pt-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-mono text-xs text-muted-foreground">
            {t('diag.schema_label', { version: schemaVersion })}
          </span>
          {trimmedQuery && (
            <span
              className="font-mono text-xs tabular-nums text-muted-foreground"
              aria-live="polite"
            >
              · {t('diag.raw_matches_count', { count: visibleLines.length })}
            </span>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <InputGroup size="sm" className="w-56 sm:w-64">
            <InputGroupAddon align="inline-start">
              <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
            </InputGroupAddon>
            <InputGroupInput
              ref={searchInputRef}
              aria-label={t('diag.raw_filter_placeholder')}
              placeholder={t('diag.raw_filter_placeholder')}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
            {query && (
              <InputGroupAddon align="inline-end">
                <InputGroupButton
                  size="icon-xs"
                  aria-label={t('common.clear')}
                  onClick={() => setQuery('')}
                >
                  <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-3" />
                </InputGroupButton>
              </InputGroupAddon>
            )}
          </InputGroup>

          <Button size="sm" variant="ghost" onClick={onCopyJson}>
            <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('diag.copy_json')}
          </Button>
        </div>
      </div>

      {sections.length > 0 && (
        <div className="flex flex-wrap items-center gap-2" aria-label={t('diag.raw_jump_label')}>
          <span className="text-xs text-muted-foreground">{t('diag.raw_jump_label')}:</span>
          {sections.map((sec) => (
            <button
              key={sec.name}
              type="button"
              onClick={() => jumpToSection(sec.lineIndex)}
              className="rounded-sm border border-border/70 bg-background px-2 py-1 font-mono text-2xs text-muted-foreground transition-colors hover:border-border hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/50 outline-none"
            >
              {sec.name}
            </button>
          ))}
        </div>
      )}

      <ScrollArea
        orientation="both"
        className="max-h-[34rem] rounded-lg border border-border/70 bg-muted/35"
        viewportClassName="p-3 pr-4 pb-4 font-mono text-xs leading-relaxed text-foreground"
        padContent={false}
      >
        <div ref={preRef} className="select-text">
          {visibleLines.map((line) => (
            <div
              key={line.lineNumber}
              data-json-line={line.lineNumber}
              className="flex gap-3 whitespace-pre"
            >
              <span className="w-10 shrink-0 text-right tabular-nums text-muted-foreground select-none">
                {line.lineNumber}
              </span>
              <span>{line.text}</span>
            </div>
          ))}
        </div>
      </ScrollArea>
    </div>
  );
});
