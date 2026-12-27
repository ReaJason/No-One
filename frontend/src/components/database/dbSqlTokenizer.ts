export type SqlTokenKind = 'keyword' | 'string' | 'number' | 'comment' | 'ident' | 'plain';

export interface SqlToken {
  kind: SqlTokenKind;
  value: string;
}

const SQL_KEYWORDS = new Set([
  'SELECT',
  'FROM',
  'WHERE',
  'INSERT',
  'INTO',
  'VALUES',
  'UPDATE',
  'SET',
  'DELETE',
  'CREATE',
  'ALTER',
  'DROP',
  'TABLE',
  'VIEW',
  'INDEX',
  'TRIGGER',
  'DATABASE',
  'SCHEMA',
  'JOIN',
  'LEFT',
  'RIGHT',
  'INNER',
  'OUTER',
  'FULL',
  'CROSS',
  'ON',
  'AS',
  'AND',
  'OR',
  'NOT',
  'IN',
  'IS',
  'NULL',
  'TRUE',
  'FALSE',
  'LIKE',
  'ILIKE',
  'BETWEEN',
  'EXISTS',
  'ORDER',
  'BY',
  'GROUP',
  'HAVING',
  'LIMIT',
  'OFFSET',
  'FETCH',
  'NEXT',
  'ROWS',
  'ONLY',
  'DISTINCT',
  'UNION',
  'ALL',
  'WITH',
  'RECURSIVE',
  'CASE',
  'WHEN',
  'THEN',
  'ELSE',
  'END',
  'BEGIN',
  'COMMIT',
  'ROLLBACK',
  'TRANSACTION',
  'PRAGMA',
  'SHOW',
  'DESCRIBE',
  'DESC',
  'ASC',
  'EXPLAIN',
  'PRIMARY',
  'KEY',
  'FOREIGN',
  'REFERENCES',
  'UNIQUE',
  'DEFAULT',
  'CHECK',
  'CONSTRAINT',
  'RETURNING',
  'TOP',
  'COUNT',
  'SUM',
  'AVG',
  'MIN',
  'MAX',
]);

export function tokenizeSql(source: string): SqlToken[] {
  if (source.length > 160_000) {
    return [{ kind: 'plain', value: source }];
  }
  const tokens: SqlToken[] = [];
  const len = source.length;
  let i = 0;

  while (i < len) {
    const ch = source[i];
    const next = i + 1 < len ? source[i + 1] : '';

    if (ch === '-' && next === '-') {
      let j = i + 2;
      while (j < len && source[j] !== '\n') j++;
      tokens.push({ kind: 'comment', value: source.slice(i, j) });
      i = j;
      continue;
    }

    if (ch === '/' && next === '*') {
      let j = i + 2;
      while (j + 1 < len && !(source[j] === '*' && source[j + 1] === '/')) j++;
      j = Math.min(len, j + 2);
      tokens.push({ kind: 'comment', value: source.slice(i, j) });
      i = j;
      continue;
    }

    if (ch === "'") {
      let j = i + 1;
      while (j < len) {
        if (source[j] === '\\' && j + 1 < len) {
          j += 2;
          continue;
        }
        if (source[j] === "'") {
          if (source[j + 1] === "'") {
            j += 2;
            continue;
          }
          j++;
          break;
        }
        j++;
      }
      tokens.push({ kind: 'string', value: source.slice(i, j) });
      i = j;
      continue;
    }

    if (ch === '"' || ch === '`') {
      const quote = ch;
      let j = i + 1;
      while (j < len) {
        if (source[j] === quote) {
          if (source[j + 1] === quote) {
            j += 2;
            continue;
          }
          j++;
          break;
        }
        j++;
      }
      tokens.push({ kind: 'ident', value: source.slice(i, j) });
      i = j;
      continue;
    }

    if (/[0-9]/.test(ch)) {
      let j = i + 1;
      while (j < len && /[0-9._eE+-]/.test(source[j])) j++;
      tokens.push({ kind: 'number', value: source.slice(i, j) });
      i = j;
      continue;
    }

    if (/[A-Za-z_]/.test(ch)) {
      let j = i + 1;
      while (j < len && /[A-Za-z0-9_$]/.test(source[j])) j++;
      const word = source.slice(i, j);
      tokens.push({
        kind: SQL_KEYWORDS.has(word.toUpperCase()) ? 'keyword' : 'plain',
        value: word,
      });
      i = j;
      continue;
    }

    let j = i + 1;
    while (j < len && !/[-/'`"[0-9A-Za-z_]/.test(source[j])) {
      j++;
    }
    tokens.push({ kind: 'plain', value: source.slice(i, j) });
    i = j;
  }

  return tokens;
}
