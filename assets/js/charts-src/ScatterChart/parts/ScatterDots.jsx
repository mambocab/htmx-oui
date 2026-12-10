import React from "../../lib/react.js";
import { CHART_CLASS_PREFIX } from "../../utils/constants.js";
import { entranceProps } from "../../utils/entranceUtils.js";
export const ScatterDots = ({
  datasets,
  xScale,
  yScale,
  colorMap,
  dotRadius,
  hoveredPoint,
  animate,
}) => {
  return (
    <g className={`${CHART_CLASS_PREFIX}-scatter-chart-dots`}>
      {datasets.map(({ dataset: ds, originalIndex }) => {
        const color = colorMap[ds.name] ?? "#000";
        const isHoveredDataset = hoveredPoint?.datasetName === ds.name;
        const hasHover = hoveredPoint !== null;
        return (
          <g key={ds.name}>
            {ds.data.map((pt, ptIdx) => {
              const isHoveredDot = isHoveredDataset && hoveredPoint?.pointIndex === ptIdx;
              const r = isHoveredDot ? dotRadius * 1.5 : dotRadius;
              // fill/stroke-opacity, NOT opacity — the entrance's forwards
              // fill holds opacity:1 (dead dim) AND an inline opacity:1 would
              // defeat the --animated class's pre-delay opacity:0 (stagger
              // flash). Both sub-properties together ≡ opacity for a dot.
              const dim = hasHover && !isHoveredDataset ? 0.3 : 1;
              const { className, animationDelay } = entranceProps(
                animate,
                `${CHART_CLASS_PREFIX}-scatter-chart-dot--animated`,
                originalIndex * 80,
              );
              return (
                <circle
                  key={ptIdx}
                  cx={xScale(pt.x)}
                  cy={yScale(pt.y)}
                  r={r}
                  fill={color}
                  className={`${CHART_CLASS_PREFIX}-scatter-chart-dot ${className}`}
                  style={{
                    fillOpacity: dim,
                    strokeOpacity: dim,
                    animationDelay,
                  }}
                />
              );
            })}
          </g>
        );
      })}
    </g>
  );
};
