import React, { useCallback, useState } from "../../lib/react.js";

/**
 * Per-element hover state for the charts where each element reports its own
 * identity on mouseover — funnel stages, pie/radial slices, heatmap cells. The
 * painter passes the hovered item straight in (`handleMouseMove(event, item)`),
 * so there's no hit-testing here.
 *
 * This is the counterpart to {@link useChartHover}, the position-based regime
 * where an SVG-level `findIndex(x, y)` resolves the index from the pointer
 * (radar, scatter, the cartesian line charts) — do not conflate the two.
 *
 * `T` defaults to `number` (the element index, used by funnel and the
 * categorical pie/radial); heatmap passes its richer `HoveredHeatmapCell`.
 */
export function usePerElementHover() {
  const [hovered, setHovered] = useState(null);
  const [mousePos, setMousePos] = useState(null);

  const handleMouseMove = useCallback((event, item) => {
    setHovered(item);
    setMousePos({ x: event.clientX, y: event.clientY });
  }, []);

  const handleMouseLeave = useCallback(() => {
    setHovered(null);
    setMousePos(null);
  }, []);

  return { hovered, mousePos, handleMouseMove, handleMouseLeave };
}
