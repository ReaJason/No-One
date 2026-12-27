import { getRemoteBaseName } from '../components/file-manager/pathUtils.ts';
import { ApiError } from '../lib/errors.ts';
import type { SaveFileResult } from '../lib/saveFile.ts';
import type { ApiTransport } from './transport.ts';
import type {
  CachedFSDirEntry,
  CachedFSFileEntry,
  ChecksumAlgorithm,
  FileTransferListResponse,
  FileTransferTask,
  FsArchiveExtractRequest,
  FsArchiveExtractResponse,
  FsArchiveListRequest,
  FsArchiveListResponse,
  FsArchiveRequest,
  FsArchiveResponse,
  FsCopyRequest,
  FsCopyResponse,
  FsDeleteResponse,
  FsDownloadResponse,
  FsListResponse,
  FsMkdirResponse,
  FsReadResponse,
  FsRenameResponse,
  FsSetAttributesResponse,
  FsUploadResponse,
  FsWriteResponse,
  TransferDestination,
} from '../types.ts';

async function fetchSiteFileBlob(
  t: ApiTransport,
  siteId: string,
  remotePath: string
): Promise<{ blob: Blob; filename: string; contentType?: string }> {
  const q = new URLSearchParams({ path: remotePath });
  const { blob, headers } = await t.reqBlobResponse(
    t.sitePath(siteId, `/files/download?${q.toString()}`)
  );
  return {
    blob,
    filename: getRemoteBaseName(remotePath),
    contentType: headers.get('content-type') || undefined,
  };
}

export function createFilesApi(t: ApiTransport) {
  return {
    fileList: (
      siteId: string,
      params: {
        path?: string;
        page?: number;
        page_size?: number;
        sort?: string;
        order?: string;
        include_attributes?: boolean;
      },
      signal?: AbortSignal
    ) => {
      const q = new URLSearchParams();
      if (params.path) q.set('path', params.path);
      if (params.page) q.set('page', String(params.page));
      if (params.page_size) q.set('page_size', String(params.page_size));
      if (params.sort) q.set('sort', params.sort);
      if (params.order) q.set('order', params.order);
      if (params.include_attributes) q.set('include_attributes', '1');
      return t.req<FsListResponse>(
        t.sitePath(siteId, `/files/list?${q.toString()}`),
        signal ? { signal } : undefined
      );
    },
    fileRead: (
      siteId: string,
      params: {
        path: string;
        mode?: 'bytes' | 'lines';
        offset?: number;
        start_line?: number;
        limit?: number;
      }
    ) => {
      const q = new URLSearchParams();
      q.set('path', params.path);
      if (params.mode) q.set('mode', params.mode);
      if (params.offset !== undefined) q.set('offset', String(params.offset));
      if (params.start_line !== undefined) q.set('start_line', String(params.start_line));
      if (params.limit !== undefined) q.set('limit', String(params.limit));
      return t.req<FsReadResponse>(t.sitePath(siteId, `/files/read?${q.toString()}`));
    },
    fileWrite: (
      siteId: string,
      body: { path: string; content: string; create_parents?: boolean; overwrite?: boolean }
    ) =>
      t.req<FsWriteResponse>(t.sitePath(siteId, '/files/write'), {
        method: 'POST',
        body: JSON.stringify(body),
      }),
    fileUpload: (
      siteId: string,
      remotePath: string,
      file: File,
      createParents = true,
      onProgress?: (loaded: number, total: number) => void,
      options?: { overwrite?: boolean; signal?: AbortSignal }
    ): Promise<FsUploadResponse> => {
      const fd = new FormData();
      fd.append('path', remotePath);
      fd.append('create_parents', createParents ? '1' : '0');
      fd.append('overwrite', options?.overwrite === false ? '0' : '1');
      fd.append('file', file);
      return t.uploadFormData<FsUploadResponse>(
        t.sitePath(siteId, '/files/upload'),
        fd,
        onProgress,
        options?.signal
      );
    },
    fileDownloadSave: (siteId: string, remotePath: string, saveAs?: string) =>
      t.req<FsDownloadResponse>(t.sitePath(siteId, '/files/download-to-workspace'), {
        method: 'POST',
        body: JSON.stringify({ path: remotePath, save_as: saveAs }),
      }),
    fileDownloadBlob: (siteId: string, remotePath: string) =>
      fetchSiteFileBlob(t, siteId, remotePath),
    fileDownloadBrowser: async (siteId: string, remotePath: string): Promise<SaveFileResult> => {
      const { blob, filename, contentType } = await fetchSiteFileBlob(t, siteId, remotePath);
      return t.saveBlobWithPicker(filename, blob, contentType);
    },
    fileDelete: (siteId: string, path: string, recursive: boolean) =>
      t.req<FsDeleteResponse>(t.sitePath(siteId, '/files/delete'), {
        method: 'POST',
        body: JSON.stringify({ path, recursive }),
      }),
    fileMkdir: (siteId: string, path: string, createParents = true) =>
      t.req<FsMkdirResponse>(t.sitePath(siteId, '/files/mkdir'), {
        method: 'POST',
        body: JSON.stringify({ path, create_parents: createParents }),
      }),
    fileRename: (siteId: string, path: string, newPath: string, overwrite = false) =>
      t.req<FsRenameResponse>(t.sitePath(siteId, '/files/rename'), {
        method: 'POST',
        body: JSON.stringify({ path, new_path: newPath, overwrite }),
      }),
    fileCopy: (siteId: string, body: FsCopyRequest) =>
      t.req<FsCopyResponse>(t.sitePath(siteId, '/files/copy'), {
        method: 'POST',
        body: JSON.stringify(body),
      }),
    fileSetAttributes: (
      siteId: string,
      path: string,
      attrs: { mode?: number; mtime?: number; atime?: number }
    ) =>
      t.req<FsSetAttributesResponse>(t.sitePath(siteId, '/files/attributes'), {
        method: 'POST',
        body: JSON.stringify({ path, ...attrs }),
      }),
    fileArchive: (siteId: string, body: FsArchiveRequest) =>
      t.req<FsArchiveResponse>(t.sitePath(siteId, '/files/archive'), {
        method: 'POST',
        body: JSON.stringify(body),
      }),
    fileArchiveList: (siteId: string, body: FsArchiveListRequest) =>
      t.req<FsArchiveListResponse>(t.sitePath(siteId, '/files/archive/list'), {
        method: 'POST',
        body: JSON.stringify(body),
      }),
    fileArchiveExtract: (siteId: string, body: FsArchiveExtractRequest) =>
      t.req<FsArchiveExtractResponse>(t.sitePath(siteId, '/files/archive/extract'), {
        method: 'POST',
        body: JSON.stringify(body),
      }),
    listFileTransfers: (
      siteId: string,
      params?: { direction?: 'upload' | 'download'; status?: string }
    ) => {
      const q = new URLSearchParams();
      if (params?.direction) q.set('direction', params.direction);
      if (params?.status) q.set('status', params.status);
      const suffix = q.toString() ? `/files/transfers?${q.toString()}` : '/files/transfers';
      return t.req<FileTransferListResponse>(t.sitePath(siteId, suffix));
    },
    getFileTransfer: (siteId: string, taskId: string) =>
      t.req<{ transfer: FileTransferTask }>(
        t.sitePath(siteId, `/files/transfers/${encodeURIComponent(taskId)}`)
      ),
    startFileUploadTransfer: (
      siteId: string,
      remotePath: string,
      file: File,
      options: {
        createParents?: boolean;
        overwrite?: boolean;
        chunkSize?: number;
        chunkMaxRetries?: number;
        checksumAlgorithm?: ChecksumAlgorithm;
        verifyChecksum?: boolean;
      }
    ) => {
      const fd = new FormData();
      fd.append('path', remotePath);
      fd.append('create_parents', options.createParents === false ? '0' : '1');
      fd.append('overwrite', options.overwrite === false ? '0' : '1');
      if (options.chunkSize !== undefined) {
        fd.append('chunk_size', String(options.chunkSize));
      }
      if (options.chunkMaxRetries !== undefined) {
        fd.append('chunk_max_retries', String(options.chunkMaxRetries));
      }
      if (options.checksumAlgorithm !== undefined) {
        fd.append('checksum_algorithm', options.checksumAlgorithm);
      }
      if (options.verifyChecksum !== undefined) {
        fd.append('verify_checksum', options.verifyChecksum ? '1' : '0');
      }
      fd.append('file', file);
      return t.req<{ transfer: FileTransferTask }>(t.sitePath(siteId, '/files/transfers/upload'), {
        method: 'POST',
        body: fd,
      });
    },
    startFileDownloadTransfer: (
      siteId: string,
      body: {
        path: string;
        destination: Exclude<TransferDestination, 'remote'>;
        save_as?: string;
        chunk_size?: number;
        chunk_max_retries?: number;
        checksum_algorithm?: ChecksumAlgorithm;
        verify_checksum?: boolean;
      }
    ) =>
      t.req<{ transfer: FileTransferTask }>(t.sitePath(siteId, '/files/transfers/download'), {
        method: 'POST',
        body: JSON.stringify(body),
      }),
    cancelFileTransfer: (siteId: string, taskId: string) =>
      t.req<{ transfer: FileTransferTask }>(
        t.sitePath(siteId, `/files/transfers/${encodeURIComponent(taskId)}/cancel`),
        { method: 'POST' }
      ),
    retryFileTransfer: (
      siteId: string,
      taskId: string,
      body?: {
        chunk_size?: number;
        chunk_max_retries?: number;
        checksum_algorithm?: ChecksumAlgorithm;
        verify_checksum?: boolean;
        restart?: boolean;
      }
    ) =>
      t.req<{ transfer: FileTransferTask }>(
        t.sitePath(siteId, `/files/transfers/${encodeURIComponent(taskId)}/retry`),
        {
          method: 'POST',
          body: JSON.stringify(body || {}),
        }
      ),
    deleteFileTransfer: (siteId: string, taskId: string) =>
      t.req<{ ok: boolean; deleted_transfer_id: string }>(
        t.sitePath(siteId, `/files/transfers/${encodeURIComponent(taskId)}`),
        { method: 'DELETE' }
      ),
    clearFinishedFileTransfers: (siteId: string) =>
      t.req<{ ok: boolean; removed_count: number }>(t.sitePath(siteId, '/files/transfers/clear'), {
        method: 'POST',
      }),
    exportFileTransferArtifact: async (
      siteId: string,
      taskId: string,
      filename: string,
      options?: { autoTrigger?: boolean }
    ): Promise<{ status: 'saved' | 'canceled'; path?: string }> => {
      let skipDesktopBridge = false;
      if (t.isDesktopRuntime()) {
        try {
          const res = await t.req<{ saved: boolean; canceled: boolean; path?: string }>(
            t.sitePath(siteId, `/files/transfers/${encodeURIComponent(taskId)}/save-desktop`),
            { method: 'POST' }
          );
          if (res.canceled || !res.saved) {
            return { status: 'canceled' };
          }
          return { status: 'saved', path: res.path };
        } catch (err) {
          if (!(err instanceof ApiError && err.code === 'desktop_unavailable')) {
            throw err;
          }
          skipDesktopBridge = true;
        }
      }
      const { blob, headers } = await t.reqBlobResponse(
        t.sitePath(siteId, `/files/transfers/${encodeURIComponent(taskId)}/artifact`)
      );
      return t.saveBlobWithPicker(
        getRemoteBaseName(filename),
        blob,
        headers.get('content-type') || undefined,
        {
          preferAnchorFallback: Boolean(options?.autoTrigger),
          skipDesktopBridge,
        }
      );
    },
    listCachedFileDirs: (siteId: string, limit?: number) =>
      t.req<{ dirs: CachedFSDirEntry[] }>(
        t.sitePath(siteId, `/files/cache/dirs${limit ? `?limit=${limit}` : ''}`)
      ),
    listCachedFiles: (siteId: string, limit?: number) =>
      t.req<{ files: CachedFSFileEntry[] }>(
        t.sitePath(siteId, `/files/cache/files${limit ? `?limit=${limit}` : ''}`)
      ),
    getCachedFileReads: (siteId: string, remotePath: string) =>
      t.req<{ entries: CachedFSFileEntry[] }>(
        t.sitePath(siteId, `/files/cache/files?path=${encodeURIComponent(remotePath)}`)
      ),
    clearSiteFilesCache: (siteId: string) =>
      t.req<{ ok: boolean }>(t.sitePath(siteId, '/files/cache'), { method: 'DELETE' }),
  };
}
