const IMAGE_MIME_BY_EXT: Record<string, string> = {
  png: 'image/png',
  jpg: 'image/jpeg',
  jpeg: 'image/jpeg',
  gif: 'image/gif',
  webp: 'image/webp',
  bmp: 'image/bmp',
  ico: 'image/x-icon',
};

const HEX_LUT = Array.from({ length: 256 }, (_, i) => i.toString(16).padStart(2, '0'));

export function inferImageMime(fileName: string): string | null {
  const idx = fileName.lastIndexOf('.');
  if (idx < 0) return null;
  const ext = fileName.slice(idx + 1).toLowerCase();
  return IMAGE_MIME_BY_EXT[ext] || null;
}

export function hexToBytes(hex: string): Uint8Array {
  const clean = hex.replace(/\s+/g, '');
  const len = Math.floor(clean.length / 2);
  const out = new Uint8Array(len);
  for (let i = 0; i < len; i++) {
    out[i] = parseInt(clean.slice(i * 2, i * 2 + 2), 16) || 0;
  }
  return out;
}

export function formatHexAsciiDump(
  hex: string,
  baseOffset = 0,
  bytesPerLineOrEmptyLabel: number | string = 16,
  maxBytesOrEmptyLabel: number | string = 524288,
  emptyLabel = '(empty)'
): string {
  const bytesPerLine = typeof bytesPerLineOrEmptyLabel === 'number' ? bytesPerLineOrEmptyLabel : 16;
  const maxBytes = typeof maxBytesOrEmptyLabel === 'number' ? maxBytesOrEmptyLabel : 524288;
  const resolvedEmptyLabel =
    typeof bytesPerLineOrEmptyLabel === 'string'
      ? bytesPerLineOrEmptyLabel
      : typeof maxBytesOrEmptyLabel === 'string'
        ? maxBytesOrEmptyLabel
        : emptyLabel;
  if (!hex) return resolvedEmptyLabel;
  const bytes = hexToBytes(hex);
  const shown = Math.min(bytes.length, maxBytes);
  const half = Math.floor(bytesPerLine / 2);
  const lineCount = Math.ceil(shown / bytesPerLine);
  const lines: string[] = Array.from({ length: lineCount + (bytes.length > maxBytes ? 1 : 0) });
  let lineIdx = 0;

  for (let i = 0; i < shown; i += bytesPerLine) {
    const addr = (baseOffset + i).toString(16).padStart(8, '0');
    let hexLeft = '';
    let hexRight = '';
    let ascii = '';
    for (let j = 0; j < bytesPerLine; j++) {
      const idx = i + j;
      if (idx < shown) {
        const b = bytes[idx];
        const h = HEX_LUT[b];
        if (j < half) hexLeft += `${h} `;
        else hexRight += `${h} `;
        ascii += b >= 0x20 && b <= 0x7e ? String.fromCharCode(b) : '.';
      } else {
        if (j < half) hexLeft += '   ';
        else hexRight += '   ';
        ascii += ' ';
      }
    }
    lines[lineIdx++] = `${addr}  ${hexLeft} ${hexRight} |${ascii}|`;
  }
  if (bytes.length > maxBytes) {
    lines[lineIdx] =
      `... (${bytes.length - maxBytes} more bytes in chunk; download file for full inspection)`;
  }
  return lines.join('\n');
}
