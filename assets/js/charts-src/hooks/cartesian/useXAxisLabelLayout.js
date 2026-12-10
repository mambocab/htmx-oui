import React, { useMemo } from "../../lib/react.js";

import { parseLineHeight } from "../../utils/labelWrap.js";
import { layoutXAxisLabels } from "../../utils/xAxisLabelLayout.js";
import { useCanvasContextForLabelSize } from "../core/useCanvasContextForLabelSize.js";

/**
 * The x-axis label layout (`layoutXAxisLabels`) measured with the render-scope
 * tick font (`scopeRef` — see measureFontScope.ts).
 */
export const useXAxisLabelLayout = (data, categoryKey, options, scopeRef) => {
  const context = useCanvasContextForLabelSize(scopeRef);
  const { variant, slotWidth, maxHeight, condensed, visibleWidth, labelShare } = options;

  return useMemo(
    () =>
      layoutXAxisLabels(
        context,
        data.map((d) => String(d[categoryKey])),
        {
          variant,
          slotWidth,
          maxHeight,
          condensed,
          visibleWidth,
          labelShare,
          lineHeight: parseLineHeight(context.font),
        },
      ),
    [
      context,
      data,
      categoryKey,
      variant,
      slotWidth,
      maxHeight,
      condensed,
      visibleWidth,
      labelShare,
    ],
  );
};
