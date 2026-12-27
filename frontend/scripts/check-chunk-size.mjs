import { readFileSync, readdirSync, statSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const MAX_CHUNK_BYTES = 500_000;
const FORBIDDEN_BOOT_PRELOAD_PREFIXES = ['i18n-en-', 'i18n-zh-', 'zh-segmenter-'];
const distDir = fileURLToPath(new URL('../dist', import.meta.url));
const assetsDir = path.join(distDir, 'assets');
const indexHtmlPath = path.join(distDir, 'index.html');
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

const indexHtml = readFileSync(indexHtmlPath, 'utf8');
const bootAssetMatches = [...indexHtml.matchAll(/(?:href|src)="\/assets\/([^"]+\.js)"/g)].map(
  (match) => match[1]
);
const bootAssets = [...new Set(bootAssetMatches)];
const forbiddenBootAssets = bootAssets.filter((asset) =>
  FORBIDDEN_BOOT_PRELOAD_PREFIXES.some((prefix) => asset.startsWith(prefix))
);

if (forbiddenBootAssets.length > 0) {
  for (const asset of forbiddenBootAssets) {
    console.error(
      `Forbidden lazy chunk preloaded on boot in frontend/dist/index.html: /assets/${asset}`
    );
  }
  process.exitCode = 1;
} else {
  const totalBootBytes = bootAssets.reduce(
    (sum, asset) => sum + statSync(path.join(assetsDir, asset)).size,
    0
  );
  console.log(
    `Boot preload check passed: ${bootAssets.length} JS chunks totaling ${(totalBootBytes / 1024).toFixed(1)} KiB (i18n-en, i18n-zh, zh-segmenter deferred)`
  );
}
