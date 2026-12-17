import React, { useMemo } from 'react';
import { cn } from 'cn';

import { formatXmlOrHtml, tokenizeMarkup, type MarkupTokenKind } from '@/lib/httpRepeaterParsers';

interface MarkupCodeViewProps {
  source: string;
  mode: 'json' | 'xml' | 'html' | 'text';
  pretty?: boolean;
  searchQuery?: string;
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

function renderHighlightedText(text: string, query: string): React.ReactNode {
  if (!query) return text;
  const lower = text.toLowerCase();
  const q = query.toLowerCase();
  if (!lower.includes(q)) return text;
  const parts: React.ReactNode[] = [];
  let cursor = 0;
  let idx = lower.indexOf(q, cursor);
  let keyIdx = 0;
  while (idx >= 0) {
    if (idx > cursor) parts.push(text.slice(cursor, idx));
    parts.push(
      <mark key={keyIdx++} className="rounded bg-status-warn/30 px-0 text-foreground">
        {text.slice(idx, idx + query.length)}
      </mark>
    );
    cursor = idx + query.length;
    idx = lower.indexOf(q, cursor);
  }
  if (cursor < text.length) parts.push(text.slice(cursor));
  return parts;
}

export const MarkupCodeView: React.FC<MarkupCodeViewProps> = ({
  source,
  mode,
  pretty = true,
  searchQuery = '',
  className,
}) => {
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

  return (
    <pre
      className={cn(
        'min-h-0 flex-1 overflow-auto rounded-md border border-border/70 bg-muted/20 p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap break-all',
        className
      )}
    >
      {jsonTokens
        ? jsonTokens.map((tok, i) => (
            <span key={i} className={JSON_KIND_CLASS[tok.kind]}>
              {renderHighlightedText(tok.value, trimmedQuery)}
            </span>
          ))
        : markupTokens
          ? markupTokens.map((tok, i) => (
              <span key={i} className={MARKUP_KIND_CLASS[tok.kind]}>
                {renderHighlightedText(tok.value, trimmedQuery)}
              </span>
            ))
          : renderHighlightedText(formatted, trimmedQuery)}
    </pre>
  );
};
