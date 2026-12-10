import { MISSING_VALUE_LABEL } from "../../../utils/chartValue.js";

export const LEGEND_ITEM_LIMIT = 6;
export const SHOW_MORE_BREAKPOINT = 450;

export const resolveStackedLegendLayout = (layout, containerWidth, itemCount) => {
  const isShowMore =
    layout === "showMore" ||
    (layout === "auto" &&
      containerWidth !== undefined &&
      (containerWidth < SHOW_MORE_BREAKPOINT || itemCount > LEGEND_ITEM_LIMIT));
  const isScrollable = layout === "scrollable" || (layout === "auto" && !isShowMore);
  return { isShowMore, isScrollable };
};

export const formatStackedValue = (value, total, format, missing = false) => {
  if (missing) return MISSING_VALUE_LABEL;
  if (format === "number") return `${value}`;
  const pct = total > 0 ? (value / total) * 100 : 0;
  return `${pct.toFixed(1)}%`;
};
