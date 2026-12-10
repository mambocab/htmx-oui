package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The commands and flags the docs tell agents and people to run exist: every `htmx-oui CMD
// ... --flag` in a code span or code block of SKILL.md, widgets.md, README.md and ADR 0007
// names a command of `htmx-oui help` and flags that command's help lists. So does every one in
// ADR 0013 and the extras (the prompts `htmx-oui extras` prints).
func TestDocsNameRealCommandsAndFlags(t *testing.T) {
	docs := []string{"skills/htmx-oui/SKILL.md", "skills/htmx-oui/widgets.md", "README.md", "docs/adr/0007-daemon-and-cli.md",
		"docs/adr/0013-extras.md", "extras/README.md", "extras/visualizer-pad.md", "extras/zoomable-views.md"}
	fence := regexp.MustCompile("(?s)```[a-z]*\n(.*?)```")
	span := regexp.MustCompile("`([^`\n]+)`")
	invocation := regexp.MustCompile(`(?:^|[\s(|;&$])htmx-oui\s+([a-z][a-z-]*)([^|;&\n]*)`)
	flagRe := regexp.MustCompile(`(?:^|[\s\[])--?([a-z][a-z-]*)`)
	other := map[string]bool{"help": true, "version": true}
	checked := 0
	for _, doc := range docs {
		b, err := os.ReadFile(filepath.Join("..", "..", doc))
		if err != nil {
			t.Fatal(err)
		}
		text := string(b)
		var code []string
		for _, m := range fence.FindAllStringSubmatch(text, -1) {
			code = append(code, strings.Split(m[1], "\n")...)
		}
		for _, m := range span.FindAllStringSubmatch(fence.ReplaceAllString(text, ""), -1) {
			code = append(code, m[1])
		}
		for _, c := range code {
			c, _, _ = strings.Cut(c, "#") // a shell comment
			for _, m := range invocation.FindAllStringSubmatch(c, -1) {
				cmd, rest := m[1], m[2]
				if other[cmd] {
					continue
				}
				if commands[cmd] == "" {
					t.Errorf("%s: `htmx-oui %s` is not a command (in %q)", doc, cmd, strings.TrimSpace(c))
					continue
				}
				fs := commandFlags(cmd)
				for _, f := range flagRe.FindAllStringSubmatch(rest, -1) {
					if f[1] == "h" || f[1] == "help" {
						continue
					}
					if fs.Lookup(f[1]) == nil {
						t.Errorf("%s: `htmx-oui %s` has no flag --%s (in %q)", doc, cmd, f[1], strings.TrimSpace(c))
					}
				}
				checked++
			}
		}
	}
	t.Logf("%d invocations checked", checked)
	if checked < 20 {
		t.Fatalf("found only %d htmx-oui invocations in the docs; the patterns of this test are out of date", checked)
	}
}
