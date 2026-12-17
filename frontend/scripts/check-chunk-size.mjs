import { readdirSync, statSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const MAX_CHUNK_BYTES = 500_000;
const assetsDir = fileURLToPath(new URL('../dist/assets', import.meta.url));
const chunks = readdirSync(assetsDir)
  .filter((file) => file.endsWith('.js'))
  .map((file) => ({
    file,
    bytes: statSync(path.join(assetsDir, file)).size,
  }))
  .sort((left, right) => right.bytes - left.bytes);

if (chunks.length === 0) {
  throw new Error('No JavaScript chunks found in frontend/dist/assets');
}

const oversized = chunks.filter((chunk) => chunk.bytes > MAX_CHUNK_BYTES);
if (oversized.length > 0) {
  for (const chunk of oversized) {
    console.error(`${chunk.file}: ${chunk.bytes} bytes exceeds the 500000-byte budget`);
  }
  process.exitCode = 1;
} else {
  const largest = chunks[0];
  console.log(
    `Chunk size budget passed: ${largest.file} is ${(largest.bytes / 1000).toFixed(2)} kB`
  );
}
