import type { FsReadResponse } from '@/types';

export type FileReadMode = 'bytes' | 'lines';

export const BYTES_CHUNK_LIMIT_DEFAULT = 65536;
export const BYTES_CHUNK_LIMIT_OPTIONS = [4096, 16384, 65536, 131072, 262144, 524288] as const;

export const LINES_CHUNK_LIMIT_DEFAULT = 200;
export const LINES_CHUNK_LIMIT_OPTIONS = [100, 200, 500, 1000] as const;

export type FileChunkSnapshot = Pick<
  FsReadResponse,
  'file_size' | 'offset' | 'next_offset' | 'eof' | 'is_binary'
>;

export interface ReadCursor {
  mode: FileReadMode;
  offset: number;
  startLine: number;
  limit: number;
}

export interface ChunkNavigationPlan {
  cursor: ReadCursor;
  nextAnchors: number[];
}

export interface ChunkPaginationMeta {
  effectiveMode: FileReadMode;
  chunkLimit: number;
  showPagination: boolean;
  hasPrev: boolean;
  hasNext: boolean;
  currentPage: number;
  totalPages: number | null;
  rangeStart: number;
  rangeEnd: number;
  hasLines: boolean;
  eof: boolean;
}

export interface PreviewLineItem {
  num: number;
  text: string;
}

export function resolveEffectiveReadMode(mode: FileReadMode, isBinary: boolean): FileReadMode {
  return isBinary ? 'bytes' : mode;
}

export function getChunkPaginationMeta(
  file: FileChunkSnapshot,
  mode: FileReadMode,
  bytesLimit: number,
  linesLimit: number
): ChunkPaginationMeta {
  const effectiveMode = resolveEffectiveReadMode(mode, file.is_binary);
  const chunkLimit =
    effectiveMode === 'lines'
      ? Math.max(1, linesLimit)
      : Math.max(1, bytesLimit);

  const hasPrev = effectiveMode === 'lines' ? file.offset > 1 : file.offset > 0;
  const hasNext = !file.eof;
  const linesInChunk = effectiveMode === 'lines' ? Math.max(0, file.next_offset - file.offset) : 0;
  const showPagination =
    hasPrev ||
    hasNext ||
    (effectiveMode === 'bytes' && file.file_size > BYTES_CHUNK_LIMIT_DEFAULT) ||
    (effectiveMode === 'lines' && linesInChunk > LINES_CHUNK_LIMIT_DEFAULT);

  if (effectiveMode === 'bytes') {
    const totalPages = Math.max(1, Math.ceil(file.file_size / chunkLimit));
    const currentPage = Math.min(totalPages, Math.ceil(Math.max(0, file.offset) / chunkLimit) + 1);
    return {
      effectiveMode,
      chunkLimit,
      showPagination,
      hasPrev,
      hasNext,
      currentPage,
      totalPages,
      rangeStart: file.offset,
      rangeEnd: file.next_offset,
      hasLines: false,
      eof: file.eof,
    };
  }

  const startLine = Math.max(1, file.offset);
  const hasLines = file.next_offset > file.offset;
  const currentPage = Math.max(1, Math.ceil((startLine - 1) / chunkLimit) + 1);
  return {
    effectiveMode,
    chunkLimit,
    showPagination,
    hasPrev,
    hasNext,
    currentPage,
    totalPages: null,
    rangeStart: startLine,
    rangeEnd: hasLines ? file.next_offset - 1 : startLine,
    hasLines,
    eof: file.eof,
  };
}

export function computeFirstChunkTarget(
  mode: FileReadMode,
  isBinary: boolean,
  bytesLimit: number,
  linesLimit: number
): ReadCursor {
  const effectiveMode = resolveEffectiveReadMode(mode, isBinary);
  if (effectiveMode === 'lines') {
    return { mode: 'lines', offset: 0, startLine: 1, limit: Math.max(1, linesLimit) };
  }
  return { mode: 'bytes', offset: 0, startLine: 1, limit: Math.max(1, bytesLimit) };
}

export function computePrevChunkTarget(
  file: FileChunkSnapshot,
  mode: FileReadMode,
  bytesLimit: number,
  linesLimit: number,
  prevAnchors: readonly number[]
): ChunkNavigationPlan | null {
  const meta = getChunkPaginationMeta(file, mode, bytesLimit, linesLimit);
  if (!meta.hasPrev) return null;

  const minOrigin = meta.effectiveMode === 'lines' ? 1 : 0;
  const topAnchor = prevAnchors.length > 0 ? prevAnchors[prevAnchors.length - 1] : undefined;

  if (topAnchor !== undefined && topAnchor >= minOrigin && topAnchor < file.offset) {
    return {
      cursor:
        meta.effectiveMode === 'lines'
          ? { mode: 'lines', offset: 0, startLine: topAnchor, limit: meta.chunkLimit }
          : { mode: 'bytes', offset: topAnchor, startLine: 1, limit: meta.chunkLimit },
      nextAnchors: prevAnchors.slice(0, -1),
    };
  }

  const prevStart = Math.max(minOrigin, file.offset - meta.chunkLimit);
  return {
    cursor:
      meta.effectiveMode === 'lines'
        ? { mode: 'lines', offset: 0, startLine: prevStart, limit: meta.chunkLimit }
        : { mode: 'bytes', offset: prevStart, startLine: 1, limit: meta.chunkLimit },
    nextAnchors: [],
  };
}

export function computeNextChunkTarget(
  file: FileChunkSnapshot,
  mode: FileReadMode,
  bytesLimit: number,
  linesLimit: number,
  prevAnchors: readonly number[]
): ChunkNavigationPlan | null {
  const meta = getChunkPaginationMeta(file, mode, bytesLimit, linesLimit);
  if (!meta.hasNext || file.next_offset <= file.offset) return null;

  return {
    cursor:
      meta.effectiveMode === 'lines'
        ? { mode: 'lines', offset: 0, startLine: file.next_offset, limit: meta.chunkLimit }
        : { mode: 'bytes', offset: file.next_offset, startLine: 1, limit: meta.chunkLimit },
    nextAnchors: [...prevAnchors, file.offset],
  };
}

export function computeTailChunkTarget(fileSize: number, bytesLimit: number): ReadCursor {
  const limit = Math.max(1, bytesLimit);
  const tailOffset = Math.max(0, fileSize - limit);
  return { mode: 'bytes', offset: tailOffset, startLine: 1, limit };
}

export function computeJumpChunkTarget(
  file: FileChunkSnapshot,
  mode: FileReadMode,
  bytesLimit: number,
  linesLimit: number,
  rawInput: string
): ReadCursor | null {
  const trimmed = rawInput.trim();
  if (!/^\d+$/.test(trimmed)) return null;

  const parsed = Number.parseInt(trimmed, 10);
  if (!Number.isSafeInteger(parsed) || parsed < 1) return null;

  const meta = getChunkPaginationMeta(file, mode, bytesLimit, linesLimit);
  if (meta.effectiveMode === 'lines') {
    return {
      mode: 'lines',
      offset: 0,
      startLine: parsed,
      limit: meta.chunkLimit,
    };
  }

  const totalPages = meta.totalPages ?? 1;
  const clampedPage = Math.min(totalPages, Math.max(1, parsed));
  return {
    mode: 'bytes',
    offset: (clampedPage - 1) * meta.chunkLimit,
    startLine: 1,
    limit: meta.chunkLimit,
  };
}

export function buildPreviewLines(
  contentText: string | undefined,
  mode: FileReadMode,
  startOffset: number,
  searchQuery: string
): PreviewLineItem[] {
  if (!contentText) return [];
  const rawLines = contentText.split('\n');
  if (mode === 'lines' && rawLines.length > 1 && rawLines[rawLines.length - 1] === '') {
    rawLines.pop();
  }
  const baseLine = mode === 'lines' ? Math.max(1, startOffset) : 1;
  const mapped = rawLines.map((text, index) => ({ num: baseLine + index, text }));
  const query = searchQuery.trim().toLowerCase();
  if (!query) return mapped;
  return mapped.filter((item) => item.text.toLowerCase().includes(query));
}
