import { useMemo } from "../../lib/react.js";

import { toChartNumber } from "../../utils/chartValue.js";
import { useChartPalette } from "../../utils/paletteUtils.js";
import { sortByValueDescending } from "../../utils/polarUtils.js";
import { useSeriesVisibility } from "./useSeriesVisibility.js";

export function useCategoricalChartData({
  data,
  categoryKey,
  dataKey,
  themePaletteName,
  customPalette,
  format = "number",
}) {
  const catKey = String(categoryKey);
  const valKey = String(dataKey);

  const sortedData = useMemo(() => sortByValueDescending(data, valKey), [data, valKey]);

  // Slices toggle by LABEL through the same machinery series use — one
  // last-visible guard implementation instead of two drifting copies.
  const sliceLabels = useMemo(
    () => sortedData.map((row) => String(row[catKey])),
    [sortedData, catKey],
  );
  const { hiddenSeries: hiddenSlices, toggleSeries: toggleSlice } =
    useSeriesVisibility(sliceLabels);

  const colors = useChartPalette({
    customPalette,
    themePaletteName,
    dataLength: sortedData.length,
  });

  const total = useMemo(
    () =>
      sortedData.reduce((sum, row) => {
        if (hiddenSlices.has(String(row[catKey]))) return sum;
        return sum + (Number(row[valKey]) || 0);
      }, 0),
    [sortedData, catKey, valKey, hiddenSlices],
  );

  const slices = useMemo(
    () =>
      sortedData.map((row, i) => {
        const raw = toChartNumber(row[valKey]);
        const value = raw ?? 0;
        return {
          label: String(row[catKey]),
          value,
          color: colors[i] ?? "#000",
          percentage: total > 0 ? (value / total) * 100 : 0,
          ...(raw === null ? { missing: true } : {}),
        };
      }),
    [sortedData, catKey, valKey, colors, total],
  );

  const legendItems = useMemo(
    () =>
      slices.map((s) => ({
        key: s.label,
        label: s.label,
        color: s.color,
        percentage: format === "percentage" ? s.percentage : undefined,
        ...(s.missing ? { missing: true } : {}),
      })),
    [slices, format],
  );

  const chartStyle = useMemo(() => {
    return slices.reduce(
      (styles, s, i) => ({
        ...styles,
        [`--slice-color-${i}`]: s.color,
      }),
      {},
    );
  }, [slices]);

  return {
    catKey,
    valKey,
    sortedData,
    slices,
    total,
    hiddenSlices,
    toggleSlice,
    legendItems,
    chartStyle,
  };
}
