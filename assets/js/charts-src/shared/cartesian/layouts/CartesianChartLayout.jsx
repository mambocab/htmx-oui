import clsx from "../../../lib/clsx.js";
import React from "../../../lib/react.js";
import { MeasureFontScopeContext } from "../../../hooks/core/measureFontScope.js";
import { CHART_CLASS_PREFIX } from "../../../utils/constants.js";
import { DefaultLegend } from "../../core/DefaultLegend/DefaultLegend.jsx";
import { LabelTooltipProvider } from "../../core/LabelTooltip/LabelTooltip.jsx";
import { ChartTooltip } from "../../core/PortalTooltip/ChartTooltip.jsx";
import { Grid } from "../Grid.jsx";
import { ScrollButtonsHorizontal } from "../ScrollButtonsHorizontal/ScrollButtonsHorizontal.jsx";
import { YAxis } from "../axes/YAxis.jsx";
/**
 * The two cartesian layouts unified. `orch.layout` is the discriminant:
 * "scroll" keeps the y-axis in a fixed `<svg>` beside a horizontally-scrolling
 * main `<svg>` (with scroll buttons); "fit" packs everything into one `<svg>`
 * with translated `<g>`s (no scroll). The shared chrome — container, legend,
 * tooltip — is identical and lives here; the divergent SVG trees are
 * `ScrollBody`/`FitBody`.
 */
export function CartesianChartLayout(props) {
  const { orch } = props;
  const prefix = `${CHART_CLASS_PREFIX}-${props.classPrefix}`;
  // Fit (condensed) mode mirrors react-ui's *Condensed charts: the axis labels
  // render as standalone text divs — yAxisLabel top-left above the chart,
  // xAxisLabel bottom-centered below it — and are kept OUT of the legend strip.
  // Scroll mode keeps them in the legend strip (react-ui's non-condensed look).
  const isFit = orch.layout === "fit";
  return (
    <LabelTooltipProvider>
      {/* Measurement-font scope: XAxis/legend children resolve the tick font
            from this container's computed style (the render channel) instead of
            the JS theme context — see measureFontScope.ts. */}
      <MeasureFontScopeContext.Provider value={orch.refs.containerRef}>
        <div
          ref={orch.refs.containerRef}
          className={clsx(`${prefix}-container`, props.className)}
          style={orch.style.containerStyle}
          // PPTX-exporter contract attribute — not derived from the class prefix.
          data-openui-chart={props.exportData ?? props.chartType}
        >
          {isFit && props.yAxisLabel && (
            <div className={`${CHART_CLASS_PREFIX}-cartesian-y-axis-label`}>{props.yAxisLabel}</div>
          )}

          {orch.layout === "scroll" ? (
            <ScrollBody {...props} prefix={prefix} />
          ) : (
            <FitBody {...props} prefix={prefix} />
          )}

          {isFit && props.xAxisLabel && (
            <div className={`${CHART_CLASS_PREFIX}-cartesian-x-axis-label`}>{props.xAxisLabel}</div>
          )}

          {props.showLegend && (
            <DefaultLegend
              ref={orch.refs.legendRef}
              items={orch.legend.legendItems}
              hiddenSeries={orch.legend.hiddenSeries}
              onItemClick={orch.legend.toggleSeries}
              isExpanded={orch.legend.isLegendExpanded}
              setIsExpanded={orch.legend.setIsLegendExpanded}
              containerWidth={orch.dimensions.containerWidth}
              xAxisLabel={isFit ? undefined : props.xAxisLabel}
              yAxisLabel={isFit ? undefined : props.yAxisLabel}
            />
          )}

          {orch.tooltip.tooltipPayload && orch.hover.mousePos && (
            <ChartTooltip
              label={orch.tooltip.tooltipPayload.label}
              items={orch.tooltip.tooltipPayload.items}
              viewportPosition={orch.hover.mousePos}
            />
          )}
        </div>
      </MeasureFontScopeContext.Provider>
    </LabelTooltipProvider>
  );
}
// ── scroll mode: fixed y-axis svg + scrolling main svg + scroll buttons ──────
function ScrollBody({
  orch,
  yScale,
  mouseHandlers,
  defs,
  series,
  xAxis,
  showYAxis,
  grid,
  yTickCount,
  ariaLabel,
  prefix,
}) {
  return (
    <>
      <div className={`${prefix}-container-inner`}>
        {showYAxis && (
          <div className={`${prefix}-y-axis-container`}>
            <svg
              width={orch.dimensions.effectiveYAxisWidth}
              height={orch.dimensions.totalHeight}
              style={{ overflow: "visible" }}
            >
              <g transform={`translate(0, ${orch.dimensions.marginTop})`}>
                <YAxis
                  className={`${prefix}-y-axis`}
                  tickClassName={`${prefix}-y-tick`}
                  scale={yScale}
                  width={orch.dimensions.effectiveYAxisWidth}
                  chartHeight={orch.dimensions.chartInnerHeight}
                  tickCount={yTickCount}
                />
              </g>
            </svg>
          </div>
        )}

        <div
          ref={orch.refs.mainContainerRef}
          className={`${prefix}-main-container`}
          onScroll={orch.scroll.handleScroll}
        >
          <svg
            role="img"
            aria-label={ariaLabel}
            width={orch.dimensions.chartAreaWidth}
            height={orch.dimensions.totalHeight}
            onMouseMove={mouseHandlers.handleMouseMove}
            onMouseLeave={mouseHandlers.handleMouseLeave}
            onTouchMove={mouseHandlers.handleTouchMove}
            onTouchEnd={mouseHandlers.handleTouchEnd}
            onClick={mouseHandlers.handleClick}
          >
            {defs}
            <g
              transform={`translate(0, ${orch.dimensions.marginTop})`}
              clipPath={`url(#clip-${orch.identity.chartId})`}
            >
              {grid && (
                <Grid
                  className={`${prefix}-grid`}
                  yScale={yScale}
                  chartWidth={orch.dimensions.chartAreaWidth}
                  chartHeight={orch.dimensions.chartInnerHeight}
                  tickCount={yTickCount}
                />
              )}
              {series}
            </g>
            <g
              transform={`translate(0, ${orch.dimensions.chartInnerHeight + orch.dimensions.marginTop})`}
            >
              {xAxis}
            </g>
          </svg>
        </div>
      </div>

      <ScrollButtonsHorizontal
        dataWidth={orch.dimensions.dataWidth}
        effectiveWidth={orch.dimensions.containerWidth - orch.dimensions.effectiveYAxisWidth}
        canScrollLeft={orch.scroll.canScrollLeft}
        canScrollRight={orch.scroll.canScrollRight}
        onScrollLeft={() => orch.scroll.scrollTo("left")}
        onScrollRight={() => orch.scroll.scrollTo("right")}
      />
    </>
  );
}
// ── fit mode: one svg, translated g's, transparent hit-rect, no scroll ───────
function FitBody({
  orch,
  yScale,
  mouseHandlers,
  defs,
  series,
  xAxis,
  showYAxis,
  grid,
  yTickCount,
  ariaLabel,
  prefix,
}) {
  return (
    <svg
      role="img"
      aria-label={ariaLabel}
      width={orch.dimensions.totalSvgWidth}
      height={orch.dimensions.totalHeight}
      style={{ overflow: "visible" }}
    >
      {defs}

      {showYAxis && (
        <g transform={`translate(0, ${orch.dimensions.marginTop})`}>
          <YAxis
            className={`${prefix}-y-axis`}
            tickClassName={`${prefix}-y-tick`}
            scale={yScale}
            width={orch.dimensions.effectiveYAxisWidth}
            chartHeight={orch.dimensions.chartInnerHeight}
            tickCount={yTickCount}
          />
        </g>
      )}

      <g
        transform={`translate(${orch.dimensions.effectiveYAxisWidth}, ${orch.dimensions.marginTop})`}
        onMouseMove={mouseHandlers.handleMouseMove}
        onMouseLeave={mouseHandlers.handleMouseLeave}
        onTouchMove={mouseHandlers.handleTouchMove}
        onTouchEnd={mouseHandlers.handleTouchEnd}
        onClick={mouseHandlers.handleClick}
      >
        <rect
          width={orch.dimensions.chartAreaWidth}
          height={orch.dimensions.chartInnerHeight}
          fill="transparent"
        />
        <g clipPath={`url(#clip-${orch.identity.chartId})`}>
          {grid && (
            <Grid
              className={`${prefix}-grid`}
              yScale={yScale}
              chartWidth={orch.dimensions.chartAreaWidth}
              chartHeight={orch.dimensions.chartInnerHeight}
              tickCount={yTickCount}
            />
          )}
          {series}
        </g>
      </g>

      <g
        transform={`translate(${orch.dimensions.effectiveYAxisWidth}, ${orch.dimensions.chartInnerHeight + orch.dimensions.marginTop})`}
      >
        {xAxis}
      </g>
    </svg>
  );
}
