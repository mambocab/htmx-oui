package render

// Ports of genui-lib/Table (Table, Col) and components/Table (ScrollableTable and primitives),
// components/IconButton (as used by tables) and components/Skeleton TableSkeleton.
//
// Client-only state:
//   - pagination (React useState currentPage) is kept per node in UIState and changed by the
//     pager buttons' server handlers, so rows that hold components render on the server;
//   - horizontal scroll state (isScrollable / canScrollLeft / canScrollRight, measured in
//     effects upstream) is measured by assets/js/behaviors/tables.js, which also inserts the
//     scroll controls exactly as the React component does.

import (
	"hash/fnv"
	"strconv"
	"strings"

	"github.com/mambocab/htmx-oui/internal/dom"
	"github.com/mambocab/htmx-oui/internal/icons"
	"github.com/mambocab/htmx-oui/internal/lang"
)

const tblDefaultPageSize = 10

func init() {
	// Col renders nothing; Table reads its props.
	register("", "Col", func(c *Ctx, el *lang.Element) dom.Node { return nil })
	register("", "Table", renderTable)
}

// tblAsArray is genui-lib helpers asArray.
func tblAsArray(v lang.Value) []lang.Value {
	switch x := v.(type) {
	case []lang.Value:
		return x
	case nil:
		return nil
	}
	return []lang.Value{v}
}

// tblReactChild renders a value the way React renders it as a child: strings and numbers as
// text, booleans and null as nothing.
func tblReactChild(v lang.Value) dom.Node {
	switch x := v.(type) {
	case string:
		return dom.Text(x)
	case float64:
		return dom.Text(lang.FormatNumber(x))
	}
	return nil
}

type tblCol struct {
	label lang.Value
	data  []lang.Value
}

func renderTable(c *Ctx, el *lang.Element) dom.Node {
	columns := List(el, "columns")
	var cols []tblCol
	for _, cv := range columns {
		ce := Elem(cv)
		if ce == nil || ce.Props == nil {
			continue
		}
		label := ce.Prop("label")
		if label == nil {
			label = ""
		}
		data := ce.Prop("data")
		if data == nil {
			data = []lang.Value{}
		}
		cols = append(cols, tblCol{label: label, data: tblAsArray(data)})
	}
	rowCount := 0
	for _, col := range cols {
		if len(col.data) > rowCount {
			rowCount = len(col.data)
		}
	}
	if c.QueryLoading() && rowCount == 0 {
		n := len(cols)
		if n == 0 {
			n = len(columns)
		}
		if n < 3 {
			n = 3
		}
		return tblTableSkeleton(5, n)
	}
	if len(cols) == 0 {
		return nil
	}

	totalPages := (rowCount + tblDefaultPageSize - 1) / tblDefaultPageSize
	currentPage := 0
	if s, ok := c.UIState("page"); ok {
		currentPage, _ = strconv.Atoi(s)
	}
	safePage := currentPage
	if m := max(0, totalPages-1); safePage > m {
		safePage = m
	}
	// A standalone page has no server: every page is rendered into a template and tables.js
	// swaps them client-side (docs/adr/0011).
	if c.Standalone() && totalPages > 1 {
		key := c.Child("pages").PaneKey()
		out := tblPageAt(c, cols, rowCount, totalPages, safePage).Attr("data-oui-pages", key).
			Attr("data-oui-page", strconv.Itoa(safePage))
		for p := 0; p < totalPages; p++ {
			c.Pane(key+"-"+strconv.Itoa(p), true, func(base *Ctx) dom.Node {
				return tblPageAt(base, cols, rowCount, totalPages, p).Attr("data-oui-pages", key).Attr("data-oui-page", strconv.Itoa(p))
			})
		}
		return out
	}
	return tblPageAt(c, cols, rowCount, totalPages, safePage)
}

// tblPageAt renders the table showing page safePage.
func tblPageAt(c *Ctx, cols []tblCol, rowCount, totalPages, safePage int) *dom.Element {
	startRow := safePage * tblDefaultPageSize
	endRow := min(startRow+tblDefaultPageSize, rowCount)

	headRow := dom.E("tr").Class("openui-table-row")
	for _, col := range cols {
		headRow.Add(tblTableHead(tblReactChild(col.label)))
	}
	body := dom.E("tbody").Class("openui-table-body")
	for ri := startRow; ri < endRow; ri++ {
		tr := dom.E("tr").Class("openui-table-row")
		for ci, col := range cols {
			var cell lang.Value
			if ri < len(col.data) {
				cell = col.data[ri]
			}
			td := dom.E("td").Class("openui-table-cell")
			switch x := cell.(type) {
			case []lang.Value, *lang.Element, *lang.Object:
				td.Add(c.Child("r" + strconv.Itoa(ri) + "c" + strconv.Itoa(ci)).Render(x))
			case nil:
			default:
				td.Add(dom.Text(lang.ToString(x)))
			}
			tr.Add(td)
		}
		body.Add(tr)
	}
	table := tblScrollableTable(dom.E("thead").Class("openui-table-header").Add(headRow), body)
	out := dom.E("div").Add(table)
	if totalPages > 1 {
		prev := tblIconButton("Previous page", "secondary", "small", "chevron-left", safePage == 0)
		next := tblIconButton("Next page", "secondary", "small", "chevron-right", safePage >= totalPages-1)
		key := c.UIKey("page")
		host := c.host
		read := func() int {
			n := 0
			if s, ok := host.UIState(key); ok {
				n, _ = strconv.Atoi(s)
			}
			return n
		}
		if !c.Standalone() {
			Bind(prev, c.On("page-prev", "click", func(Event) {
				host.SetUIState(key, strconv.Itoa(max(0, read()-1)))
			}), "click")
			Bind(next, c.On("page-next", "click", func(Event) {
				host.SetUIState(key, strconv.Itoa(min(totalPages-1, read()+1)))
			}), "click")
		}
		out.Add(dom.E("div").Css("display", "flex", "align-items", "center", "justify-content", "flex-end",
			"gap", "8px", "padding-top", "8px").Add(
			prev,
			dom.E("span").Css("font-size", "13px", "color", "#6b7280").Add(
				dom.Text(strconv.Itoa(safePage+1)), dom.Text(" / "), dom.Text(strconv.Itoa(totalPages))),
			next,
		))
	}
	return out
}

// tblTableHead is components/Table TableHead with no icon and no alignment.
func tblTableHead(children ...dom.Node) *dom.Element {
	return dom.E("th").Class("openui-table-head").Add(
		dom.E("div").Class("openui-table-head-content").Add(
			dom.E("div").Class("openui-table-head-label").Add(children...),
		),
	)
}

// tblScrollableTable is components/Table ScrollableTable as rendered before its effects run
// (not scrollable). tables.js measures it and adds the scroll controls like the component does.
func tblScrollableTable(children ...dom.Node) *dom.Element {
	var b strings.Builder
	for _, ch := range children {
		ch.WriteHTML(&b)
	}
	return dom.E("div").Class("openui-scrollable-table-wrapper").Attr("tabindex", "0").Attr("data-oui-fp", tblHash(b.String())).Add(
		dom.E("div").Class("openui-table-container", "openui-scrollable-table-scroll-container").Add(
			dom.E("table").Class("openui-table").Css("width", "100%").Add(children...),
		),
	)
}

// tblIconButton is components/IconButton (square shape, normal appearance) with a lucide icon.
func tblIconButton(label, variant, size, icon string, disabled bool) *dom.Element {
	return dom.E("button").Class("openui-icon-button", "openui-icon-button-"+variant, "openui-icon-button-"+size, "openui-icon-button-square").
		Attr("aria-label", label).BoolAttr("disabled", disabled).
		Add(dom.E("span").Class("openui-icon-button-icon").Add(dom.Raw(icons.SVG(icon, 16, ""))))
}

// tblTableSkeleton is components/Skeleton TableSkeleton.
func tblTableSkeleton(rows, columns int) *dom.Element {
	grid := "repeat(" + strconv.Itoa(columns) + ", 1fr)"
	bar := func(width string) *dom.Element {
		return dom.E("div").Class("openui-skeleton-bar").Css("height", "14px", "width", width)
	}
	out := dom.E("div").Class("openui-skeleton-table")
	head := dom.E("div").Class("openui-skeleton-table-row").Css("grid-template-columns", grid)
	for i := 0; i < columns; i++ {
		head.Add(dom.E("div").Class("openui-skeleton-table-cell", "openui-skeleton-table-cell-short").Add(bar("100%")))
	}
	out.Add(head)
	for ri := 0; ri < rows; ri++ {
		row := dom.E("div").Class("openui-skeleton-table-row").Css("grid-template-columns", grid)
		for ci := 0; ci < columns; ci++ {
			row.Add(dom.E("div").Class("openui-skeleton-table-cell").Add(bar(strconv.Itoa(50+((ri*7+ci*13)%40)) + "%")))
		}
		out.Add(row)
	}
	return out
}

// tblHash fingerprints what a measuring effect depends on (tables.js re-measures on change).
func tblHash(s string) string {
	h := fnv.New64a()
	h.Write([]byte(s))
	return strconv.FormatUint(h.Sum64(), 36)
}
