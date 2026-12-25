import React, { useCallback, useMemo, useRef, useState } from 'react';
import { cn } from 'cn';

import {
  findStatementAtCursor,
  tokenizeSql,
  type SqlTokenKind,
} from '@/components/database/dbUtils';
import { ScrollBarOverlay } from '@/components/ui/scroll-area';
import { useI18n } from '@/lib/i18n';

interface Props {
  value: string;
  cursorOffset: number;
  fontSize?: number;
  errorLine?: number | null;
  readOnly?: boolean;
  onChange: (value: string) => void;
  onCursorChange: (offset: number, selectionStart: number, selectionEnd: number) => void;
  onRunCurrent: () => void;
  onRunAll: () => void;
}

const TOKEN_CLASS: Record<SqlTokenKind, string> = {
  keyword: 'font-semibold text-primary',
  string: 'text-status-ok',
  number: 'text-status-warn',
  comment: 'italic text-muted-foreground/80',
  ident: 'text-foreground/90',
  plain: 'text-foreground',
};

export const DatabaseSqlEditor: React.FC<Props> = ({
  value,
  cursorOffset,
  fontSize = 13,
  errorLine = null,
  readOnly = false,
  onChange,
  onCursorChange,
  onRunCurrent,
  onRunAll,
}) => {
  const { t } = useI18n();
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const [textareaEl, setTextareaEl] = useState<HTMLTextAreaElement | null>(null);
  const preRef = useRef<HTMLPreElement | null>(null);
  const gutterRef = useRef<HTMLDivElement | null>(null);

  const bindTextareaRef = useCallback((node: HTMLTextAreaElement | null) => {
    textareaRef.current = node;
    setTextareaEl(node);
  }, []);

  const tokens = useMemo(() => tokenizeSql(value), [value]);
  const lineCount = useMemo(() => Math.max(1, value.split('\n').length), [value]);
  const activeSpan = useMemo(
    () => findStatementAtCursor(value, cursorOffset),
    [cursorOffset, value]
  );

  const syncScroll = useCallback(() => {
    const ta = textareaRef.current;
    if (!ta) return;
    if (preRef.current) {
      preRef.current.scrollTop = ta.scrollTop;
      preRef.current.scrollLeft = ta.scrollLeft;
    }
    if (gutterRef.current) {
      gutterRef.current.scrollTop = ta.scrollTop;
    }
  }, []);

  const handleSelectEvent = useCallback(() => {
    const ta = textareaRef.current;
    if (!ta) return;
    onCursorChange(ta.selectionStart, ta.selectionStart, ta.selectionEnd);
  }, [onCursorChange]);

  const handleKeyDown = useCallback(
    (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.currentTarget.blur();
        return;
      }
      if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
        e.preventDefault();
        if (e.shiftKey) {
          onRunAll();
        } else {
          onRunCurrent();
        }
        return;
      }
      if (e.key === 'Tab' && !readOnly) {
        e.preventDefault();
        const ta = e.currentTarget;
        const start = ta.selectionStart;
        const end = ta.selectionEnd;

        if (e.shiftKey) {
          const lineStart = value.lastIndexOf('\n', Math.max(0, start - 1)) + 1;
          const lineEndIdx = value.indexOf('\n', end);
          const blockEnd = lineEndIdx === -1 ? value.length : lineEndIdx;
          const block = value.slice(lineStart, blockEnd);
          const lines = block.split('\n');

          let firstLineRemoved = 0;
          let totalRemoved = 0;
          const outdentedLines = lines.map((line, idx) => {
            let removeCount = 0;
            if (line.startsWith('  ')) {
              removeCount = 2;
            } else if (line.startsWith('\t') || line.startsWith(' ')) {
              removeCount = 1;
            }
            if (idx === 0) firstLineRemoved = removeCount;
            totalRemoved += removeCount;
            return line.slice(removeCount);
          });

          if (totalRemoved === 0) return;

          const next = `${value.slice(0, lineStart)}${outdentedLines.join('\n')}${value.slice(blockEnd)}`;
          const nextStart = Math.max(lineStart, start - firstLineRemoved);
          const nextEnd = Math.max(nextStart, end - totalRemoved);
          onChange(next);
          window.requestAnimationFrame(() => {
            ta.selectionStart = nextStart;
            ta.selectionEnd = nextEnd;
            onCursorChange(nextStart, nextStart, nextEnd);
          });
          return;
        }

        const next = `${value.slice(0, start)}  ${value.slice(end)}`;
        onChange(next);
        window.requestAnimationFrame(() => {
          ta.selectionStart = start + 2;
          ta.selectionEnd = start + 2;
          onCursorChange(start + 2, start + 2, start + 2);
        });
      }
    },
    [onChange, onCursorChange, onRunAll, onRunCurrent, readOnly, value]
  );

  const lineHeightPx = Math.round(fontSize * 1.6);

  return (
    <div
      data-testid="db-sql-editor"
      className="relative flex min-h-0 flex-1 overflow-hidden bg-background font-mono"
      style={{ fontSize: `${fontSize}px`, lineHeight: `${lineHeightPx}px` }}
    >
      {/* Line numbers & active cursor statement accent bar */}
      <div
        ref={gutterRef}
        aria-hidden="true"
        className="w-12 shrink-0 overflow-hidden border-r border-border/70 bg-muted/20 pt-3 pr-2 pb-4 text-right text-caption tabular-nums text-muted-foreground/70 select-none"
      >
        {Array.from({ length: lineCount }, (_, idx) => {
          const lineNum = idx + 1;
          const inActiveStmt =
            activeSpan !== null && lineNum >= activeSpan.startLine && lineNum <= activeSpan.endLine;
          const isError = errorLine === lineNum;
          return (
            <div
              key={lineNum}
              data-active-stmt={inActiveStmt ? 'true' : undefined}
              style={{ height: `${lineHeightPx}px`, lineHeight: `${lineHeightPx}px` }}
              className={cn(
                'relative pl-2 pr-1',
                inActiveStmt && 'border-l-2 border-primary text-foreground',
                isError && 'bg-destructive/15 text-destructive font-semibold'
              )}
            >
              {lineNum}
            </div>
          );
        })}
      </div>

      {/* Synced dual-layer syntax highlight + transparent textarea */}
      <div className="noone-scroll-host relative min-h-0 min-w-0 flex-1 overflow-hidden">
        <pre
          ref={preRef}
          aria-hidden="true"
          className="pointer-events-none absolute inset-0 m-0 overflow-hidden whitespace-pre p-3 pr-4 pb-4 font-mono"
          style={{
            fontSize: `${fontSize}px`,
            lineHeight: `${lineHeightPx}px`,
            tabSize: 2,
          }}
        >
          {tokens.map((tok, i) => (
            <span key={i} className={TOKEN_CLASS[tok.kind]}>
              {tok.value}
            </span>
          ))}
          {'\n'}
        </pre>

        <textarea
          ref={bindTextareaRef}
          value={value}
          readOnly={readOnly}
          spellCheck={false}
          autoCapitalize="off"
          autoCorrect="off"
          autoComplete="off"
          aria-label={t('db.sql_editor_aria')}
          placeholder={t('db.sql_editor_placeholder')}
          data-testid="db-sql-textarea"
          onChange={(e) => {
            onChange(e.target.value);
            onCursorChange(e.target.selectionStart, e.target.selectionStart, e.target.selectionEnd);
          }}
          onScroll={syncScroll}
          onClick={handleSelectEvent}
          onKeyUp={handleSelectEvent}
          onSelect={handleSelectEvent}
          onKeyDown={handleKeyDown}
          className="noone-scroll-viewport absolute inset-0 h-full w-full resize-none overflow-auto bg-transparent p-3 pr-4 pb-4 font-mono text-transparent caret-foreground outline-none selection:bg-primary/25 placeholder:text-muted-foreground/60"
          style={{
            fontSize: `${fontSize}px`,
            lineHeight: `${lineHeightPx}px`,
            tabSize: 2,
          }}
        />
        <ScrollBarOverlay targetElement={textareaEl} orientation="both" />
      </div>
    </div>
  );
};
