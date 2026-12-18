import type { ChecksumAlgorithm, FileTransferSettings } from '@/types';

export const MIN_CHUNK_SIZE_KIB = 1;
export const MAX_CHUNK_SIZE_KIB = 1024;
export const DEFAULT_CHUNK_SIZE_KIB = 256;
export const CHUNK_SIZE_PRESETS_KIB = [16, 64, 256, 512, 1024] as const;
export const MIN_CHUNK_MAX_RETRIES = 0;
export const MAX_CHUNK_MAX_RETRIES = 10;
export const DEFAULT_CHUNK_MAX_RETRIES = 3;
export const CHUNK_MAX_RETRIES_PRESETS = [0, 1, 3, 5, 10] as const;
export const TRANSFER_SETTINGS_STORAGE_KEY = 'noone-file-transfer-settings';

export const DEFAULT_TRANSFER_SETTINGS: FileTransferSettings = {
  chunkSizeKiB: DEFAULT_CHUNK_SIZE_KIB,
  chunkMaxRetries: DEFAULT_CHUNK_MAX_RETRIES,
  verifyChecksum: true,
  checksumAlgorithm: 'sha256',
  createParents: true,
  autoSaveBrowserDownloads: true,
};

export function clampChunkSizeKiB(raw: number): number {
  if (!Number.isFinite(raw)) return DEFAULT_CHUNK_SIZE_KIB;
  return Math.min(MAX_CHUNK_SIZE_KIB, Math.max(MIN_CHUNK_SIZE_KIB, Math.round(raw)));
}

export function clampChunkMaxRetries(raw: number): number {
  if (!Number.isFinite(raw)) return DEFAULT_CHUNK_MAX_RETRIES;
  return Math.min(MAX_CHUNK_MAX_RETRIES, Math.max(MIN_CHUNK_MAX_RETRIES, Math.round(raw)));
}

export function chunkSizeBytesFromKiB(kib: number): number {
  return clampChunkSizeKiB(kib) * 1024;
}

export function effectiveChecksumAlgorithm(settings: FileTransferSettings): ChecksumAlgorithm {
  if (!settings.verifyChecksum) return 'none';
  return settings.checksumAlgorithm === 'md5' ? 'md5' : 'sha256';
}

export function normalizeTransferSettings(
  raw: Partial<FileTransferSettings> | null | undefined
): FileTransferSettings {
  if (!raw || typeof raw !== 'object') {
    return { ...DEFAULT_TRANSFER_SETTINGS };
  }
  return {
    chunkSizeKiB:
      typeof raw.chunkSizeKiB === 'number'
        ? clampChunkSizeKiB(raw.chunkSizeKiB)
        : DEFAULT_TRANSFER_SETTINGS.chunkSizeKiB,
    chunkMaxRetries:
      typeof raw.chunkMaxRetries === 'number'
        ? clampChunkMaxRetries(raw.chunkMaxRetries)
        : DEFAULT_TRANSFER_SETTINGS.chunkMaxRetries,
    verifyChecksum:
      typeof raw.verifyChecksum === 'boolean'
        ? raw.verifyChecksum
        : DEFAULT_TRANSFER_SETTINGS.verifyChecksum,
    checksumAlgorithm: raw.checksumAlgorithm === 'md5' ? 'md5' : 'sha256',
    createParents:
      typeof raw.createParents === 'boolean'
        ? raw.createParents
        : DEFAULT_TRANSFER_SETTINGS.createParents,
    autoSaveBrowserDownloads:
      typeof raw.autoSaveBrowserDownloads === 'boolean'
        ? raw.autoSaveBrowserDownloads
        : DEFAULT_TRANSFER_SETTINGS.autoSaveBrowserDownloads,
  };
}

export function loadTransferSettings(): FileTransferSettings {
  try {
    const raw = localStorage.getItem(TRANSFER_SETTINGS_STORAGE_KEY);
    if (!raw) return { ...DEFAULT_TRANSFER_SETTINGS };
    return normalizeTransferSettings(JSON.parse(raw) as Partial<FileTransferSettings>);
  } catch {
    return { ...DEFAULT_TRANSFER_SETTINGS };
  }
}

export function saveTransferSettings(settings: FileTransferSettings): void {
  try {
    localStorage.setItem(
      TRANSFER_SETTINGS_STORAGE_KEY,
      JSON.stringify(normalizeTransferSettings(settings))
    );
  } catch {
    // ignore storage errors
  }
}

export function formatChunkSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '256 KiB';
  if (bytes >= 1024 * 1024 && bytes % (1024 * 1024) === 0) {
    return `${bytes / (1024 * 1024)} MiB`;
  }
  if (bytes >= 1024) {
    const kib = bytes / 1024;
    return Number.isInteger(kib) ? `${kib} KiB` : `${kib.toFixed(1)} KiB`;
  }
  return `${bytes} B`;
}

export function formatTransferSpeed(bytesPerSec: number): string {
  if (!Number.isFinite(bytesPerSec) || bytesPerSec <= 0) return '—';
  if (bytesPerSec >= 1024 * 1024) {
    return `${(bytesPerSec / (1024 * 1024)).toFixed(1)} MiB/s`;
  }
  if (bytesPerSec >= 1024) {
    return `${(bytesPerSec / 1024).toFixed(1)} KiB/s`;
  }
  return `${Math.round(bytesPerSec)} B/s`;
}

export function estimateEtaSeconds(
  transferredBytes: number,
  totalBytes: number,
  speedBytesPerSec: number
): number | null {
  if (
    !Number.isFinite(transferredBytes) ||
    !Number.isFinite(totalBytes) ||
    !Number.isFinite(speedBytesPerSec) ||
    totalBytes <= 0 ||
    speedBytesPerSec <= 0 ||
    transferredBytes >= totalBytes
  ) {
    return null;
  }
  return Math.max(1, Math.ceil((totalBytes - transferredBytes) / speedBytesPerSec));
}

export function isDefaultTransferSettings(settings: FileTransferSettings): boolean {
  const norm = normalizeTransferSettings(settings);
  return (
    norm.chunkSizeKiB === DEFAULT_TRANSFER_SETTINGS.chunkSizeKiB &&
    norm.chunkMaxRetries === DEFAULT_TRANSFER_SETTINGS.chunkMaxRetries &&
    norm.verifyChecksum === DEFAULT_TRANSFER_SETTINGS.verifyChecksum &&
    norm.checksumAlgorithm === DEFAULT_TRANSFER_SETTINGS.checksumAlgorithm &&
    norm.createParents === DEFAULT_TRANSFER_SETTINGS.createParents &&
    norm.autoSaveBrowserDownloads === DEFAULT_TRANSFER_SETTINGS.autoSaveBrowserDownloads
  );
}

export function formatTransferDuration(
  startedAt?: string | null,
  finishedAt?: string | null
): string | null {
  if (!startedAt || !finishedAt) return null;
  const startMs = Date.parse(startedAt);
  const endMs = Date.parse(finishedAt);
  if (Number.isNaN(startMs) || Number.isNaN(endMs) || endMs < startMs) return null;
  const elapsedSec = (endMs - startMs) / 1000;
  if (elapsedSec < 1) return '<1s';
  return formatEta(elapsedSec);
}

export function formatEta(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return '<1s';
  if (seconds < 60) return `${Math.ceil(seconds)}s`;
  const mins = Math.floor(seconds / 60);
  const secs = Math.ceil(seconds % 60);
  if (mins < 60) return `${mins}m ${secs}s`;
  const hrs = Math.floor(mins / 60);
  const remMins = mins % 60;
  return `${hrs}h ${remMins}m`;
}
