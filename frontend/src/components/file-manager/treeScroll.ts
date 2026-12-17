export interface TreeScrollComputationInput {
  containerScrollTop: number;
  containerClientHeight: number;
  containerScrollHeight: number;
  rowOffsetTop: number;
  rowHeight: number;
  forceAlign?: boolean;
}

const EDGE_PADDING_PX = 8;
const MAX_TOP_OFFSET_PX = 96;
const TOP_OFFSET_RATIO = 0.3;

export function computeTreeScrollTarget(input: TreeScrollComputationInput): number | null {
  const {
    containerScrollTop,
    containerClientHeight,
    containerScrollHeight,
    rowOffsetTop,
    rowHeight,
    forceAlign = false,
  } = input;

  if (containerClientHeight <= 0 || containerScrollHeight <= containerClientHeight) {
    return null;
  }

  const maxScrollTop = containerScrollHeight - containerClientHeight;
  const viewTop = containerScrollTop + EDGE_PADDING_PX;
  const viewBottom = containerScrollTop + containerClientHeight - EDGE_PADDING_PX;
  const rowBottom = rowOffsetTop + rowHeight;
  const alreadyVisible = rowOffsetTop >= viewTop && rowBottom <= viewBottom;

  if (!forceAlign && alreadyVisible) {
    return null;
  }

  // Position the selected row in the upper third so both parent context and expanded children remain visible.
  const preferredTopOffset = Math.min(
    Math.round(containerClientHeight * TOP_OFFSET_RATIO),
    MAX_TOP_OFFSET_PX
  );
  const target = Math.max(0, Math.min(maxScrollTop, Math.round(rowOffsetTop - preferredTopOffset)));

  if (Math.abs(target - containerScrollTop) < 1) {
    return null;
  }
  return target;
}
