import { ApiError } from './errors.ts';

export interface DesktopClipboardBridge {
  isDesktopRuntime: () => boolean;
  readDesktopClipboard: () => Promise<{ text: string }>;
  writeDesktopClipboard: (text: string) => Promise<{ ok: boolean }>;
}

let desktopClipboardBridge: DesktopClipboardBridge | null = null;

export function registerDesktopClipboard(bridge: DesktopClipboardBridge | null): void {
  desktopClipboardBridge = bridge;
}

export async function copyText(text: string): Promise<boolean> {
  if (desktopClipboardBridge?.isDesktopRuntime()) {
    try {
      const res = await desktopClipboardBridge.writeDesktopClipboard(text);
      return res.ok;
    } catch (err) {
      if (!(err instanceof ApiError && err.code === 'desktop_unavailable')) {
        return false;
      }
    }
  }
  if (typeof navigator === 'undefined' || !navigator.clipboard?.writeText) {
    return false;
  }
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}

export async function readClipboardText(): Promise<string | null> {
  if (desktopClipboardBridge?.isDesktopRuntime()) {
    try {
      const res = await desktopClipboardBridge.readDesktopClipboard();
      return typeof res.text === 'string' ? res.text : '';
    } catch (err) {
      if (!(err instanceof ApiError && err.code === 'desktop_unavailable')) {
        return null;
      }
    }
  }
  if (typeof navigator === 'undefined' || !navigator.clipboard?.readText) {
    return null;
  }
  try {
    return await navigator.clipboard.readText();
  } catch {
    return null;
  }
}
