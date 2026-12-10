import React from "../../lib/react.js";
const DEFAULT_MIN_TICK_SPACING = 60;
export const VerticalGrid = ({
  xScale,
  chartWidth,
  chartHeight,
  className,
  minTickSpacing = DEFAULT_MIN_TICK_SPACING,
}) => {
  const tickCount = Math.max(2, Math.floor(chartWidth / minTickSpacing));
  const ticks = xScale.ticks(tickCount);
  return (
    <g className={className}>
      {ticks.map((t) => (
        <line key={t} x1={xScale(t)} x2={xScale(t)} y1={0} y2={chartHeight} />
      ))}
    </g>
  );
};
