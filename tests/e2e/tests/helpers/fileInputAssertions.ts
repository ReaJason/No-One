import { expect, type Locator } from '@playwright/test';

export interface FileInputAlignmentOptions {
  maxCenterOffsetPx?: number;
}

export interface FileInputAlignmentMetrics {
  scale: number;
  topGapCss: number;
  bottomGapCss: number;
  centerOffsetCss: number;
  hasInk: boolean;
}

export async function measureFileInputAlignment(
  locator: Locator
): Promise<FileInputAlignmentMetrics> {
  await expect(locator).toBeVisible();
  await locator.evaluate(async (el) => {
    const dialog = el.closest('[data-slot="dialog-content"]');
    const animations = [...el.getAnimations(), ...(dialog ? dialog.getAnimations() : [])];
    await Promise.allSettled(animations.map((anim) => anim.finished));
    if (document.fonts) {
      await document.fonts.ready;
    }
  });

  const box = await locator.boundingBox();
  expect(box).not.toBeNull();
  const cssHeight = box!.height;
  expect(cssHeight).toBeGreaterThan(0);

  const png = await locator.screenshot({ animations: 'disabled' });
  return locator.page().evaluate(
    async ({ b64, heightCss }) => {
      const img = new Image();
      img.src = `data:image/png;base64,${b64}`;
      await img.decode();

      const canvas = document.createElement('canvas');
      canvas.width = img.width;
      canvas.height = img.height;
      const ctx = canvas.getContext('2d');
      if (!ctx) {
        throw new Error('2D canvas context unavailable');
      }
      ctx.drawImage(img, 0, 0);
      const { data, width, height } = ctx.getImageData(0, 0, canvas.width, canvas.height);

      const scale = height / heightCss;
      const padX = Math.ceil(10 * scale);
      const padY = Math.ceil(3 * scale);
      const bgX = Math.min(width - 1, Math.max(0, Math.ceil(4 * scale)));
      const bgY = Math.floor(height / 2);
      const bgIdx = (bgY * width + bgX) * 4;
      const bgR = data[bgIdx];
      const bgG = data[bgIdx + 1];
      const bgB = data[bgIdx + 2];

      let minY = height;
      let maxY = -1;
      for (let y = padY; y < height - padY; y++) {
        for (let x = padX; x < width - padX; x++) {
          const idx = (y * width + x) * 4;
          const diff =
            Math.abs(data[idx] - bgR) +
            Math.abs(data[idx + 1] - bgG) +
            Math.abs(data[idx + 2] - bgB);
          if (diff > 45) {
            if (y < minY) minY = y;
            if (y > maxY) maxY = y;
          }
        }
      }

      if (maxY < minY) {
        return { scale, topGapCss: 0, bottomGapCss: 0, centerOffsetCss: 0, hasInk: false };
      }
      const topGapCss = +(minY / scale).toFixed(2);
      const bottomGapCss = +((height - 1 - maxY) / scale).toFixed(2);
      const centerOffsetCss = +(((minY + maxY) / 2 - (height - 1) / 2) / scale).toFixed(2);
      return { scale, topGapCss, bottomGapCss, centerOffsetCss, hasInk: true };
    },
    { b64: png.toString('base64'), heightCss: cssHeight }
  );
}

export async function expectFileInputVerticallyCentered(
  locator: Locator,
  options: FileInputAlignmentOptions = {}
): Promise<FileInputAlignmentMetrics> {
  const maxCenterOffsetPx = options.maxCenterOffsetPx ?? 1.0;
  await expect(locator).toBeVisible();

  const padding = await locator.evaluate((el) => {
    const cs = getComputedStyle(el);
    return { paddingTop: cs.paddingTop, paddingBottom: cs.paddingBottom };
  });
  expect(padding).toEqual({ paddingTop: '0px', paddingBottom: '0px' });

  const metrics = await measureFileInputAlignment(locator);
  expect(metrics.hasInk).toBe(true);
  expect(
    Math.abs(metrics.centerOffsetCss),
    `file input text vertical offset ${metrics.centerOffsetCss}px exceeds ${maxCenterOffsetPx}px (top=${metrics.topGapCss}px, bottom=${metrics.bottomGapCss}px)`
  ).toBeLessThanOrEqual(maxCenterOffsetPx);

  return metrics;
}
