package render

import (
	"strings"
	"testing"
	"time"

	"github.com/mambocab/htmx-oui/internal/lang"
)

func TestFmCompact(t *testing.T) {
	for in, want := range map[float64]string{0: "0", 999: "999", 1000: "1k", 1050: "1.1k", 9950: "10k", 12345: "12k",
		999500: "1m", 2.5e6: "2.5m", 3e9: "3b", 1.5: "1.5"} {
		if got := fmCompact(in); got != want {
			t.Errorf("fmCompact(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestFmParseDate(t *testing.T) {
	utc := func(s string) time.Time {
		tt, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return tt
	}
	for in, want := range map[string]time.Time{
		"2024-05-01":                utc("2024-05-01T00:00:00Z"),
		"2024-05":                   utc("2024-05-01T00:00:00Z"),
		"2024-05-01T10:30:00Z":      utc("2024-05-01T10:30:00Z"),
		"2024-05-01T10:30:00+02:00": utc("2024-05-01T08:30:00Z"),
		"2024-02-30":                utc("2024-03-01T00:00:00Z"), // V8 rolls the day over
	} {
		got, ok := fmParseDate(in)
		if !ok || !got.Equal(want) {
			t.Errorf("fmParseDate(%q) = %v %v, want %v", in, got, ok, want)
		}
	}
	local, ok := fmParseDate("2024-05-01T10:30")
	if !ok || local.Hour() != 10 || local.Location() != time.Local {
		t.Errorf("date-time without offset is local time: %v", local)
	}
	for _, bad := range []lang.Value{"nope", "2024-13-01", "2024-02-32", true, nil} {
		if _, ok := fmParseDate(bad); ok {
			t.Errorf("fmParseDate(%v) should be invalid", bad)
		}
	}
	if got, ok := fmParseDate(float64(1714521600000)); !ok || !got.Equal(utc("2024-05-01T00:00:00Z")) {
		t.Errorf("epoch ms: %v", got)
	}
}

func TestFmDatePickerText(t *testing.T) {
	// Dates display in local time (like date-fns in the browser); pin it for the expectations.
	saved := time.Local
	time.Local = time.UTC
	defer func() { time.Local = saved }()
	rng := func(kv ...lang.Value) lang.Value { return lang.ObjectOf(kv...) }
	cases := []struct {
		mode string
		v    lang.Value
		keys []string
		want string
		has  bool
	}{
		{"single", nil, nil, "Select a date", false},
		{"single", "", nil, "Select a date", false},
		{"single", "2024-05-01", nil, "May 1, 2024", true},
		{"range", nil, nil, "Select a range", false},
		{"range", "2024-05-01", nil, "Select a range", false},
		{"range", rng("from", "2024-05-01"), nil, "May 1, 2024", false},
		{"range", rng("from", "2024-05-01T00:00:00.000Z", "to", "2024-05-09T00:00:00.000Z"), []string{"from", "to"}, "May 1, 2024 - May 9, 2024", true},
		{"range", rng("from", "2024-05-01T00:00:00.000Z", "to", "2024-05-01T00:00:00.000Z"), []string{"from", "to"}, "May 1, 2024", true},
	}
	for _, c := range cases {
		got, has := fmDatePickerText(c.mode, c.v, c.keys)
		if got != c.want || has != c.has {
			t.Errorf("%s %v: got %q %v, want %q %v", c.mode, string(lang.AppendJSON(nil, c.v)), got, has, c.want, c.has)
		}
	}
	// A range whose ends are not Dates throws (from.toDateString is not a function).
	func() {
		defer func() {
			if recover() == nil {
				t.Error("range of strings should panic")
			}
		}()
		fmDatePickerText("range", rng("from", "2024-05-01", "to", "2024-05-09"), nil)
	}()
}

// TextArea's rows attribute is String(rows), as React writes a number attribute.
func TestTextAreaRowsFormat(t *testing.T) {
	for in, want := range map[string]string{"4": "4", "2.5": "2.5", "1e20": "100000000000000000000",
		"1e21": "1e+21", "0.000015": "0.000015", "1e-7": "1e-7"} {
		p := newTblPage(t, `root = Stack([Form("f", Buttons([]), [FormControl("M", TextArea("m", "", `+in+`))])])`)
		if !strings.Contains(p.html, `rows="`+want+`"`) {
			t.Errorf("rows %s: want rows=%q in %s", in, want, p.html)
		}
	}
}
