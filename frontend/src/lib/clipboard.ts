export const SENSITIVE_CLIPBOARD_TTL_MS = 60_000;

let pendingClearTimer: number | null = null;

export function cancelPendingClipboardClear(): void {
  if (pendingClearTimer !== null) {
    window.clearTimeout(pendingClearTimer);
    pendingClearTimer = null;
  }
}

export async function copyText(text: string): Promise<boolean> {
  if (!navigator.clipboard?.writeText) {
    return false;
  }
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}

export async function copySensitiveText(
  text: string,
  clearAfterMs: number = SENSITIVE_CLIPBOARD_TTL_MS
): Promise<void> {
  await navigator.clipboard.writeText(text);
  cancelPendingClipboardClear();
  if (clearAfterMs <= 0) {
    return;
  }
  pendingClearTimer = window.setTimeout(() => {
    pendingClearTimer = null;
    void clearClipboardIfMatches(text);
  }, clearAfterMs);
}

async function clearClipboardIfMatches(expected: string): Promise<void> {
  if (!navigator.clipboard?.writeText) {
    return;
  }
  try {
    if (navigator.clipboard.readText) {
      const current = await navigator.clipboard.readText();
      if (current !== expected) {
        return;
      }
    }
    await navigator.clipboard.writeText('');
  } catch {
    try {
      await navigator.clipboard.writeText('');
    } catch {
      // Ignore clipboard write errors when the document does not hold focus.
    }
  }
}
