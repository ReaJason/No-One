import type { Parser } from 'budoux';

const HAN_RE = /\p{Script=Han}/u;
const ENDS_WITH_ASCII_WORD_RE = /[A-Za-z0-9]$/;
const STARTS_WITH_ASCII_WORD_RE = /^[A-Za-z0-9]/;
const MAX_CACHE_ENTRIES = 256;

let cachedParser: Parser | null = null;
let loadingPromise: Promise<Parser | null> | null = null;
const readinessListeners = new Set<() => void>();
const segmentCache = new Map<string, readonly string[]>();

function notifyReadinessListeners(): void {
  for (const listener of readinessListeners) {
    listener();
  }
}

export function isZhHeadingSegmenterReady(): boolean {
  return cachedParser !== null;
}

export function subscribeZhHeadingSegmenterReady(listener: () => void): () => void {
  readinessListeners.add(listener);
  return () => {
    readinessListeners.delete(listener);
  };
}

export function preloadZhHeadingSegmenter(): Promise<boolean> {
  if (cachedParser) {
    return Promise.resolve(true);
  }
  if (!loadingPromise) {
    loadingPromise = import('budoux')
      .then(({ Parser, zhHansModel }) => {
        cachedParser = new Parser(zhHansModel);
        notifyReadinessListeners();
        return cachedParser;
      })
      .catch(() => {
        loadingPromise = null;
        return null;
      });
  }
  return loadingPromise.then((parser) => parser !== null);
}

/** @internal Exposed for deterministic unit tests. */
export function resetZhHeadingSegmenterForTest(): void {
  cachedParser = null;
  loadingPromise = null;
  segmentCache.clear();
}

export function containsHan(text: string): boolean {
  return HAN_RE.test(text);
}

/**
 * Splits a Chinese heading into phrase chunks using BudouX's Simplified Chinese model
 * so `<wbr>` break points can be inserted safely before enabling `word-break: keep-all`.
 * Merges adjacent chunks that would split a contiguous ASCII word or acronym (e.g. `MCP`).
 * Returns `[text]` immediately if BudouX has not finished loading yet.
 */
export function segmentChineseHeading(text: string): readonly string[] {
  if (!text || !containsHan(text) || !cachedParser) {
    return [text];
  }
  const hit = segmentCache.get(text);
  if (hit) return hit;

  const raw = cachedParser.parse(text);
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
