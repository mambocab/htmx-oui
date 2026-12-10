import React, { useId, useMemo, useRef, useState } from "../../lib/react.js";

import { buildContainerStyle } from "../../utils/buildContainerStyle.js";
import { useChartData } from "../core/useChartData.js";
import { useChartHover } from "../core/useChartHover.js";
import { useTooltipPayload } from "../core/useTooltipPayload.js";
import { useChartDimensions } from "./useChartDimensions.js";
import { useChartScroll } from "./useChartScroll.js";

/**
 * Composes the data / geometry / hover / scroll / tooltip hooks behind one
 * cartesian contract. `layout` flows into `useChartDimensions` (which owns the
 * scroll-vs-fit value branching); the slices below are mode-agnostic. Every hook
 * is called unconditionally so the orchestrator obeys the Rules of Hooks across
 * a `layout` change.
 */
export function useCartesianChartOrchestrator({
  layout,
  data,
  categoryKey,
  themePaletteName,
  customPalette,
  showLegend,
  showYAxis,
  height,
  fixedWidth,
  fitLegendInHeight,
  tickVariantProp,
  chartIdPrefix,
  icons,
  onClick,
  density,
  stacked,
  stackOffset,
  yTickCount,
  labelShare,
}) {
  const containerRef = useRef(null);
  const mainContainerRef = useRef(null);
  const legendRef = useRef(null);
  const chartId = `${chartIdPrefix}-${useId()}`;

  // Data: keys, colors, hidden series, config
  const chartData = useChartData({
    data,
    categoryKey,
    themePaletteName,
    customPalette,
    icons,
  });

  // Dimensions: sizing, layout, axis measurements (mode-aware)
  const dimensions = useChartDimensions({
    layout,
    containerRef,
    legendRef,
    data,
    catKey: chartData.catKey,
    dataKeys: chartData.dataKeys,
    showYAxis,
    showLegend,
    height,
    fixedWidth,
    fitLegendInHeight,
    tickVariantProp,
    density,
    stacked,
    stackOffset,
    yTickCount,
    labelShare,
  });

  // Hover: index, mouse position, handler factory
  const hover = useChartHover({ data, onClick });

  // Scroll: buttons, snap navigation (inert in fit — needsScroll is false there)
  const scroll = useChartScroll({
    mainContainerRef,
    data,
    needsScroll: dimensions.needsScroll,
    widthOfGroup: dimensions.widthOfGroup,
  });

  // Legend expand/collapse
  const [isLegendExpanded, setIsLegendExpanded] = useState(false);

  // Tooltip
  const tooltipPayload = useTooltipPayload(
    hover.hoveredIndex,
    data,
    chartData.dataKeys,
    chartData.catKey,
    chartData.chartConfig,
  );

  // Container style
  const containerStyle = useMemo(
    () => buildContainerStyle(chartData.chartStyle, fixedWidth, height),
    [chartData.chartStyle, fixedWidth, height],
  );

  return {
    layout,
    refs: { containerRef, mainContainerRef, legendRef },
    identity: { chartId },
    data: {
      catKey: chartData.catKey,
      allDataKeys: chartData.allDataKeys,
      dataKeys: chartData.dataKeys,
      colors: chartData.colors,
      transformedKeys: chartData.transformedKeys,
      chartConfig: chartData.chartConfig,
      colorMap: chartData.colorMap,
    },
    dimensions: {
      containerWidth: dimensions.containerWidth,
      effectiveYAxisWidth: dimensions.effectiveYAxisWidth,
      chartAreaWidth: dimensions.chartAreaWidth,
      widthOfGroup: dimensions.widthOfGroup,
      chartInnerHeight: dimensions.chartInnerHeight,
      totalHeight: dimensions.totalHeight,
      totalSvgWidth: dimensions.totalSvgWidth,
      dataWidth: dimensions.dataWidth,
      needsScroll: dimensions.needsScroll,
      tickVariant: dimensions.tickVariant,
      labelInterval: dimensions.labelInterval,
      marginTop: dimensions.marginTop,
    },
    xAxis: dimensions.xAxis,
    scroll: {
      canScrollLeft: scroll.canScrollLeft,
      canScrollRight: scroll.canScrollRight,
      handleScroll: scroll.handleScroll,
      scrollTo: scroll.scrollTo,
    },
    hover: {
      hoveredIndex: hover.hoveredIndex,
      mousePos: hover.mousePos,
      createMouseHandlers: hover.createMouseHandlers,
    },
    legend: {
      legendItems: chartData.legendItems,
      hiddenSeries: chartData.hiddenSeries,
      isLegendExpanded,
      setIsLegendExpanded,
      toggleSeries: chartData.toggleSeries,
    },
    tooltip: { tooltipPayload },
    style: { containerStyle, chartStyle: chartData.chartStyle },
  };
}
