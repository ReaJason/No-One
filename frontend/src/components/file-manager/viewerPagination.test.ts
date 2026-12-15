import assert from 'node:assert/strict';
import test from 'node:test';

import {
  BYTES_CHUNK_LIMIT_DEFAULT,
  LINES_CHUNK_LIMIT_DEFAULT,
  buildPreviewLines,
  computeFirstChunkTarget,
  computeJumpChunkTarget,
  computeNextChunkTarget,
  computePrevChunkTarget,
  computeTailChunkTarget,
  getChunkPaginationMeta,
  resolveEffectiveReadMode,
} from './viewerPagination.ts';
import { formatHexAsciiDump } from './viewerUtils.ts';

test('small files do not show pagination while large or partial files do', () => {
  const smallText = getChunkPaginationMeta(
    { file_size: 1024, offset: 0, next_offset: 1024, eof: true, is_binary: false },
    'bytes',
    BYTES_CHUNK_LIMIT_DEFAULT,
    LINES_CHUNK_LIMIT_DEFAULT
  );
  assert.equal(smallText.showPagination, false);
  assert.equal(smallText.hasPrev, false);
  assert.equal(smallText.hasNext, false);
  assert.equal(smallText.currentPage, 1);
  assert.equal(smallText.totalPages, 1);

  const largeBytes = getChunkPaginationMeta(
    { file_size: 204800, offset: 0, next_offset: 65536, eof: false, is_binary: false },
    'bytes',
    BYTES_CHUNK_LIMIT_DEFAULT,
    LINES_CHUNK_LIMIT_DEFAULT
  );
  assert.equal(largeBytes.showPagination, true);
  assert.equal(largeBytes.hasPrev, false);
  assert.equal(largeBytes.hasNext, true);
  assert.equal(largeBytes.currentPage, 1);
  assert.equal(largeBytes.totalPages, 4);

  const largeSingleChunk = getChunkPaginationMeta(
    { file_size: 100 * 1024, offset: 0, next_offset: 100 * 1024, eof: true, is_binary: false },
    'bytes',
    131072,
    LINES_CHUNK_LIMIT_DEFAULT
  );
  assert.equal(largeSingleChunk.showPagination, true);
  assert.equal(largeSingleChunk.hasPrev, false);
  assert.equal(largeSingleChunk.hasNext, false);
  assert.equal(largeSingleChunk.totalPages, 1);

  const largeLinesSingleChunk = getChunkPaginationMeta(
    { file_size: 20 * 1024, offset: 1, next_offset: 401, eof: true, is_binary: false },
    'lines',
    BYTES_CHUNK_LIMIT_DEFAULT,
    500
  );
  assert.equal(largeLinesSingleChunk.showPagination, true);
  assert.equal(largeLinesSingleChunk.hasPrev, false);
  assert.equal(largeLinesSingleChunk.hasNext, false);
  assert.equal(largeLinesSingleChunk.rangeStart, 1);
  assert.equal(largeLinesSingleChunk.rangeEnd, 400);
});

test('bytes mode forward, backward, tail-then-prev, and jump navigation stay strictly consistent', () => {
  const fileSize = 204800; // 200 KiB = 3 * 64 KiB + 8 KiB
  const chunk1 = {
    file_size: fileSize,
    offset: 0,
    next_offset: 65536,
    eof: false,
    is_binary: false,
  };
  assert.equal(computePrevChunkTarget(chunk1, 'bytes', 65536, 200, []), null);

  const toChunk2 = computeNextChunkTarget(chunk1, 'bytes', 65536, 200, []);
  assert.deepEqual(toChunk2, {
    cursor: { mode: 'bytes', offset: 65536, startLine: 1, limit: 65536 },
    nextAnchors: [0],
  });

  const chunk4 = {
    file_size: fileSize,
    offset: 196608,
    next_offset: fileSize,
    eof: true,
    is_binary: false,
  };
  assert.equal(computeNextChunkTarget(chunk4, 'bytes', 65536, 200, [0, 65536, 131072]), null);
  const backToChunk3 = computePrevChunkTarget(chunk4, 'bytes', 65536, 200, [0, 65536, 131072]);
  assert.deepEqual(backToChunk3, {
    cursor: { mode: 'bytes', offset: 131072, startLine: 1, limit: 65536 },
    nextAnchors: [0, 65536],
  });

  // Tail jump lands on unaligned offset 139264, walking backwards steps cleanly 4 -> 3 -> 2 -> 1
  const tailCursor = computeTailChunkTarget(fileSize, 65536);
  assert.deepEqual(tailCursor, { mode: 'bytes', offset: 139264, startLine: 1, limit: 65536 });

  const tailSnap = {
    file_size: fileSize,
    offset: 139264,
    next_offset: fileSize,
    eof: true,
    is_binary: false,
  };
  assert.equal(getChunkPaginationMeta(tailSnap, 'bytes', 65536, 200).currentPage, 4);

  const step1 = computePrevChunkTarget(tailSnap, 'bytes', 65536, 200, []);
  assert.equal(step1?.cursor.offset, 73728);
  assert.equal(
    getChunkPaginationMeta(
      { file_size: fileSize, offset: 73728, next_offset: 139264, eof: false, is_binary: false },
      'bytes',
      65536,
      200
    ).currentPage,
    3
  );

  const step2 = computePrevChunkTarget(
    { file_size: fileSize, offset: 73728, next_offset: 139264, eof: false, is_binary: false },
    'bytes',
    65536,
    200,
    []
  );
  assert.equal(step2?.cursor.offset, 8192);
  assert.equal(
    getChunkPaginationMeta(
      { file_size: fileSize, offset: 8192, next_offset: 73728, eof: false, is_binary: false },
      'bytes',
      65536,
      200
    ).currentPage,
    2
  );

  const step3 = computePrevChunkTarget(
    { file_size: fileSize, offset: 8192, next_offset: 73728, eof: false, is_binary: false },
    'bytes',
    65536,
    200,
    []
  );
  assert.equal(step3?.cursor.offset, 0);

  // Page jump clamps to [1, totalPages] and rejects invalid input
  assert.deepEqual(computeJumpChunkTarget(chunk1, 'bytes', 65536, 200, '3'), {
    mode: 'bytes',
    offset: 131072,
    startLine: 1,
    limit: 65536,
  });
  assert.deepEqual(computeJumpChunkTarget(chunk1, 'bytes', 65536, 200, '99'), {
    mode: 'bytes',
    offset: 196608,
    startLine: 1,
    limit: 65536,
  });
  assert.equal(computeJumpChunkTarget(chunk1, 'bytes', 65536, 200, '0'), null);
  assert.equal(computeJumpChunkTarget(chunk1, 'bytes', 65536, 200, 'abc'), null);
});

test('lines mode handles regular chunks, byte-capped short chunks, jumps, and out-of-range offsets', () => {
  const page1 = { file_size: 40000, offset: 1, next_offset: 201, eof: false, is_binary: false };
  const meta1 = getChunkPaginationMeta(page1, 'lines', 65536, 200);
  assert.equal(meta1.effectiveMode, 'lines');
  assert.equal(meta1.hasPrev, false);
  assert.equal(meta1.hasNext, true);
  assert.equal(meta1.rangeStart, 1);
  assert.equal(meta1.rangeEnd, 200);
  assert.equal(meta1.hasLines, true);
  assert.equal(meta1.totalPages, null);

  // Short chunk capped at 512 KiB (only 120 lines returned: 201..320)
  const cappedPage2 = {
    file_size: 900000,
    offset: 201,
    next_offset: 321,
    eof: false,
    is_binary: false,
  };
  const toPage3 = computeNextChunkTarget(cappedPage2, 'lines', 65536, 200, [1]);
  assert.deepEqual(toPage3, {
    cursor: { mode: 'lines', offset: 0, startLine: 321, limit: 200 },
    nextAnchors: [1, 201],
  });

  // Stepping back from 321 returns exact previous anchor 201 instead of 121
  const page3 = { file_size: 900000, offset: 321, next_offset: 521, eof: false, is_binary: false };
  const backToPage2 = computePrevChunkTarget(page3, 'lines', 65536, 200, [1, 201]);
  assert.deepEqual(backToPage2, {
    cursor: { mode: 'lines', offset: 0, startLine: 201, limit: 200 },
    nextAnchors: [1],
  });

  // Direct line jump followed by prev clamps at line 1
  const jumped = computeJumpChunkTarget(page1, 'lines', 65536, 200, '150');
  assert.deepEqual(jumped, { mode: 'lines', offset: 0, startLine: 150, limit: 200 });
  const backFrom150 = computePrevChunkTarget(
    { file_size: 40000, offset: 150, next_offset: 350, eof: false, is_binary: false },
    'lines',
    65536,
    200,
    []
  );
  assert.deepEqual(backFrom150, {
    cursor: { mode: 'lines', offset: 0, startLine: 1, limit: 200 },
    nextAnchors: [],
  });

  // Out-of-range line still keeps pagination visible so user can step back
  const beyondEof = getChunkPaginationMeta(
    { file_size: 40000, offset: 900, next_offset: 900, eof: true, is_binary: false },
    'lines',
    65536,
    200
  );
  assert.equal(beyondEof.showPagination, true);
  assert.equal(beyondEof.hasPrev, true);
  assert.equal(beyondEof.hasNext, false);
  assert.equal(beyondEof.hasLines, false);
  assert.equal(beyondEof.rangeStart, 900);
  assert.equal(beyondEof.rangeEnd, 900);
});

test('binary files force bytes pagination even when requested mode is lines', () => {
  assert.equal(resolveEffectiveReadMode('lines', true), 'bytes');
  const binSnap = { file_size: 200000, offset: 0, next_offset: 65536, eof: false, is_binary: true };
  const meta = getChunkPaginationMeta(binSnap, 'lines', 65536, 200);
  assert.equal(meta.effectiveMode, 'bytes');
  assert.equal(meta.totalPages, 4);

  const next = computeNextChunkTarget(binSnap, 'lines', 65536, 200, []);
  assert.deepEqual(next, {
    cursor: { mode: 'bytes', offset: 65536, startLine: 1, limit: 65536 },
    nextAnchors: [0],
  });

  assert.deepEqual(computeFirstChunkTarget('lines', true, 65536, 200), {
    mode: 'bytes',
    offset: 0,
    startLine: 1,
    limit: 65536,
  });
});

test('buildPreviewLines preserves absolute line numbers in lines mode and trims trailing newline artifact', () => {
  assert.deepEqual(buildPreviewLines('', 'bytes', 0, ''), []);
  assert.deepEqual(buildPreviewLines(undefined, 'lines', 1, ''), []);

  const linesChunk = buildPreviewLines('alpha\nbeta\ngamma\n', 'lines', 201, '');
  assert.deepEqual(linesChunk, [
    { num: 201, text: 'alpha' },
    { num: 202, text: 'beta' },
    { num: 203, text: 'gamma' },
  ]);

  const filtered = buildPreviewLines('alpha\nbeta\ngamma\n', 'lines', 201, 'BET');
  assert.deepEqual(filtered, [{ num: 202, text: 'beta' }]);

  const bytesChunk = buildPreviewLines('part1\npart2', 'bytes', 65536, '');
  assert.deepEqual(bytesChunk, [
    { num: 1, text: 'part1' },
    { num: 2, text: 'part2' },
  ]);
});

test('formatHexAsciiDump renders full 64 KiB and 128 KiB binary chunks without 256-byte truncation', () => {
  const bytes64k = Buffer.alloc(65536, 0x41);
  bytes64k.write('TAIL64K!', 65536 - 8, 'ascii');
  const dump64k = formatHexAsciiDump(bytes64k.toString('hex'), 0, 16);
  assert.ok(dump64k.includes('0000fff0'));
  assert.ok(dump64k.includes('TAIL64K!'));
  assert.ok(!dump64k.includes('more bytes in chunk'));

  const bytes128k = Buffer.alloc(131072, 0x42);
  bytes128k.write('END128K!', 131072 - 8, 'ascii');
  const dump128k = formatHexAsciiDump(bytes128k.toString('hex'), 65536, 16);
  assert.ok(dump128k.startsWith('00010000'));
  assert.ok(dump128k.includes('0002fff0'));
  assert.ok(dump128k.includes('END128K!'));
});
