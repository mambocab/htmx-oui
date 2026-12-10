// Package extras embeds the prompts in this directory: guidance for agents that use htmx-oui
// as a visual scratch pad for a person. They are an htmx-oui addition with no upstream
// equivalent (ADR 0013). Each prompt is NAME.md, starting with front matter that holds a
// one-line summary:
//
//	---
//	summary: what the prompt helps with
//	---
package extras

import (
	"embed"
	"fmt"
	"sort"
	"strings"
)

//go:embed *.md
var files embed.FS

// Prompt is one prompt.
type Prompt struct {
	Name    string
	Summary string
	// Body is the markdown after the front matter.
	Body string
}

// List returns every prompt, sorted by name. README.md is not a prompt.
func List() ([]Prompt, error) {
	entries, err := files.ReadDir(".")
	if err != nil {
		return nil, err
	}
	var out []Prompt
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".md")
		if !ok || name == "README" {
			continue
		}
		p, err := Get(name)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Get returns the prompt NAME.
func Get(name string) (Prompt, error) {
	if name == "" || name == "README" || strings.ContainsAny(name, "/\\.") {
		return Prompt{}, fmt.Errorf("no extra named %q", name)
	}
	b, err := files.ReadFile(name + ".md")
	if err != nil {
		return Prompt{}, fmt.Errorf("no extra named %q", name)
	}
	front, body, ok := strings.Cut(strings.TrimPrefix(string(b), "---\n"), "\n---\n")
	if !strings.HasPrefix(string(b), "---\n") || !ok {
		return Prompt{}, fmt.Errorf("extras/%s.md: no front matter", name)
	}
	p := Prompt{Name: name, Body: strings.TrimLeft(body, "\n")}
	for _, line := range strings.Split(front, "\n") {
		if v, ok := strings.CutPrefix(line, "summary:"); ok {
			p.Summary = strings.TrimSpace(v)
		}
	}
	if p.Summary == "" {
		return Prompt{}, fmt.Errorf("extras/%s.md: front matter has no summary", name)
	}
	return p, nil
}
