import React, { useMemo } from "../../lib/react.js";

import { get2dChartConfig, getDataKeys, getLegendItems } from "../../utils/dataUtils.js";
import { useChartPalette } from "../../utils/paletteUtils.js";
import { useSeriesVisibility } from "./useSeriesVisibility.js";
import { useTransformedKeys } from "./useTransformedKeys.js";

export function useChartData({ data, categoryKey, themePaletteName, customPalette, icons }) {
  const catKey = String(categoryKey);
  const allDataKeys = useMemo(() => getDataKeys(data, catKey), [data, catKey]);

  const { hiddenSeries, toggleSeries } = useSeriesVisibility(allDataKeys);
  const dataKeys = useMemo(
    () => allDataKeys.filter((k) => !hiddenSeries.has(k)),
    [allDataKeys, hiddenSeries],
  );

  const colors = useChartPalette({
    customPalette,
    themePaletteName,
    dataLength: allDataKeys.length,
  });

  const transformedKeys = useTransformedKeys(allDataKeys);

  const chartConfig = useMemo(
    () => get2dChartConfig(allDataKeys, colors, transformedKeys, icons),
    [allDataKeys, colors, transformedKeys, icons],
  );

  const colorMap = useMemo(() => {
    return allDataKeys.reduce((map, key) => {
      map[key] = chartConfig[key]?.color ?? "#000";
      return map;
    }, {});
  }, [allDataKeys, chartConfig]);

  const chartStyle = useMemo(() => {
    return allDataKeys.reduce((styles, key) => {
      const transformedKey = transformedKeys[key];
      const color = chartConfig[key]?.color;
      return {
        ...styles,
        [`--color-${transformedKey}`]: color,
      };
    }, {});
  }, [allDataKeys, transformedKeys, chartConfig]);

  const legendItems = useMemo(
    () => getLegendItems(allDataKeys, colors, icons),
    [allDataKeys, colors, icons],
  );

  return {
    catKey,
    allDataKeys,
    dataKeys,
    hiddenSeries,
    toggleSeries,
    colors,
    transformedKeys,
    chartConfig,
    colorMap,
    chartStyle,
    legendItems,
  };
}
