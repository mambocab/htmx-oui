package render

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

// jsDateParse agrees with V8's `new Date(s)` on the cases in testdata/jsdate.json (written by
// reference/scripts/gen-jsdate-fixtures.mjs): streamed prefixes of date strings and seeded
// mutations of them.
func TestJSDateParse(t *testing.T) {
	b, err := os.ReadFile("testdata/jsdate.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx struct {
		TZ    string
		Cases []struct {
			S  string
			MS *int64
		}
	}
	if err := json.Unmarshal(b, &fx); err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation(fx.TZ)
	if err != nil {
		t.Skipf("no zone data for %s: %v", fx.TZ, err)
	}
	old := time.Local
	time.Local = loc
	defer func() { time.Local = old }()
	bad := 0
	for _, c := range fx.Cases {
		got, ok := jsDateParse(c.S)
		switch {
		case c.MS == nil && ok:
			t.Errorf("jsDateParse(%q) = %d, V8 gives an invalid date", c.S, got)
		case c.MS != nil && !ok:
			t.Errorf("jsDateParse(%q) invalid, V8 gives %d", c.S, *c.MS)
		case c.MS != nil && got != *c.MS:
			t.Errorf("jsDateParse(%q) = %d, V8 gives %d", c.S, got, *c.MS)
		default:
			continue
		}
		if bad++; bad >= 20 {
			t.Fatal("too many differences")
		}
	}
}
