import React, { useMemo, useRef } from "../../lib/react.js";
import { AnimatedPath } from "../../shared/cartesian/AnimatedPath.jsx";
import {
  AREA_STRIDE,
  buildAreaD,
  buildAreaEdgeD,
  seriesCurve,
} from "../../shared/cartesian/seriesGeometry.js";
import {
  springPresets,
  useDataMorph,
  useIsomorphicLayoutEffect,
} from "../../shared/core/spring/index.js";
import { toChartNumber } from "../../utils/chartValue.js";
import { CHART_CLASS_PREFIX } from "../../utils/constants.js";
/** Stacked: clip ranges for each run of rows with a value, and which rows get a dot. */
function stackedVisibility(drawn, x, step) {
  const runs = [];
  const dots = drawn.map(() => false);
  const last = drawn.length - 1;
  let start = -1;
  drawn.forEach((on, i) => {
    if (on && start < 0) start = i;
    if (start >= 0 && (!on || i === last)) {
      const end = on ? i : i - 1;
      if (step) {
        const x0 = start > 0 ? (x(start - 1) + x(start)) / 2 : x(start);
        const x1 = end < last ? (x(end) + x(end + 1)) / 2 : x(end);
        runs.push([x0, x1]);
      } else if (start === end) {
        dots[start] = true;
      } else {
        runs.push([x(start), x(end)]);
      }
      start = -1;
    }
  });
  return { runs, dots };
}
export const AreaSeries = ({
  data,
  dataKeys,
  xScale,
  yScale,
  variant,
  stackedData,
  stackDrawn,
  categoryKey,
  transformedKeys,
  colors,
  chartId,
  isAnimationActive,
}) => {
  const curve = seriesCurve(variant);
  // Target geometry per series: flat `[x, y0, y1, yEdge]` pixel scalars (see
  // seriesGeometry.ts for the layout) + the two paths built from them. React
  // commits these as the attributes; the morph only writes BETWEEN targets.
  const seriesGeom = useMemo(() => {
    const xAt = (i) => xScale(String(data[i][categoryKey])) ?? 0;
    if (stackedData) {
      // All bands share the same points; a missing value adds 0 and is clipped out.
      return stackedData.map((series) => {
        const points = series;
        const values = new Float64Array(points.length * AREA_STRIDE);
        const drawn = points.map((_, i) => stackDrawn?.[i]?.[series.index] ?? true);
        const { runs, dots } = stackedVisibility(drawn, xAt, variant === "step");
        points.forEach((point, i) => {
          values[i * AREA_STRIDE] = xAt(i);
          values[i * AREA_STRIDE + 1] = yScale(point[0]);
          values[i * AREA_STRIDE + 2] = yScale(point[1]);
          // Stroke the running total after this series.
          values[i * AREA_STRIDE + 3] = yScale(point[1]);
        });
        return {
          key: series.key,
          values,
          dots,
          clipRuns: runs,
          areaPath: buildAreaD(values, curve),
          linePath: buildAreaEdgeD(values, curve),
        };
      });
    }
    // Not stacked: a missing value is NaN, so the area breaks there.
    return dataKeys.map((key) => {
      const values = new Float64Array(data.length * AREA_STRIDE);
      const present = [];
      data.forEach((row, i) => {
        const value = toChartNumber(row[key]);
        const y = value === null ? NaN : yScale(value);
        present[i] = value !== null;
        values[i * AREA_STRIDE] = xAt(i);
        values[i * AREA_STRIDE + 1] = yScale(0);
        values[i * AREA_STRIDE + 2] = y;
        values[i * AREA_STRIDE + 3] = y;
      });
      // A point with gaps on both sides gets a dot.
      return {
        key,
        values,
        dots: present.map((p, i) => p && !present[i - 1] && !present[i + 1]),
        clipRuns: null,
        areaPath: buildAreaD(values, curve),
        linePath: buildAreaEdgeD(values, curve),
      };
    });
  }, [data, dataKeys, xScale, yScale, stackedData, stackDrawn, categoryKey, curve, variant]);
  return (
    <g className={`${CHART_CLASS_PREFIX}-area-chart-areas`}>
      {seriesGeom.map(({ key, values, dots, clipRuns, areaPath, linePath }) => (
        <AreaSeriesItem
          key={key}
          values={values}
          dots={dots}
          clipRuns={clipRuns}
          clipId={`clip-${chartId}-${transformedKeys[key]}`}
          areaPath={areaPath}
          linePath={linePath}
          curve={curve}
          color={colors[key] ?? "#000"}
          gradientId={`grad-${chartId}-${transformedKeys[key]}`}
          isAnimationActive={isAnimationActive}
        />
      ))}
    </g>
  );
};
/**
 * One series' fill + value-edge stroke under the spring data morph — same
 * design as LineSeriesItem (see there for the streaming rationale). ONE morph
 * drives both paths from the same scalars, so fill and stroke can never seam
 * apart mid-animation.
 */
function AreaSeriesItem({
  values,
  dots: dotMask,
  clipRuns,
  clipId,
  areaPath,
  linePath,
  curve,
  color,
  gradientId,
  isAnimationActive,
}) {
  const areaRef = useRef(null);
  const lineRef = useRef(null);
  const dotsRef = useRef(null);
  const curveRef = useRef(curve);
  curveRef.current = curve;
  const aim = useDataMorph(springPresets.dataMorph, (animated) => {
    areaRef.current?.setAttribute("d", buildAreaD(animated, curveRef.current));
    lineRef.current?.setAttribute("d", buildAreaEdgeD(animated, curveRef.current));
    const dots = dotsRef.current?.children;
    if (dots) {
      const n = Math.min(dots.length, Math.floor(animated.length / AREA_STRIDE));
      for (let i = 0; i < n; i++) {
        const cy = animated[i * AREA_STRIDE + 3];
        if (!Number.isFinite(cy)) continue;
        const dot = dots[i];
        dot.setAttribute("cx", String(animated[i * AREA_STRIDE]));
        dot.setAttribute("cy", String(cy));
      }
    }
  });
  // Pre-paint so a mid-glide retarget restores the animated geometry before
  // the freshly committed target attributes can flash.
  useIsomorphicLayoutEffect(() => {
    aim(values, !isAnimationActive);
  }, [values, isAnimationActive, aim]);
  // Clip stacked series to where they're drawn (1px pad for the stroke).
  const clip = clipRuns ? `url(#${clipId})` : undefined;
  return (
    <g>
      {clipRuns && (
        <defs>
          <clipPath id={clipId}>
            {clipRuns.map(([x0, x1], r) => (
              <rect key={r} x={x0 - 1} y={-1e5} width={x1 - x0 + 2} height={2e5} />
            ))}
          </clipPath>
        </defs>
      )}
      <path
        ref={areaRef}
        className={`${CHART_CLASS_PREFIX}-area-chart-area-path${isAnimationActive ? ` ${CHART_CLASS_PREFIX}-area-chart-area-path--animated` : ""}`}
        d={areaPath}
        fill={`url(#${gradientId})`}
        clipPath={clip}
      />
      <AnimatedPath
        d={linePath}
        color={color}
        className={`${CHART_CLASS_PREFIX}-area-chart-area-line`}
        isAnimationActive={isAnimationActive}
        pathRef={lineRef}
        clipPath={clip}
      />
      {dotMask.some(Boolean) && (
        // One circle per point keeps the morph's index → dot mapping intact.
        <g ref={dotsRef}>
          {dotMask.map((lone, i) => {
            const cy = values[i * AREA_STRIDE + 3];
            return (
              <circle
                key={i}
                cx={values[i * AREA_STRIDE]}
                cy={Number.isFinite(cy) ? cy : 0}
                r={3}
                fill={color}
                display={lone ? undefined : "none"}
                className={`${CHART_CLASS_PREFIX}-area-chart-dot`}
              />
            );
          })}
        </g>
      )}
    </g>
  );
}
