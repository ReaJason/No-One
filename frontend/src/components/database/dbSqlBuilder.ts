import type {
  DatabaseCellValue,
  DatabaseFilterCondition,
  DatabaseStagedMutation,
} from '../../types.ts';
import { base64ToHex, getEngineMeta, isBinaryCell } from './dbEngines.ts';

export function quoteIdentifier(name: string, engine?: string): string {
  const family = getEngineMeta(engine).family;
  if (family === 'mysql') {
    return `\`${name.replace(/`/g, '``')}\``;
  }
  if (family === 'sqlserver') {
    return `[${name.replace(/]/g, ']]')}]`;
  }
  return `"${name.replace(/"/g, '""')}"`;
}

export function qualifyTableName(
  engine: string | undefined,
  database: string | undefined,
  schema: string | undefined,
  table: string
): string {
  const family = getEngineMeta(engine).family;
  if (family === 'mysql') {
    const db = schema || database;
    return db
      ? `${quoteIdentifier(db, engine)}.${quoteIdentifier(table, engine)}`
      : quoteIdentifier(table, engine);
  }
  if (family === 'sqlite') {
    const trimmedSchema = schema?.trim();
    if (
      trimmedSchema &&
      !/[\\/:]/.test(trimmedSchema) &&
      !/\.(sqlite3?|db)$/i.test(trimmedSchema)
    ) {
      return `${quoteIdentifier(trimmedSchema, engine)}.${quoteIdentifier(table, engine)}`;
    }
    if (
      database &&
      database !== 'main' &&
      !/[\\/:]/.test(database) &&
      !/\.(sqlite3?|db)$/i.test(database)
    ) {
      return `${quoteIdentifier(database, engine)}.${quoteIdentifier(table, engine)}`;
    }
    return quoteIdentifier(table, engine);
  }
  if (schema) {
    return `${quoteIdentifier(schema, engine)}.${quoteIdentifier(table, engine)}`;
  }
  return quoteIdentifier(table, engine);
}

export function sqlLiteral(value: DatabaseCellValue, engine?: string): string {
  if (value === null || value === undefined) return 'NULL';
  if (typeof value === 'boolean') return value ? 'TRUE' : 'FALSE';
  if (typeof value === 'number') return String(value);
  if (isBinaryCell(value)) {
    const hex = base64ToHex(value.$bin);
    const family = getEngineMeta(engine).family;
    if (family === 'sqlserver') return `0x${hex}`;
    if (family === 'postgresql') return `'\\x${hex}'`;
    return `X'${hex}'`;
  }
  return `'${value.replace(/'/g, "''")}'`;
}

function buildTableFilterAndOrderClauses(params: {
  engine?: string;
  filters?: DatabaseFilterCondition[];
  rawWhere?: string;
  sortColumn?: string;
  sortDirection?: 'asc' | 'desc';
}): { whereSql: string; orderSql: string } {
  const { engine, filters = [], rawWhere = '', sortColumn, sortDirection = 'asc' } = params;
  const clauses: string[] = [];
  if (rawWhere.trim()) {
    clauses.push(`(${rawWhere.trim()})`);
  } else {
    for (const f of filters) {
      if (!f.enabled || !f.column) continue;
      const col = quoteIdentifier(f.column, engine);
      if (f.operator === 'IS NULL' || f.operator === 'IS NOT NULL') {
        clauses.push(`${col} ${f.operator}`);
      } else if (f.operator === 'IN') {
        const items = f.value
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean)
          .map((s) => sqlLiteral(s, engine));
        if (items.length > 0) {
          clauses.push(`${col} IN (${items.join(', ')})`);
        }
      } else {
        clauses.push(`${col} ${f.operator} ${sqlLiteral(f.value, engine)}`);
      }
    }
  }

  const whereSql = clauses.length > 0 ? ` WHERE ${clauses.join(' AND ')}` : '';
  const orderSql = sortColumn
    ? ` ORDER BY ${quoteIdentifier(sortColumn, engine)} ${sortDirection.toUpperCase()}`
    : '';
  return { whereSql, orderSql };
}

export function buildTableExportSql(params: {
  engine?: string;
  database?: string;
  schema?: string;
  table: string;
  filters?: DatabaseFilterCondition[];
  rawWhere?: string;
  sortColumn?: string;
  sortDirection?: 'asc' | 'desc';
}): string {
  const { engine, database, schema, table } = params;
  const target = qualifyTableName(engine, database, schema, table);
  const { whereSql, orderSql } = buildTableFilterAndOrderClauses(params);
  return `SELECT * FROM ${target}${whereSql}${orderSql}`;
}

export function buildTableBrowseSql(params: {
  engine?: string;
  database?: string;
  schema?: string;
  table: string;
  filters?: DatabaseFilterCondition[];
  rawWhere?: string;
  sortColumn?: string;
  sortDirection?: 'asc' | 'desc';
  limit?: number;
  offset?: number;
  unlimited?: boolean;
}): string {
  const { engine, database, schema, table, limit = 200, offset = 0, unlimited = false } = params;
  const family = getEngineMeta(engine).family;
  const target = qualifyTableName(engine, database, schema, table);
  const { whereSql, orderSql } = buildTableFilterAndOrderClauses(params);

  if (unlimited) {
    return `SELECT * FROM ${target}${whereSql}${orderSql}`;
  }

  if (family === 'sqlserver') {
    if (orderSql) {
      return `SELECT * FROM ${target}${whereSql}${orderSql} OFFSET ${offset} ROWS FETCH NEXT ${limit} ROWS ONLY`;
    }
    return `SELECT TOP ${limit} * FROM ${target}${whereSql}`;
  }
  if (family === 'oracle') {
    if (offset > 0) {
      return `SELECT * FROM ${target}${whereSql}${orderSql} OFFSET ${offset} ROWS FETCH NEXT ${limit} ROWS ONLY`;
    }
    return `SELECT * FROM (SELECT * FROM ${target}${whereSql}${orderSql}) WHERE ROWNUM <= ${limit}`;
  }
  const offsetSql = offset > 0 ? ` OFFSET ${offset}` : '';
  return `SELECT * FROM ${target}${whereSql}${orderSql} LIMIT ${limit}${offsetSql}`;
}

export function coerceTypedCellValue(
  value: DatabaseCellValue,
  columnKind?: string
): DatabaseCellValue {
  if (value === null || value === undefined || isBinaryCell(value)) {
    return value;
  }
  if (typeof value === 'boolean' || typeof value === 'number') {
    return value;
  }
  if (typeof value !== 'string' || !columnKind) {
    return value;
  }
  const trimmed = value.trim();
  if (!trimmed) {
    return value;
  }
  const kind = columnKind.toLowerCase();
  if (kind === 'bool') {
    const lower = trimmed.toLowerCase();
    if (lower === 'true' || lower === 't' || lower === '1' || lower === 'yes' || lower === 'on') {
      return true;
    }
    if (lower === 'false' || lower === 'f' || lower === '0' || lower === 'no' || lower === 'off') {
      return false;
    }
    return value;
  }
  if (kind === 'int') {
    if (/^[+-]?\d+$/.test(trimmed)) {
      const parsed = Number(trimmed);
      if (Number.isSafeInteger(parsed)) {
        return parsed;
      }
    }
    return value;
  }
  if (kind === 'float' || kind === 'decimal') {
    if (/^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?$/.test(trimmed)) {
      const parsed = Number(trimmed);
      if (Number.isFinite(parsed)) {
        return parsed;
      }
    }
    return value;
  }
  return value;
}

export function coerceRecordByColumnTypes(
  record: Record<string, DatabaseCellValue> | undefined,
  columnTypes?: Record<string, string>
): Record<string, DatabaseCellValue> | undefined {
  if (!record) return undefined;
  if (!columnTypes || Object.keys(columnTypes).length === 0) return record;
  const out: Record<string, DatabaseCellValue> = {};
  for (const [col, val] of Object.entries(record)) {
    out[col] = coerceTypedCellValue(val, columnTypes[col]);
  }
  return out;
}

export function buildMutationPreviewSql(
  engine: string | undefined,
  database: string | undefined,
  schema: string | undefined,
  table: string,
  mutations: DatabaseStagedMutation[],
  columnTypes?: Record<string, string>
): string {
  const family = getEngineMeta(engine).family;
  const effectiveSchema = family === 'sqlite' && !schema && database === 'main' ? 'main' : schema;
  const target = qualifyTableName(engine, database, effectiveSchema, table);
  const literalFor = (col: string, val: DatabaseCellValue) =>
    sqlLiteral(coerceTypedCellValue(val, columnTypes?.[col]), engine);
  const lines: string[] = ['BEGIN;'];
  for (const m of mutations) {
    if (m.op === 'insert') {
      const entries = Object.entries(m.values);
      if (entries.length === 0) {
        lines.push(`INSERT INTO ${target} DEFAULT VALUES;`);
      } else {
        const cols = entries.map(([k]) => quoteIdentifier(k, engine)).join(', ');
        const vals = entries.map(([k, v]) => literalFor(k, v)).join(', ');
        lines.push(`INSERT INTO ${target} (${cols}) VALUES (${vals});`);
      }
    } else if (m.op === 'update') {
      const sets = Object.entries(m.values)
        .map(([k, v]) => `${quoteIdentifier(k, engine)} = ${literalFor(k, v)}`)
        .join(', ');
      const where = Object.entries(m.keys || {})
        .map(([k, v]) =>
          v === null
            ? `${quoteIdentifier(k, engine)} IS NULL`
            : `${quoteIdentifier(k, engine)} = ${literalFor(k, v)}`
        )
        .join(' AND ');
      lines.push(`UPDATE ${target} SET ${sets} WHERE ${where};`);
    } else if (m.op === 'delete') {
      const where = Object.entries(m.keys || {})
        .map(([k, v]) =>
          v === null
            ? `${quoteIdentifier(k, engine)} IS NULL`
            : `${quoteIdentifier(k, engine)} = ${literalFor(k, v)}`
        )
        .join(' AND ');
      lines.push(`DELETE FROM ${target} WHERE ${where};`);
    }
  }
  lines.push('COMMIT;');
  return lines.join('\n');
}
