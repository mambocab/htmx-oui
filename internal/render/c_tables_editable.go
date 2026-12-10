package render

// Port of genui-lib/EditableTable and components/EditableTable (the tanstack grid, its cell
// renderers under base/components, the keyboard hook and EditableTableChangesBar).
//
// Upstream keeps the grid's state in React: tableData (edited rows), changedCellCount, the
// baseline map, selectedPosition and editingPosition. Here that state is server-side UI state
// (UIState "et", JSON) so a re-render keeps it, and every transition upstream makes in a React
// handler is made by the same logic in a Go handler. tables.js posts the browser events (cell
// clicks, keydowns, blurs, outside clicks) and does what React effects do in the browser (focus
// the selected cell or the editing input, measure horizontal scroll).

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/mambocab/htmx-oui/internal/dom"
	"github.com/mambocab/htmx-oui/internal/icons"
	"github.com/mambocab/htmx-oui/internal/lang"
)

// etRow is an EditableTableRow: column key -> value, plus "id". A missing key is undefined.
type etRow map[string]any

type etPos struct {
	Row int    `json:"r"`
	Col string `json:"c"`
}

type etState struct {
	Src     string  `json:"src"` // what tableData was last reset from (useEffect deps)
	Data    []etRow `json:"data"`
	HasBase bool    `json:"hasBase"`
	Base    []etRow `json:"base"` // baseline Map values, in Map order
	Count   int     `json:"count"`
	Sel     *etPos  `json:"sel"`
	Edit    *etPos  `json:"edit"`
	// EditType is editingPosition.cellType.
	EditType string `json:"editType"`
	// Buf is the text cell's edit buffer when set by onStartEditWithChar.
	Buf *string `json:"buf"`
	// BufSel: the buffer is still selected (the input's select() after start-with-char), so the
	// next typed character replaces it.
	BufSel bool `json:"bufSel"`
}

type etColumn struct {
	Type string // "" when missing
	Key  string // the row property the key names (String(key))
	// NoAccessor: the key is falsy (missing while streaming, ""), so TanStack's column has no
	// accessor and every cell reads undefined.
	NoAccessor bool
	Header     lang.Value
	Width      lang.Value
	Options    []etOption
	HasOpts    bool
}

type etOption struct{ Value, Label string }

func init() {
	register("", "EditableTable", renderEditableTable)
}

func etColumns(el *lang.Element) []etColumn {
	var cols []etColumn
	for _, v := range List(el, "columns") {
		o, ok := v.(*lang.Object)
		if !ok {
			continue
		}
		col := etColumn{Header: o.Value("header"), Width: o.Value("width")}
		col.Type, _ = o.Value("type").(string)
		// The schema's default ("default") fills a missing key once the statement is complete;
		// while it streams, the key can be missing or partial.
		kv := o.Value("key")
		if k, ok := kv.(string); ok && k != "" {
			col.Key = k
		} else if lang.Truthy(kv) {
			// columnHelper.accessor(key): createColumn calls accessorKey.replaceAll.
			panic("accessorKey.replaceAll is not a function")
		} else {
			col.Key, col.NoAccessor = lang.ToString(kv), true
			// Without an accessor the column's id is its header, if that is a non-empty string.
			if h, ok := col.Header.(string); !ok || h == "" {
				panic("Columns require an id when using a non-string header")
			}
		}
		if col.Header == nil {
			col.Header = ""
		}
		if opts, ok := o.Value("options").([]lang.Value); ok {
			col.HasOpts = true
			for _, ov := range opts {
				oo, ok := ov.(*lang.Object)
				if !ok {
					continue
				}
				val, _ := oo.Value("value").(string)
				lab, _ := oo.Value("label").(string)
				col.Options = append(col.Options, etOption{val, lab})
			}
		}
		cols = append(cols, col)
	}
	return cols
}

// etToRows is the renderer's toRows: positional values -> keyed rows. It throws where the JS
// does (data.map on a non-array, row.values[i] on a row without values, row.id on null), which
// happens while the program streams and the error boundary then keeps the last valid render.
func etToRows(data lang.Value, keys []string) []etRow {
	arr, ok := data.([]lang.Value)
	if !ok {
		panic("data.map is not a function")
	}
	rows := make([]etRow, 0, len(arr))
	for _, rv := range arr {
		if rv == nil {
			panic("Cannot read properties of " + lang.ToString(rv) + " (reading 'values')")
		}
		r := etRow{}
		o, _ := rv.(*lang.Object)
		var values lang.Value
		if o != nil {
			values = o.Value("values")
		}
		if values == nil && len(keys) > 0 {
			panic("Cannot read properties of undefined (reading '0')")
		}
		for i, k := range keys {
			if v, ok := etIndex(values, i); ok {
				r[k] = etPlain(v)
			} else {
				delete(r, k) // acc[key] = undefined
			}
		}
		if o != nil && o.Has("id") {
			r["id"] = etPlain(o.Value("id"))
		} else {
			delete(r, "id")
		}
		rows = append(rows, r)
	}
	return rows
}

// etIndex is values[i] for a JS value: an array item, a string's UTF-16 unit, an object's
// property "i"; anything else is undefined.
func etIndex(values lang.Value, i int) (lang.Value, bool) {
	switch x := values.(type) {
	case []lang.Value:
		if i < len(x) {
			return x[i], true
		}
	case string:
		u := utf16.Encode([]rune(x))
		if i < len(u) {
			return string(utf16.Decode(u[i : i+1])), true
		}
	case *lang.Object:
		if x.Has(strconv.Itoa(i)) {
			return x.Value(strconv.Itoa(i)), true
		}
	}
	return nil, false
}

// etGet is the cell's value as TanStack's accessorKey reads it: a key holding "." is a path
// (row["a"]["b"] for "a.b"), anything else row[key].
func etGet(r etRow, col etColumn) (any, bool) {
	key := col.Key
	if col.NoAccessor {
		return nil, false
	}
	if !strings.Contains(key, ".") {
		v, ok := r[key]
		return v, ok
	}
	var cur any = map[string]any(r)
	for _, k := range strings.Split(key, ".") {
		switch x := cur.(type) {
		case map[string]any:
			v, ok := x[k]
			if !ok {
				return nil, false
			}
			cur = v
		case etRow:
			v, ok := x[k]
			if !ok {
				return nil, false
			}
			cur = v
		case []any:
			if k == "length" {
				cur = float64(len(x))
			} else if i, err := strconv.Atoi(k); err == nil && i >= 0 && i < len(x) && strconv.Itoa(i) == k {
				cur = x[i]
			} else {
				return nil, false
			}
		case string:
			u := utf16.Encode([]rune(x))
			if k == "length" {
				cur = float64(len(u))
			} else if i, err := strconv.Atoi(k); err == nil && i >= 0 && i < len(u) && strconv.Itoa(i) == k {
				cur = string(utf16.Decode(u[i : i+1]))
			} else {
				return nil, false
			}
		default: // null, undefined, numbers, booleans: no own properties worth reading
			return nil, false
		}
	}
	return cur, true
}

// etPlain keeps JSON-compatible primitives (the schema allows strings and numbers).
func etPlain(v lang.Value) any {
	switch x := v.(type) {
	case nil, string, float64, bool:
		return x
	}
	var out any
	_ = json.Unmarshal([]byte(lang.JSONString(v)), &out)
	return out
}

// etFromRows is fromRows: keyed rows -> {id, values} as a lang value.
func etFromRows(rows []etRow, keys []string) lang.Value {
	out := make([]lang.Value, 0, len(rows))
	for _, r := range rows {
		vals := make([]lang.Value, len(keys))
		for i, k := range keys {
			vals[i] = etLang(r[k])
		}
		out = append(out, lang.ObjectOf("id", etLang(r["id"]), "values", vals))
	}
	return out
}

func etLang(v any) lang.Value {
	switch x := v.(type) {
	case nil, string, float64, bool:
		return x
	case int:
		return float64(x)
	}
	b, _ := json.Marshal(v)
	val, err := lang.ParseJSON(b)
	if err != nil {
		return nil
	}
	return val
}

// etBaseline is `new Map(rows.map(r => [r.id, r]))` as its values in Map order.
func etBaseline(rows []etRow) []etRow {
	var out []etRow
	idx := map[string]int{}
	for _, r := range rows {
		k := etKey(r["id"])
		if i, ok := idx[k]; ok {
			out[i] = r
			continue
		}
		idx[k] = len(out)
		out = append(out, r)
	}
	return out
}

// etKey is a Map key with SameValueZero semantics for the primitive ids rows have.
func etKey(v any) string {
	b, _ := json.Marshal(v)
	if _, has := v.(float64); has {
		return "n" + string(b)
	}
	if v == nil {
		return "u"
	}
	return "s" + string(b)
}

func etStrictEq(a, b any, aok, bok bool) bool {
	if !aok || !bok {
		return !aok && !bok
	}
	switch x := a.(type) {
	case nil:
		return b == nil
	case string:
		y, ok := b.(string)
		return ok && x == y
	case float64:
		y, ok := b.(float64)
		return ok && x == y
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	}
	return false // objects compare by identity
}

// etCount is calculateChangedCellCount.
func etCount(changed []etRow, st *etState, keys []string) int {
	if !st.HasBase {
		return 0
	}
	cm := map[string]etRow{}
	for _, r := range changed {
		cm[etKey(r["id"])] = r
	}
	n := 0
	for _, base := range st.Base {
		ch, ok := cm[etKey(base["id"])]
		if !ok {
			continue
		}
		for _, k := range keys {
			cv, cok := ch[k]
			if k == "id" { // ({ id, ...values }) drops id from the changed side
				cv, cok = nil, false
			}
			bv, bok := base[k]
			if !etStrictEq(cv, bv, cok, bok) {
				n++
			}
		}
	}
	return n
}

func etJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func renderEditableTable(c *Ctx, el *lang.Element) dom.Node {
	tableName := Str(el, "name")
	cols := etColumns(el)
	keys := make([]string, len(cols))
	for i, col := range cols {
		keys[i] = col.Key
	}
	host := c.host
	stateKey := c.UIKey("et")

	load := func() *etState {
		st := &etState{}
		if s, ok := host.UIState(stateKey); ok {
			_ = json.Unmarshal([]byte(s), st)
		}
		return st
	}
	saveState := func(st *etState) { host.SetUIState(stateKey, etJSON(st)) }

	// existingValue || initialData
	source := func() lang.Value {
		existing := host.GetFieldValue(tableName, tableName)
		if lang.Truthy(existing) {
			return existing
		}
		if d := el.Prop("data"); d != nil {
			return d
		}
		return []lang.Value{} // the schema default, which upstream applies while streaming too
	}

	st := load()
	src := source()
	fp := lang.JSONString(src) + "|" + etJSON(keys)
	if st.Src != fp || st.Data == nil {
		mounted := st.Data != nil
		st.Src = fp
		if mounted {
			// On a mounted table toRows runs in an effect (setTableData(toRows(...))).
			func() {
				defer func() {
					if r := recover(); r != nil {
						panic(EffectCrash{Msg: fmt.Sprint(r), Path: c.path})
					}
				}()
				st.Data = etToRows(src, keys)
			}()
		} else {
			st.Data = etToRows(src, keys)
		}
	}
	if !c.Streaming() && !st.HasBase {
		st.HasBase = true
		st.Base = etBaseline(etToRows(src, keys))
	}
	saveState(st)

	colByKey := func(k string) *etColumn {
		for i := range cols {
			if cols[i].Key == k {
				return &cols[i]
			}
		}
		return nil
	}
	cellType := func(k string) string {
		if col := colByKey(k); col != nil && col.Type != "" {
			return col.Type
		}
		return "text"
	}

	handler := c.On("et", "cell", func(ev Event) {
		st := load()
		defer saveState(st)
		data := st.Data // the render's `data` closure
		sel := st.Sel   // the render's selectedPosition
		d := ev.Data
		row, _ := strconv.Atoi(d["row"])
		col := d["col"]
		// Keys typed before the browser has the previous key's render go, upstream, to the cell
		// React has focused by then: the selected one.
		staleKey := d["op"] == "key" && d["stale"] == "1" && d["edit"] != "1" && st.Sel != nil
		if staleKey {
			row, col = st.Sel.Row, st.Sel.Col
		}

		updateData := func(rowIndex int, columnID string, value any, present bool) {
			if rowIndex < 0 || rowIndex >= len(data) {
				return
			}
			nd := make([]etRow, len(data))
			copy(nd, data)
			nr := etRow{}
			for k, v := range data[rowIndex] {
				nr[k] = v
			}
			if present {
				nr[columnID] = value
			} else {
				nr[columnID] = nil
				delete(nr, columnID)
			}
			nd[rowIndex] = nr
			st.Count = etCount(nd, st, keys)
			st.Data = nd
		}
		cellSelect := func(r int, k string) {
			st.Sel = &etPos{r, k}
			st.Edit = nil
			st.Buf = nil
		}
		startEdit := func(r int, k string) {
			t := "text"
			if col := colByKey(k); col != nil && col.Type != "" {
				t = col.Type
			}
			st.Sel = &etPos{r, k}
			st.Edit = &etPos{r, k}
			st.EditType = t
			st.Buf = nil
		}
		finishEdit := func() { st.Edit = nil; st.Buf = nil }
		navigate := func(dir string) {
			if sel == nil {
				return
			}
			ci := -1
			for i, cc := range cols {
				if cc.Key == sel.Col {
					ci = i
					break
				}
			}
			r, nci := sel.Row, ci
			switch dir {
			case "up":
				r = max(0, r-1)
			case "down":
				r = min(len(data)-1, r+1)
			case "left":
				nci = max(0, ci-1)
			case "right":
				nci = min(len(cols)-1, ci+1)
			}
			nc := sel.Col
			if nci >= 0 && nci < len(cols) && cols[nci].Key != "" {
				nc = cols[nci].Key
			}
			st.Sel = &etPos{r, nc}
			st.Edit = nil
			st.Buf = nil
		}
		isSel := st.Sel != nil && st.Sel.Row == row && st.Sel.Col == col
		isEdit := st.Edit != nil && st.Edit.Row == row && st.Edit.Col == col
		typ := cellType(col)
		parse := func(raw string) any {
			if typ == "number" {
				f := etParseFloat(raw)
				if math.IsNaN(f) || math.IsInf(f, 0) {
					return float64(0)
				}
				return f
			}
			return raw
		}
		// The edit buffer: the input's value posted with the event.
		buf := d["value"]
		if staleKey && isEdit {
			if st.Buf != nil {
				buf = *st.Buf
			} else if row < len(data) {
				v, has := data[row][col]
				buf = etDisplay(v, has)
			}
			if typ != "select" && typ != "date-single" && etKeyLen(d["key"]) == 1 && d["mod"] != "1" {
				// A character typed into the input that isn't on screen yet.
				if st.BufSel || st.Buf == nil {
					buf = d["key"]
				} else {
					buf += d["key"]
				}
				st.Buf, st.BufSel = &buf, false
				return
			}
		}
		saveText := func() { updateData(row, col, parse(buf), true); finishEdit() }

		switch d["op"] {
		case "click":
			switch typ {
			case "date-single":
				if isEdit {
					// The click reaches FloatingDateInput: setIsOpen(!isOpen) closes the picker.
					if d["dateInput"] == "1" {
						finishEdit()
					}
					break
				}
				if !isSel {
					cellSelect(row, col)
				} else {
					startEdit(row, col)
				}
			case "select":
				if !isSel && !isEdit {
					cellSelect(row, col)
				} else if isSel && !isEdit {
					startEdit(row, col)
				}
			default:
				if !isSel && !isEdit {
					cellSelect(row, col)
				} else {
					startEdit(row, col)
				}
			}
		case "key":
			key := d["key"]
			shift := d["shift"] == "1"
			if isEdit {
				switch typ {
				case "select":
					// handleSave writes the cell's editValue, `(value as string) || ""`.
					var editValue any = ""
					if row < len(data) {
						if v, has := data[row][col]; has && lang.Truthy(etLang(v)) {
							editValue = v
						}
					}
					switch key {
					case "Tab":
						updateData(row, col, editValue, true)
						finishEdit()
						navigate(map[bool]string{true: "left", false: "right"}[shift])
						return
					case "Escape":
						finishEdit()
						return
					case "Enter":
						updateData(row, col, editValue, true)
						finishEdit()
						navigate("down")
					}
					return
				case "date-single":
					switch key {
					case "Tab":
						navigate(map[bool]string{true: "left", false: "right"}[shift])
					case "Enter":
						navigate("down")
					case "Escape":
						finishEdit()
					}
					return
				}
				switch key {
				case "Enter":
					saveText()
					navigate("down")
				case "Tab":
					saveText()
					navigate(map[bool]string{true: "left", false: "right"}[shift])
				case "Escape":
					finishEdit()
				}
				return
			}
			if !isSel {
				return
			}
			switch key {
			case "Enter", "F2":
				startEdit(row, col)
			case "Tab":
				navigate(map[bool]string{true: "left", false: "right"}[shift])
			case "ArrowUp":
				navigate("up")
			case "ArrowDown":
				navigate("down")
			case "ArrowLeft":
				navigate("left")
			case "ArrowRight":
				navigate("right")
			default:
				if etKeyLen(key) == 1 && d["mod"] != "1" {
					startEdit(row, col)
					if typ != "select" && typ != "date-single" {
						k := key
						st.Buf, st.BufSel = &k, true
					}
				}
			}
		case "blur":
			if isEdit && typ != "select" && typ != "date-single" {
				saveText()
			}
		case "pick": // select item chosen / date picked
			if typ == "select" || typ == "date-single" {
				if typ == "date-single" && d["value"] == "" {
					updateData(row, col, nil, false)
				} else {
					updateData(row, col, d["value"], true)
				}
				finishEdit()
			}
		case "close": // select/date popover closed without a choice
			if isEdit {
				finishEdit()
			}
		case "outside":
			if !(st.Edit != nil && (st.EditType == "date-single" || st.EditType == "select")) {
				st.Sel = nil
				st.Edit = nil
				st.Buf = nil
			}
		case "tab":
			if st.Edit == nil && st.Sel == nil && len(data) > 0 && len(cols) > 0 {
				st.Sel = &etPos{0, cols[0].Key}
			}
		}
	})

	wrapper := dom.E("div").Class("openui-editable-table-wrapper").Attr("tabindex", "0")
	Bind(wrapper, handler, "oui-cell")
	// The scroll effect's dependencies: [columns, data].
	wrapper.Attr("data-oui-fp", tblHash(lang.JSONString(el.Prop("columns"))+etJSON(st.Data)))
	headRow := dom.E("tr")
	for _, col := range cols {
		hc := dom.E("div").Class("openui-editable-table-header-container").Add(tblReactChild(col.Header))
		icon := dom.E("div").Class("openui-editable-table-header-icon")
		if col.Type != "" {
			icon.Add(dom.Raw(icons.SVG(etHeaderIcon(col.Type), 16, "")))
		}
		headRow.Add(dom.E("th").Css("width", etSize(col.Width)).Add(hc.Add(icon)))
	}
	body := dom.E("tbody")
	for ri, r := range st.Data {
		tr := dom.E("tr")
		for _, col := range cols {
			v, has := etGet(r, col)
			isSel := st.Sel != nil && st.Sel.Row == ri && st.Sel.Col == col.Key
			isEdit := st.Edit != nil && st.Edit.Row == ri && st.Edit.Col == col.Key
			typ := cellType(col.Key)
			dateHandler := ""
			if typ == "date-single" {
				dateHandler = etDateHandler(c, ri, col.Key, load, saveState, keys)
			}
			cell := etCell(typ, v, has, isSel, isEdit, st.Buf, st.BufSel, colByKey(col.Key), dateHandler)
			cell.Attr("data-oui-row", strconv.Itoa(ri)).Attr("data-oui-col", col.Key).Attr("data-oui-type", typ)
			tr.Add(dom.E("td").Css("width", etSize(col.Width)).Add(cell))
		}
		body.Add(tr)
	}
	wrapper.Add(dom.E("div").Class("openui-editable-table-scroll-container").Add(
		dom.E("table").Class("openui-editable-table-table").Css("width", "100%").Add(
			dom.E("thead").Add(headRow), body)))

	out := dom.Fragment{wrapper}
	if st.Count > 0 {
		resetBtn := ButtonBase("secondary", "small", "").Add(dom.Raw(icons.SVG("rotate-ccw", 16, "")), dom.Text("Reset"))
		saveBtn := ButtonBase("primary", "small", "").Add(dom.Raw(icons.SVG("check", 16, "")), dom.Text("Save Changes"))
		Bind(resetBtn, c.On("et-reset", "click", func(Event) {
			st := load()
			st.Count = 0
			if st.HasBase {
				st.Data = append([]etRow(nil), st.Base...)
			}
			saveState(st)
		}), "click")
		Bind(saveBtn, c.On("et-save", "click", func(Event) {
			st := load()
			host.SetFieldValue(tableName, "EditableTable", tableName, etFromRows(st.Data, keys), true)
			host.TriggerAction("Save Changes", tableName, nil)
			st.Count = 0
			st.HasBase = true
			st.Base = etBaseline(st.Data)
			// The field changed: the data effect re-runs with the saved value.
			saveState(st)
		}), "click")
		out = append(out, dom.E("div").Class("openui-editable-table-changes-container").Add(
			dom.E("div").Class("openui-editable-table-changes-count").Add(dom.Text(strconv.Itoa(st.Count)), dom.Text(" changes made")),
			dom.E("div").Class("openui-editable-table-changes-buttons").Add(resetBtn, saveBtn),
		))
	}
	return out
}

// etDateHandler handles the DatePicker of an EditableDateCell: setIsOpen(false) finishes the
// edit; a picked day is handleDateChange (updateData with date?.toISOString(), finish).
func etDateHandler(c *Ctx, row int, col string, load func() *etState, save func(*etState), keys []string) string {
	isEdit := func(st *etState) bool { return st.Edit != nil && st.Edit.Row == row && st.Edit.Col == col }
	purpose := "et-date-" + strconv.Itoa(row) + "-" + col
	c.On(purpose, "open", func(ev Event) {
		st := load()
		if !lang.Truthy(ev.Value) && isEdit(st) {
			st.Edit, st.Buf = nil, nil
			save(st)
		}
	})
	return c.On(purpose, "select", func(ev Event) {
		st := load()
		s, _ := ev.Value.(string)
		var in struct {
			V any `json:"v"`
		}
		if json.Unmarshal([]byte(s), &in) != nil || row >= len(st.Data) {
			return
		}
		nd := make([]etRow, len(st.Data))
		copy(nd, st.Data)
		nr := etRow{}
		for k, v := range st.Data[row] {
			nr[k] = v
		}
		if iso, ok := in.V.(string); ok {
			nr[col] = iso
		} else {
			delete(nr, col) // date?.toISOString() is undefined
		}
		nd[row] = nr
		st.Count = etCount(nd, st, keys)
		st.Data = nd
		st.Edit, st.Buf = nil, nil
		save(st)
	})
}

func etHeaderIcon(t string) string {
	switch t {
	case "url":
		return "link"
	case "date-single":
		return "calendar-days"
	case "select":
		return "list"
	}
	return "type"
}

// etSize is header.getSize() as a React px style: Math.min(Math.max(0, col.width || 120),
// MAX_SAFE_INTEGER), with JavaScript's ToNumber (true is 1, "50" is 50). NaN makes React write
// an invalid "NaNpx", so no width.
func etSize(w lang.Value) string {
	if !lang.Truthy(w) {
		w = 120.0
	}
	var f float64
	switch x := w.(type) {
	case float64:
		f = x
	case bool:
		f = 1
	case string:
		f = lang.StringToNumber(x)
	case []lang.Value:
		f = lang.StringToNumber(lang.ToString(x))
	default:
		f = math.NaN()
	}
	switch {
	case math.IsNaN(f):
		return ""
	case f <= 0:
		return "0"
	case f > 9007199254740991:
		f = 9007199254740991
	}
	return lang.FormatNumber(f) + "px"
}

// etKeyLen is JavaScript's e.key.length (UTF-16 code units).
func etKeyLen(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

var etFloatRe = regexp.MustCompile(`^[+-]?(Infinity|(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?)`)

// etParseFloat is JavaScript parseFloat.
func etParseFloat(s string) float64 {
	s = strings.TrimLeftFunc(s, etIsSpace)
	m := etFloatRe.FindString(s)
	if m == "" {
		return math.NaN()
	}
	switch strings.TrimLeft(m, "+") {
	case "Infinity":
		return math.Inf(1)
	case "-Infinity":
		return math.Inf(-1)
	}
	f, err := strconv.ParseFloat(m, 64)
	if err != nil {
		// Out of range exponents saturate like JS.
		if strings.HasPrefix(m, "-") {
			return math.Inf(-1)
		}
		return math.Inf(1)
	}
	return f
}

// etDisplay is toDisplayString / String(value) for a cell value (undefined/null -> "").
func etDisplay(v any, has bool) string {
	if !has || v == nil {
		return ""
	}
	return lang.ToString(etLang(v))
}

func etOutline(isSel, isEdit bool) []dom.Node {
	var out []dom.Node
	for _, side := range []string{"top", "bottom", "left", "right"} {
		base := "openui-editable-table-cell-outline-" + side
		cls := []string{base}
		if isSel {
			cls = append(cls, base+"-selected")
		}
		if isEdit {
			cls = append(cls, base+"-editing")
		}
		out = append(out, dom.E("div").Class(cls...))
	}
	return out
}

func etCell(typ string, v any, has, isSel, isEdit bool, buf *string, bufSel bool, col *etColumn, dateHandler string) *dom.Element {
	cell := dom.E("div").Class("openui-editable-table-cell-base").Attr("tabindex", "0").Css("outline", "none")
	cell.Add(etOutline(isSel, isEdit)...)
	switch typ {
	case "select":
		var opts []etOption
		if col != nil {
			opts = col.Options
		}
		// editValue = (value as string) || ""
		cell.Add(etSelectTrigger(v, has && lang.Truthy(etLang(v)), opts, isEdit))
		return cell
	case "date-single":
		raw := ""
		if s, ok := v.(string); ok {
			raw = s
		} else if f, ok := v.(float64); ok {
			raw = "n:" + lang.FormatNumber(f)
		}
		// forms.js's DatePicker behavior runs the calendar from data-oui-date (open = isEditing)
		// and posts oui-open / oui-select to dateHandler.
		var dv any
		if has {
			dv = v
		}
		box := etDatePicker(v, has, isEdit).Attr("data-oui-et-date", raw).
			Attr("data-oui-date", etJSON(map[string]any{"mode": "single", "v": dv, "keys": []string{}, "open": isEdit}))
		if dateHandler != "" {
			Bind(box, dateHandler, "oui-select", "oui-open")
		}
		cell.Add(box)
		return cell
	}
	inputType := map[string]string{"number": "number", "url": "url"}[typ]
	if inputType == "" {
		inputType = "text"
	}
	if isEdit {
		val := etDisplay(v, has)
		if buf != nil {
			val = *buf
		}
		in := dom.E("input").Attr("type", inputType).Attr("value", val).Class("openui-editable-table-cell-input")
		if buf != nil && !bufSel {
			in.Attr("data-oui-noselect", "")
		}
		cell.Add(in)
		return cell
	}
	var display dom.Node
	if inputType == "text" {
		// value ?? "" rendered as a React child.
		if has && v != nil {
			display = tblReactChild(etLang(v))
		}
	} else {
		display = dom.Text(etDisplay(v, has))
	}
	if inputType == "url" {
		raw := etDisplay(v, has)
		safe, ok := etSafeURL(raw)
		valid := etIsValidURL(raw) && ok
		box := dom.E("div").Class("openui-editable-table-display-url-container").Add(
			dom.Raw(icons.SVG("link", 16, "openui-editable-table-display-url-icon")))
		if ok {
			box.Add(dom.E("a").Attr("href", safe).Attr("target", "_blank").Attr("rel", "noopener noreferrer").
				Class("openui-editable-table-display-url").Add(display))
		} else {
			box.Add(dom.E("span").Class("openui-editable-table-display-url").Add(display))
		}
		if !valid {
			box.Add(dom.E("div").Attr("data-state", "closed").Attr("data-oui-tooltip", "This might not be a valid URL").Add(
				dom.Raw(icons.SVG("info", 16, "openui-editable-table-display-url-warning-icon"))))
		}
		return cell.Add(box)
	}
	cls := "openui-editable-table-display-text"
	if inputType == "number" {
		cls = "openui-editable-table-display-number"
	}
	return cell.Add(dom.E("span").Class(cls).Add(display))
}

// etSelectTrigger is components/Select's SelectTrigger + SelectValue for the cell's editValue.
func etSelectTrigger(v any, truthy bool, opts []etOption, open bool) *dom.Element {
	state := "closed"
	if open {
		state = "open"
	}
	t := dom.E("button").Attr("type", "button").Attr("role", "combobox").Attr("aria-expanded", strconv.FormatBool(open)).
		Attr("aria-autocomplete", "none").Attr("dir", "ltr").Attr("data-state", state).
		BoolAttr("data-placeholder", !truthy).
		Class("openui-select-trigger", "openui-select-trigger-md", "openui-editable-table-select-trigger")
	span := dom.E("span").Css("pointer-events", "none")
	if !truthy {
		span.Add(dom.Text("Select an option"))
	} else if s, ok := v.(string); ok {
		for _, o := range opts {
			if o.Value == s {
				span.Add(dom.Text(o.Label))
				break
			}
		}
	}
	// tables.js opens Radix's popover from this (forms.js's selectOpen) while the cell edits.
	type item struct {
		V string `json:"v"`
		L string `json:"l"`
	}
	items := []item{}
	for _, o := range opts {
		items = append(items, item{o.Value, o.Label})
	}
	value, _ := v.(string)
	if !truthy {
		value = ""
	}
	t.Attr("data-oui-et-select", etJSON(map[string]any{"items": items, "value": value, "size": "md"}))
	return t.Add(span, dom.Raw(icons.SVG("chevron-down", 24, "openui-select-trigger-icon")))
}

// etDatePicker is DatePicker (FloatingDatePickerRenderer) in single mode, controlled open.
// The text is computed with JavaScript Date semantics by tables.js; the server approximates it.
func etDatePicker(v any, has, open bool) *dom.Element {
	t, ok := etToDate(v, has)
	text := "Select a date"
	if ok {
		text = t.Format("Jan 2, 2006")
	}
	inCls := []string{"openui-date-picker-renderer-floating-input-container"}
	if open {
		inCls = append(inCls, "openui-date-picker-renderer-floating-input-container-open")
	} else {
		inCls = append(inCls, "openui-date-picker-renderer-floating-input-container-not-open")
	}
	if !ok {
		inCls = append(inCls, "openui-date-picker-renderer-floating-input-container-has-no-selected-date")
	}
	iconCls := ""
	if open {
		iconCls = "openui-date-picker-renderer-floating-input-container-icon"
	}
	box := dom.E("div").Class("openui-date-picker-renderer-floating-container").Add(
		dom.E("div").Class(inCls...).Add(
			dom.E("span").Class("openui-date-picker-renderer-floating-input-container-text").Add(dom.Text(text)),
			dom.Raw(icons.SVG("chevron-down", 16, iconCls)),
		))
	if open {
		box.Add(dom.E("div").Class("openui-date-picker-renderer-floating-reference"))
	}
	return box
}

// etToDate is `new Date(value)` for strings and epoch numbers (local time zone).
func etToDate(v any, has bool) (time.Time, bool) {
	if !has {
		return time.Time{}, false
	}
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.Abs(x) > 8.64e15 {
			return time.Time{}, false
		}
		return time.UnixMilli(int64(x)).In(time.Local), true
	case string:
		if ms, ok := jsDateParse(x); ok {
			return time.UnixMilli(ms).In(time.Local), true
		}
	}
	return time.Time{}, false
}

var etDangerousURI = regexp.MustCompile(`(?i)^\s*(?:javascript|data|vbscript|file)\s*:`)
var etCtrl = regexp.MustCompile("[\x00-\x1f\x7f]")

// etSafeURL is _shared/utils safeUrl.
func etSafeURL(u string) (string, bool) {
	t := etTrim(u)
	if t == "" {
		return "", false
	}
	if etDangerousURI.MatchString(etCtrl.ReplaceAllString(t, "")) {
		return "", false
	}
	return t, true
}

// etTrim is String.prototype.trim (JS whitespace + line terminators).
func etTrim(s string) string {
	return strings.TrimFunc(s, etIsSpace)
}

// etIsSpace is JavaScript's WhiteSpace or LineTerminator.
func etIsSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

var etURLRe = regexp.MustCompile(`(?i)^(https?://)?((([a-z\d]([a-z\d-]*[a-z\d])*)\.?)+[a-z]{2,}|((\d{1,3}\.){3}\d{1,3}))(:\d+)?(/[-a-z\d%_.~+]*)*(\?[;&a-z\d%_.~+=-]*)?(#[-a-z\d_]*)?$`)

// etIsValidURL is base/utils isValidUrl.
func etIsValidURL(v any) bool {
	s, ok := v.(string)
	if !ok {
		return false
	}
	s = etTrim(s)
	if s == "" {
		return false
	}
	return etURLRe.MatchString(s)
}
