import { expect, type Page } from '@playwright/test';

export interface BadgeClippingViolation {
  text: string;
  testId: string | null;
  reason: string;
}

export async function assertVisibleBadgesUnclipped(page: Page, context: string): Promise<void> {
  const result = await page.evaluate(() => {
    const badges = Array.from(document.querySelectorAll<HTMLElement>('[data-slot="badge"]'));
    const violations: BadgeClippingViolation[] = [];
    let checkedCount = 0;

    for (const badge of badges) {
      const cs = getComputedStyle(badge);
      if (cs.display === 'none' || cs.visibility === 'hidden' || parseFloat(cs.opacity) === 0) {
        continue;
      }
      const rect = badge.getBoundingClientRect();
      if (rect.width <= 0 || rect.height <= 0) {
        continue;
      }
      checkedCount++;

      const text = (badge.textContent || '').trim();
      const testId = badge.getAttribute('data-testid');

      if (cs.overflowX !== 'visible' || cs.overflowY !== 'visible') {
        violations.push({
          text,
          testId,
          reason: `expected overflow visible, got ${cs.overflowX}/${cs.overflowY}`,
        });
      }

      if (cs.transitionProperty === 'all' || cs.transitionProperty.includes('width')) {
        violations.push({
          text,
          testId,
          reason: `disallowed geometric transition-property: ${cs.transitionProperty}`,
        });
      }

      const cornerShape = cs.getPropertyValue('corner-shape').trim();
      if (cornerShape && cornerShape !== 'round' && cornerShape !== 'superellipse(1)') {
        violations.push({
          text,
          testId,
          reason: `badge must use round corner-shape (got ${cornerShape})`,
        });
      }

      if (
        badge.scrollWidth > badge.clientWidth + 1 ||
        badge.scrollHeight > badge.clientHeight + 1
      ) {
        violations.push({
          text,
          testId,
          reason: `internal scroll overflow (${badge.scrollWidth}x${badge.scrollHeight} > ${badge.clientWidth}x${badge.clientHeight})`,
        });
      }

      const borderL = parseFloat(cs.borderLeftWidth) || 0;
      const borderR = parseFloat(cs.borderRightWidth) || 0;
      const borderT = parseFloat(cs.borderTopWidth) || 0;
      const borderB = parseFloat(cs.borderBottomWidth) || 0;

      const range = document.createRange();
      range.selectNodeContents(badge);
      const contentRect = range.getBoundingClientRect();
      if (contentRect.width > 0 && contentRect.height > 0) {
        const innerLeft = rect.left + borderL;
        const innerRight = rect.right - borderR;
        const innerTop = rect.top + borderT;
        const innerBottom = rect.bottom - borderB;
        if (
          contentRect.left < innerLeft - 1 ||
          contentRect.right > innerRight + 1 ||
          contentRect.top < innerTop - 1 ||
          contentRect.bottom > innerBottom + 1
        ) {
          violations.push({
            text,
            testId,
            reason: `content bounds [${contentRect.left.toFixed(1)},${contentRect.top.toFixed(1)},${contentRect.right.toFixed(1)},${contentRect.bottom.toFixed(1)}] exceed badge inner border box [${innerLeft.toFixed(1)},${innerTop.toFixed(1)},${innerRight.toFixed(1)},${innerBottom.toFixed(1)}]`,
          });
        }
      }

      const td = badge.closest('td, th');
      if (td) {
        const tdRect = td.getBoundingClientRect();
        if (rect.left < tdRect.left - 1 || rect.right > tdRect.right + 1) {
          violations.push({
            text,
            testId,
            reason: `badge horizontal box [${rect.left.toFixed(1)}..${rect.right.toFixed(1)}] exceeds table cell [${tdRect.left.toFixed(1)}..${tdRect.right.toFixed(1)}]`,
          });
        }
      }

      let anc = badge.parentElement;
      while (anc && anc !== document.body) {
        const acs = getComputedStyle(anc);
        const clipsX = acs.overflowX === 'hidden' || acs.overflowX === 'clip';
        const clipsY = acs.overflowY === 'hidden' || acs.overflowY === 'clip';
        const isScrollViewport =
          acs.overflowX === 'auto' ||
          acs.overflowX === 'scroll' ||
          acs.overflowY === 'auto' ||
          acs.overflowY === 'scroll';
        if ((clipsX || clipsY) && !isScrollViewport) {
          const ar = anc.getBoundingClientRect();
          const insideScroller = badge.closest('.noone-scroll-viewport');
          const scrolledPastWrapper =
            insideScroller && anc.contains(insideScroller) && insideScroller !== anc;
          if (!scrolledPastWrapper) {
            if (clipsX && (rect.left < ar.left - 0.75 || rect.right > ar.right + 0.75)) {
              violations.push({
                text,
                testId,
                reason: `clipped horizontally by ancestor <${anc.tagName.toLowerCase()}> [${ar.left.toFixed(1)}..${ar.right.toFixed(1)}] vs badge [${rect.left.toFixed(1)}..${rect.right.toFixed(1)}]`,
              });
              break;
            }
            if (clipsY && (rect.top < ar.top - 0.75 || rect.bottom > ar.bottom + 0.75)) {
              violations.push({
                text,
                testId,
                reason: `clipped vertically by ancestor <${anc.tagName.toLowerCase()}> [${ar.top.toFixed(1)}..${ar.bottom.toFixed(1)}] vs badge [${rect.top.toFixed(1)}..${rect.bottom.toFixed(1)}]`,
              });
              break;
            }
          }
        }
        anc = anc.parentElement;
      }
    }

    return { checkedCount, violations };
  });

  expect(result.checkedCount, `${context}: expected at least one visible badge`).toBeGreaterThan(0);
  expect(result.violations, `${context}: badge clipping violations`).toEqual([]);
}
