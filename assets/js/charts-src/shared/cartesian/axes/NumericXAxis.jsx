import React from "../../../lib/react.js";
import { numberTickFormatter } from "../../../utils/styleUtils.js";
const MIN_TICK_SPACING = 60;
export const NumericXAxis = ({
  scale,
  chartWidth,
  height,
  className,
  tickClassName,
  edgeAlign = false,
}) => {
  const tickCount = Math.max(2, Math.floor(chartWidth / MIN_TICK_SPACING));
  const ticks = scale.ticks(tickCount);
  return (
    <g className={className}>
      {ticks.map((tick, i) => {
        const anchor = edgeAlign
          ? i === 0
            ? "start"
            : i === ticks.length - 1
              ? "end"
              : "middle"
          : "middle";
        return (
          <text
            key={tick}
            className={tickClassName}
            x={scale(tick)}
            y={height / 2}
            textAnchor={anchor}
            dominantBaseline="middle"
          >
            {numberTickFormatter(tick)}
          </text>
        );
      })}
    </g>
  );
};
