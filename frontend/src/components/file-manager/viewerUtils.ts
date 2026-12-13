const IMAGE_MIME_BY_EXT: Record<string, string> = {
  png: 'image/png',
  jpg: 'image/jpeg',
  jpeg: 'image/jpeg',
  gif: 'image/gif',
  webp: 'image/webp',
  bmp: 'image/bmp',
  ico: 'image/x-icon',
};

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
  bytesPerLine = 16,
  maxBytes = 16384
): string {
  if (!hex) return '(empty)';
  const bytes = hexToBytes(hex);
  const shown = Math.min(bytes.length, maxBytes);
  const half = Math.floor(bytesPerLine / 2);
  const lines: string[] = [];
  for (let i = 0; i < shown; i += bytesPerLine) {
    const addr = (baseOffset + i).toString(16).padStart(8, '0');
    let hexLeft = '';
    let hexRight = '';
    let ascii = '';
    for (let j = 0; j < bytesPerLine; j++) {
      const idx = i + j;
      if (idx < shown) {
        const b = bytes[idx];
        const h = b.toString(16).padStart(2, '0');
        if (j < half) hexLeft += `${h} `;
        else hexRight += `${h} `;
        ascii += b >= 0x20 && b <= 0x7e ? String.fromCharCode(b) : '.';
      } else {
        if (j < half) hexLeft += '   ';
        else hexRight += '   ';
        ascii += ' ';
      }
    }
    lines.push(`${addr}  ${hexLeft} ${hexRight} |${ascii}|`);
  }
  if (bytes.length > maxBytes) {
    lines.push(
      `... (${bytes.length - maxBytes} more bytes in chunk; download file for full inspection)`
    );
  }
  return lines.join('\n');
}
