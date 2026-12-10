import { scaleLinear } from "d3-scale";
import { useMemo, useRef } from "../../lib/react.js";

import { buildContainerStyle } from "../../utils/buildContainerStyle.js";
import { useChartData } from "../core/useChartData.js";
import { useChartHover } from "../core/useChartHover.js";
import { useChartShell } from "../core/useChartShell.js";
import { useTooltipPayload } from "../core/useTooltipPayload.js";

export function useRadarChartOrchestrator({
  data,
  categoryKey,
  themePaletteName,
  customPalette,
  icons,
  showLegend,
  maxChartSize,
  minChartSize,
  height,
  width,
  fitLegendInHeight,
  onClick,
}) {
  const containerRef = useRef(null);
  const legendRef = useRef(null);
  const {
    isPrinting,
    containerWidth,
    containerHeight,
    isEmpty,
    legendHeight,
    shouldFitLegend,
    isLegendExpanded,
    setIsLegendExpanded,
  } = useChartShell({
    data,
    showLegend,
    containerRef,
    legendRef,
    width,
    height,
    fitLegendInHeight,
  });

  const {
    catKey,
    allDataKeys,
    dataKeys,
    hiddenSeries,
    toggleSeries,
    chartConfig,
    colorMap,
    chartStyle,
    legendItems,
  } = useChartData({
    data,
    categoryKey,
    themePaletteName,
    customPalette,
    icons,
  });

  // Dimensions
  const legendDeduction = showLegend && shouldFitLegend ? legendHeight : 0;
  const availableHeight = (containerHeight || 300) - legendDeduction;
  const availableWidth = containerWidth || 300;

  const chartSize = Math.max(minChartSize, Math.min(maxChartSize, availableWidth, availableHeight));

  const svgWidth = chartSize;
  const svgHeight = chartSize;
  const centerX = chartSize / 2;
  const centerY = chartSize / 2;
  const maxRadius = chartSize * 0.35;

  // Radial scale
  const maxValue = useMemo(() => {
    let max = 0;
    for (const row of data) {
      for (const key of dataKeys) {
        const val = Number(row[key]) || 0;
        if (val > max) max = val;
      }
    }
    return max;
  }, [data, dataKeys]);

  const radialScale = useMemo(
    () =>
      scaleLinear()
        .domain([0, maxValue || 1])
        .range([0, maxRadius]),
    [maxValue, maxRadius],
  );

  // Hover
  const hover = useChartHover({ data, onClick });

  // Tooltip
  const tooltipPayload = useTooltipPayload(hover.hoveredIndex, data, dataKeys, catKey, chartConfig);

  // Container style
  const containerStyle = useMemo(
    () => buildContainerStyle(chartStyle, width, height),
    [chartStyle, width, height],
  );

  return {
    refs: { containerRef, legendRef },
    isEmpty,
    data: { catKey, allDataKeys, dataKeys, colorMap, chartConfig },
    dimensions: {
      containerWidth,
      chartSize,
      svgWidth,
      svgHeight,
      centerX,
      centerY,
      maxRadius,
      radialScale,
    },
    isPrinting,
    hover: {
      hoveredIndex: hover.hoveredIndex,
      mousePos: hover.mousePos,
      createMouseHandlers: hover.createMouseHandlers,
    },
    legend: {
      legendItems,
      hiddenSeries,
      isLegendExpanded,
      setIsLegendExpanded,
      toggleSeries,
    },
    tooltip: { tooltipPayload },
    style: { containerStyle },
  };
}
