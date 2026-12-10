import React from "../../../lib/react.js";
import { useCanvasContextForLabelSize } from "../../../hooks/core/useCanvasContextForLabelSize.js";
import {
  MAX_LABEL_LINES,
  parseLineHeight,
  truncateToWidth,
  wrapLabelLines,
} from "../../../utils/labelWrap.js";
import { LabelTooltip } from "../../core/LabelTooltip/LabelTooltip.jsx";
const X_AXIS_TOP_GAP = 4;
/** Space kept between neighbouring labels on a thinned axis. */
const THINNED_LABEL_GAP = 8;
function isBandScale(scale) {
  return typeof scale.paddingInner === "function";
}
/**
 * X-axis category labels as native SVG `<text>` (multi-line via `<tspan>`,
 * measured-trim ellipsis), matching the YAxis/CondensedXAxis. Native text — rather
 * than `<foreignObject>` HTML — so labels survive print/PDF and server-side
 * rasterization. A transparent `<rect>` provides the hover target for the
 * full-label tooltip when a label is truncated.
 */
export const XAxis = ({
  scale,
  tickVariant,
  widthOfGroup,
  labelHeight,
  labelInterval = 1,
  maxLines = MAX_LABEL_LINES,
  classPrefix,
}) => {
  const ctx = useCanvasContextForLabelSize();
  const lineHeight = parseLineHeight(ctx.font);
  const domain = scale.domain();
  const band = isBandScale(scale);
  const bandWidth = band ? scale.bandwidth() : (widthOfGroup ?? 0);
  const step = band ? scale.step() : (widthOfGroup ?? 0);
  const shown = domain
    .map((_, i) => i)
    .filter((i) => labelInterval <= 1 || i % labelInterval === 0 || i === domain.length - 1);
  // The last label is always shown; a regular label too close before it makes
  // way, so neither is squeezed.
  if (labelInterval > 1 && shown.length > 2) {
    const [prev, last] = shown.slice(-2);
    if (last - prev < labelInterval) shown.splice(-2, 1);
  }
  // On a thinned axis a label may use the room up to its nearest shown
  // neighbour, not just its own category.
  const labelWidthAt = (pos) => {
    if (labelInterval <= 1) return bandWidth;
    const i = shown[pos];
    const gaps = [shown[pos - 1], shown[pos + 1]]
      .filter((n) => n !== undefined)
      .map((n) => Math.abs(n - i));
    const span = gaps.length ? Math.min(...gaps) : 1;
    return Math.max(bandWidth, step * span - THINNED_LABEL_GAP);
  };
  return (
    <g className={`${classPrefix}-x-axis`}>
      {shown.map((i, pos) => {
        const category = domain[i];
        const labelWidth = labelWidthAt(pos);
        const rawX = scale(category) ?? 0;
        const cx = band ? rawX + bandWidth / 2 : rawX;
        const label = String(category);
        const lines =
          tickVariant === "multiLine"
            ? wrapLabelLines(ctx, label, labelWidth, maxLines)
            : [truncateToWidth(ctx, label, labelWidth)];
        const truncated = lines.some((line) => line.endsWith("…"));
        const text = (
          <text
            x={cx}
            y={X_AXIS_TOP_GAP}
            textAnchor="middle"
            dominantBaseline="hanging"
            className={`${classPrefix}-x-tick`}
          >
            {lines.map((line, li) => (
              <tspan key={li} x={cx} dy={li === 0 ? 0 : lineHeight}>
                {line}
              </tspan>
            ))}
          </text>
        );
        return (
          <LabelTooltip key={category} content={label} disabled={!truncated}>
            <g>
              {truncated && (
                <rect
                  x={cx - labelWidth / 2}
                  y={0}
                  width={labelWidth}
                  height={labelHeight}
                  fill="transparent"
                />
              )}
              {text}
            </g>
          </LabelTooltip>
        );
      })}
    </g>
  );
};
