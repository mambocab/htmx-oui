package render

// Port of genui-lib/Slider and components/Slider (SliderBlock + Slider over Radix Slider). The
// server renders SliderBlock for its current value; forms.js keeps SliderBlock's local `value`
// state while the user drags, types or picks, and posts onValueCommit like upstream (immediately
// on Radix's slide end / key step, and debounced by 200ms from SliderBlock).

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/mambocab/htmx-oui/internal/dom"
	"github.com/mambocab/htmx-oui/internal/lang"
)

// fmCompact mirrors the Slider's formatNumber: String(num), or Intl compact notation for >= 1000.
func fmCompact(n float64) string {
	if !(n >= 1000) {
		return lang.FormatNumber(n)
	}
	units := []struct {
		v float64
		s string
	}{{1e3, "k"}, {1e6, "m"}, {1e9, "b"}, {1e12, "t"}}
	for i := 0; i < len(units); i++ {
		u := units[i]
		if i+1 < len(units) && n >= units[i+1].v {
			continue
		}
		var s string
		if n/u.v < 10 {
			r := math.Floor(n/(u.v/10) + 0.5)
			s = strconv.FormatFloat(r/10, 'f', -1, 64)
		} else {
			r := math.Floor(n/u.v + 0.5)
			if r >= 1000 && i+1 < len(units) {
				continue
			}
			s = strconv.FormatFloat(r, 'f', -1, 64)
		}
		return s + u.s
	}
	return lang.FormatNumber(n)
}

func fmPercent(v, min, max float64) float64 {
	p := 100 / (max - min) * (v - min)
	return math.Max(0, math.Min(100, p))
}

// fmSliderError mirrors SliderBlock's checkValue: isNaN(v), then v < min || v > max, with
// JavaScript's coercions (null is 0, true is 1, "40" is 40, undefined is NaN).
func fmSliderError(v lang.Value, min, max float64) string {
	n := slNum(v)
	if math.IsNaN(n) {
		return "Invalid number"
	}
	if n < min || n > max {
		return "Value must be between " + lang.FormatNumber(min) + " and " + lang.FormatNumber(max)
	}
	return ""
}

// The slider's value is whatever array the program gave, so its elements are JavaScript values,
// not only numbers. These helpers do what upstream's code does with them.

// slNum is JavaScript's Number(v).
func slNum(v lang.Value) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case nil:
		return 0
	case bool:
		if x {
			return 1
		}
		return 0
	case string:
		return lang.StringToNumber(x)
	case []lang.Value:
		return lang.StringToNumber(lang.ToString(x))
	}
	return math.NaN() // undefined, objects
}

// slOr is JavaScript's `v ?? def`.
func slOr(v lang.Value, def float64) lang.Value {
	if v == nil || lang.IsUndefined(v) {
		return def
	}
	return v
}

// slGreater is JavaScript's a > b: strings (and arrays, which become strings) compare as
// strings, anything else as numbers.
func slGreater(a, b lang.Value) bool {
	prim := func(v lang.Value) (string, bool) {
		switch x := v.(type) {
		case string:
			return x, true
		case []lang.Value, *lang.Object:
			return lang.ToString(x), true
		}
		return "", false
	}
	as, aok := prim(a)
	bs, bok := prim(b)
	if aok && bok {
		return as > bs
	}
	return slNum(a) > slNum(b)
}

// slAt is value[i] (undefined past the end).
func slAt(vals []lang.Value, i int) lang.Value {
	if i < len(vals) {
		return vals[i]
	}
	return lang.Undefined
}

// slFormat is the Slider's formatNumber: "" for undefined, compact notation for >= 1000, and
// String(num) otherwise.
func slFormat(v lang.Value) string {
	if lang.IsUndefined(v) {
		return ""
	}
	if n := slNum(v); n >= 1000 {
		return fmCompact(n)
	}
	return lang.ToString(v)
}

// fmSliderConfig is SliderBlock's props for forms.js.
type fmSliderConfig struct {
	Min       float64         `json:"min"`
	Max       float64         `json:"max"`
	Step      float64         `json:"step"`
	Discrete  bool            `json:"discrete"`
	Disabled  bool            `json:"disabled"`
	Streaming bool            `json:"streaming"`
	Value     json.RawMessage `json:"value"` // SliderBlock's value as the program gave it
}

func init() {
	register("", "Slider", func(c *Ctx, el *lang.Element) dom.Node {
		name := Str(el, "name")
		prop := el.Prop("value")
		fieldValue := c.StateField(name, prop)
		rules, hasRules := fmRules(el)
		value := fieldValue
		if value == nil {
			value = el.Prop("defaultValue")
		}
		fmRegister(c, name, rules, hasRules, func() lang.Value { return fieldValue })
		streaming := c.Streaming()
		validation := c.Validation()

		// SliderBlock: min = 0, max = 100 defaults; value = defaultValue ?? [min].
		min, ok := Num(el, "min")
		if !ok {
			min = 0
		}
		max, ok := Num(el, "max")
		if !ok {
			max = 100
		}
		// SliderBlock's local `value` (useState, reset by useEffect whenever defaultValue changes):
		// forms.js reports it as {base, v}; it applies while the committed value is still `base`.
		base := string(lang.AppendJSON(nil, value))
		if raw, ok := c.UIState("local"); ok && raw != "" {
			var loc struct {
				Base string    `json:"base"`
				V    []float64 `json:"v"`
			}
			if json.Unmarshal([]byte(raw), &loc) == nil && loc.Base == base && loc.V != nil {
				lv := make([]lang.Value, len(loc.V))
				for i, f := range loc.V {
					lv[i] = f
				}
				value = lv
			}
		}
		var vals []lang.Value
		if a, ok := value.([]lang.Value); ok {
			vals = a
		} else {
			vals = []lang.Value{min}
		}
		variant := StrOr(el, "variant", "continuous")
		discrete := variant == "discrete"
		stepProp, hasStep := Num(el, "step")
		effStep := 1.0
		if discrete {
			if hasStep {
				effStep = stepProp
			}
		} else if hasStep {
			effStep = math.Max(1, stepProp)
		}
		label := StrOr(el, "label", name)
		isRange := len(vals) > 1

		localKey := c.UIKey("local")
		c.On("slider", "local", func(ev Event) {
			// setValue(newValue) of SliderBlock: kept until the committed value changes.
			cur := c.StateField(name, prop)
			if cur == nil {
				cur = el.Prop("defaultValue")
			}
			b, _ := json.Marshal(map[string]any{"base": string(lang.AppendJSON(nil, cur)), "v": ev.Value})
			c.host.SetUIState(localKey, string(b))
		})
		id := c.On("slider", "commit", func(ev Event) {
			c.host.SetUIState(localKey, "")
			c.SetStateField(name, prop, ev.Value, "")
			if hasRules && validation {
				var first lang.Value
				if a, ok := ev.Value.([]lang.Value); ok && len(a) > 0 {
					first = a[0]
				}
				c.ValidateField(name, first, rules)
			}
		})

		// Errors (SliderBlock useMemo).
		minErr := fmSliderError(slAt(vals, 0), min, max)
		maxErr := fmSliderError(slAt(vals, 1), min, max)
		if isRange && slGreater(vals[0], vals[1]) {
			minErr = "Min must be less than max"
		}

		header := dom.E("div").Class("openui-slider-block__header",
			fmIf(!streaming && !discrete && (minErr != "" || (isRange && maxErr != "")), "openui-slider-block__header--with-error")).
			Add(dom.E("span").Class("openui-slider-block__label").Add(dom.Text(label)))
		if !streaming {
			header.Add(fmSliderControls(discrete, isRange, vals, min, max, effStep, minErr, maxErr, streaming))
		}

		block := dom.E("div").Class("openui-slider-block").Add(
			header,
			dom.E("div").Class("openui-slider-block__content").Add(
				fmSlider(vals, min, max, effStep, discrete && !streaming, streaming)),
		)
		cfg, _ := json.Marshal(fmSliderConfig{Min: min, Max: max, Step: effStep, Discrete: discrete,
			Disabled: streaming, Streaming: streaming, Value: lang.AppendJSON(nil, vals)})
		block.Attr("data-oui-slider", string(cfg))
		return Bind(block, id, "oui-commit", "oui-local")
	})
}

// fmSliderControls renders SliderBlock's controlElements.
func fmSliderControls(discrete, isRange bool, vals []lang.Value, min, max, step float64, minErr, maxErr string, disabled bool) dom.Node {
	at := func(i int, def float64) lang.Value { return slOr(slAt(vals, i), def) }
	str := func(i int) string { return lang.ToString(slAt(vals, i)) }
	if discrete {
		var all []float64
		if step > 0 {
			n := int(math.Floor((max-min)/step)) + 1
			for i := 0; i < n; i++ {
				all = append(all, min+float64(i)*step)
			}
		}
		opts := func(keep func(float64) bool) []fmOption {
			var out []fmOption
			for _, o := range all {
				if keep(o) {
					s := lang.FormatNumber(o)
					out = append(out, fmOption{Value: s, Label: s})
				}
			}
			return out
		}
		sel := func(value string, items []fmOption, idx int) *dom.Element {
			t := fmSelectTrigger("md", value, "", items, disabled)
			return fmSelectData(t, fmSelectConfig{Items: items, Value: value, Size: "md", Kind: "slider" + strconv.Itoa(idx)})
		}
		if isRange {
			hi, lo := slNum(at(1, max)), slNum(at(0, min))
			return dom.E("div").Class("openui-slider-block__controls", "is-range").Add(
				dom.E("div").Class("openui-slider-block__validated-select-container").Add(
					sel(str(0), opts(func(o float64) bool { return o < hi }), 0),
					dom.E("div").Class("openui-slider-block__separator"),
					sel(str(1), opts(func(o float64) bool { return o > lo }), 1),
				))
		}
		return dom.E("div").Class("openui-slider-block__controls", "is-single").Add(
			sel(str(0), opts(func(float64) bool { return true }), 0))
	}
	input := func(v lang.Value, err string, idx int) dom.Node {
		return dom.E("div").Class("openui-slider-block__validated-input").Add(
			dom.E("input").Attr("autocomplete", "off").
				Class("openui-input", "openui-input-medium", "openui-slider-block__input", fmIf(err != "", "openui-slider-block__input-error")).
				Attr("type", "text").Attr("value", lang.ToString(v)).BoolAttr("disabled", disabled).
				Attr("data-oui-slider-input", strconv.Itoa(idx)))
	}
	if isRange {
		ctl := dom.E("div").Class("openui-slider-block__controls", "openui-slider-block__controls--inputs", "is-range").Add(
			dom.E("div").Class("openui-slider-block__validated-input-container").Add(
				input(at(0, min), minErr, 0),
				dom.E("div").Class("openui-slider-block__separator"),
				input(at(1, max), maxErr, 1),
			))
		if e := minErr; e != "" || maxErr != "" {
			if e == "" {
				e = maxErr
			}
			// `<AlertCircle size={14} /> {minError || maxError}`: " " and the message.
			ctl.Add(dom.E("div").Class("openui-slider-block__error-message").
				Add(fmIcon("alert-circle", 14, ""), dom.Text(" "+e)))
		}
		return ctl
	}
	ctl := dom.E("div").Class("openui-slider-block__controls", "openui-slider-block__controls--inputs", "is-single").Add(
		input(at(0, min), minErr, 0))
	if minErr != "" {
		ctl.Add(dom.E("div").Class("openui-slider-block__error-message").Add(fmIcon("alert-circle", 14, ""), dom.Text(minErr)))
	}
	return ctl
}

// fmSlider renders components/Slider (Radix Slider Root/Track/Range/Thumb) for controlled values.
// Radix computes positions with JavaScript arithmetic, so a value that isn't a number gives NaN,
// and a style declaration of "NaN%" or "Infinity%" is one the browser drops.
func fmSlider(vals []lang.Value, min, max, step float64, dots, disabled bool) dom.Node {
	isRange := len(vals) > 1
	root := dom.E("span").Attr("dir", "ltr").Attr("data-orientation", "horizontal").
		AttrIf(disabled, "aria-disabled", "true").BoolAttr("data-disabled", disabled).
		Class("openui-slider-root", fmIf(disabled, "openui-slider--disabled")).
		Css("--radix-slider-thumb-transform", "translateX(-50%)")
	// convertValueToPercentage: clamp(100 / (max - min) * (value - min), [0, 100]).
	pctOf := func(v lang.Value) float64 { return fmPercent(slNum(v), min, max) }
	// SliderRange: offsetStart = count > 1 ? Math.min(...p) : 0; offsetEnd = 100 - Math.max(...p).
	start, hi := 0.0, math.Inf(-1)
	if isRange {
		start = math.Inf(1)
	}
	for _, v := range vals {
		p := pctOf(v)
		if math.IsNaN(p) || math.IsNaN(hi) {
			hi = math.NaN()
		} else {
			hi = math.Max(hi, p)
		}
		if isRange {
			if math.IsNaN(p) || math.IsNaN(start) {
				start = math.NaN()
			} else {
				start = math.Min(start, p)
			}
		}
	}
	atMin := false
	if !isRange && len(vals) > 0 {
		f, ok := vals[0].(float64)
		atMin = ok && f == min
	}
	rng := dom.E("span").Attr("data-orientation", "horizontal").BoolAttr("data-disabled", disabled).
		Class("openui-slider-range", fmIf(atMin, "openui-slider-range--at-min")).
		Css("left", fmPctCSS(start), "right", fmPctCSS(100-hi))
	track := dom.E("span").Attr("data-orientation", "horizontal").BoolAttr("data-disabled", disabled).
		Class("openui-slider-track").Add(rng)
	if dots && step != 0 {
		n := int(math.Floor((max - min) / step))
		cur := slNum(slOr(slAt(vals, 0), min))
		lo, up := slNum(slOr(slAt(vals, 0), min)), slNum(slOr(slAt(vals, 1), max))
		for i := 0; i <= n; i++ {
			v := min + step*float64(i)
			active := v <= cur
			if isRange {
				active = v >= lo && v <= up
			}
			track.Add(dom.E("div").Class("openui-slider-dots-dot", fmIf(active, "openui-slider-dots-dot--active")).
				Css("left", fmPct((v-min)/(max-min)*100)))
		}
	}
	root.Add(track)
	// One thumb per value for a range, else one thumb for value[0] (undefined when empty).
	thumbVals := vals
	if !isRange {
		thumbVals = []lang.Value{slAt(vals, 0)}
	}
	for i, v := range thumbVals {
		undef := lang.IsUndefined(v)
		th := dom.E("span").Attr("role", "slider").
			Attr("aria-valuemin", lang.FormatNumber(min)).Attr("aria-valuemax", lang.FormatNumber(max)).
			Attr("aria-orientation", "horizontal").Attr("data-orientation", "horizontal").
			BoolAttr("data-disabled", disabled).AttrIf(!disabled, "tabindex", "0").
			Class("openui-slider-thumb").Attr("data-radix-collection-item", "")
		if len(thumbVals) == 2 {
			th.Attr("aria-label", []string{"Minimum", "Maximum"}[i])
		} else if len(thumbVals) > 2 {
			th.Attr("aria-label", "Value "+strconv.Itoa(i+1)+" of "+strconv.Itoa(len(thumbVals)))
		}
		if !undef && v != nil {
			th.Attr("aria-valuenow", lang.ToString(v))
		}
		// style: value === undefined ? {display: "none"} : props.style (none: React leaves "").
		if undef {
			th.Css("display", "none")
		} else {
			th.Attr("style", "")
		}
		handle := dom.E("div").Class("openui-slider-thumb-handle").Add(
			dom.E("div").Class("openui-slider-thumb-handle-inner").Add(dom.E("div").Class("openui-slider-thumb-handle-inner-dot")))
		if !disabled {
			handle.Add(dom.E("div").Class("openui-slider-thumb-value").Add(dom.Text(slFormat(v))))
		}
		th.Add(handle)
		// percent = value === undefined ? 0 : convertValueToPercentage(value).
		p := 0.0
		if !undef {
			p = pctOf(v)
		}
		wrap := dom.E("span").Css("transform", "var(--radix-slider-thumb-transform)", "position", "absolute")
		if !math.IsNaN(p) {
			wrap.Css("left", "calc("+fmPctNum(p)+"% + 0px)")
		}
		root.Add(wrap.Add(th))
	}
	return dom.E("div").Class("openui-slider-wrapper").Add(
		dom.E("div").Class("openui-slider-container-wrapper").Add(
			dom.E("div").Class("openui-slider-container").Add(root),
			dom.E("div").Class("openui-slider-labels").Add(
				dom.E("span").Add(dom.Text(fmCompact(min))),
				dom.E("span").Add(dom.Text(fmCompact(max))),
			),
		),
	)
}

// fmPctCSS is `p + "%"` as a style value, or "" (no declaration) where the browser would drop
// it: NaN% and Infinity% aren't CSS.
func fmPctCSS(p float64) string {
	if math.IsNaN(p) || math.IsInf(p, 0) {
		return ""
	}
	return fmPct(p)
}

func fmPctNum(p float64) string { return strings.TrimSpace(lang.FormatNumber(p)) }

func fmPct(p float64) string { return fmPctNum(p) + "%" }
