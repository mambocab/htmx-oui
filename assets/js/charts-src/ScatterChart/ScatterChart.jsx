import { useMemo } from "../lib/react.js";
import { useEffectiveAnimation, useScatterChartOrchestrator } from "../hooks/index.js";
import { NumericXAxis } from "../shared/cartesian/axes/NumericXAxis.jsx";
import { YAxis } from "../shared/cartesian/axes/YAxis.jsx";
import { Grid } from "../shared/cartesian/Grid.jsx";
import { VerticalGrid } from "../shared/cartesian/VerticalGrid.jsx";
import { ChartShell } from "../shared/core/ChartShell.jsx";
import { DefaultLegend } from "../shared/core/DefaultLegend/DefaultLegend.jsx";
import { ChartTooltip } from "../shared/core/PortalTooltip/ChartTooltip.jsx";
import { CHART_CLASS_PREFIX } from "../utils/constants.js";
import { toChartData } from "../utils/dataUtils.js";
import { ScatterDots } from "./parts/ScatterDots.jsx";
import { toPlottableScatterData } from "./utils/scatterChartUtils.js";
export function ScatterChart(props) {
  const {
    data: rawData,
    xAxisDataKey = "x",
    yAxisDataKey = "y",
    customPalette,
    grid: showGrid = true,
    verticalGrid: showVerticalGrid = true,
    legend: showLegend = true,
    showYAxis = true,
    xAxisLabel,
    yAxisLabel,
    isAnimationActive = false,
    dotRadius = 4,
    className,
    height,
    width,
    fitLegendInHeight,
    onClick,
  } = props;
  // null data shows "No data available" instead of crashing.
  const data = toChartData(rawData);
  // A point missing x or y is left out.
  const points = useMemo(
    () => toPlottableScatterData(data, xAxisDataKey, yAxisDataKey),
    [data, xAxisDataKey, yAxisDataKey],
  );
  // `onClick` reports where the point sits in `data`, not among the plotted points.
  const handlePointClick = useMemo(
    () =>
      onClick &&
      ((point, datasetName, datasetIndex, pointIndex) =>
        onClick(
          point,
          datasetName,
          datasetIndex,
          points.pointIndexes[datasetIndex]?.[pointIndex] ?? pointIndex,
        )),
    [onClick, points],
  );
  const orch = useScatterChartOrchestrator({
    data: points.data,
    themePaletteName: "defaultChartPalette",
    customPalette,
    showLegend,
    showYAxis,
    height,
    width,
    fitLegendInHeight,
    xAxisLabel: typeof xAxisLabel === "string" ? xAxisLabel : undefined,
    yAxisLabel: typeof yAxisLabel === "string" ? yAxisLabel : undefined,
    onClick: handlePointClick,
  });
  const animate = useEffectiveAnimation(isAnimationActive);
  const {
    dimensions: {
      effectiveYAxisWidth,
      chartAreaWidth,
      chartInnerHeight,
      totalSvgWidth,
      totalSvgHeight,
      xAxisHeight,
      CHART_MARGIN_TOP: marginTop,
    },
    scales: { xScale, yScale },
  } = orch;
  return (
    <ChartShell
      containerRef={orch.refs.containerRef}
      classPrefix={`${CHART_CLASS_PREFIX}-scatter-chart`}
      className={className}
      style={orch.style.containerStyle}
      isEmpty={orch.isEmpty}
    >
      {() => (
        <>
          <svg
            width={totalSvgWidth}
            height={totalSvgHeight}
            style={{ overflow: "visible" }}
            role="img"
            aria-label="Scatter chart"
          >
            {showYAxis && (
              <g transform={`translate(0, ${marginTop})`}>
                <YAxis
                  scale={yScale}
                  width={effectiveYAxisWidth}
                  chartHeight={chartInnerHeight}
                  className={`${CHART_CLASS_PREFIX}-scatter-chart-y-axis`}
                  tickClassName={`${CHART_CLASS_PREFIX}-scatter-chart-y-tick`}
                />
              </g>
            )}

            <g
              transform={`translate(${effectiveYAxisWidth}, ${marginTop})`}
              onMouseMove={orch.hover.handleMouseMove}
              onMouseLeave={orch.hover.handleMouseLeave}
              onTouchMove={orch.hover.handleTouchMove}
              onTouchEnd={orch.hover.handleTouchEnd}
              onClick={orch.hover.handleClick}
            >
              <rect width={chartAreaWidth} height={chartInnerHeight} fill="transparent" />

              {showGrid && (
                <Grid
                  yScale={yScale}
                  chartWidth={chartAreaWidth}
                  chartHeight={chartInnerHeight}
                  className={`${CHART_CLASS_PREFIX}-scatter-chart-grid`}
                />
              )}

              {showVerticalGrid && (
                <VerticalGrid
                  xScale={xScale}
                  chartWidth={chartAreaWidth}
                  chartHeight={chartInnerHeight}
                  className={`${CHART_CLASS_PREFIX}-scatter-chart-grid-vertical`}
                />
              )}

              <ScatterDots
                datasets={orch.data.visibleDatasets}
                xScale={xScale}
                yScale={yScale}
                colorMap={orch.data.colorMap}
                dotRadius={dotRadius}
                hoveredPoint={orch.hover.hoveredPoint}
                animate={animate}
              />
            </g>

            <g transform={`translate(${effectiveYAxisWidth}, ${chartInnerHeight + marginTop})`}>
              <NumericXAxis
                scale={xScale}
                chartWidth={chartAreaWidth}
                height={xAxisHeight}
                className={`${CHART_CLASS_PREFIX}-scatter-chart-x-axis`}
                tickClassName={`${CHART_CLASS_PREFIX}-scatter-chart-x-tick`}
              />
            </g>
          </svg>

          {showLegend && (
            <DefaultLegend
              ref={orch.refs.legendRef}
              items={orch.legend.legendItems}
              containerWidth={orch.dimensions.containerWidth}
              isExpanded={orch.legend.isLegendExpanded}
              setIsExpanded={orch.legend.setIsLegendExpanded}
              onItemClick={orch.legend.toggleSeries}
              hiddenSeries={orch.legend.hiddenSeries}
              xAxisLabel={xAxisLabel}
              yAxisLabel={yAxisLabel}
            />
          )}

          {orch.tooltip.tooltipPayload && orch.hover.mousePos && (
            <ChartTooltip
              label={orch.tooltip.tooltipPayload.label}
              items={orch.tooltip.tooltipPayload.items}
              viewportPosition={orch.hover.mousePos}
            />
          )}
        </>
      )}
    </ChartShell>
  );
}
