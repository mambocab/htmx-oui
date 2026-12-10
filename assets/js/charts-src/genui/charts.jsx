// The genui-lib chart components (react-ui/src/genui-lib/Charts/*.ts): each
// maps the openui-lang props to the chart component's props, or renders
// nothing. Keyed by the component name the language uses. The element-only
// components (Series, Slice, Point, ScatterSeries) render null upstream and are
// consumed here as {"type":"element","typeName":...,"props":{...}} nodes.
import { AreaChartCondensed as AreaChartCondensedComponent } from "../AreaChart/AreaChartCondensed.jsx";
import { BarChartCondensed as BarChartCondensedComponent } from "../BarChart/BarChartCondensed.jsx";
import { HorizontalBarChart as HorizontalBarChartComponent } from "../BarChart/HorizontalBarChart.jsx";
import { LineChartCondensed as LineChartCondensedComponent } from "../LineChart/LineChartCondensed.jsx";
import { PieChart as PieChartComponent } from "../PieChart/PieChart.jsx";
import { RadarChart as RadarChartComponent } from "../RadarChart/RadarChart.jsx";
import { RadialChart as RadialChartComponent } from "../RadialChart/RadialChart.jsx";
import { ScatterChart as ScatterChartComponent } from "../ScatterChart/ScatterChart.jsx";
import { SingleStackedBar as SingleStackedBarChartComponent } from "../SegmentedBar/SingleStackedBar.jsx";
import { PieChartSkeleton } from "../ui/Skeleton/Skeleton.jsx";
import { toChartNumber } from "../utils/chartValue.js";
import { asArray, buildChartData, buildSliceData, hasAllProps } from "./helpers.js";

// BarChart / LineChart / AreaChart / HorizontalBarChart / RadarChart share the
// labels + Series shape.
const cartesian = (Component, withVariantAndLabels, withHeight) => (props) => {
  if (!hasAllProps(props, "labels", "series")) return null;
  const data = buildChartData(props.labels, props.series);
  if (!data.length) return null;
  if (!withVariantAndLabels) {
    return <Component data={data} categoryKey="category" isAnimationActive={false} />;
  }
  return (
    <Component
      data={data}
      categoryKey="category"
      variant={props.variant}
      xAxisLabel={props.xLabel}
      yAxisLabel={props.yLabel}
      {...(withHeight ? { height: props.height } : {})}
      isAnimationActive={false}
    />
  );
};

// PieChart / RadialChart / SingleStackedBarChart share labels[] + values[]
// with the legacy Slice[] fallback.
const oneDimensional = (Component, extraProps, skeleton) => (props, isQueryLoading) => {
  const labels = asArray(props.labels);
  const values = asArray(props.values);
  const extra = extraProps(props);
  if (labels.length > 0 && values.length > 0) {
    const data = labels.map((cat, i) => ({
      category: cat,
      value: typeof values[i] === "number" ? values[i] : 0,
    }));
    if (!data.length) return null;
    return <Component data={data} categoryKey="category" dataKey="value" {...extra} />;
  }
  const sliceData = buildSliceData(props.labels);
  if (sliceData.length) {
    return <Component data={sliceData} categoryKey="category" dataKey="value" {...extra} />;
  }
  if (skeleton && isQueryLoading) return skeleton(extra);
  return null;
};

const unwrap = (node) => (node?.type === "element" ? node.props : node);

function ScatterChart(props) {
  if (!hasAllProps(props, "datasets")) return null;
  const rawDatasets = asArray(props.datasets);
  const data = rawDatasets.map((ds) => {
    const dsProps = unwrap(ds);
    const rawPoints = asArray(dsProps?.points);
    return {
      name: dsProps?.name ?? "",
      // Skip a point until both x and y arrive; a bad z just drops the size.
      data: rawPoints.flatMap((pt) => {
        const ptProps = unwrap(pt);
        const x = toChartNumber(ptProps?.x);
        const y = toChartNumber(ptProps?.y);
        if (x === null || y === null) return [];
        const z = toChartNumber(ptProps?.z);
        return [{ x, y, ...(z !== null ? { z } : {}) }];
      }),
    };
  });
  if (!data.length) return null;
  return (
    <ScatterChartComponent
      data={data}
      xAxisDataKey="x"
      yAxisDataKey="y"
      xAxisLabel={props.xLabel}
      yAxisLabel={props.yLabel}
      isAnimationActive={false}
    />
  );
}

/** name → (props, isQueryLoading) => element | null */
export const genuiCharts = {
  BarChart: cartesian(BarChartCondensedComponent, true, true),
  LineChart: cartesian(LineChartCondensedComponent, true, true),
  AreaChart: cartesian(AreaChartCondensedComponent, true, true),
  HorizontalBarChart: cartesian(HorizontalBarChartComponent, true, false),
  RadarChart: cartesian(RadarChartComponent, false, false),
  PieChart: oneDimensional(
    PieChartComponent,
    (props) => ({
      variant: props.variant ?? "pie",
      appearance: props.appearance ?? "circular",
      isAnimationActive: false,
    }),
    ({ variant, appearance }) => <PieChartSkeleton variant={variant} appearance={appearance} />,
  ),
  RadialChart: oneDimensional(RadialChartComponent, () => ({ isAnimationActive: false })),
  SingleStackedBarChart: oneDimensional(SingleStackedBarChartComponent, () => ({})),
  ScatterChart,
};
