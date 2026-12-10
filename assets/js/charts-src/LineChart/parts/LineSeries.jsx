import React, { useMemo, useRef } from "../../lib/react.js";
import { AnimatedPath } from "../../shared/cartesian/AnimatedPath.jsx";
import { buildLineD, LINE_STRIDE, seriesCurve } from "../../shared/cartesian/seriesGeometry.js";
import {
  springPresets,
  useDataMorph,
  useIsomorphicLayoutEffect,
} from "../../shared/core/spring/index.js";
import { toChartNumber } from "../../utils/chartValue.js";
import { CHART_CLASS_PREFIX } from "../../utils/constants.js";
export const LineSeries = ({
  data,
  dataKeys,
  xScale,
  yScale,
  variant,
  categoryKey,
  colors,
  showDots,
  dotRadius,
  isAnimationActive,
}) => {
  const curve = seriesCurve(variant);
  // Target geometry per series: flat point pixels + the d built from them.
  // React commits these as the attributes (SSR/print/snap correct by
  // construction); the morph only ever writes BETWEEN target states.
  // A missing value is NaN, so the line breaks there.
  const seriesGeom = useMemo(() => {
    return dataKeys.map((key) => {
      const points = new Float64Array(data.length * LINE_STRIDE);
      data.forEach((row, i) => {
        const value = toChartNumber(row[key]);
        points[i * LINE_STRIDE] = xScale(String(row[categoryKey])) ?? 0;
        points[i * LINE_STRIDE + 1] = value === null ? NaN : yScale(value);
      });
      return { key, points, linePath: buildLineD(points, curve) };
    });
  }, [data, dataKeys, xScale, yScale, categoryKey, curve]);
  return (
    <g className={`${CHART_CLASS_PREFIX}-line-chart-lines`}>
      {seriesGeom.map(({ key, points, linePath }) => (
        <LineSeriesItem
          key={key}
          points={points}
          linePath={linePath}
          curve={curve}
          color={colors[key] ?? "#000"}
          showDots={showDots}
          dotRadius={dotRadius}
          isAnimationActive={isAnimationActive}
        />
      ))}
    </g>
  );
};
/**
 * One series' line (+ optional dots) under the spring data morph. When target
 * geometry changes with `isAnimationActive` on, the point vector springs from
 * its live position/velocity and `d` (and dot cx/cy) regenerate per ticker
 * tick — per-frame data churn (streaming) retargets the spring mid-flight and
 * converges, where the removed CSS `transition: d` restarted at progress 0 on
 * every write and pinned the rendered geometry. With the flag off (the
 * default, and every c1 surface) there is no morph at all: React's own
 * attribute commit IS the snap. The dots ride the same scalars, so stroke and
 * dots can never seam apart.
 */
function LineSeriesItem({
  points,
  linePath,
  curve,
  color,
  showDots,
  dotRadius,
  isAnimationActive,
}) {
  const pathRef = useRef(null);
  const dotsRef = useRef(null);
  const curveRef = useRef(curve);
  curveRef.current = curve;
  const aim = useDataMorph(springPresets.dataMorph, (values) => {
    pathRef.current?.setAttribute("d", buildLineD(values, curveRef.current));
    const dots = dotsRef.current?.children;
    if (dots) {
      const n = Math.min(dots.length, Math.floor(values.length / LINE_STRIDE));
      for (let i = 0; i < n; i++) {
        const cy = values[i * LINE_STRIDE + 1];
        // A missing point's dot stays hidden (React set display="none").
        if (!Number.isFinite(cy)) continue;
        const dot = dots[i];
        dot.setAttribute("cx", String(values[i * LINE_STRIDE]));
        dot.setAttribute("cy", String(cy));
      }
    }
  });
  // Pre-paint so a mid-glide retarget restores the animated geometry before
  // the freshly committed target attributes can flash.
  useIsomorphicLayoutEffect(() => {
    aim(points, !isAnimationActive);
  }, [points, isAnimationActive, aim]);
  // Dots: every point with showDots, else only lone points (no line of their own).
  const dotVisible = useMemo(() => {
    const n = points.length / LINE_STRIDE;
    const present = (i) => i >= 0 && i < n && Number.isFinite(points[i * LINE_STRIDE + 1]);
    return Array.from(
      { length: n },
      (_, i) => present(i) && (showDots || (!present(i - 1) && !present(i + 1))),
    );
  }, [points, showDots]);
  const anyDot = dotVisible.some(Boolean);
  return (
    <g>
      <AnimatedPath
        d={linePath}
        color={color}
        className={`${CHART_CLASS_PREFIX}-line-chart-line`}
        isAnimationActive={isAnimationActive}
        pathRef={pathRef}
      />
      {anyDot && (
        // One circle per point keeps the morph's index mapping; extras are hidden.
        <g ref={dotsRef}>
          {dotVisible.map((visible, i) => {
            const cy = points[i * LINE_STRIDE + 1];
            return (
              <circle
                key={i}
                cx={points[i * LINE_STRIDE]}
                cy={Number.isFinite(cy) ? cy : 0}
                r={dotRadius}
                fill={color}
                display={visible ? undefined : "none"}
                className={`${CHART_CLASS_PREFIX}-line-chart-dot`}
              />
            );
          })}
        </g>
      )}
    </g>
  );
}
