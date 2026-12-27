import { getEngineMeta } from './dbEngines.ts';

export interface SqlStatementSpan {
  text: string;
  start: number;
  end: number;
  startLine: number;
  endLine: number;
}

function isCreateTriggerHeader(headerTokens: string[]): boolean {
  if (headerTokens[0] !== 'CREATE') return false;
  for (let idx = 1; idx < headerTokens.length; idx++) {
    const token = headerTokens[idx];
    if (token === 'TRIGGER') return true;
    if (
      token !== 'OR' &&
      token !== 'REPLACE' &&
      token !== 'TEMP' &&
      token !== 'TEMPORARY' &&
      token !== 'DEFINER'
    ) {
      return false;
    }
  }
  return false;
}

function lineAtOffset(sql: string, offset: number): number {
  let line = 1;
  const limit = Math.min(offset, sql.length);
  for (let k = 0; k < limit; k++) {
    if (sql.charCodeAt(k) === 10) line++;
  }
  return line;
}

function buildTrimmedSpan(sql: string, rawStart: number, rawEnd: number): SqlStatementSpan | null {
  let s = rawStart;
  let e = rawEnd;
  while (s < e && /\s/.test(sql[s])) s++;
  while (e > s && /\s/.test(sql[e - 1])) e--;
  if (e <= s) return null;
  return {
    text: sql.slice(s, e),
    start: s,
    end: e,
    startLine: lineAtOffset(sql, s),
    endLine: lineAtOffset(sql, Math.max(s, e - 1)),
  };
}

function scanQuotedSpan(
  sql: string,
  start: number,
  closeChar: string,
  allowBackslashEscape: boolean
): number {
  const len = sql.length;
  let i = start + 1;
  while (i < len) {
    const ch = sql[i];
    const next = i + 1 < len ? sql[i + 1] : '';
    if (allowBackslashEscape && ch === '\\' && next) {
      i += 2;
      continue;
    }
    if (ch === closeChar) {
      if (next === closeChar) {
        i += 2;
        continue;
      }
      return i + 1;
    }
    i++;
  }
  return len;
}

function scanCommentSpan(sql: string, start: number): number | null {
  const ch = sql[start];
  const next = start + 1 < sql.length ? sql[start + 1] : '';
  if (ch === '-' && next === '-') {
    const nl = sql.indexOf('\n', start + 2);
    return nl >= 0 ? nl + 1 : sql.length;
  }
  if (ch === '/' && next === '*') {
    const close = sql.indexOf('*/', start + 2);
    return close >= 0 ? close + 2 : sql.length;
  }
  return null;
}

function scanDollarQuotedSpan(sql: string, start: number): number | null {
  const match = sql.slice(start).match(/^\$[A-Za-z0-9_]*\$/);
  if (!match) return null;
  const tag = match[0];
  const close = sql.indexOf(tag, start + tag.length);
  return close >= 0 ? close + tag.length : sql.length;
}

function advanceTriggerBlockDepth(
  upper: string,
  headerTokens: string[],
  triggerBlockDepth: number
): number {
  if (triggerBlockDepth > 0) {
    if (upper === 'BEGIN' || upper === 'CASE') return triggerBlockDepth + 1;
    if (upper === 'END') return Math.max(0, triggerBlockDepth - 1);
    return triggerBlockDepth;
  }
  if (upper === 'BEGIN' && isCreateTriggerHeader(headerTokens)) {
    return 1;
  }
  return 0;
}

const QUOTE_CLOSE_CHAR: Record<string, string> = {
  "'": "'",
  '"': '"',
  '`': '`',
  '[': ']',
};

export function splitSqlStatements(sql: string, engine?: string): SqlStatementSpan[] {
  const spans: SqlStatementSpan[] = [];
  const len = sql.length;
  const allowBackslashEscape = engine ? getEngineMeta(engine).family === 'mysql' : false;
  let stmtStart = 0;
  let hasExecutableContent = false;
  let headerTokens: string[] = [];
  let triggerBlockDepth = 0;
  let prevNonSpaceChar = '';
  let i = 0;

  const flushSpan = (rawEnd: number) => {
    if (!hasExecutableContent) return;
    const span = buildTrimmedSpan(sql, stmtStart, rawEnd);
    if (span) spans.push(span);
  };

  while (i < len) {
    const commentEnd = scanCommentSpan(sql, i);
    if (commentEnd !== null) {
      i = commentEnd;
      continue;
    }

    const ch = sql[i];
    const closeChar = QUOTE_CLOSE_CHAR[ch];
    if (closeChar) {
      hasExecutableContent = true;
      prevNonSpaceChar = ch;
      i = scanQuotedSpan(sql, i, closeChar, ch === "'" && allowBackslashEscape);
      continue;
    }

    if (ch === '$') {
      const dollarEnd = scanDollarQuotedSpan(sql, i);
      if (dollarEnd !== null) {
        hasExecutableContent = true;
        prevNonSpaceChar = '$';
        i = dollarEnd;
        continue;
      }
    }

    if (/[A-Za-z_]/.test(ch)) {
      let j = i + 1;
      while (j < len && /[A-Za-z0-9_$]/.test(sql[j])) j++;
      const upper = sql.slice(i, j).toUpperCase();
      hasExecutableContent = true;
      if (prevNonSpaceChar !== '.') {
        if (headerTokens.length < 5) headerTokens.push(upper);
        triggerBlockDepth = advanceTriggerBlockDepth(upper, headerTokens, triggerBlockDepth);
      }
      prevNonSpaceChar = sql[j - 1];
      i = j;
      continue;
    }

    if (ch === ';' && triggerBlockDepth === 0) {
      flushSpan(i);
      stmtStart = i + 1;
      hasExecutableContent = false;
      headerTokens = [];
      triggerBlockDepth = 0;
      prevNonSpaceChar = '';
      i++;
      continue;
    }

    if (!/\s/.test(ch)) {
      hasExecutableContent = true;
      prevNonSpaceChar = ch;
    }
    i++;
  }

  flushSpan(len);
  return spans;
}

export function findStatementAtCursor(
  sql: string,
  cursorOffset: number,
  engine?: string
): SqlStatementSpan | null {
  const spans = splitSqlStatements(sql, engine);
  if (spans.length === 0) return null;
  for (const span of spans) {
    if (cursorOffset >= span.start && cursorOffset <= span.end) {
      return span;
    }
  }
  for (let i = spans.length - 1; i >= 0; i--) {
    if (cursorOffset >= spans[i].start) {
      return spans[i];
    }
  }
  return spans[0];
}
