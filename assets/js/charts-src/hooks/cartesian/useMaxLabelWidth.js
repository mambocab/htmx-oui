import React, { useMemo } from "../../lib/react.js";

import { useCanvasContextForLabelSize } from "../core/useCanvasContextForLabelSize.js";

/**
 * Measures the pixel width of each category label and returns the maximum width found.
 * Uses a canvas context to accurately measure text dimensions based on the
 * render-scope font (`scopeRef` — see measureFontScope.ts).
 */
export const useMaxLabelWidth = (data, categoryKey, scopeRef) => {
  const context = useCanvasContextForLabelSize(scopeRef);

  return useMemo(() => {
    if (!data || data.length === 0) {
      return 0;
    }

    let maxWidth = 0;

    for (const item of data) {
      const labelValue = String(item[categoryKey] ?? "");
      const metrics = context.measureText(labelValue);
      const width = metrics.width;

      if (width > maxWidth) {
        maxWidth = width;
      }
    }

    return maxWidth;
  }, [data, categoryKey, context]);
};
