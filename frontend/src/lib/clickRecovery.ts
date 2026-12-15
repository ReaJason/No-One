const ACTIVATION_SELECTOR = [
  'button',
  'a[href]',
  'input[type="button"]',
  'input[type="submit"]',
  'input[type="reset"]',
  'input[type="checkbox"]',
  'input[type="radio"]',
  'select',
  'summary',
  'label',
  '[role="button"]',
  '[role="tab"]',
  '[role="menuitem"]',
  '[role="menuitemcheckbox"]',
  '[role="menuitemradio"]',
  '[role="option"]',
  '[role="switch"]',
  '[role="checkbox"]',
  '[role="radio"]',
].join(',');

const LOCAL_RECOVERY_SELECTOR =
  '[data-sidebar-nav-item="true"], [data-local-click-recovery="true"]';

const INVERTED_WINDOW_MS = 120;
const INVERTED_MAX_DIST_PX = 8;

interface PendingClick {
  clickable: HTMLElement;
  cancel: () => void;
}

function activationTarget(target: EventTarget | null): HTMLElement | null {
  if (!(target instanceof Element)) return null;
  const clickable = target.closest<HTMLElement>(ACTIVATION_SELECTOR);
  if (!clickable || !clickable.isConnected) return null;
  if (clickable.closest(LOCAL_RECOVERY_SELECTOR)) return null;
  if (clickable.matches(':disabled') || clickable.closest('[aria-disabled="true"]')) return null;
  if (clickable.isContentEditable) return null;
  return clickable;
}

export function installClickRecovery(): void {
  if (typeof window === 'undefined' || typeof document === 'undefined') return;
  const marker = window as Window & { __nooneClickRecoveryInstalled?: boolean };
  if (marker.__nooneClickRecoveryInstalled) return;
  marker.__nooneClickRecoveryInstalled = true;

  let pressStarted = false;
  let pressed: { clickable: HTMLElement } | null = null;
  let orphanUp: { clickable: HTMLElement; x: number; y: number; at: number } | null = null;
  let synthesizing: HTMLElement | null = null;
  const pending: PendingClick[] = [];

  const clearPending = (clickable: HTMLElement) => {
    for (let index = pending.length - 1; index >= 0; index -= 1) {
      if (pending[index].clickable === clickable) {
        pending[index].cancel();
        pending.splice(index, 1);
      }
    }
  };

  const synthesize = (clickable: HTMLElement) => {
    if (!clickable.isConnected) return;
    clearPending(clickable);
    synthesizing = clickable;
    try {
      clickable.click();
    } finally {
      synthesizing = null;
    }
  };

  const schedule = (clickable: HTMLElement, nextFrame: boolean) => {
    const entry: PendingClick = { clickable, cancel: () => {} };
    const fire = () => {
      const index = pending.indexOf(entry);
      if (index < 0) return;
      pending.splice(index, 1);
      synthesize(clickable);
    };
    if (nextFrame) {
      const frame = window.requestAnimationFrame(fire);
      entry.cancel = () => window.cancelAnimationFrame(frame);
    } else {
      const timer = window.setTimeout(fire, 0);
      entry.cancel = () => window.clearTimeout(timer);
    }
    pending.push(entry);
  };

  const reset = () => {
    pressStarted = false;
    pressed = null;
    orphanUp = null;
    for (const entry of pending.splice(0)) entry.cancel();
  };

  const onPointerDown = (event: PointerEvent) => {
    if (event.button === 0) pressStarted = true;
  };

  const onPointerUp = (event: PointerEvent) => {
    if (event.button === 0) pressStarted = false;
  };

  const onMouseDown = (event: MouseEvent) => {
    if (event.button !== 0) return;
    pressStarted = true;
    const clickable = activationTarget(event.target);
    const now = performance.now();
    if (
      clickable &&
      orphanUp &&
      orphanUp.clickable === clickable &&
      now - orphanUp.at <= INVERTED_WINDOW_MS &&
      Math.hypot(event.clientX - orphanUp.x, event.clientY - orphanUp.y) <= INVERTED_MAX_DIST_PX
    ) {
      orphanUp = null;
      pressed = { clickable };
      schedule(clickable, false);
      return;
    }
    orphanUp = null;
    pressed = clickable ? { clickable } : null;
  };

  const onMouseUp = (event: MouseEvent) => {
    if (event.button !== 0) return;
    const started = pressStarted;
    pressStarted = false;
    const clickable = activationTarget(event.target);
    if (pressed) {
      const target = pressed.clickable;
      pressed = null;
      if (clickable === target) schedule(target, true);
      return;
    }
    if (!started && event.detail === 0 && clickable) {
      orphanUp = {
        clickable,
        x: event.clientX,
        y: event.clientY,
        at: performance.now(),
      };
      return;
    }
    orphanUp = null;
  };

  const onClick = (event: MouseEvent) => {
    const clickable = activationTarget(event.target);
    if (clickable && synthesizing !== clickable) clearPending(clickable);
  };

  document.addEventListener('pointerdown', onPointerDown, true);
  document.addEventListener('pointerup', onPointerUp, true);
  document.addEventListener('pointercancel', reset, true);
  document.addEventListener('mousedown', onMouseDown, true);
  document.addEventListener('mouseup', onMouseUp, true);
  document.addEventListener('click', onClick, true);
  window.addEventListener('blur', reset);
}
