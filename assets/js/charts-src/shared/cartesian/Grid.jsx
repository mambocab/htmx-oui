import React from "../../lib/react.js";
import { CHART_CLASS_PREFIX, resolveTickCount } from "../../utils/constants.js";
export const Grid = ({
  yScale,
  chartWidth,
  chartHeight,
  className,
  tickCount: tickCountOverride,
}) => {
  const tickCount = resolveTickCount(chartHeight, tickCountOverride);
  const ticks = yScale.ticks(tickCount);
  // Emphasize the zero baseline only when the domain actually spans negatives —
  // for all-positive charts tick 0 sits at the chart bottom and must stay a
  // regular (dashed) gridline, pixel-identical to before negative support.
  const spansNegative = (yScale.domain()[0] ?? 0) < 0;
  return (
    <g className={className}>
      {ticks.map((tick) => (
        <line
          key={tick}
          className={
            spansNegative && tick === 0 ? `${CHART_CLASS_PREFIX}-grid-zero-line` : undefined
          }
          x1={0}
          x2={chartWidth}
          y1={yScale(tick)}
          y2={yScale(tick)}
        />
      ))}
    </g>
  );
};
