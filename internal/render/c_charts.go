package render

// Ports of genui-lib/Charts (upstream @openuidev/react-ui): BarChart, LineChart, AreaChart,
// HorizontalBarChart, RadarChart, PieChart, RadialChart, SingleStackedBarChart, ScatterChart and
// the element-only Series, Slice, Point, ScatterSeries.
//
// The charts themselves are client-side islands (assets/js/charts.js, built from
// assets/js/charts-src; the contract is in assets/js/charts-src/README.md). Go decides whether
// upstream's genui component renders anything at all, mirroring its early `return null`s, and
// emits the placeholder that becomes the chart's own root element:
//
//	<div data-oui-island="chart" data-oui-chart="<name>" data-oui-props="<JSON props>">
//
// charts.js adopts that element: it replaces every non-data-oui attribute with the root
// element's attributes upstream renders, and fills it.

import (
	"github.com/mambocab/htmx-oui/internal/dom"
	"github.com/mambocab/htmx-oui/internal/lang"
)

// chartAsArray mirrors genui-lib/helpers asArray: an array as is, null/undefined as [], else [v].
func chartAsArray(v lang.Value) []lang.Value {
	switch x := v.(type) {
	case []lang.Value:
		return x
	case nil:
		return nil
	default:
		return []lang.Value{v}
	}
}

// chartHasAllProps mirrors helpers hasAllProps: every key is neither null nor undefined.
func chartHasAllProps(el *lang.Element, keys ...string) bool {
	for _, k := range keys {
		if el.Prop(k) == nil {
			return false
		}
	}
	return true
}

// chartDataLen is the length of helpers buildChartData(labels, series): the row count of the
// tabular format (series is a 2-D array), else one point per label.
func chartDataLen(el *lang.Element) int {
	rows := chartAsArray(el.Prop("series"))
	if len(rows) > 0 {
		if _, tabular := rows[0].([]lang.Value); tabular {
			return len(rows)
		}
	}
	return len(chartAsArray(el.Prop("labels")))
}

// sliceCount is the length of helpers buildSliceData(labels): the element nodes among labels.
func sliceCount(v lang.Value) int {
	n := 0
	for _, x := range chartAsArray(v) {
		if _, ok := x.(*lang.Element); ok {
			n++
		}
	}
	return n
}

// chartIsland emits the placeholder for one chart. class is the root element's class on the
// first client render, so the box has upstream's container styles until charts.js runs.
func chartIsland(c *Ctx, el *lang.Element, class string) dom.Node {
	c.NeedCharts()
	props := el.Props
	if props == nil {
		props = lang.NewObject()
	}
	n := c.Island(dom.E("div").
		Attr("data-oui-island", "chart").
		Attr("data-oui-chart", el.Type).
		Attr("data-oui-props", lang.JSONString(props)))
	if class != "" {
		n.Class(class)
	}
	return n
}

func init() {
	// BarChart, LineChart, AreaChart (the *Condensed components), HorizontalBarChart and
	// RadarChart: `if (!hasAllProps(props, "labels", "series")) return null;
	// const data = buildChartData(...); if (!data.length) return null;`
	cartesian := func(class string) Component {
		return func(c *Ctx, el *lang.Element) dom.Node {
			if !chartHasAllProps(el, "labels", "series") || chartDataLen(el) == 0 {
				return nil
			}
			return chartIsland(c, el, class)
		}
	}
	register("", "BarChart", cartesian("openui-bar-chart-container"))
	register("", "LineChart", cartesian("openui-line-chart-container"))
	register("", "AreaChart", cartesian("openui-area-chart-container"))
	register("", "HorizontalBarChart", cartesian("openui-horizontal-bar-chart-container"))
	register("", "RadarChart", cartesian("openui-radar-chart-container"))

	// PieChart, RadialChart, SingleStackedBarChart: labels[] + values[] when both are non-empty,
	// else the legacy Slice[] in labels, else (PieChart only) the skeleton while a query loads,
	// else null.
	oneDimensional := func(class string, skeleton bool) Component {
		return func(c *Ctx, el *lang.Element) dom.Node {
			hasData := len(chartAsArray(el.Prop("labels"))) > 0 && len(chartAsArray(el.Prop("values"))) > 0
			if !hasData && sliceCount(el.Prop("labels")) == 0 {
				if !skeleton || !c.QueryLoading() {
					return nil
				}
				n := chartIsland(c, el, "openui-skeleton-pie-chart-wrapper")
				return n.(*dom.Element).Attr("data-oui-loading", "")
			}
			return chartIsland(c, el, class)
		}
	}
	stacked := "openui-chart-with-stacked-legend openui-chart-with-stacked-legend--column"
	register("", "PieChart", oneDimensional(stacked, true))
	register("", "RadialChart", oneDimensional(stacked, false))
	register("", "SingleStackedBarChart", oneDimensional("openui-segmented-bar-container", false))

	// ScatterChart: `if (!hasAllProps(props, "datasets")) return null;` and null for an empty
	// datasets list (a dataset without points still renders the chart's empty state).
	register("", "ScatterChart", func(c *Ctx, el *lang.Element) dom.Node {
		if !chartHasAllProps(el, "datasets") || len(chartAsArray(el.Prop("datasets"))) == 0 {
			return nil
		}
		return chartIsland(c, el, "openui-scatter-chart-container")
	})

	// Data-only elements: `component: () => null`.
	for _, name := range []string{"Series", "Slice", "Point", "ScatterSeries"} {
		register("", name, func(c *Ctx, el *lang.Element) dom.Node { return nil })
	}
}
