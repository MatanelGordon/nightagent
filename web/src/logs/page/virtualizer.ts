type VirtualWindow = {
  count: number;
  first: number;
  rendered: number;
  renderedHeight?: number;
  rowHeight: number;
  scrollTop: number;
  viewportHeight: number;
  place: number;
};

export function virtualWindowTop({ count, first, rendered, rowHeight, renderedHeight = rendered * rowHeight, scrollTop, viewportHeight, place }: VirtualWindow): number {
  if (count <= 0 || rendered <= 0 || rowHeight <= 0) return 0;
  if (count * rowHeight <= viewportHeight) return 0;
  // With every row rendered there is nothing to place, and the end of a short list must not push its start out of reach.
  if (first === 0 && rendered >= count) return 0;
  if (place >= count - viewportHeight / rowHeight - 1) {
    const remaining = Math.max(0, count - first - rendered);
    return scrollTop + viewportHeight - renderedHeight - remaining * rowHeight;
  }
  return scrollTop - (place - first) * rowHeight;
}
