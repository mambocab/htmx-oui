package render

// Port of genui-lib/DatePicker over components/DatePicker (FloatingDatePickerRenderer + Calendar
// on react-day-picker). The server renders the floating input (text, open/closed classes and the
// floating reference); forms.js builds the calendar portal, runs react-day-picker's selection,
// focus and navigation, and posts the chosen value.
//
// Values: upstream stores whatever it was given (strings/numbers from the program) or the Date
// objects react-day-picker hands back. Dates are stored here as their ISO string (what JSON gives
// a host for a Date); which parts of the stored value are such Dates is remembered beside it, so
// the input text can tell a Date from a string the way upstream's `from.toDateString()` does.

import (
	"encoding/json"
	"math"
	"strconv"
	"time"

	"github.com/mambocab/htmx-oui/internal/dom"
	"github.com/mambocab/htmx-oui/internal/lang"
)

// fmDateVal is a picker value with its Date marks: keys is "." (the value itself is a Date) or
// the range keys ("from", "to") that hold Dates.
type fmDateVal struct {
	V    json.RawMessage `json:"v"`
	Keys []string        `json:"keys,omitempty"`
}

func fmJSON(v lang.Value) string { return string(lang.AppendJSON(nil, v)) }

func fmHas(keys []string, k string) bool {
	for _, x := range keys {
		if x == k {
			return true
		}
	}
	return false
}

// fmDateMarks returns the Date marks for value v from the stored record raw, if it still applies.
func fmDateMarks(raw string, ok bool, v lang.Value) []string {
	if !ok || raw == "" {
		return nil
	}
	var rec fmDateVal
	if json.Unmarshal([]byte(raw), &rec) != nil {
		return nil
	}
	if string(rec.V) != fmJSON(v) {
		return nil
	}
	return rec.Keys
}

// fmParseDate mirrors `new Date(x)` (date-fns toDate) for strings and numbers.
func fmParseDate(v lang.Value) (time.Time, bool) {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Abs(x) > 8.64e15 {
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

// fmFormatDate is date-fns format(d, "MMM d, yyyy"); an invalid date throws (RangeError).
func fmFormatDate(v lang.Value) string {
	t, ok := fmParseDate(v)
	if !ok {
		panic("RangeError: Invalid time value")
	}
	y := t.Year()
	ys := strconv.Itoa(y)
	if y >= 0 {
		for len(ys) < 4 {
			ys = "0" + ys
		}
	}
	return t.Format("Jan") + " " + strconv.Itoa(t.Day()) + ", " + ys
}

// fmDatePickerText mirrors formatSingleDate / formatDateRange, including the TypeError upstream
// throws for a range end that is not a Date (`from.toDateString()`).
func fmDatePickerText(mode string, sel lang.Value, keys []string) (string, bool) {
	if mode != "range" {
		if !lang.Truthy(sel) {
			return "Select a date", false
		}
		return fmFormatDate(sel), true
	}
	o, isObj := sel.(*lang.Object)
	if !lang.Truthy(sel) {
		return "Select a range", false
	}
	var from, to lang.Value
	if isObj {
		from, to = o.Value("from"), o.Value("to")
	}
	has := lang.Truthy(from) && lang.Truthy(to)
	if !lang.Truthy(from) {
		return "Select a range", has
	}
	if !lang.Truthy(to) {
		return fmFormatDate(from), has
	}
	if !fmHas(keys, "from") || !fmHas(keys, "to") {
		panic("TypeError: toDateString is not a function")
	}
	a, _ := fmParseDate(from)
	b, _ := fmParseDate(to)
	if a.Year() == b.Year() && a.YearDay() == b.YearDay() {
		return fmFormatDate(from), has
	}
	return fmFormatDate(from) + " - " + fmFormatDate(to), has
}

// fmDateRuleValue is the value the validators see. A Date is an object without own keys, so for
// the rules it is an empty object (`required` fails on it, as upstream's isEmpty does).
func fmDateRuleValue(v lang.Value, keys []string) lang.Value {
	if fmHas(keys, ".") {
		return lang.NewObject()
	}
	return v
}

// fmDateClient is what forms.js needs to build the calendar.
type fmDateClient struct {
	Mode string          `json:"mode"`
	V    json.RawMessage `json:"v"`
	Keys []string        `json:"keys,omitempty"`
	Open bool            `json:"open"`
}

func init() {
	register("", "DatePicker", func(c *Ctx, el *lang.Element) dom.Node {
		name := Str(el, "name")
		prop := el.Prop("value")
		fieldValue := c.StateField(name, prop)
		mode := Str(el, "mode")
		if mode == "" {
			mode = "single"
		}
		rules, hasRules := fmRules(el)
		validation := c.Validation()

		datesKey, internalKey, openKey := c.UIKey("dates"), c.UIKey("internal"), c.UIKey("open")
		rawDates, okDates := c.UIState("dates")
		fieldKeys := fmDateMarks(rawDates, okDates, fieldValue)
		fmRegister(c, name, rules, hasRules, func() lang.Value { return fmDateRuleValue(fieldValue, fieldKeys) })

		// DatePicker's internal state: useState(selected) at mount, updated only by selections
		// made while the parent value is falsy; shown when the parent value is nullish.
		rawInt, okInt := c.UIState("internal")
		if !okInt {
			b, _ := json.Marshal(fmDateVal{V: json.RawMessage(fmJSON(fieldValue)), Keys: fieldKeys})
			rawInt = string(b)
			c.host.SetUIState(internalKey, rawInt)
		}
		var internal fmDateVal
		_ = json.Unmarshal([]byte(rawInt), &internal)

		sel, keys := fieldValue, fieldKeys
		if sel == nil {
			if v, err := lang.ParseJSON(internal.V); err == nil {
				sel, keys = v, internal.Keys
			}
		}
		text, hasSelected := fmDatePickerText(mode, sel, keys)
		open, _ := c.UIState("open")
		isOpen := open == "1"

		c.On("date", "open", func(ev Event) {
			v := ""
			if lang.Truthy(ev.Value) {
				v = "1"
			}
			c.host.SetUIState(openKey, v)
		})
		id := c.On("date", "select", func(ev Event) {
			var in fmDateVal
			if s, ok := ev.Value.(string); !ok || json.Unmarshal([]byte(s), &in) != nil {
				return
			}
			val, err := lang.ParseJSON(in.V)
			if err != nil {
				return
			}
			// selectedDateHandler / selectedRangeHandler. The client sends null for
			// react-day-picker's undefined (deselected): store undefined, as upstream.
			if val == nil {
				val = lang.Undefined
			}
			parentSet := lang.Truthy(c.StateField(name, prop))
			c.SetStateField(name, prop, val, "")
			b, _ := json.Marshal(fmDateVal{V: json.RawMessage(fmJSON(val)), Keys: in.Keys})
			c.host.SetUIState(datesKey, string(b))
			if !parentSet {
				c.host.SetUIState(internalKey, string(b))
			}
			if hasRules && validation {
				c.ValidateField(name, fmDateRuleValue(val, in.Keys), rules)
			}
		})

		cls := []string{"openui-date-picker-renderer-floating-input-container"}
		if isOpen {
			cls = append(cls, "openui-date-picker-renderer-floating-input-container-open")
		} else {
			cls = append(cls, "openui-date-picker-renderer-floating-input-container-not-open")
		}
		if !hasSelected {
			cls = append(cls, "openui-date-picker-renderer-floating-input-container-has-no-selected-date")
		}
		iconCls := ""
		if isOpen {
			iconCls = "openui-date-picker-renderer-floating-input-container-icon"
		}
		input := dom.E("div").Class(cls...).Add(
			dom.E("span").Class("openui-date-picker-renderer-floating-input-container-text").Add(dom.Text(text)),
			fmIcon("chevron-down", 16, iconCls),
		)
		cfg, _ := json.Marshal(fmDateClient{Mode: mode, V: json.RawMessage(fmJSON(sel)), Keys: keys, Open: isOpen})
		box := dom.E("div").Class("openui-date-picker-renderer-floating-container").
			Attr("data-oui-date", string(cfg)).Add(input)
		if isOpen {
			box.Add(dom.E("div").Class("openui-date-picker-renderer-floating-reference"))
		}
		return Bind(box, id, "oui-select", "oui-open")
	})
}
