import React, { useEffect, useMemo, useRef, useState } from 'react';
import { cn } from 'cn';

import {
  ScrollArea,
  collectDomSearchMatches,
  scrollElementIntoViewport,
  type ScrollSearchMatch,
} from '@/components/ui/scroll-area';
import { formatXmlOrHtml, tokenizeMarkup, type MarkupTokenKind } from '@/lib/httpRepeaterParsers';

interface MarkupCodeViewProps {
  source: string;
  mode: 'json' | 'xml' | 'html' | 'text';
  pretty?: boolean;
  searchQuery?: string;
  activeMatchIndex?: number;
  onActiveMatchChange?: (index: number) => void;
  onMatchCountChange?: (count: number) => void;
  className?: string;
}

const MARKUP_KIND_CLASS: Record<MarkupTokenKind, string> = {
  comment: 'text-muted-foreground italic',
  doctype: 'text-muted-foreground',
  tag: 'text-primary font-medium',
  attrName: 'text-status-warn',
  attrValue: 'text-status-ok',
  text: 'text-foreground',
};

interface JsonToken {
  kind: 'key' | 'string' | 'number' | 'bool' | 'null' | 'punct';
  value: string;
}

function tokenizeJson(source: string): JsonToken[] {
  const tokens: JsonToken[] = [];
  const re =
    /("(?:\\u[a-fA-F0-9]{4}|\\[^u]|[^\\"])*"(\s*:)?|\b(?:true|false|null)\b|-?\d+(?:\.\d*)?(?:[eE][+-]?\d+)?)/g;
  let last = 0;
  let match: RegExpExecArray | null;
  while ((match = re.exec(source)) !== null) {
    if (match.index > last) {
      tokens.push({ kind: 'punct', value: source.slice(last, match.index) });
    }
    const raw = match[0];
    if (raw.startsWith('"')) {
      if (match[2]) {
        const keyPart = raw.slice(0, raw.length - match[2].length);
        tokens.push({ kind: 'key', value: keyPart });
        tokens.push({ kind: 'punct', value: match[2] });
      } else {
        tokens.push({ kind: 'string', value: raw });
      }
    } else if (raw === 'true' || raw === 'false') {
      tokens.push({ kind: 'bool', value: raw });
    } else if (raw === 'null') {
      tokens.push({ kind: 'null', value: raw });
    } else {
      tokens.push({ kind: 'number', value: raw });
    }
    last = re.lastIndex;
  }
  if (last < source.length) {
    tokens.push({ kind: 'punct', value: source.slice(last) });
  }
  return tokens;
}

const JSON_KIND_CLASS: Record<JsonToken['kind'], string> = {
  key: 'text-primary font-medium',
  string: 'text-status-ok',
  number: 'text-primary/80',
  bool: 'text-status-warn',
  null: 'text-muted-foreground italic',
  punct: 'text-muted-foreground',
};

const MAX_HIGHLIGHT_MARKS = 800;

function renderHighlightedText(
  text: string,
  query: string,
  counter: { current: number },
  activeIndex: number
): React.ReactNode {
  if (!query) return text;
  const lower = text.toLowerCase();
  const q = query.toLowerCase();
  if (!lower.includes(q)) return text;
  const parts: React.ReactNode[] = [];
  let cursor = 0;
  let idx = lower.indexOf(q, cursor);
  let keyIdx = 0;
  while (idx >= 0) {
    const matchIdx = counter.current++;
    if (matchIdx < MAX_HIGHLIGHT_MARKS || matchIdx === activeIndex) {
      if (idx > cursor) parts.push(text.slice(cursor, idx));
      const isCurrent = matchIdx === activeIndex;
      parts.push(
        <mark
          key={keyIdx++}
          data-scroll-match="true"
          data-scroll-match-index={matchIdx}
          data-current={isCurrent ? 'true' : undefined}
          className={cn(
            'rounded-sm px-0 text-foreground',
            isCurrent ? 'bg-primary/25 ring-1 ring-primary/60' : 'bg-status-warn/30'
          )}
        >
          {text.slice(idx, idx + query.length)}
        </mark>
      );
      cursor = idx + query.length;
    }
    idx = lower.indexOf(q, idx + query.length);
  }
  if (parts.length === 0) return text;
  if (cursor < text.length) parts.push(text.slice(cursor));
  return parts;
}

const TOKEN_TAG_LABEL: Record<string, string> = {
  key: 'JSON key',
  string: 'JSON value',
  number: 'JSON number',
  bool: 'JSON boolean',
  tag: 'Tag',
  attrName: 'Attribute',
  attrValue: 'Attribute value',
  comment: 'Comment',
};

export const MarkupCodeView: React.FC<MarkupCodeViewProps> = ({
  source,
  mode,
  pretty = true,
  searchQuery = '',
  activeMatchIndex = 0,
  onActiveMatchChange,
  onMatchCountChange,
  className,
}) => {
  const preRef = useRef<HTMLPreElement | null>(null);
  const [scrollMatches, setScrollMatches] = useState<ScrollSearchMatch[]>([]);

  const formatted = useMemo(() => {
    if (!pretty) return source;
    if (mode === 'json') {
      try {
        return JSON.stringify(JSON.parse(source), null, 2);
      } catch {
        return source;
      }
    }
    if (mode === 'xml' || mode === 'html') {
      return formatXmlOrHtml(source);
    }
    return source;
  }, [mode, pretty, source]);

  const trimmedQuery = searchQuery.trim();
  const jsonTokens = useMemo(
    () => (mode === 'json' && formatted.length <= 200_000 ? tokenizeJson(formatted) : null),
    [formatted, mode]
  );
  const markupTokens = useMemo(
    () =>
      (mode === 'xml' || mode === 'html') && formatted.length <= 200_000
        ? tokenizeMarkup(formatted)
        : null,
    [formatted, mode]
  );

  const matchCounter = { current: 0 };

  const renderedBody = jsonTokens
    ? jsonTokens.map((tok, i) => (
        <span
          key={i}
          data-scroll-match-tag={TOKEN_TAG_LABEL[tok.kind] ?? ''}
          className={JSON_KIND_CLASS[tok.kind]}
        >
          {renderHighlightedText(tok.value, trimmedQuery, matchCounter, activeMatchIndex)}
        </span>
      ))
    : markupTokens
      ? markupTokens.map((tok, i) => (
          <span
            key={i}
            data-scroll-match-tag={TOKEN_TAG_LABEL[tok.kind] ?? ''}
            className={MARKUP_KIND_CLASS[tok.kind]}
          >
            {renderHighlightedText(tok.value, trimmedQuery, matchCounter, activeMatchIndex)}
          </span>
        ))
      : renderHighlightedText(formatted, trimmedQuery, matchCounter, activeMatchIndex);

  const totalMatches = matchCounter.current;

  useEffect(() => {
    onMatchCountChange?.(totalMatches);
  }, [totalMatches, onMatchCountChange]);

  useEffect(() => {
    const preEl = preRef.current;
    if (!preEl || !trimmedQuery || totalMatches === 0) {
      setScrollMatches([]);
      return;
    }

    const collect = () => {
      const next = collectDomSearchMatches(
        preEl,
        'mark[data-scroll-match="true"]',
        activeMatchIndex,
        (idx) => onActiveMatchChange?.(idx),
        (el) =>
          el.closest('[data-scroll-match-tag]')?.getAttribute('data-scroll-match-tag') || undefined
      );
      setScrollMatches(next);
    };

    const rafId = requestAnimationFrame(collect);
    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(collect);
      ro.observe(preEl);
    }
    return () => {
      cancelAnimationFrame(rafId);
      ro?.disconnect();
    };
  }, [trimmedQuery, totalMatches, activeMatchIndex, formatted, onActiveMatchChange]);

  useEffect(() => {
    const preEl = preRef.current;
    if (!preEl || !trimmedQuery || totalMatches === 0) return;
    const clampedIdx = Math.max(0, Math.min(activeMatchIndex, totalMatches - 1));
    const activeEl = preEl.querySelector<HTMLElement>(
      `mark[data-scroll-match-index="${clampedIdx}"]`
    );
    if (activeEl) {
      scrollElementIntoViewport(preEl, activeEl, { targetFraction: 0.35, durationMs: 420 });
    }
  }, [activeMatchIndex, trimmedQuery, totalMatches]);

  return (
    <ScrollArea
      as="pre"
      orientation="both"
      className={cn('min-h-0 flex-1 rounded-md border border-border/70 bg-muted/20', className)}
      viewportRef={preRef}
      viewportClassName="p-3 pr-4 pb-4 font-mono text-xs leading-relaxed whitespace-pre-wrap break-all"
      padContent={false}
      searchMatches={scrollMatches}
    >
      {renderedBody}
    </ScrollArea>
  );
};
