import type {
  ChecksumAlgorithm,
  FileTransferSettings,
  RemoteStagingMode,
  SiteTransferPreferences,
  TransferConflictPolicy,
  TransferTransportMode,
} from '@/types';

export const MIN_CHUNK_SIZE_KIB = 1;
export const MAX_CHUNK_SIZE_KIB = 1024;
export const DEFAULT_CHUNK_SIZE_KIB = 256;
export const CHUNK_SIZE_PRESETS_KIB = [16, 64, 256, 512, 1024] as const;

export const MIN_CHUNK_MAX_RETRIES = 0;
export const MAX_CHUNK_MAX_RETRIES = 10;
export const DEFAULT_CHUNK_MAX_RETRIES = 3;
export const CHUNK_MAX_RETRIES_PRESETS = [0, 1, 3, 5, 10] as const;

export const MIN_DELAY_MS = 0;
export const MAX_DELAY_MS = 50000;
export const MIN_RATE_KIBPS = 0;
export const MAX_RATE_KIBPS = 102400;
export const MIN_CONCURRENT_TRANSFERS = 1;
export const MAX_CONCURRENT_TRANSFERS = 8;
export const DEFAULT_CONCURRENT_TRANSFERS = 2;

export const MIN_CHUNK_TIMEOUT_SEC = 5;
export const MAX_CHUNK_TIMEOUT_SEC = 180;
export const DEFAULT_CHUNK_TIMEOUT_SEC = 25;

export const MIN_RETRY_BACKOFF_BASE_MS = 50;
export const MAX_RETRY_BACKOFF_BASE_MS = 10000;
export const DEFAULT_RETRY_BACKOFF_BASE_MS = 400;
export const MIN_RETRY_BACKOFF_MAX_MS = 250;
export const MAX_RETRY_BACKOFF_MAX_MS = 60000;
export const DEFAULT_RETRY_BACKOFF_MAX_MS = 4000;

export const MIN_SEPARATE_HASH_MIB = 1;
export const MAX_SEPARATE_HASH_MIB = 512;
export const DEFAULT_SEPARATE_HASH_MIB = 16;

export const MIN_NODE_AFFINITY_RETRIES = 0;
export const MAX_NODE_AFFINITY_RETRIES = 30;
export const DEFAULT_NODE_AFFINITY_RETRIES = 5;

export const MIN_DIRECT_THRESHOLD_KIB = 0;
export const MAX_DIRECT_THRESHOLD_KIB = 512;

export const TRANSFER_SETTINGS_STORAGE_KEY = 'noone-file-transfer-settings';
export const TRANSFER_SETTINGS_CHANGED_EVENT = 'noone:transfer-settings-changed';

export const DEFAULT_TRANSFER_SETTINGS: FileTransferSettings = {
  chunkSizeKiB: DEFAULT_CHUNK_SIZE_KIB,
  randomChunkSize: false,
  minChunkSizeKiB: 64,
  maxChunkSizeKiB: 256,
  delayEnabled: false,
  minDelayMs: 100,
  maxDelayMs: 500,
  transportMode: 'auto_stream',
  maxRateKiBps: 0,
  maxConcurrentTransfers: DEFAULT_CONCURRENT_TRANSFERS,
  chunkMaxRetries: DEFAULT_CHUNK_MAX_RETRIES,
  chunkTimeoutSec: DEFAULT_CHUNK_TIMEOUT_SEC,
  retryBackoffBaseMs: DEFAULT_RETRY_BACKOFF_BASE_MS,
  retryBackoffMaxMs: DEFAULT_RETRY_BACKOFF_MAX_MS,
  retryBackoffJitter: true,
  adaptiveChunkDowngrade: true,
  verifyChecksum: true,
  checksumAlgorithm: 'sha256',
  verifyPerChunk: false,
  separateHashThresholdMiB: DEFAULT_SEPARATE_HASH_MIB,
  pinUploadEndpoint: true,
  nodeAffinityRetries: DEFAULT_NODE_AFFINITY_RETRIES,
  remoteStagingMode: 'system_tmp',
  remoteTempDir: '',
  directTransferThresholdKiB: 0,
  createParents: true,
  autoSaveBrowserDownloads: true,
  conflictPolicy: 'ask',
  persistPartOnRestart: false,
  preserveMtime: false,
};

function clampInt(raw: number, min: number, max: number, fallback: number): number {
  if (!Number.isFinite(raw)) return fallback;
  return Math.min(max, Math.max(min, Math.round(raw)));
}

export function clampChunkSizeKiB(raw: number): number {
  return clampInt(raw, MIN_CHUNK_SIZE_KIB, MAX_CHUNK_SIZE_KIB, DEFAULT_CHUNK_SIZE_KIB);
}

export function clampChunkMaxRetries(raw: number): number {
  return clampInt(raw, MIN_CHUNK_MAX_RETRIES, MAX_CHUNK_MAX_RETRIES, DEFAULT_CHUNK_MAX_RETRIES);
}

export function clampDelayMs(raw: number, fallback = 0): number {
  return clampInt(raw, MIN_DELAY_MS, MAX_DELAY_MS, fallback);
}

export function clampMaxRateKiBps(raw: number): number {
  return clampInt(raw, MIN_RATE_KIBPS, MAX_RATE_KIBPS, 0);
}

export function clampMaxConcurrentTransfers(raw: number): number {
  return clampInt(
    raw,
    MIN_CONCURRENT_TRANSFERS,
    MAX_CONCURRENT_TRANSFERS,
    DEFAULT_CONCURRENT_TRANSFERS
  );
}

export function clampChunkTimeoutSec(raw: number): number {
  return clampInt(raw, MIN_CHUNK_TIMEOUT_SEC, MAX_CHUNK_TIMEOUT_SEC, DEFAULT_CHUNK_TIMEOUT_SEC);
}

export function clampRetryBackoffBaseMs(raw: number): number {
  return clampInt(
    raw,
    MIN_RETRY_BACKOFF_BASE_MS,
    MAX_RETRY_BACKOFF_BASE_MS,
    DEFAULT_RETRY_BACKOFF_BASE_MS
  );
}

export function clampRetryBackoffMaxMs(raw: number): number {
  return clampInt(
    raw,
    MIN_RETRY_BACKOFF_MAX_MS,
    MAX_RETRY_BACKOFF_MAX_MS,
    DEFAULT_RETRY_BACKOFF_MAX_MS
  );
}

export function clampSeparateHashMiB(raw: number): number {
  return clampInt(raw, MIN_SEPARATE_HASH_MIB, MAX_SEPARATE_HASH_MIB, DEFAULT_SEPARATE_HASH_MIB);
}

export function clampNodeAffinityRetries(raw: number): number {
  return clampInt(
    raw,
    MIN_NODE_AFFINITY_RETRIES,
    MAX_NODE_AFFINITY_RETRIES,
    DEFAULT_NODE_AFFINITY_RETRIES
  );
}

export function clampDirectThresholdKiB(raw: number): number {
  return clampInt(raw, MIN_DIRECT_THRESHOLD_KIB, MAX_DIRECT_THRESHOLD_KIB, 0);
}

export function chunkSizeBytesFromKiB(kib: number): number {
  return clampChunkSizeKiB(kib) * 1024;
}

export function effectiveChecksumAlgorithm(settings: FileTransferSettings): ChecksumAlgorithm {
  if (!settings.verifyChecksum) return 'none';
  return settings.checksumAlgorithm === 'md5' ? 'md5' : 'sha256';
}

export function isEffectiveForceUnary(settings: FileTransferSettings): boolean {
  return (
    settings.transportMode === 'force_unary' ||
    settings.randomChunkSize ||
    settings.delayEnabled ||
    settings.verifyPerChunk ||
    settings.remoteStagingMode !== 'system_tmp'
  );
}

function normalizeTransportMode(raw: unknown): TransferTransportMode {
  return raw === 'force_unary' ? 'force_unary' : 'auto_stream';
}

function normalizeStagingMode(raw: unknown): RemoteStagingMode {
  if (raw === 'target_dir' || raw === 'custom_dir' || raw === 'in_place') {
    return raw;
  }
  return 'system_tmp';
}

function normalizeConflictPolicy(raw: unknown): TransferConflictPolicy {
  if (raw === 'overwrite' || raw === 'skip' || raw === 'rename') {
    return raw;
  }
  return 'ask';
}

export function normalizeTransferSettings(
  raw: Partial<FileTransferSettings> | null | undefined
): FileTransferSettings {
  if (!raw || typeof raw !== 'object') {
    return { ...DEFAULT_TRANSFER_SETTINGS };
  }
  const minChunkSizeKiB =
    typeof raw.minChunkSizeKiB === 'number'
      ? clampChunkSizeKiB(raw.minChunkSizeKiB)
      : DEFAULT_TRANSFER_SETTINGS.minChunkSizeKiB;
  const maxChunkSizeKiB = Math.max(
    minChunkSizeKiB,
    typeof raw.maxChunkSizeKiB === 'number'
      ? clampChunkSizeKiB(raw.maxChunkSizeKiB)
      : DEFAULT_TRANSFER_SETTINGS.maxChunkSizeKiB
  );
  const minDelayMs =
    typeof raw.minDelayMs === 'number'
      ? clampDelayMs(raw.minDelayMs, DEFAULT_TRANSFER_SETTINGS.minDelayMs)
      : DEFAULT_TRANSFER_SETTINGS.minDelayMs;
  const maxDelayMs = Math.max(
    minDelayMs,
    typeof raw.maxDelayMs === 'number'
      ? clampDelayMs(raw.maxDelayMs, DEFAULT_TRANSFER_SETTINGS.maxDelayMs)
      : DEFAULT_TRANSFER_SETTINGS.maxDelayMs
  );
  const retryBackoffBaseMs =
    typeof raw.retryBackoffBaseMs === 'number'
      ? clampRetryBackoffBaseMs(raw.retryBackoffBaseMs)
      : DEFAULT_TRANSFER_SETTINGS.retryBackoffBaseMs;
  const retryBackoffMaxMs = Math.max(
    retryBackoffBaseMs,
    typeof raw.retryBackoffMaxMs === 'number'
      ? clampRetryBackoffMaxMs(raw.retryBackoffMaxMs)
      : DEFAULT_TRANSFER_SETTINGS.retryBackoffMaxMs
  );

  return {
    chunkSizeKiB:
      typeof raw.chunkSizeKiB === 'number'
        ? clampChunkSizeKiB(raw.chunkSizeKiB)
        : DEFAULT_TRANSFER_SETTINGS.chunkSizeKiB,
    randomChunkSize:
      typeof raw.randomChunkSize === 'boolean'
        ? raw.randomChunkSize
        : DEFAULT_TRANSFER_SETTINGS.randomChunkSize,
    minChunkSizeKiB,
    maxChunkSizeKiB,
    delayEnabled:
      typeof raw.delayEnabled === 'boolean'
        ? raw.delayEnabled
        : DEFAULT_TRANSFER_SETTINGS.delayEnabled,
    minDelayMs,
    maxDelayMs,
    transportMode: normalizeTransportMode(raw.transportMode),
    maxRateKiBps:
      typeof raw.maxRateKiBps === 'number'
        ? clampMaxRateKiBps(raw.maxRateKiBps)
        : DEFAULT_TRANSFER_SETTINGS.maxRateKiBps,
    maxConcurrentTransfers:
      typeof raw.maxConcurrentTransfers === 'number'
        ? clampMaxConcurrentTransfers(raw.maxConcurrentTransfers)
        : DEFAULT_TRANSFER_SETTINGS.maxConcurrentTransfers,
    chunkMaxRetries:
      typeof raw.chunkMaxRetries === 'number'
        ? clampChunkMaxRetries(raw.chunkMaxRetries)
        : DEFAULT_TRANSFER_SETTINGS.chunkMaxRetries,
    chunkTimeoutSec:
      typeof raw.chunkTimeoutSec === 'number'
        ? clampChunkTimeoutSec(raw.chunkTimeoutSec)
        : DEFAULT_TRANSFER_SETTINGS.chunkTimeoutSec,
    retryBackoffBaseMs,
    retryBackoffMaxMs,
    retryBackoffJitter:
      typeof raw.retryBackoffJitter === 'boolean'
        ? raw.retryBackoffJitter
        : DEFAULT_TRANSFER_SETTINGS.retryBackoffJitter,
    adaptiveChunkDowngrade:
      typeof raw.adaptiveChunkDowngrade === 'boolean'
        ? raw.adaptiveChunkDowngrade
        : DEFAULT_TRANSFER_SETTINGS.adaptiveChunkDowngrade,
    verifyChecksum:
      typeof raw.verifyChecksum === 'boolean'
        ? raw.verifyChecksum
        : DEFAULT_TRANSFER_SETTINGS.verifyChecksum,
    checksumAlgorithm: raw.checksumAlgorithm === 'md5' ? 'md5' : 'sha256',
    verifyPerChunk:
      typeof raw.verifyPerChunk === 'boolean'
        ? raw.verifyPerChunk
        : DEFAULT_TRANSFER_SETTINGS.verifyPerChunk,
    separateHashThresholdMiB:
      typeof raw.separateHashThresholdMiB === 'number'
        ? clampSeparateHashMiB(raw.separateHashThresholdMiB)
        : DEFAULT_TRANSFER_SETTINGS.separateHashThresholdMiB,
    pinUploadEndpoint:
      typeof raw.pinUploadEndpoint === 'boolean'
        ? raw.pinUploadEndpoint
        : DEFAULT_TRANSFER_SETTINGS.pinUploadEndpoint,
    nodeAffinityRetries:
      typeof raw.nodeAffinityRetries === 'number'
        ? clampNodeAffinityRetries(raw.nodeAffinityRetries)
        : DEFAULT_TRANSFER_SETTINGS.nodeAffinityRetries,
    remoteStagingMode: normalizeStagingMode(raw.remoteStagingMode),
    remoteTempDir: typeof raw.remoteTempDir === 'string' ? raw.remoteTempDir : '',
    directTransferThresholdKiB:
      typeof raw.directTransferThresholdKiB === 'number'
        ? clampDirectThresholdKiB(raw.directTransferThresholdKiB)
        : DEFAULT_TRANSFER_SETTINGS.directTransferThresholdKiB,
    createParents:
      typeof raw.createParents === 'boolean'
        ? raw.createParents
        : DEFAULT_TRANSFER_SETTINGS.createParents,
    autoSaveBrowserDownloads:
      typeof raw.autoSaveBrowserDownloads === 'boolean'
        ? raw.autoSaveBrowserDownloads
        : DEFAULT_TRANSFER_SETTINGS.autoSaveBrowserDownloads,
    conflictPolicy: normalizeConflictPolicy(raw.conflictPolicy),
    persistPartOnRestart:
      typeof raw.persistPartOnRestart === 'boolean'
        ? raw.persistPartOnRestart
        : DEFAULT_TRANSFER_SETTINGS.persistPartOnRestart,
    preserveMtime:
      typeof raw.preserveMtime === 'boolean'
        ? raw.preserveMtime
        : DEFAULT_TRANSFER_SETTINGS.preserveMtime,
  };
}

export function resolveEffectiveSiteTransferSettings(
  globalSettings: FileTransferSettings,
  siteTransferPrefs?: SiteTransferPreferences | null
): FileTransferSettings {
  const base = normalizeTransferSettings(globalSettings);
  if (!siteTransferPrefs || !siteTransferPrefs.enabled) {
    return base;
  }
  const patch: Partial<FileTransferSettings> = {};
  if (siteTransferPrefs.chunk_size_kib !== undefined) {
    patch.chunkSizeKiB = siteTransferPrefs.chunk_size_kib;
  }
  if (siteTransferPrefs.random_chunk_size !== undefined) {
    patch.randomChunkSize = siteTransferPrefs.random_chunk_size;
  }
  if (siteTransferPrefs.min_chunk_size_kib !== undefined) {
    patch.minChunkSizeKiB = siteTransferPrefs.min_chunk_size_kib;
  }
  if (siteTransferPrefs.max_chunk_size_kib !== undefined) {
    patch.maxChunkSizeKiB = siteTransferPrefs.max_chunk_size_kib;
  }
  if (siteTransferPrefs.delay_enabled !== undefined) {
    patch.delayEnabled = siteTransferPrefs.delay_enabled;
  }
  if (siteTransferPrefs.min_delay_ms !== undefined) {
    patch.minDelayMs = siteTransferPrefs.min_delay_ms;
  }
  if (siteTransferPrefs.max_delay_ms !== undefined) {
    patch.maxDelayMs = siteTransferPrefs.max_delay_ms;
  }
  if (siteTransferPrefs.transport_mode !== undefined) {
    patch.transportMode = siteTransferPrefs.transport_mode;
  }
  if (siteTransferPrefs.max_rate_kibps !== undefined) {
    patch.maxRateKiBps = siteTransferPrefs.max_rate_kibps;
  }
  if (siteTransferPrefs.max_concurrent_transfers !== undefined) {
    patch.maxConcurrentTransfers = siteTransferPrefs.max_concurrent_transfers;
  }
  if (siteTransferPrefs.checksum_algorithm !== undefined) {
    if (siteTransferPrefs.checksum_algorithm === 'none') {
      patch.verifyChecksum = false;
    } else {
      patch.verifyChecksum = true;
      patch.checksumAlgorithm = siteTransferPrefs.checksum_algorithm === 'md5' ? 'md5' : 'sha256';
    }
  }
  if (siteTransferPrefs.verify_per_chunk !== undefined) {
    patch.verifyPerChunk = siteTransferPrefs.verify_per_chunk;
  }
  if (siteTransferPrefs.separate_hash_threshold_mib !== undefined) {
    patch.separateHashThresholdMiB = siteTransferPrefs.separate_hash_threshold_mib;
  }
  if (siteTransferPrefs.chunk_max_retries !== undefined) {
    patch.chunkMaxRetries = siteTransferPrefs.chunk_max_retries;
  }
  if (siteTransferPrefs.chunk_timeout_sec !== undefined) {
    patch.chunkTimeoutSec = siteTransferPrefs.chunk_timeout_sec;
  }
  if (siteTransferPrefs.retry_backoff_base_ms !== undefined) {
    patch.retryBackoffBaseMs = siteTransferPrefs.retry_backoff_base_ms;
  }
  if (siteTransferPrefs.retry_backoff_max_ms !== undefined) {
    patch.retryBackoffMaxMs = siteTransferPrefs.retry_backoff_max_ms;
  }
  if (siteTransferPrefs.retry_backoff_jitter !== undefined) {
    patch.retryBackoffJitter = siteTransferPrefs.retry_backoff_jitter;
  }
  if (siteTransferPrefs.adaptive_chunk_downgrade !== undefined) {
    patch.adaptiveChunkDowngrade = siteTransferPrefs.adaptive_chunk_downgrade;
  }
  if (siteTransferPrefs.pin_upload_endpoint !== undefined) {
    patch.pinUploadEndpoint = siteTransferPrefs.pin_upload_endpoint;
  }
  if (siteTransferPrefs.node_affinity_retries !== undefined) {
    patch.nodeAffinityRetries = siteTransferPrefs.node_affinity_retries;
  }
  if (siteTransferPrefs.remote_staging_mode !== undefined) {
    patch.remoteStagingMode = siteTransferPrefs.remote_staging_mode;
  }
  if (siteTransferPrefs.remote_temp_dir !== undefined) {
    patch.remoteTempDir = siteTransferPrefs.remote_temp_dir;
  }
  if (siteTransferPrefs.direct_transfer_threshold_kib !== undefined) {
    patch.directTransferThresholdKiB = siteTransferPrefs.direct_transfer_threshold_kib;
  }
  if (siteTransferPrefs.conflict_policy !== undefined) {
    patch.conflictPolicy = siteTransferPrefs.conflict_policy;
  }
  if (siteTransferPrefs.persist_part_on_restart !== undefined) {
    patch.persistPartOnRestart = siteTransferPrefs.persist_part_on_restart;
  }
  if (siteTransferPrefs.preserve_mtime !== undefined) {
    patch.preserveMtime = siteTransferPrefs.preserve_mtime;
  }
  return normalizeTransferSettings({ ...base, ...patch });
}

export function toSiteTransferPreferences(
  settings: FileTransferSettings,
  enabled: boolean
): SiteTransferPreferences {
  const norm = normalizeTransferSettings(settings);
  return {
    enabled,
    chunk_size_kib: norm.chunkSizeKiB,
    random_chunk_size: norm.randomChunkSize,
    min_chunk_size_kib: norm.minChunkSizeKiB,
    max_chunk_size_kib: norm.maxChunkSizeKiB,
    delay_enabled: norm.delayEnabled,
    min_delay_ms: norm.minDelayMs,
    max_delay_ms: norm.maxDelayMs,
    transport_mode: norm.transportMode,
    max_rate_kibps: norm.maxRateKiBps,
    max_concurrent_transfers: norm.maxConcurrentTransfers,
    checksum_algorithm: effectiveChecksumAlgorithm(norm),
    verify_per_chunk: norm.verifyPerChunk,
    separate_hash_threshold_mib: norm.separateHashThresholdMiB,
    chunk_max_retries: norm.chunkMaxRetries,
    chunk_timeout_sec: norm.chunkTimeoutSec,
    retry_backoff_base_ms: norm.retryBackoffBaseMs,
    retry_backoff_max_ms: norm.retryBackoffMaxMs,
    retry_backoff_jitter: norm.retryBackoffJitter,
    adaptive_chunk_downgrade: norm.adaptiveChunkDowngrade,
    pin_upload_endpoint: norm.pinUploadEndpoint,
    node_affinity_retries: norm.nodeAffinityRetries,
    remote_staging_mode: norm.remoteStagingMode,
    remote_temp_dir: norm.remoteTempDir.trim(),
    direct_transfer_threshold_kib: norm.directTransferThresholdKiB,
    conflict_policy: norm.conflictPolicy,
    persist_part_on_restart: norm.persistPartOnRestart,
    preserve_mtime: norm.preserveMtime,
  };
}

export interface TransferWireOptions {
  chunk_size: number;
  random_chunk_size?: boolean;
  min_chunk_size?: number;
  max_chunk_size?: number;
  delay_enabled?: boolean;
  min_delay_ms?: number;
  max_delay_ms?: number;
  transport_mode?: TransferTransportMode;
  max_rate_kibps?: number;
  chunk_max_retries: number;
  chunk_timeout_ms?: number;
  retry_backoff_base_ms?: number;
  retry_backoff_max_ms?: number;
  retry_backoff_jitter?: boolean;
  adaptive_chunk_downgrade?: boolean;
  pin_upload_endpoint?: boolean;
  node_affinity_retries?: number;
  remote_staging_mode?: RemoteStagingMode;
  remote_temp_dir?: string;
  direct_transfer_threshold_bytes?: number;
  conflict_policy?: TransferConflictPolicy;
  persist_part_on_restart?: boolean;
  preserve_mtime?: boolean;
  source_mtime?: number;
  checksum_algorithm: ChecksumAlgorithm;
  verify_checksum: boolean;
  verify_per_chunk?: boolean;
  separate_hash_threshold_bytes?: number;
}

export function buildTransferWireOptions(
  settings: FileTransferSettings,
  extras?: {
    conflictPolicy?: TransferConflictPolicy;
    sourceMtimeSec?: number;
    includeUploadOnly?: boolean;
  }
): TransferWireOptions {
  const norm = normalizeTransferSettings(settings);
  const wire: TransferWireOptions = {
    chunk_size: chunkSizeBytesFromKiB(norm.chunkSizeKiB),
    random_chunk_size: norm.randomChunkSize,
    min_chunk_size: chunkSizeBytesFromKiB(norm.minChunkSizeKiB),
    max_chunk_size: chunkSizeBytesFromKiB(norm.maxChunkSizeKiB),
    delay_enabled: norm.delayEnabled,
    min_delay_ms: norm.minDelayMs,
    max_delay_ms: norm.maxDelayMs,
    transport_mode: norm.transportMode,
    max_rate_kibps: norm.maxRateKiBps,
    chunk_max_retries: clampChunkMaxRetries(norm.chunkMaxRetries),
    chunk_timeout_ms: norm.chunkTimeoutSec * 1000,
    retry_backoff_base_ms: norm.retryBackoffBaseMs,
    retry_backoff_max_ms: norm.retryBackoffMaxMs,
    retry_backoff_jitter: norm.retryBackoffJitter,
    adaptive_chunk_downgrade: norm.adaptiveChunkDowngrade,
    checksum_algorithm: effectiveChecksumAlgorithm(norm),
    verify_checksum: norm.verifyChecksum,
    verify_per_chunk: norm.verifyPerChunk,
    separate_hash_threshold_bytes: norm.separateHashThresholdMiB * 1024 * 1024,
    conflict_policy: extras?.conflictPolicy ?? norm.conflictPolicy,
    persist_part_on_restart: norm.persistPartOnRestart,
    preserve_mtime: norm.preserveMtime,
  };
  if (extras?.includeUploadOnly) {
    wire.pin_upload_endpoint = norm.pinUploadEndpoint;
    wire.node_affinity_retries = norm.nodeAffinityRetries;
    wire.remote_staging_mode = norm.remoteStagingMode;
    if (norm.remoteStagingMode === 'custom_dir' && norm.remoteTempDir.trim()) {
      wire.remote_temp_dir = norm.remoteTempDir.trim();
    }
    wire.direct_transfer_threshold_bytes = norm.directTransferThresholdKiB * 1024;
    if (norm.preserveMtime && extras.sourceMtimeSec && extras.sourceMtimeSec > 0) {
      wire.source_mtime = Math.floor(extras.sourceMtimeSec);
    }
  }
  return wire;
}

export function estimateChunkCountRange(
  totalBytes: number,
  settings: FileTransferSettings,
  splitCapBytes = 0
): { minChunks: number; maxChunks: number } {
  if (!Number.isFinite(totalBytes) || totalBytes <= 0) {
    return { minChunks: 1, maxChunks: 1 };
  }
  if (
    settings.directTransferThresholdKiB > 0 &&
    totalBytes <= settings.directTransferThresholdKiB * 1024
  ) {
    return { minChunks: 1, maxChunks: 1 };
  }
  const applyCap = (bytes: number) =>
    splitCapBytes > 0 && bytes > splitCapBytes ? splitCapBytes : bytes;
  if (settings.randomChunkSize) {
    const hi = Math.max(1024, applyCap(settings.maxChunkSizeKiB * 1024));
    const lo = Math.max(1024, Math.min(hi, applyCap(settings.minChunkSizeKiB * 1024)));
    return {
      minChunks: Math.max(1, Math.ceil(totalBytes / hi)),
      maxChunks: Math.max(1, Math.ceil(totalBytes / lo)),
    };
  }
  const fixed = Math.max(1024, applyCap(settings.chunkSizeKiB * 1024));
  const count = Math.max(1, Math.ceil(totalBytes / fixed));
  return { minChunks: count, maxChunks: count };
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
    if (typeof window !== 'undefined' && typeof window.dispatchEvent === 'function') {
      window.dispatchEvent(new Event(TRANSFER_SETTINGS_CHANGED_EVENT));
    }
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

export function formatChunkRange(minBytes: number, maxBytes: number): string {
  return `${formatChunkSize(minBytes)}~${formatChunkSize(maxBytes)}`;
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
    norm.randomChunkSize === DEFAULT_TRANSFER_SETTINGS.randomChunkSize &&
    norm.minChunkSizeKiB === DEFAULT_TRANSFER_SETTINGS.minChunkSizeKiB &&
    norm.maxChunkSizeKiB === DEFAULT_TRANSFER_SETTINGS.maxChunkSizeKiB &&
    norm.delayEnabled === DEFAULT_TRANSFER_SETTINGS.delayEnabled &&
    norm.minDelayMs === DEFAULT_TRANSFER_SETTINGS.minDelayMs &&
    norm.maxDelayMs === DEFAULT_TRANSFER_SETTINGS.maxDelayMs &&
    norm.transportMode === DEFAULT_TRANSFER_SETTINGS.transportMode &&
    norm.maxRateKiBps === DEFAULT_TRANSFER_SETTINGS.maxRateKiBps &&
    norm.maxConcurrentTransfers === DEFAULT_TRANSFER_SETTINGS.maxConcurrentTransfers &&
    norm.chunkMaxRetries === DEFAULT_TRANSFER_SETTINGS.chunkMaxRetries &&
    norm.chunkTimeoutSec === DEFAULT_TRANSFER_SETTINGS.chunkTimeoutSec &&
    norm.retryBackoffBaseMs === DEFAULT_TRANSFER_SETTINGS.retryBackoffBaseMs &&
    norm.retryBackoffMaxMs === DEFAULT_TRANSFER_SETTINGS.retryBackoffMaxMs &&
    norm.retryBackoffJitter === DEFAULT_TRANSFER_SETTINGS.retryBackoffJitter &&
    norm.adaptiveChunkDowngrade === DEFAULT_TRANSFER_SETTINGS.adaptiveChunkDowngrade &&
    norm.verifyChecksum === DEFAULT_TRANSFER_SETTINGS.verifyChecksum &&
    norm.checksumAlgorithm === DEFAULT_TRANSFER_SETTINGS.checksumAlgorithm &&
    norm.verifyPerChunk === DEFAULT_TRANSFER_SETTINGS.verifyPerChunk &&
    norm.separateHashThresholdMiB === DEFAULT_TRANSFER_SETTINGS.separateHashThresholdMiB &&
    norm.pinUploadEndpoint === DEFAULT_TRANSFER_SETTINGS.pinUploadEndpoint &&
    norm.nodeAffinityRetries === DEFAULT_TRANSFER_SETTINGS.nodeAffinityRetries &&
    norm.remoteStagingMode === DEFAULT_TRANSFER_SETTINGS.remoteStagingMode &&
    norm.remoteTempDir === DEFAULT_TRANSFER_SETTINGS.remoteTempDir &&
    norm.directTransferThresholdKiB === DEFAULT_TRANSFER_SETTINGS.directTransferThresholdKiB &&
    norm.createParents === DEFAULT_TRANSFER_SETTINGS.createParents &&
    norm.autoSaveBrowserDownloads === DEFAULT_TRANSFER_SETTINGS.autoSaveBrowserDownloads &&
    norm.conflictPolicy === DEFAULT_TRANSFER_SETTINGS.conflictPolicy &&
    norm.persistPartOnRestart === DEFAULT_TRANSFER_SETTINGS.persistPartOnRestart &&
    norm.preserveMtime === DEFAULT_TRANSFER_SETTINGS.preserveMtime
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
