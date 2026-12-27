import type { DatabaseCellValue, DatabaseColumnMeta } from '../../types.ts';
import { base64ToBytes, isBinaryCell } from './dbEngines.ts';
import { qualifyTableName, quoteIdentifier, sqlLiteral } from './dbSqlBuilder.ts';

export function detectImageMimeFromBase64(b64: string): string | null {
  const bytes = base64ToBytes(b64.slice(0, 64));
  if (
    bytes.length >= 4 &&
    bytes[0] === 0x89 &&
    bytes[1] === 0x50 &&
    bytes[2] === 0x4e &&
    bytes[3] === 0x47
  ) {
    return 'image/png';
  }
  if (bytes.length >= 3 && bytes[0] === 0xff && bytes[1] === 0xd8 && bytes[2] === 0xff) {
    return 'image/jpeg';
  }
  if (
    bytes.length >= 4 &&
    bytes[0] === 0x47 &&
    bytes[1] === 0x49 &&
    bytes[2] === 0x46 &&
    bytes[3] === 0x38
  ) {
    return 'image/gif';
  }
  if (
    bytes.length >= 12 &&
    bytes[0] === 0x52 &&
    bytes[1] === 0x49 &&
    bytes[2] === 0x46 &&
    bytes[3] === 0x46 &&
    bytes[8] === 0x57 &&
    bytes[9] === 0x45 &&
    bytes[10] === 0x42 &&
    bytes[11] === 0x50
  ) {
    return 'image/webp';
  }
  const headText = new TextDecoder().decode(bytes).trimStart();
  if (headText.startsWith('<svg') || (headText.startsWith('<?xml') && headText.includes('<svg'))) {
    return 'image/svg+xml';
  }
  return null;
}

export function formatBase64HexDump(b64: string, maxBytes = 4096): string {
  const bytes = base64ToBytes(b64);
  const limit = Math.min(bytes.length, maxBytes);
  const lines: string[] = [];
  for (let offset = 0; offset < limit; offset += 16) {
    const slice = bytes.subarray(offset, Math.min(offset + 16, limit));
    const hexParts: string[] = [];
    let ascii = '';
    for (let i = 0; i < 16; i++) {
      if (i < slice.length) {
        hexParts.push(slice[i].toString(16).padStart(2, '0'));
        ascii += slice[i] >= 32 && slice[i] <= 126 ? String.fromCharCode(slice[i]) : '.';
      } else {
        hexParts.push('  ');
        ascii += ' ';
      }
    }
    lines.push(`${offset.toString(16).padStart(8, '0')}  ${hexParts.join(' ')}  |${ascii}|`);
  }
  if (bytes.length > maxBytes) {
    lines.push(`... (${bytes.length - maxBytes} more bytes)`);
  }
  return lines.join('\n');
}

export function tryParseJsonString(raw: string): { ok: true; value: unknown } | { ok: false } {
  const trimmed = raw.trim();
  if (
    trimmed.length < 2 ||
    !(
      (trimmed.startsWith('{') && trimmed.endsWith('}')) ||
      (trimmed.startsWith('[') && trimmed.endsWith(']'))
    )
  ) {
    return { ok: false };
  }
  try {
    return { ok: true, value: JSON.parse(trimmed) };
  } catch {
    return { ok: false };
  }
}

export function detectMarkupMode(raw: string): 'xml' | 'html' | null {
  const trimmed = raw.trim();
  if (!trimmed.startsWith('<') || !trimmed.endsWith('>')) return null;
  if (/^<!doctype\s+html/i.test(trimmed) || /^<html\b/i.test(trimmed)) return 'html';
  if (/^<\?xml\b/i.test(trimmed) || /^<[A-Za-z_][\w:.-]*[\s>]/.test(trimmed)) return 'xml';
  return null;
}

export function cellToPlainText(value: DatabaseCellValue): string {
  if (value === null || value === undefined) return 'NULL';
  if (isBinaryCell(value)) return `base64:${value.$bin}`;
  return String(value);
}

export function formatRowsAsTSV(
  columns: DatabaseColumnMeta[],
  rows: DatabaseCellValue[][]
): string {
  const header = columns.map((c) => c.label || c.name).join('\t');
  const body = rows.map((row) =>
    row
      .map((cell) => {
        if (cell === null || cell === undefined) return '';
        if (isBinaryCell(cell)) return cell.$bin;
        return String(cell).replace(/[\t\r\n]+/g, ' ');
      })
      .join('\t')
  );
  return [header, ...body].join('\n');
}

export function formatRowsAsJSON(
  columns: DatabaseColumnMeta[],
  rows: DatabaseCellValue[][]
): string {
  const objects = rows.map((row) => {
    const obj: Record<string, DatabaseCellValue> = {};
    columns.forEach((col, idx) => {
      obj[col.label || col.name] = row[idx] ?? null;
    });
    return obj;
  });
  return JSON.stringify(objects, null, 2);
}

export function formatRowsAsInsertSQL(
  engine: string | undefined,
  database: string | undefined,
  schema: string | undefined,
  table: string,
  columns: DatabaseColumnMeta[],
  rows: DatabaseCellValue[][]
): string {
  const target = qualifyTableName(engine, database, schema, table || 'table_name');
  const colNames = columns.map((c) => quoteIdentifier(c.name, engine)).join(', ');
  return rows
    .map((row) => {
      const vals = columns.map((_, idx) => sqlLiteral(row[idx] ?? null, engine)).join(', ');
      return `INSERT INTO ${target} (${colNames}) VALUES (${vals});`;
    })
    .join('\n');
}
