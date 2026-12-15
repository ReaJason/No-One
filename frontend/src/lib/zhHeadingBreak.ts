import { loadDefaultSimplifiedChineseParser } from 'budoux';

const HAN_RE = /\p{Script=Han}/u;
const ENDS_WITH_ASCII_WORD_RE = /[A-Za-z0-9]$/;
const STARTS_WITH_ASCII_WORD_RE = /^[A-Za-z0-9]/;
const MAX_CACHE_ENTRIES = 256;

let cachedParser: ReturnType<typeof loadDefaultSimplifiedChineseParser> | null = null;
const segmentCache = new Map<string, readonly string[]>();

function getZhHansParser() {
  if (!cachedParser) {
    cachedParser = loadDefaultSimplifiedChineseParser();
  }
  return cachedParser;
}

export function containsHan(text: string): boolean {
  return HAN_RE.test(text);
}

/**
 * Splits a Chinese heading into phrase chunks using BudouX's Simplified Chinese model
 * so `<wbr>` break points can be inserted safely before enabling `word-break: keep-all`.
 * Merges adjacent chunks that would split a contiguous ASCII word or acronym (e.g. `MCP`).
 */
export function segmentChineseHeading(text: string): readonly string[] {
  if (!text || !containsHan(text)) {
    return [text];
  }
  const hit = segmentCache.get(text);
  if (hit) return hit;

  const raw = getZhHansParser().parse(text);
  const chunks: string[] = [];
  for (const part of raw) {
    if (
      chunks.length > 0 &&
      ENDS_WITH_ASCII_WORD_RE.test(chunks[chunks.length - 1]) &&
      STARTS_WITH_ASCII_WORD_RE.test(part)
    ) {
      chunks[chunks.length - 1] += part;
    } else {
      chunks.push(part);
    }
  }
  if (segmentCache.size >= MAX_CACHE_ENTRIES) {
    segmentCache.clear();
  }
  segmentCache.set(text, chunks);
  return chunks;
}
