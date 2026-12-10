package render

import (
	"reflect"
	"testing"

	"github.com/mambocab/htmx-oui/internal/lang"
)

func TestRowConfiguration(t *testing.T) {
	cases := []struct {
		n, max int
		want   []int
	}{
		{0, 3, nil}, {1, 3, []int{1}}, {2, 3, []int{2}}, {3, 3, []int{3}}, {4, 3, []int{2, 2}},
		{5, 3, []int{3, 2}}, {7, 3, []int{3, 2, 2}}, {8, 3, []int{3, 2, 3}}, {11, 3, []int{3, 3, 2, 3}},
		{3, 2, []int{2, 1}}, {4, 2, []int{2, 2}},
	}
	for _, c := range cases {
		if got := rowConfiguration(c.n, c.max); !reflect.DeepEqual(got, c.want) {
			t.Errorf("rowConfiguration(%d, %d) = %v, want %v", c.n, c.max, got, c.want)
		}
	}
}

func TestToCssURL(t *testing.T) {
	cases := map[lang.Value]string{
		nil:                         "",
		"":                          "",
		"  https://x/a.png ":        `url("https://x/a.png")`,
		"javascript:alert(1)":       "",
		"java\tscript:alert(1)":     "",
		" DATA:image/png;base64,AA": "",
		`a"b\c`:                     `url("a\22 b\5c c")`,
		42.0:                        "",
	}
	for in, want := range cases {
		if got := toCssURL(in); got != want {
			t.Errorf("toCssURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWithItemContext(t *testing.T) {
	ic := itemCtx{}.add("itemIndex", 1.0).add("itemId", nil).add("itemTitle", undefined{}).add("itemValue", "v")
	plan := &lang.ActionPlan{Steps: []lang.ActionStep{
		{Type: lang.StepContinueConversation, Message: "a"},
		{Type: lang.StepContinueConversation, Message: "b", Context: "ctx", HasContext: true},
		{Type: lang.StepContinueConversation, Message: "c", Context: lang.ObjectOf("k", 1.0), HasContext: true},
		{Type: lang.StepOpenURL, URL: "u"},
	}}
	out := withItemContext(plan, ic).(*lang.ActionPlan)
	suffix := `Selected item: {"itemIndex":1,"itemId":null,"itemValue":"v"}`
	want := []lang.Value{suffix, "ctx\n" + suffix, `{"k":1}` + "\n" + suffix, nil}
	for i, s := range out.Steps {
		if s.Context != want[i] {
			t.Errorf("step %d context = %#v, want %#v", i, s.Context, want[i])
		}
	}
	if plan.Steps[0].Context != nil {
		t.Error("input plan was modified")
	}
	legacy := withItemContext(lang.ObjectOf("url", "x", "params", lang.ObjectOf("a", 1.0, "itemIndex", 9.0)), ic)
	if got := lang.JSONString(legacy); got != `{"type":"continue_conversation","params":{"a":1,"itemIndex":1,"url":"x","itemId":null,"itemValue":"v"}}` {
		t.Errorf("legacy = %s", got)
	}
}
