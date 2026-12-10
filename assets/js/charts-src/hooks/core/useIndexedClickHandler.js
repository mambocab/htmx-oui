import { useCallback } from "../../lib/react.js";

/**
 * The click handler shared by the single-element painters (pie / radial /
 * funnel): map a clicked element's index back to its data item and forward it.
 * No-ops when `onClick` is absent. (The heatmap's handler is 3-arg —
 * row/column/key — and stays bespoke.)
 */
export function useIndexedClickHandler(items, onClick) {
  return useCallback((index) => onClick?.(items[index], index), [onClick, items]);
}
