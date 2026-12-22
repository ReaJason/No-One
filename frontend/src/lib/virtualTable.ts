export interface VirtualRowLayoutParams {
  count: number;
  getRowHeight: (index: number) => number;
  scrollTop: number;
  viewportHeight: number;
  overscan: number;
  headerHeight: number;
}

export interface VirtualRowLayout {
  offsets: Float64Array;
  totalBodyHeight: number;
  startIndex: number;
  endIndex: number;
  topSpacerHeight: number;
  bottomSpacerHeight: number;
}

function lowerBoundOffset(offsets: Float64Array, count: number, target: number): number {
  let lo = 0;
  let hi = count;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    if (offsets[mid + 1] <= target) {
      lo = mid + 1;
    } else {
      hi = mid;
    }
  }
  return lo;
}

export function computeVirtualRowLayout(params: VirtualRowLayoutParams): VirtualRowLayout {
  const { count, getRowHeight, scrollTop, viewportHeight, overscan, headerHeight } = params;
  const offsets = new Float64Array(count + 1);
  if (count <= 0) {
    return {
      offsets,
      totalBodyHeight: 0,
      startIndex: 0,
      endIndex: 0,
      topSpacerHeight: 0,
      bottomSpacerHeight: 0,
    };
  }

  let acc = 0;
  for (let i = 0; i < count; i += 1) {
    offsets[i] = acc;
    const h = getRowHeight(i);
    acc += h > 0 ? h : 1;
  }
  offsets[count] = acc;

  const visibleTop = Math.max(0, scrollTop - headerHeight);
  const visibleBottom = Math.max(
    visibleTop,
    scrollTop + Math.max(1, viewportHeight) - headerHeight
  );
  const firstVisible = lowerBoundOffset(offsets, count, visibleTop);
  const lastVisible = lowerBoundOffset(offsets, count, visibleBottom);

  const startIndex = Math.max(0, firstVisible - overscan);
  const endIndex = Math.min(count, lastVisible + 1 + overscan);

  return {
    offsets,
    totalBodyHeight: acc,
    startIndex,
    endIndex,
    topSpacerHeight: offsets[startIndex],
    bottomSpacerHeight: Math.max(0, acc - offsets[endIndex]),
  };
}
