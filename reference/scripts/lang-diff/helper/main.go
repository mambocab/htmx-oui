// Command helper answers lang-diff.mjs: it reads one JSON request per line on stdin and writes
// one JSON answer per line on stdout, using internal/lang with the default library.
//
// Requests:
//
//	{"mode":"parse","src":"..."}         Parse: errors, unresolved, orphans, incomplete, statements, root, state
//	{"mode":"stream","chunks":["..."]}   the same fields after each StreamParser.Push, then after End
//	{"mode":"eval","src":"..."}          Runtime.Evaluate: root and runtime errors
//	{"mode":"merge","a":"...","b":"..."} MergeEdit(a, b)
//
// A panic is answered with {"panic":"..."}.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"runtime/debug"

	"github.com/mambocab/htmx-oui/internal/lang"
	"github.com/mambocab/htmx-oui/internal/libs"
)

type request struct {
	Mode   string   `json:"mode"`
	Src    string   `json:"src"`
	Chunks []string `json:"chunks"`
	A      string   `json:"a"`
	B      string   `json:"b"`
}

func strs(s []string) []lang.Value {
	out := []lang.Value{}
	for _, x := range s {
		out = append(out, x)
	}
	return out
}

func parseResult(p *lang.Program) lang.Value {
	m := lang.ObjectOf()
	errs, err := json.Marshal(p.Errors())
	if err != nil {
		panic(err)
	}
	ev, err := lang.ParseJSON(errs)
	if err != nil {
		panic(err)
	}
	m.Set("errors", ev)
	m.Set("unresolved", strs(p.Meta.Unresolved))
	m.Set("orphans", strs(p.Meta.Orphaned))
	m.Set("incomplete", p.Meta.Incomplete)
	m.Set("statements", float64(p.Meta.StatementCount))
	if p.Root != nil {
		m.Set("root", p.Root)
	} else {
		m.Set("root", nil)
	}
	m.Set("state", p.StateDeclarations)
	return m
}

func evalResult(lib *lang.Library, src string) lang.Value {
	rt := lang.NewRuntime(lib, nil)
	defer rt.Close()
	rt.SetSource(src, false)
	r := rt.Evaluate()
	m := lang.ObjectOf()
	if r.Root != nil {
		m.Set("root", r.Root)
	} else {
		m.Set("root", nil)
	}
	errs := []lang.Value{}
	for _, e := range r.Errors {
		if e.Source != "runtime" {
			continue
		}
		o := lang.ObjectOf("code", e.Code, "message", e.Message)
		// Empty fields are absent, as in the wire error (upstream leaves them undefined).
		for _, f := range [][2]string{{"statementId", e.StatementID}, {"component", e.Component}, {"path", e.Path}} {
			if f[1] != "" {
				o.Set(f[0], f[1])
			}
		}
		errs = append(errs, o)
	}
	m.Set("errors", errs)
	return m
}

func answer(lib *lang.Library, req request) (out []byte) {
	defer func() {
		if r := recover(); r != nil {
			out, _ = json.Marshal(map[string]string{"panic": fmt.Sprint(r) + "\n" + string(debug.Stack())})
		}
	}()
	switch req.Mode {
	case "parse":
		return lang.AppendJSON(nil, parseResult(lang.Parse(req.Src, lib)))
	case "stream":
		sp := lang.NewStreamParser(lib)
		steps := []lang.Value{}
		for _, c := range req.Chunks {
			steps = append(steps, parseResult(sp.Push(c)))
		}
		steps = append(steps, parseResult(sp.End()))
		return lang.AppendJSON(nil, steps)
	case "eval":
		return lang.AppendJSON(nil, evalResult(lib, req.Src))
	case "merge":
		return lang.AppendJSON(nil, lang.MergeEdit(req.A, req.B))
	}
	out, _ = json.Marshal(map[string]string{"panic": "unknown mode " + req.Mode})
	return out
}

func main() {
	lib, err := libs.Get("default")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	in := bufio.NewReader(os.Stdin)
	w := bufio.NewWriter(os.Stdout)
	for {
		line, err := in.ReadBytes('\n')
		if len(line) > 0 {
			var req request
			if jerr := json.Unmarshal(line, &req); jerr != nil {
				fmt.Fprintln(os.Stderr, "bad request:", jerr)
				os.Exit(1)
			}
			w.Write(answer(lib, req))
			w.WriteByte('\n')
			w.Flush()
		}
		if err != nil {
			return
		}
	}
}
