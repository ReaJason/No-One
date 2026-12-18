/**
 * Sidebar motion engine inspired by yetone/magpie:
 * 1. Single shared SwiftUI-style damped spring highlight sliding across all
 *    navigable rows in a SidebarContent container (including cross-group
 *    transitions and variable row heights), anticipating pointer-down and
 *    springing back on cancel/drag-out.
 * 2. Pointer-tracking "navlamp" torch gradient lighting hovered (non-active)
 *    row text and icons smoothly with slight lag and soft decay on leave.
 * 3. Scroll edge fade attributes (`data-more-above` / `data-more-below`).
 */

// SwiftUI-equivalent spring terms matching magpie's NAV_SPRING
const SPRING_RESPONSE = 0.4; // seconds
const SPRING_DAMPING = 0.84; // damping ratio (near-critically damped, subtle settle)
const SPRING_STIFFNESS = ((2 * Math.PI) / SPRING_RESPONSE) ** 2;
const SPRING_FRICTION = (4 * Math.PI * SPRING_DAMPING) / SPRING_RESPONSE;
const SUBSTEPS = 4;

const NAV_EASE = 'cubic-bezier(0.32, 0.72, 0, 1)';

const NAV_ITEM_SELECTOR = '[data-sidebar-nav-item="true"]';
const ACTIVE_ITEM_SELECTOR = '[data-sidebar-nav-item="true"][data-sidebar-nav-active="true"]';
const IGNORE_TARGET_SELECTOR = '[data-sidebar-nav-ignore="true"]';
const LAMP_ROW_SELECTOR = '[data-sidebar-lamp-row="true"]';

const LAMP_RADIUS = 36; // px reach of the torch core (matches magpie's 36px)
const LAMP_X_RATE = 16; // time-normalized pointer tracking rate (1/s)
const LAMP_IN_RATE = 15; // light-up rate (1/s)
const LAMP_OUT_RATE = 9.5; // soft afterglow fade-out rate (1/s)

function prefersReducedMotion(): boolean {
  return (
    typeof window !== 'undefined' && window.matchMedia('(prefers-reduced-motion: reduce)').matches
  );
}

/**
 * Heat falloff from torch center (0..1) matching radial-gradient stops in CSS:
 * full intensity to 12%, 45% at 45%, zero at 100%.
 */
function lampHeat(distRatio: number): number {
  if (distRatio <= 0.12) return 1;
  if (distRatio <= 0.45) return 1 - ((distRatio - 0.12) / 0.33) * 0.55;
  return Math.max(0, 0.45 * (1 - (distRatio - 0.45) / 0.55));
}

function isRowDisabled(el: HTMLElement): boolean {
  return (
    el.hasAttribute('disabled') ||
    el.getAttribute('aria-disabled') === 'true' ||
    el.matches(':disabled')
  );
}

interface BoxMetrics {
  x: number;
  y: number;
  w: number;
  h: number;
}

function getEffectiveCssZoom(): number {
  if (typeof document === 'undefined') return 1;
  const raw = document.documentElement.style.getPropertyValue('--noone-css-zoom');
  const parsed = Number(raw);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : 1;
}

function measureRow(container: HTMLElement, row: HTMLElement): BoxMetrics | null {
  const rect = row.getBoundingClientRect();
  if (rect.width <= 0 || rect.height <= 0) return null;
  const cRect = container.getBoundingClientRect();
  const zoom = getEffectiveCssZoom();
  return {
    x: (rect.left - cRect.left) / zoom + container.scrollLeft,
    y: (rect.top - cRect.top) / zoom + container.scrollTop,
    w: rect.width / zoom,
    h: rect.height / zoom,
  };
}

export interface SidebarMotionHandle {
  sync: (glide?: boolean) => void;
  destroy: () => void;
}

/**
 * Attaches the shared spring highlight + scroll edge fade controller to a
 * SidebarContent scroll container and its highlight element.
 */
export function attachSidebarHighlight(
  container: HTMLElement,
  highlight: HTMLElement
): SidebarMotionHandle {
  const state = {
    target: null as HTMLElement | null,
    preview: null as HTMLElement | null,
    x: 0,
    y: 0,
    w: 0,
    h: 0,
    vx: 0,
    vy: 0,
    vw: 0,
    vh: 0,
    at: 0,
    raf: 0,
    seen: false,
    visible: false,
    destroyed: false,
  };

  function getActiveRow(): HTMLElement | null {
    const el = container.querySelector<HTMLElement>(ACTIVE_ITEM_SELECTOR);
    if (!el || isRowDisabled(el)) return null;
    return el;
  }

  function draw() {
    highlight.style.transform = `translate3d(${state.x.toFixed(2)}px, ${state.y.toFixed(2)}px, 0)`;
    highlight.style.width = `${state.w.toFixed(2)}px`;
    highlight.style.height = `${state.h.toFixed(2)}px`;
  }

  function snapTo(metrics: BoxMetrics) {
    state.x = metrics.x;
    state.y = metrics.y;
    state.w = metrics.w;
    state.h = metrics.h;
    state.vx = 0;
    state.vy = 0;
    state.vw = 0;
    state.vh = 0;
    draw();
  }

  function stopSpring() {
    if (state.raf) {
      cancelAnimationFrame(state.raf);
      state.raf = 0;
    }
  }

  function hide() {
    stopSpring();
    state.target = null;
    state.visible = false;
    highlight.hidden = true;
    container.classList.remove('noone-nav-hl-on');
  }

  function step(now: number) {
    state.raf = 0;
    if (state.destroyed) return;
    const row = state.target;
    if (!row || !row.isConnected) {
      hide();
      return;
    }
    const target = measureRow(container, row);
    if (!target) {
      hide();
      return;
    }

    const dt = Math.min(1 / 30, Math.max(0, (now - state.at) / 1000));
    state.at = now;

    const d = dt / SUBSTEPS;
    for (let i = 0; i < SUBSTEPS; i++) {
      state.vx += (SPRING_STIFFNESS * (target.x - state.x) - SPRING_FRICTION * state.vx) * d;
      state.x += state.vx * d;
      state.vy += (SPRING_STIFFNESS * (target.y - state.y) - SPRING_FRICTION * state.vy) * d;
      state.y += state.vy * d;
      state.vw += (SPRING_STIFFNESS * (target.w - state.w) - SPRING_FRICTION * state.vw) * d;
      state.w += state.vw * d;
      state.vh += (SPRING_STIFFNESS * (target.h - state.h) - SPRING_FRICTION * state.vh) * d;
      state.h += state.vh * d;
    }

    const settled =
      Math.abs(target.x - state.x) < 0.2 &&
      Math.abs(state.vx) < 3 &&
      Math.abs(target.y - state.y) < 0.2 &&
      Math.abs(state.vy) < 3 &&
      Math.abs(target.w - state.w) < 0.2 &&
      Math.abs(state.vw) < 3 &&
      Math.abs(target.h - state.h) < 0.2 &&
      Math.abs(state.vh) < 3;

    if (settled) {
      snapTo(target);
      return;
    }

    draw();
    state.raf = requestAnimationFrame(step);
  }

  function go(row: HTMLElement | null, glide: boolean) {
    if (state.destroyed) return;
    const valid = row && row.isConnected && !isRowDisabled(row) ? row : null;
    if (!valid) {
      hide();
      return;
    }

    const metrics = measureRow(container, valid);
    if (!metrics) {
      hide();
      return;
    }

    const appearing = !state.visible;
    const sameRowAtRest = valid === state.target && !state.raf;
    const shouldGlide = glide && state.seen && !appearing && !prefersReducedMotion();

    state.target = valid;
    state.visible = true;
    highlight.hidden = false;
    container.classList.add('noone-nav-hl-on');

    if (!state.seen) {
      // Wait two frames before enabling spring animations so initial mount
      // settles cleanly without flying from (0, 0).
      requestAnimationFrame(() => {
        requestAnimationFrame(() => {
          if (!state.destroyed && state.visible) {
            state.seen = true;
          }
        });
      });
    }

    if (sameRowAtRest) {
      // Still verify position in case layout shifted (e.g. a group above expanded)
      const moved =
        Math.abs(metrics.x - state.x) > 0.5 ||
        Math.abs(metrics.y - state.y) > 0.5 ||
        Math.abs(metrics.w - state.w) > 0.5 ||
        Math.abs(metrics.h - state.h) > 0.5;
      if (!moved) return;
      if (!shouldGlide) {
        snapTo(metrics);
        return;
      }
    }

    if (!shouldGlide) {
      stopSpring();
      snapTo(metrics);
      if (appearing && glide && state.seen && !prefersReducedMotion() && highlight.animate) {
        highlight.animate([{ opacity: 0 }, { opacity: 1 }], {
          duration: 220,
          easing: NAV_EASE,
        });
      }
      return;
    }

    if (!state.raf) {
      state.at = performance.now();
      state.raf = requestAnimationFrame(step);
    }
  }

  function sync(glide = true) {
    const desired = state.preview && state.preview.isConnected ? state.preview : getActiveRow();
    go(desired, glide);
  }

  const INVERTED_TAP_WINDOW_MS = 120;
  const INVERTED_TAP_MAX_DIST_PX = 8;

  const resolveNavRow = (target: EventTarget | null): HTMLElement | null => {
    if (!(target instanceof HTMLElement)) return null;
    if (target.closest(IGNORE_TARGET_SELECTOR)) return null;
    const row = target.closest<HTMLElement>(NAV_ITEM_SELECTOR);
    if (!row || !container.contains(row) || isRowDisabled(row)) return null;
    return row;
  };

  let docDown = false;
  let lastPressEndAt = 0;
  let pressedAt = 0;
  let pressSeq = 0;
  let clickedSeq = 0;
  let orphanUp: { row: HTMLElement; at: number; x: number; y: number } | null = null;
  let recoveredRow: HTMLElement | null = null;
  let recoveredDownAt = 0;

  // After a completed press on a nav row, wait one frame for the browser's native
  // `click`. If WKWebView dropped `click` (e.g. due to NSTextInputContext reordering
  // mouseUp(detail=0) ahead of mouseDown(detail=1)), synthesize it once and then
  // reconcile the highlight with React's committed active row.
  const scheduleClickRecovery = (row: HTMLElement, seq: number) => {
    requestAnimationFrame(() => {
      if (state.destroyed || seq !== pressSeq) return;
      if (clickedSeq !== seq && row.isConnected && !isRowDisabled(row)) {
        row.click();
      }
      requestAnimationFrame(() => {
        if (state.destroyed || state.preview || seq !== pressSeq) return;
        const active = getActiveRow();
        if (active !== row) {
          go(active, true);
        }
      });
    });
  };

  const cancelPreview = () => {
    if (!state.preview) return;
    state.preview = null;
    go(getActiveRow(), true);
  };

  // Pointer-down anticipation + WKWebView inverted up->down tap recovery.
  // Listens to both pointerdown and mousedown because WKWebView skips pointerdown
  // on the click following an inverted tap while its internal pointer state resets.
  const onDocDown = (e: MouseEvent) => {
    if (e.button !== 0) return;
    const now = performance.now();
    const row = resolveNavRow(e.target);

    if (e.type === 'mousedown') {
      if (recoveredRow && recoveredRow === row && now - recoveredDownAt < 50) return;
      if (state.preview && state.preview === row && now - pressedAt < 50) return;
    }

    if (
      row &&
      orphanUp &&
      orphanUp.row === row &&
      now - orphanUp.at <= INVERTED_TAP_WINDOW_MS &&
      Math.hypot(e.clientX - orphanUp.x, e.clientY - orphanUp.y) <= INVERTED_TAP_MAX_DIST_PX
    ) {
      orphanUp = null;
      docDown = false;
      recoveredRow = row;
      recoveredDownAt = now;
      state.preview = null;
      const seq = ++pressSeq;
      go(row, true);
      scheduleClickRecovery(row, seq);
      return;
    }

    orphanUp = null;
    recoveredRow = null;
    docDown = true;

    if (!row) return;
    pressedAt = now;
    pressSeq++;
    state.preview = row;
    go(row, true);
  };

  const onPointerMove = (e: PointerEvent) => {
    if (!state.preview) return;
    if ((e.buttons & 1) === 0) {
      cancelPreview();
      return;
    }
    const target = e.target as HTMLElement | null;
    const overRow = target?.closest<HTMLElement>(NAV_ITEM_SELECTOR);
    if (overRow !== state.preview) {
      // User dragged pointer away while holding primary button -> spring back
      cancelPreview();
    }
  };

  const onDocUp = (e: MouseEvent) => {
    if (e.button !== 0) return;
    const now = performance.now();
    const row = resolveNavRow(e.target);

    if (!docDown) {
      if (e.type === 'mouseup' && now - lastPressEndAt < 50) return;
      if (row && e.detail === 0) {
        orphanUp = { row, at: now, x: e.clientX, y: e.clientY };
      }
      return;
    }

    docDown = false;
    lastPressEndAt = now;
    if (!state.preview) return;

    const pressed = state.preview;
    const seq = pressSeq;
    state.preview = null;

    if (row === pressed) {
      scheduleClickRecovery(pressed, seq);
      return;
    }

    requestAnimationFrame(() => {
      if (state.destroyed || seq !== pressSeq) return;
      requestAnimationFrame(() => {
        if (state.destroyed || state.preview || seq !== pressSeq) return;
        const active = getActiveRow();
        if (active !== pressed) {
          go(active, true);
        }
      });
    });
  };

  const onClickCapture = (e: MouseEvent) => {
    if (resolveNavRow(e.target)) {
      clickedSeq = pressSeq;
    }
    state.preview = null;
  };

  // Scroll edge fade indicators (matching magpie's sidebars.js more-above/more-below)
  const updateScrollFade = () => {
    const { scrollTop, scrollHeight, clientHeight } = container;
    const overflows = clientHeight > 0 && scrollHeight > clientHeight + 1;
    const moreAbove = overflows && scrollTop > 2;
    const moreBelow = overflows && scrollTop < scrollHeight - clientHeight - 2;
    container.toggleAttribute('data-more-above', moreAbove);
    container.toggleAttribute('data-more-below', moreBelow);
  };

  const onPointerLeave = (e: PointerEvent) => {
    if (e.buttons & 1) cancelPreview();
  };

  const onResetPress = () => {
    docDown = false;
    orphanUp = null;
    cancelPreview();
  };

  const onTextSizeChanged = () => {
    updateScrollFade();
    sync(false);
  };

  document.addEventListener('pointerdown', onDocDown, true);
  document.addEventListener('mousedown', onDocDown, true);
  document.addEventListener('pointerup', onDocUp, true);
  document.addEventListener('mouseup', onDocUp, true);
  document.addEventListener('pointercancel', onResetPress, true);
  window.addEventListener('blur', onResetPress);
  window.addEventListener('noone:text-size-changed', onTextSizeChanged);
  container.addEventListener('pointermove', onPointerMove, { passive: true });
  container.addEventListener('pointerleave', onPointerLeave);
  container.addEventListener('click', onClickCapture, { capture: true, passive: true });
  container.addEventListener('scroll', updateScrollFade, { passive: true });

  // Observe active-attribute changes and subtree insertions/removals (e.g. group expand/collapse).
  // Coalesce into rAF so DOM reads do not force a synchronous layout during React's commit microtask.
  let mutationRaf = 0;
  const mutationObserver = new MutationObserver(() => {
    if (mutationRaf) return;
    mutationRaf = requestAnimationFrame(() => {
      mutationRaf = 0;
      if (state.destroyed) return;
      updateScrollFade();
      const active = getActiveRow();
      // If React committed a new active item, clear preview if it matches
      if (state.preview && state.preview === active) {
        state.preview = null;
      }
      sync(true);
    });
  });
  mutationObserver.observe(container, {
    subtree: true,
    childList: true,
    attributes: true,
    attributeFilter: ['data-sidebar-nav-active', 'disabled', 'aria-disabled'],
  });

  // Observe container width/height changes (sidebar resize / collapse / content height change)
  const resizeObserver = new ResizeObserver(() => {
    updateScrollFade();
    if (!state.raf && state.target && state.visible) {
      const m = measureRow(container, state.target);
      if (m) {
        // If only container width changed, snap cleanly; if y shifted due to tree change, glide
        const yDelta = Math.abs(m.y - state.y);
        if (yDelta > 1 && state.seen && !prefersReducedMotion()) {
          state.at = performance.now();
          state.raf = requestAnimationFrame(step);
        } else {
          snapTo(m);
        }
      }
    }
  });
  resizeObserver.observe(container);
  // Also watch the first child wrapper if present so inner height changes fire ResizeObserver
  const observedChildren = new Set<Element>();
  const observeDirectChildren = () => {
    for (const child of Array.from(container.children)) {
      if (child === highlight || observedChildren.has(child)) continue;
      observedChildren.add(child);
      resizeObserver.observe(child);
    }
  };
  observeDirectChildren();

  // Initial sync
  updateScrollFade();
  sync(false);

  return {
    sync,
    destroy() {
      state.destroyed = true;
      if (mutationRaf) {
        cancelAnimationFrame(mutationRaf);
        mutationRaf = 0;
      }
      stopSpring();
      document.removeEventListener('pointerdown', onDocDown, true);
      document.removeEventListener('mousedown', onDocDown, true);
      document.removeEventListener('pointerup', onDocUp, true);
      document.removeEventListener('mouseup', onDocUp, true);
      document.removeEventListener('pointercancel', onResetPress, true);
      window.removeEventListener('blur', onResetPress);
      window.removeEventListener('noone:text-size-changed', onTextSizeChanged);
      container.removeEventListener('pointermove', onPointerMove);
      container.removeEventListener('pointerleave', onPointerLeave);
      container.removeEventListener('click', onClickCapture, true);
      container.removeEventListener('scroll', updateScrollFade);
      mutationObserver.disconnect();
      resizeObserver.disconnect();
      container.classList.remove('noone-nav-hl-on');
    },
  };
}

/**
 * Attaches magpie's "navlamp" torch lighting effect to a sidebar root element.
 * Smoothly lights the text and icon of the hovered non-active row under the
 * pointer and fades out gracefully as the pointer moves on.
 */
export function attachSidebarNavlamp(sidebarRoot: HTMLElement): () => void {
  const lit = new Map<HTMLElement, number>(); // textEl -> intensity 0..1
  let currentRow: HTMLElement | null = null;
  let currentText: HTMLElement | null = null;
  let tx = 0;
  let x = 0;
  let lastAt = 0;
  let raf = 0;
  let pointerHeld = false;
  let destroyed = false;

  sidebarRoot.classList.add('noone-navlamp');

  function findParts(row: HTMLElement): { text: HTMLElement | null; icon: HTMLElement | null } {
    const text =
      row.querySelector<HTMLElement>('[data-sidebar-lamp-text="true"]') ??
      row.querySelector<HTMLElement>(':scope > span:not([aria-hidden="true"])');
    const icon =
      row.querySelector<HTMLElement>('[data-sidebar-lamp-icon="true"]') ??
      row.querySelector<HTMLElement>(':scope > svg');
    return { text, icon };
  }

  function isRowActive(row: HTMLElement): boolean {
    return (
      row.getAttribute('data-sidebar-nav-active') === 'true' || row.hasAttribute('data-active')
    );
  }

  function isRowLitable(row: HTMLElement): boolean {
    if (!row.isConnected) return false;
    if (isRowActive(row)) return false;
    if (isRowDisabled(row)) return false;
    return true;
  }

  function clearElement(el: HTMLElement | null) {
    if (!el) return;
    el.classList.remove('noone-lamp-lit');
    el.style.removeProperty('--si');
    el.style.removeProperty('--lx');
    el.style.removeProperty('--iw');
  }

  function purgeNonLitableRows() {
    if (currentRow && !isRowLitable(currentRow)) {
      currentRow = null;
      currentText = null;
    }
    for (const textEl of Array.from(lit.keys())) {
      const row = textEl.closest<HTMLElement>(LAMP_ROW_SELECTOR);
      if (textEl.isConnected && row && isRowLitable(row)) continue;
      lit.delete(textEl);
      clearElement(textEl);
      if (row) clearElement(findParts(row).icon);
    }
  }

  function frame(now: number) {
    raf = 0;
    if (destroyed) return;

    const dt = lastAt ? Math.min(0.05, Math.max(0.001, (now - lastAt) / 1000)) : 1 / 60;
    lastAt = now;

    const calm = prefersReducedMotion();
    const activeText =
      currentRow && currentText && isRowLitable(currentRow) && currentText.isConnected
        ? currentText
        : null;

    if (activeText && !lit.has(activeText)) {
      lit.set(activeText, 0);
    }

    const xAlpha = 1 - Math.exp(-dt * LAMP_X_RATE);
    const inAlpha = 1 - Math.exp(-dt * LAMP_IN_RATE);
    const outAlpha = 1 - Math.exp(-dt * LAMP_OUT_RATE);

    x = calm ? tx : x + (tx - x) * xAlpha;
    let busy = Math.abs(tx - x) > 0.3;

    for (const [textEl, v] of lit) {
      const row = textEl.closest<HTMLElement>(LAMP_ROW_SELECTOR);
      const iconEl = row ? findParts(row).icon : null;

      if (!textEl.isConnected || !row || !isRowLitable(row)) {
        lit.delete(textEl);
        clearElement(textEl);
        clearElement(iconEl);
        continue;
      }

      const to = textEl === activeText ? 1 : 0;
      const nowVal = calm ? to : v + (to - v) * (to > v ? inAlpha : outAlpha);

      if (!to && nowVal < 0.015) {
        lit.delete(textEl);
        clearElement(textEl);
        clearElement(iconEl);
        continue;
      }

      if (Math.abs(to - nowVal) > 0.002) busy = true;
      lit.set(textEl, nowVal);

      const zoom = getEffectiveCssZoom();
      const textRect = textEl.getBoundingClientRect();
      textEl.classList.add('noone-lamp-lit');
      textEl.style.setProperty('--si', nowVal.toFixed(3));
      textEl.style.setProperty('--lx', `${((x - textRect.left) / zoom).toFixed(1)}px`);

      if (iconEl && iconEl.isConnected) {
        const iconRect = iconEl.getBoundingClientRect();
        const iconCenter = iconRect.left + iconRect.width / 2;
        const heat = lampHeat(Math.abs(x - iconCenter) / (LAMP_RADIUS * zoom));
        iconEl.classList.add('noone-lamp-lit');
        iconEl.style.setProperty('--si', nowVal.toFixed(3));
        iconEl.style.setProperty('--iw', heat.toFixed(3));
      }
    }

    if (busy) {
      raf = requestAnimationFrame(frame);
    } else {
      lastAt = 0;
    }
  }

  const schedule = () => {
    if (!raf && !destroyed) {
      lastAt = performance.now();
      raf = requestAnimationFrame(frame);
    }
  };

  const onPointerMove = (e: PointerEvent) => {
    if (e.pointerType === 'touch') return;
    // Freeze navlamp DOM/style mutations while a mouse button is held down so WebKit
    // never invalidates the clicked row's text layer between pointerdown and click.
    if (pointerHeld || (e.buttons & 1) !== 0) return;
    const target = e.target as HTMLElement | null;
    if (!target || target.closest(IGNORE_TARGET_SELECTOR)) {
      if (currentText) {
        currentRow = null;
        currentText = null;
        schedule();
      }
      return;
    }
    const row = target.closest<HTMLElement>(LAMP_ROW_SELECTOR);
    const nextText =
      row && sidebarRoot.contains(row) && isRowLitable(row) ? findParts(row).text : null;

    if (nextText && !currentText) {
      x = e.clientX;
    }
    tx = e.clientX;

    if (nextText !== currentText) {
      currentRow = nextText ? row : null;
      currentText = nextText;
    }
    if (currentText || lit.size > 0) {
      schedule();
    }
  };

  const onPointerDown = () => {
    pointerHeld = true;
    // Pause pending rAF style mutations during click press
    if (raf) {
      cancelAnimationFrame(raf);
      raf = 0;
    }
  };

  const onClickRelease = () => {
    pointerHeld = false;
    purgeNonLitableRows();
  };

  const onPointerRelease = () => {
    requestAnimationFrame(() => {
      if (destroyed) return;
      pointerHeld = false;
      purgeNonLitableRows();
      if (currentText || lit.size > 0) {
        schedule();
      }
    });
  };

  const onPointerLeave = () => {
    currentRow = null;
    currentText = null;
    if (lit.size > 0) schedule();
  };

  const mutationObserver = new MutationObserver(() => {
    purgeNonLitableRows();
  });
  mutationObserver.observe(sidebarRoot, {
    subtree: true,
    attributes: true,
    attributeFilter: ['data-sidebar-nav-active', 'data-active', 'disabled', 'aria-disabled'],
  });

  sidebarRoot.addEventListener('pointerdown', onPointerDown, { passive: true });
  sidebarRoot.addEventListener('pointermove', onPointerMove, { passive: true });
  sidebarRoot.addEventListener('pointerleave', onPointerLeave, { passive: true });
  sidebarRoot.addEventListener('click', onClickRelease, { capture: true, passive: true });
  window.addEventListener('pointerup', onPointerRelease, { passive: true });
  window.addEventListener('pointercancel', onPointerRelease, { passive: true });
  window.addEventListener('blur', onPointerRelease);

  return () => {
    destroyed = true;
    if (raf) cancelAnimationFrame(raf);
    mutationObserver.disconnect();
    sidebarRoot.removeEventListener('pointerdown', onPointerDown);
    sidebarRoot.removeEventListener('pointermove', onPointerMove);
    sidebarRoot.removeEventListener('pointerleave', onPointerLeave);
    sidebarRoot.removeEventListener('click', onClickRelease, true);
    window.removeEventListener('pointerup', onPointerRelease);
    window.removeEventListener('pointercancel', onPointerRelease);
    window.removeEventListener('blur', onPointerRelease);
    sidebarRoot.classList.remove('noone-navlamp');
    for (const textEl of lit.keys()) {
      const row = textEl.closest<HTMLElement>(LAMP_ROW_SELECTOR);
      clearElement(textEl);
      if (row) clearElement(findParts(row).icon);
    }
    lit.clear();
  };
}
