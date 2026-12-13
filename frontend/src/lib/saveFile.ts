import { api, isDesktopRuntime } from '@/api';

export interface SaveFilePayload {
  filename: string;
  content: string;
  encoding: 'utf8' | 'base64';
  contentType: string;
}

export type SaveFileResult = { status: 'saved'; path?: string } | { status: 'canceled' };

interface SaveFilePickerOptions {
  suggestedName?: string;
  types?: Array<{
    description?: string;
    accept: Record<string, string[]>;
  }>;
}

interface WritableFileStreamLike {
  write: (data: Blob) => Promise<void>;
  close: () => Promise<void>;
}

interface FileSystemFileHandleLike {
  name: string;
  createWritable: () => Promise<WritableFileStreamLike>;
}

type ShowSaveFilePickerFn = (options?: SaveFilePickerOptions) => Promise<FileSystemFileHandleLike>;

function buildBlob(payload: SaveFilePayload): Blob {
  if (payload.encoding === 'base64') {
    const binStr = atob(payload.content);
    const bytes = new Uint8Array(binStr.length);
    for (let i = 0; i < binStr.length; i++) {
      bytes[i] = binStr.charCodeAt(i);
    }
    return new Blob([bytes], { type: payload.contentType || 'application/octet-stream' });
  }
  return new Blob([payload.content], { type: payload.contentType || 'text/plain;charset=utf-8' });
}

function buildPickerTypes(filename: string, contentType: string): SaveFilePickerOptions['types'] {
  const dotIdx = filename.lastIndexOf('.');
  if (dotIdx <= 0 || dotIdx === filename.length - 1) return undefined;
  const ext = filename.slice(dotIdx).toLowerCase();
  if (!/^\.[a-z0-9]{1,12}$/.test(ext)) return undefined;
  const mime = (contentType.split(';')[0] || '').trim() || 'application/octet-stream';
  return [{ accept: { [mime]: [ext] } }];
}

function triggerAnchorDownload(filename: string, blob: Blob) {
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

async function blobToBase64(blob: Blob): Promise<string> {
  const buf = await blob.arrayBuffer();
  const bytes = new Uint8Array(buf);
  let bin = '';
  const chunk = 8192;
  for (let i = 0; i < bytes.length; i += chunk) {
    bin += String.fromCharCode(...bytes.subarray(i, i + chunk));
  }
  return btoa(bin);
}

export async function saveBlobWithPicker(
  filename: string,
  blob: Blob,
  contentType?: string
): Promise<SaveFileResult> {
  const resolvedType = contentType || blob.type || 'application/octet-stream';
  if (isDesktopRuntime()) {
    const content = await blobToBase64(blob);
    const res = await api.saveDesktopFile({
      filename,
      content,
      encoding: 'base64',
    });
    if (res.canceled || !res.saved) {
      return { status: 'canceled' };
    }
    return { status: 'saved', path: res.path };
  }

  const showSaveFilePicker = (
    window as Window & { showSaveFilePicker?: ShowSaveFilePickerFn }
  ).showSaveFilePicker;
  if (showSaveFilePicker && !navigator.webdriver) {
    try {
      const handle = await showSaveFilePicker({
        suggestedName: filename,
        types: buildPickerTypes(filename, resolvedType),
      });
      const writable = await handle.createWritable();
      await writable.write(blob);
      await writable.close();
      return { status: 'saved', path: handle.name };
    } catch (err) {
      if (err instanceof DOMException && err.name === 'AbortError') {
        return { status: 'canceled' };
      }
      throw err;
    }
  }

  triggerAnchorDownload(filename, blob);
  return { status: 'saved' };
}

export async function saveFileWithPicker(payload: SaveFilePayload): Promise<SaveFileResult> {
  if (isDesktopRuntime()) {
    const res = await api.saveDesktopFile({
      filename: payload.filename,
      content: payload.content,
      encoding: payload.encoding,
    });
    if (res.canceled || !res.saved) {
      return { status: 'canceled' };
    }
    return { status: 'saved', path: res.path };
  }

  const blob = buildBlob(payload);
  const showSaveFilePicker = (
    window as Window & { showSaveFilePicker?: ShowSaveFilePickerFn }
  ).showSaveFilePicker;

  // Use native OS save dialog in interactive browsers; keep anchor download for webdriver E2E and browsers without File System Access API.
  if (showSaveFilePicker && !navigator.webdriver) {
    try {
      const handle = await showSaveFilePicker({
        suggestedName: payload.filename,
        types: buildPickerTypes(payload.filename, payload.contentType),
      });
      const writable = await handle.createWritable();
      await writable.write(blob);
      await writable.close();
      return { status: 'saved', path: handle.name };
    } catch (err) {
      if (err instanceof DOMException && err.name === 'AbortError') {
        return { status: 'canceled' };
      }
      throw err;
    }
  }

  triggerAnchorDownload(payload.filename, blob);
  return { status: 'saved' };
}
