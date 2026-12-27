function resolveFocusElement(target: EventTarget | null): HTMLElement | null {
  if (target instanceof HTMLElement) return target;
  if (target instanceof Node) return target.parentElement;
  return null;
}

function isScrollableOverflow(overflowY: string): boolean {
  return overflowY === 'auto' || overflowY === 'scroll' || overflowY === 'overlay';
}

function isInsideStickyDescendant(element: HTMLElement, ancestor: HTMLElement): boolean {
  let node: HTMLElement | null = element;
  while (node && node !== ancestor) {
    if (window.getComputedStyle(node).position === 'sticky') {
      return true;
    }
    node = node.parentElement;
  }
  return false;
}

export interface ScrollPaddingAdjustmentInput {
  scrollTop: number;
  scrollPaddingTop: number;
  ancestorTop: number;
  elementTop: number;
}

/**
 * Returns the new `scrollTop` needed to keep a focused element below an
 * ancestor's `scroll-padding-top` inset, or `null` if no adjustment is needed.
 */
export function computeScrollPaddingTopAdjustment({
  scrollTop,
  scrollPaddingTop,
  ancestorTop,
  elementTop,
}: ScrollPaddingAdjustmentInput): number | null {
  if (!Number.isFinite(scrollPaddingTop) || scrollPaddingTop <= 0 || scrollTop <= 0) {
    return null;
  }
  const minTop = ancestorTop + scrollPaddingTop;
  if (elementTop >= minTop) {
    return null;
  }
  return Math.max(0, scrollTop - (minTop - elementTop));
}

/**
 * WebKit (WKWebView / WebKitGTK / Safari) does not consistently honor CSS
 * `scroll-padding-top` on overflow scroll containers when keyboard focus
 * (`Tab` / `Shift+Tab`) moves to an element occluded behind a sticky header.
 *
 * When a focused element sits above an overflow ancestor's `scroll-padding-top`
 * inset, scroll that ancestor up just enough to clear the sticky header.
 */
export function ensureFocusedElementClearsScrollPadding(target: EventTarget | null): void {
  if (typeof window === 'undefined') return;
  const element = resolveFocusElement(target);
  if (!element) return;

  let ancestor = element.parentElement;
  while (ancestor && ancestor !== document.documentElement && ancestor !== document.body) {
    const style = window.getComputedStyle(ancestor);
    if (isScrollableOverflow(style.overflowY) && ancestor.scrollHeight > ancestor.clientHeight) {
      const scrollPaddingTop = Number.parseFloat(style.scrollPaddingTop);
      if (
        Number.isFinite(scrollPaddingTop) &&
        scrollPaddingTop > 0 &&
        ancestor.scrollTop > 0 &&
        !isInsideStickyDescendant(element, ancestor)
      ) {
        const elementRect = element.getBoundingClientRect();
        if (elementRect.width > 0 || elementRect.height > 0) {
          const ancestorRect = ancestor.getBoundingClientRect();
          const nextScrollTop = computeScrollPaddingTopAdjustment({
            scrollTop: ancestor.scrollTop,
            scrollPaddingTop,
            ancestorTop: ancestorRect.top,
            elementTop: elementRect.top,
          });
          if (nextScrollTop !== null) {
            ancestor.scrollTop = nextScrollTop;
          }
        }
      }
    }
    ancestor = ancestor.parentElement;
  }
}

export function installFocusScrollGuard(): void {
  if (typeof window === 'undefined' || typeof document === 'undefined') return;
  const marker = window as Window & { __nooneFocusScrollGuardInstalled?: boolean };
  if (marker.__nooneFocusScrollGuardInstalled) return;
  marker.__nooneFocusScrollGuardInstalled = true;

  const onFocusIn = (event: FocusEvent) => {
    ensureFocusedElementClearsScrollPadding(event.target);
  };

  document.addEventListener('focusin', onFocusIn, true);
}
