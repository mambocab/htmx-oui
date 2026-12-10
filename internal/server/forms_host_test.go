package server

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/mambocab/htmx-oui/internal/lang"
)

// handlerID returns the handler id in a render that ends with suffix (e.g. "#btn").
func handlerID(t *testing.T, ss *session, suffix string) string {
	t.Helper()
	ss.mu.Lock()
	body := ss.html
	ss.mu.Unlock()
	for _, id := range handlerIDs(t, body) {
		if strings.HasSuffix(id, suffix) {
			return id
		}
	}
	t.Fatalf("no handler ending in %s in %v", suffix, handlerIDs(t, body))
	return ""
}

// The session's form methods (render.Host) through a page: a required Input blocks the
// submit with an empty value, shows the error and logs no event; typing clears the error and
// the submit then logs the event with the typed value.
func TestRequiredInputBlocksSubmit(t *testing.T) {
	s := testServer(t, Options{})
	ss := testSession(t, s, "root = Form(\"f\", btns, [FormControl(\"Name\", Input(\"name\", \"Your name\", \"text\", {required: true}))])\n"+
		"btns = Buttons([Button(\"Send\", Action([@ToAssistant(\"sent\")]))])\n")
	btn, field := handlerID(t, ss, "#btn"), handlerID(t, ss, "#field")
	const msg = "This field is required"
	if strings.Contains(ss.html, msg) {
		t.Fatal("the error shows before any submit")
	}

	body, _, _, _ := ss.handle(btn, "click", ss.gen, nil, nil)
	if !strings.Contains(body, msg) {
		t.Fatalf("submit with an empty required field: no %q in %s", msg, body)
	}
	if n := len(eventsOf(s)); n != 0 {
		t.Fatalf("submit with an empty required field logged %d events", n)
	}
	if e := ss.FieldError("f", "name"); e != msg {
		t.Fatalf("FieldError = %q, want %q", e, msg)
	}

	body, _, _, _ = ss.handle(field, "input", ss.gen, "Ann", nil)
	if v := ss.GetFieldValue("f", "name"); v != "Ann" {
		t.Fatalf("GetFieldValue after typing = %#v", v)
	}
	if strings.Contains(body, msg) {
		t.Fatalf("the error stays after typing a value: %s", body)
	}
	ss.handle(btn, "click", ss.gen, nil, nil)
	evs := eventsOf(s)
	if len(evs) != 1 || !strings.Contains(string(evs[0].Event), `"Ann"`) {
		t.Fatalf("submit after typing: events %s", evsString(evs))
	}

	// ValidateField and ClearFieldError directly.
	rules := lang.ObjectOf("required", true)
	if ss.ValidateField("f", "name", "", rules) {
		t.Error("ValidateField accepts an empty required value")
	}
	if ss.FieldError("f", "name") == "" {
		t.Error("ValidateField of an empty value set no error")
	}
	ss.ClearFieldError("f", "name")
	if e := ss.FieldError("f", "name"); e != "" {
		t.Errorf("after ClearFieldError: %q", e)
	}
	if !ss.ValidateField("f", "name", "x", rules) {
		t.Error("ValidateField refuses a value")
	}
}

// A field whose validation is gone from the render (the agent removed the input) no longer
// blocks the submit.
func TestRemovedFieldUnregistersValidation(t *testing.T) {
	s := testServer(t, Options{})
	ss := testSession(t, s, "root = Form(\"f\", btns, [FormControl(\"Name\", Input(\"name\", \"Your name\", \"text\", {required: true}))])\n"+
		"btns = Buttons([Button(\"Send\", Action([@ToAssistant(\"sent\")]))])\n")
	if ss.ValidateForm("f") {
		t.Fatal("ValidateForm passes with the required field empty")
	}
	s.setPage("p", "root = Form(\"f\", btns, [FormControl(\"Other\", Input(\"other\", \"x\"))])\n"+
		"btns = Buttons([Button(\"Send\", Action([@ToAssistant(\"sent\")]))])\n", false)
	ss.handle(handlerID(t, ss, "#btn"), "click", ss.gen, nil, nil)
	if n := len(eventsOf(s)); n != 1 {
		t.Fatalf("submit after the required field was removed logged %d events", n)
	}
}

// Saving an EditableTable inside a Form stores the edited rows in the form field
// (SetFieldValue) and the save event carries them.
func TestEditableTableSaveSetsField(t *testing.T) {
	s := testServer(t, Options{})
	ss := testSession(t, s, "root = Form(\"f\", Buttons([Button(\"Send\")]), [EditableTable(\"t\", [{type: \"text\", key: \"x\", header: \"X\"}], [{id: \"1\", values: [\"hello\"]}])])\n")
	et := handlerID(t, ss, "#et")
	cell := func(kv ...string) {
		d := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			d[kv[i]] = kv[i+1]
		}
		ss.handle(et, "cell", ss.gen, nil, d)
	}
	cell("op", "click", "row", "0", "col", "x")
	cell("op", "click", "row", "0", "col", "x")
	cell("op", "key", "row", "0", "col", "x", "key", "Enter", "value", "edited", "edit", "1")
	if !strings.Contains(ss.html, "1<!-- --> changes made") {
		t.Fatalf("the edit did not count: %s", ss.html)
	}
	if v := ss.GetFieldValue("t", "t"); v != nil {
		t.Fatalf("the field changed before the save: %s", lang.JSONString(v))
	}
	ss.handle(handlerID(t, ss, "#et-save"), "click", ss.gen, nil, nil)
	got := lang.JSONString(ss.GetFieldValue("t", "t"))
	if want := `[{"id":"1","values":["edited"]}]`; got != want {
		t.Fatalf("field after save = %s, want %s", got, want)
	}
	evs := eventsOf(s)
	if len(evs) != 1 || !strings.Contains(string(evs[0].Event), `"edited"`) {
		t.Fatalf("save events: %s", evsString(evs))
	}
}

func evsString(evs []LoggedEvent) string {
	var b strings.Builder
	for _, e := range evs {
		b.Write(e.Event)
		b.WriteByte('\n')
	}
	return b.String()
}

// Text typed into a native field reaches the field as typed, whatever it starts with; a
// widget's JSON value comes in its own parameter (j) and is parsed.
func TestTypedTextStaysText(t *testing.T) {
	s := testServer(t, Options{})
	ss := testSession(t, s, "root = Form(\"f\", btns, [FormControl(\"Name\", Input(\"name\", \"Your name\"))])\nbtns = Buttons([Button(\"Send\")])\n")
	field := handlerID(t, ss, "#field")
	h := s.routes()
	for _, typed := range []string{"j:42", "j:true", "j:[1,2]", `j:{"a":1}`, "j:", "j:null", "plain"} {
		form := url.Values{"h": {field}, "k": {"input"}, "v": {typed}}
		req := httptest.NewRequest("POST", "/ev", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Oui-Session", ss.id)
		req.Header.Set("X-Oui-Gen", itoa(ss.gen))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("POST /ev v=%q: %d %s", typed, w.Code, w.Body)
		}
		if v := ss.GetFieldValue("f", "name"); v != typed {
			t.Errorf("typed %q, the field holds %s", typed, lang.JSONString(v))
		}
	}
	for j, want := range map[string]string{"42": "42", "[1,2]": "[1,2]", `{"a":1}`: `{"a":1}`, `"j:1"`: `"j:1"`, "not json": "null"} {
		if got := lang.JSONString(parseValue(url.Values{"j": {j}, "v": {"ignored"}})); got != want {
			t.Errorf("j=%s parsed as %s, want %s", j, got, want)
		}
	}
	if v := parseValue(url.Values{}); v != nil {
		t.Errorf("no value parsed as %#v", v)
	}
}
