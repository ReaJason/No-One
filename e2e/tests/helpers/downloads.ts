import type { Download } from '@playwright/test';
import fs from 'node:fs';

export async function readDownloadBuffer(download: Download): Promise<Buffer> {
  const downloadPath = await download.path();
  if (downloadPath) {
    return fs.readFileSync(downloadPath);
  }
  const stream = await download.createReadStream();
  if (!stream) {
    throw new Error('download stream and path both unavailable');
  }
  const chunks: Buffer[] = [];
  for await (const chunk of stream) {
    chunks.push(Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk));
  }
  return Buffer.concat(chunks);
}
