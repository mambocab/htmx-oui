import { useCallback, useState } from "../../lib/react.js";

export function useSeriesVisibility(seriesKeys) {
  const [hiddenSeries, setHiddenSeries] = useState(new Set());

  const toggleSeries = useCallback(
    (key) => {
      setHiddenSeries((prev) => {
        const next = new Set(prev);
        if (next.has(key)) {
          next.delete(key);
        } else {
          // At least one series stays visible. Count only hidden keys that
          // still exist in the CURRENT series — the set is never pruned on
          // data swaps, and counting stale keys could block hiding a series
          // that is visibly present.
          const hiddenCurrent = seriesKeys.filter((k) => next.has(k)).length;
          if (hiddenCurrent >= seriesKeys.length - 1) return prev;
          next.add(key);
        }
        return next;
      });
    },
    [seriesKeys],
  );

  return { hiddenSeries, toggleSeries };
}
