export const BLOCKING_MODAL_SELECTOR =
  '[data-slot="dialog-content"], [data-slot="alert-dialog-content"], [data-slot="sheet-content"]';

export function hasBlockingModal(
  root: Pick<Document, 'querySelector'> | null | undefined = typeof document !== 'undefined'
    ? document
    : null
): boolean {
  return Boolean(root?.querySelector(BLOCKING_MODAL_SELECTOR));
}

export function isEditableKeyboardTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  const tag = target.tagName;
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return true;
  return target.isContentEditable || Boolean(target.closest('[contenteditable="true"]'));
}
