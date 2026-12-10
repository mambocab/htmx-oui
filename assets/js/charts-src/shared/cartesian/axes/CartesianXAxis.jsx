import React from "../../../lib/react.js";
import { CondensedXAxis } from "./CondensedXAxis.jsx";
import { XAxis } from "./XAxis.jsx";
/**
 * The scroll-vs-fit x-axis switch shared by the cartesian line charts
 * (area / line / bar). `scroll` mode renders the full <XAxis> (multi-line
 * ticks, group width, label interval); `fit` mode renders the
 * <CondensedXAxis>. Area and line were byte-identical here; bar differs only by
 * omitting `widthOfGroup`. Heatmap's x-axis is deliberately different (its own
 * single-line variant, no angled branch) and is NOT routed through this.
 */
export const CartesianXAxis = ({
  mode,
  scale,
  classPrefix,
  tickVariant,
  widthOfGroup,
  labelHeight,
  labelInterval = 1,
  labelWidth,
  maxLines,
  angle,
  chartWidth,
  yAxisWidth,
}) =>
  mode === "scroll" ? (
    <XAxis
      scale={scale}
      tickVariant={tickVariant}
      widthOfGroup={widthOfGroup}
      labelHeight={labelHeight}
      labelInterval={labelInterval}
      maxLines={maxLines}
      classPrefix={classPrefix}
    />
  ) : (
    <CondensedXAxis
      scale={scale}
      angle={angle}
      labelInterval={labelInterval}
      labelWidth={labelWidth}
      maxLines={maxLines}
      labelHeight={labelHeight}
      chartWidth={chartWidth}
      yAxisWidth={yAxisWidth}
      classPrefix={classPrefix}
    />
  );
