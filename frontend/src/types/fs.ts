export interface FsEntry {
  name: string;
  path: string;
  type: 'dir' | 'file' | 'symlink' | 'other';
  size: number;
  mtime: number;
  readable: boolean;
  writable: boolean;
  executable?: boolean;
  mode?: number;
  atime?: number;
  symlink_target?: string;
}

export interface FsSetAttributesResponse {
  resolved_path: string;
  mode: number;
  mtime: number;
  atime: number;
}

export interface FsListResponse {
  resolved_path: string;
  parent_path: string;
  total: number;
  page: number;
  page_size: number;
  has_more: boolean;
  entries: FsEntry[];
}

export interface FsReadResponse {
  resolved_path: string;
  file_size: number;
  offset: number;
  next_offset: number;
  eof: boolean;
  is_binary: boolean;
  encoding: string;
  content_text?: string;
  content_hex?: string;
  bytes_read: number;
}

export interface FsWriteResponse {
  resolved_path: string;
  bytes_written: number;
  mtime: number;
}

export type ChecksumAlgorithm = 'sha256' | 'md5' | 'none';

export type TransferDirection = 'upload' | 'download';

export type TransferDestination = 'remote' | 'workspace' | 'browser';

export type TransferStatus = 'queued' | 'running' | 'completed' | 'failed' | 'canceled';

export interface FileTransferSettings {
  chunkSizeKiB: number;
  chunkMaxRetries: number;
  verifyChecksum: boolean;
  checksumAlgorithm: 'sha256' | 'md5';
  createParents: boolean;
  autoSaveBrowserDownloads: boolean;
}

export interface FileTransferTask {
  id: string;
  site_id: string;
  site_name?: string;
  direction: TransferDirection;
  destination: TransferDestination;
  status: TransferStatus;
  file_name: string;
  remote_path: string;
  resolved_remote_path?: string;
  local_path?: string;
  save_as?: string;
  create_parents?: boolean;
  overwrite?: boolean;
  chunk_size: number;
  chunk_max_retries?: number;
  checksum_algorithm: ChecksumAlgorithm;
  verify_checksum: boolean;
  checksum?: string;
  sha256?: string;
  md5?: string;
  checksum_verified: boolean;
  total_bytes: number;
  transferred_bytes: number;
  total_chunks: number;
  completed_chunks: number;
  speed_bytes_per_sec: number;
  error_code?: string;
  error_message?: string;
  artifact_available: boolean;
  can_retry: boolean;
  resumable?: boolean;
  resume_offset?: number;
  retry_count?: number;
  created_at: string;
  started_at?: string;
  finished_at?: string;
  updated_at: string;
}

export interface FileTransferSummary {
  total: number;
  active: number;
  queued: number;
  running: number;
  completed: number;
  failed: number;
  canceled: number;
}

export interface FileTransferListResponse {
  transfers: FileTransferTask[];
  summary: FileTransferSummary;
}

export interface FsUploadResponse {
  resolved_path: string;
  received_bytes: number;
  sha256?: string;
  md5?: string;
  checksum_algorithm?: ChecksumAlgorithm;
  checksum?: string;
  checksum_verified?: boolean;
  chunks: number;
}

export interface FsDownloadResponse {
  resolved_path: string;
  local_path: string;
  file_size: number;
  mtime: number;
  sha256?: string;
  md5?: string;
  checksum_algorithm?: ChecksumAlgorithm;
  checksum?: string;
  checksum_verified?: boolean;
  chunks: number;
}

export interface FsDeleteResponse {
  resolved_path: string;
  deleted_count: number;
}

export interface FsMkdirResponse {
  resolved_path: string;
}

export interface FsRenameResponse {
  resolved_path: string;
}

export interface FsCopyRequest {
  path: string;
  new_path: string;
  overwrite?: boolean;
  recursive?: boolean;
  create_parents?: boolean;
}

export interface FsCopyResponse {
  resolved_path: string;
  copied_files: number;
  copied_dirs: number;
  bytes_copied: number;
}

export interface FsArchiveRequest {
  paths: string[];
  output: string;
  format?: 'zip';
  level?: number;
  password?: string;
  overwrite?: boolean;
  include_root?: boolean;
}

export interface FsArchiveResponse {
  archive: string;
  format: string;
  files: number;
  directories: number;
  skipped: number;
  size: number;
  sha256: string;
  duration_ms: number;
  encrypted?: boolean;
  warnings?: string[];
}

export interface FsArchiveEntry {
  name: string;
  type: string;
  size: number;
  compressed_size: number;
  mtime: number;
  crc32: string;
  method: string;
  mode: number;
  symlink_target?: string;
  unsafe_reason?: string;
  encrypted?: boolean;
}

export interface FsArchiveListRequest {
  archive: string;
  format?: 'zip';
  page?: number;
  page_size?: number;
  filter?: string;
  password?: string;
}

export interface FsArchiveListResponse {
  archive: string;
  format: string;
  size: number;
  total_entries: number;
  filtered_entries: number;
  files: number;
  directories: number;
  symlinks: number;
  total_uncompressed_bytes: number;
  safe: boolean;
  violation_count: number;
  first_violation?: string;
  page: number;
  page_size: number;
  has_more: boolean;
  entries: FsArchiveEntry[];
}

export interface FsArchiveExtractRequest {
  archive: string;
  output: string;
  format?: 'zip';
  overwrite?: boolean;
  max_files?: number;
  max_total_bytes?: number;
  password?: string;
}

export interface FsArchiveExtractResponse {
  archive: string;
  output: string;
  format: string;
  files: number;
  directories: number;
  symlinks: number;
  bytes_extracted: number;
  duration_ms: number;
}

export type FileManagerSubView = 'browser' | 'transfers';

export interface CachedFSDirEntry {
  site_id: string;
  path_key: string;
  resolved_path: string;
  cached_at: string;
  listing: FsListResponse;
}

export interface CachedFSFileEntry {
  id: string;
  site_id: string;
  path_key: string;
  resolved_path: string;
  mode: string;
  offset: number;
  start_line: number;
  chunk_limit: number;
  file_size: number;
  is_binary: boolean;
  cached_at: string;
  response?: FsReadResponse;
}
