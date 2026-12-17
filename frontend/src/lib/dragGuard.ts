const INTERACTIVE_DRAG_IGNORE_SELECTOR = [
  'button',
  'a',
  'input',
  'select',
  'textarea',
  '[role="button"]',
  '[role="checkbox"]',
  '[role="menuitem"]',
  '[role="switch"]',
].join(',');

function resolveDragElement(target: EventTarget | null): Element | null {
  if (target instanceof Element) return target;
  if (target instanceof Node) return target.parentElement;
  return null;
}

export function shouldAllowDragStart(target: EventTarget | null): boolean {
  const element = resolveDragElement(target);
  if (!element) return false;
  const draggableHost = element.closest('[draggable="true"]');
  if (!draggableHost) return false;
  if (element !== draggableHost && element.closest(INTERACTIVE_DRAG_IGNORE_SELECTOR)) {
    return false;
  }
  return true;
}

export function installDragGuard(): void {
  if (typeof window === 'undefined' || typeof document === 'undefined') return;
  const marker = window as Window & { __nooneDragGuardInstalled?: boolean };
  if (marker.__nooneDragGuardInstalled) return;
  marker.__nooneDragGuardInstalled = true;

  // Prevent WKWebView / browser native selection & element ghost drags outside explicit draggable hosts.
  const onDragStart = (event: DragEvent) => {
    if (!shouldAllowDragStart(event.target)) {
      event.preventDefault();
    }
  };

  document.addEventListener('dragstart', onDragStart, true);
}
