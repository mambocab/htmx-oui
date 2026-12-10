import { stack, stackOffsetNone, stackOrderNone } from "d3-shape";
import { useMemo } from "../../lib/react.js";

import { stackValues } from "../../utils/chartValue.js";

/**
 * d3's stackOffsetDiverging with ONE change: zero-value segments ride the
 * positive running total instead of being re-based to [0, 0]. d3's zero branch
 * (`d[0] = 0, d[1] = dy`) pins zeros to the baseline, which visibly drops a
 * stacked AREA series' band/line to the floor wherever a value is exactly 0 —
 * stackOffsetNone (the previous offset) kept zeros at the running cumulative.
 * With this branch, all-non-negative data produces output identical to
 * stackOffsetNone (pixel-compat), while mixed signs still diverge: positives
 * stack up from zero, negatives stack down.
 */
export const stackOffsetDivergingZeroPreserving = (series, order) => {
  const orderArr = Array.from(order);
  const n = series.length;
  if (n === 0) return;
  const m = series[orderArr[0]].length;
  for (let j = 0; j < m; ++j) {
    let positiveSum = 0;
    let negativeSum = 0;
    for (let i = 0; i < n; ++i) {
      const d = series[orderArr[i]][j];
      const dy = d[1] - d[0];
      if (dy > 0) {
        d[0] = positiveSum;
        d[1] = positiveSum += dy;
      } else if (dy < 0) {
        d[1] = negativeSum;
        d[0] = negativeSum += dy;
      } else {
        // Zero: ride the positive running total (d3 re-bases to [0, dy]).
        d[0] = positiveSum;
        d[1] = positiveSum;
      }
    }
  }
};

export const useStackedData = (data, dataKeys, stacked, stackOffset = "sign") => {
  return useMemo(() => {
    if (!stacked || dataKeys.length === 0) return null;

    // A missing value adds 0 (never NaN, which breaks the running total).
    const { values } = stackValues(data, dataKeys);
    const column = new Map(dataKeys.map((key, k) => [key, k]));
    const stackGenerator = stack()
      .keys(dataKeys)
      .value((_row, key, i) => values[i]?.[column.get(key)] ?? 0)
      .order(stackOrderNone)
      .offset(stackOffset === "none" ? stackOffsetNone : stackOffsetDivergingZeroPreserving);

    return stackGenerator(data);
  }, [data, dataKeys, stacked, stackOffset]);
};
