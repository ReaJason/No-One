import type { BrowserContext, Page } from '@playwright/test';

interface ClipboardSpyState {
  lastCopied: string;
  failWrites: boolean;
}

export async function installClipboardSpy(target: BrowserContext | Page): Promise<void> {
  await target.addInitScript(() => {
    const state: ClipboardSpyState = { lastCopied: '', failWrites: false };
    (window as unknown as { __copiedSpy: ClipboardSpyState }).__copiedSpy = state;
    const origClipboard = navigator.clipboard;
    const writeText = async (text: string) => {
      if (state.failWrites) {
        throw new DOMException('Clipboard write denied', 'NotAllowedError');
      }
      state.lastCopied = text;
      if (origClipboard?.writeText) {
        try {
          await origClipboard.writeText(text);
        } catch {
          // Headless WebKit rejects OS clipboard writes without native window focus.
        }
      }
    };
    const readText = async () => state.lastCopied;
    try {
      Object.defineProperty(navigator, 'clipboard', {
        configurable: true,
        value: { writeText, readText },
      });
    } catch {
      if (origClipboard) {
        origClipboard.writeText = writeText;
        origClipboard.readText = readText;
      }
    }
  });
}

export async function readCopiedText(page: Page): Promise<string> {
  return page.evaluate(
    () => (window as unknown as { __copiedSpy?: ClipboardSpyState }).__copiedSpy?.lastCopied || ''
  );
}

export async function resetCopiedText(page: Page): Promise<void> {
  await page.evaluate(() => {
    const spy = (window as unknown as { __copiedSpy?: ClipboardSpyState }).__copiedSpy;
    if (spy) spy.lastCopied = '';
  });
}

export async function seedClipboardText(page: Page, text: string): Promise<void> {
  await page.evaluate((nextText) => {
    const spy = (window as unknown as { __copiedSpy?: ClipboardSpyState }).__copiedSpy;
    if (spy) spy.lastCopied = nextText;
  }, text);
}

export async function setClipboardWriteFailure(page: Page, fail: boolean): Promise<void> {
  await page.evaluate((nextFail) => {
    const spy = (window as unknown as { __copiedSpy?: ClipboardSpyState }).__copiedSpy;
    if (spy) spy.failWrites = nextFail;
  }, fail);
}
