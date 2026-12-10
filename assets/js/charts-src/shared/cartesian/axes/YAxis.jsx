import React from "../../../lib/react.js";
import { resolveTickCount } from "../../../utils/constants.js";
import { numberTickFormatter } from "../../../utils/styleUtils.js";
export const YAxis = ({
  scale,
  width,
  chartHeight,
  className,
  tickClassName,
  tickCount: tickCountOverride,
}) => {
  const tickCount = resolveTickCount(chartHeight, tickCountOverride);
  const ticks = scale.ticks(tickCount);
  return (
    <g className={className}>
      {ticks.map((tick) => (
        <text
          key={tick}
          className={tickClassName}
          x={width - 8}
          y={scale(tick)}
          textAnchor="end"
          dominantBaseline="middle"
        >
          {numberTickFormatter(tick)}
        </text>
      ))}
    </g>
  );
};
