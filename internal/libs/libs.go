// Package libs loads the two upstream component libraries from the embedded LibrarySpecs.
package libs

import (
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/mambocab/htmx-oui/assets"
	"github.com/mambocab/htmx-oui/internal/lang"
)

// Names are the library names, default first.
var Names = []string{"default", "chat"}

var (
	once   sync.Once
	loaded map[string]*lang.Library
	errLd  error
)

// Get returns the language library for name ("default" = openuiLibrary, "chat" = openuiChatLibrary).
func Get(name string) (*lang.Library, error) {
	once.Do(func() {
		loaded = map[string]*lang.Library{}
		for _, n := range Names {
			b, err := assets.FS.ReadFile("upstream/library-" + n + ".json")
			if err != nil {
				errLd = err
				return
			}
			lib, err := lang.LoadLibrarySpec(b)
			if err != nil {
				errLd = fmt.Errorf("library %s: %w", n, err)
				return
			}
			// The reference libraries' Form gives its subtree a form name (spec 5.3).
			lib.SetFormComponent("Form", "name")
			loaded[n] = lib
		}
	})
	if errLd != nil {
		return nil, errLd
	}
	lib, ok := loaded[name]
	if !ok {
		return nil, fmt.Errorf("unknown library %q (want one of %s)", name, strings.Join(Names, ", "))
	}
	return lib, nil
}

// Spec returns the embedded LibrarySpec JSON of a library (library.toSpec()).
func Spec(name string) ([]byte, error) {
	b, err := assets.FS.ReadFile("upstream/library-" + name + ".json")
	if err != nil {
		return nil, fmt.Errorf("unknown library %q", name)
	}
	return b, nil
}

// PromptOptions returns the prompt options upstream generates a library's prompt with.
func PromptOptions(name string) ([]byte, error) {
	b, err := assets.FS.ReadFile("upstream/prompt-options-" + name + ".json")
	if err != nil {
		return nil, fmt.Errorf("unknown library %q", name)
	}
	return b, nil
}

// Prompt returns upstream's system prompt for a library with its default prompt options.
func Prompt(name string) (string, error) {
	b, err := assets.FS.ReadFile("upstream/prompt-" + name + ".md")
	if err != nil {
		return "", fmt.Errorf("unknown library %q", name)
	}
	return string(b), nil
}

// directive is the library comment: exactly "// lib: NAME" as the first line.
var directive = regexp.MustCompile(`\A// lib: (\w+)[ \t]*\r?(?:\n|\z)`)

// FromSource picks the library from a first-line "// lib: chat" comment, or returns def.
// Comments are stripped before parsing (spec 1.2), so the directive never affects the program.
func FromSource(src, def string) string {
	if m := directive.FindStringSubmatch(src); m != nil {
		for _, n := range Names {
			if n == m[1] {
				return n
			}
		}
	}
	return def
}

// PartialDirective reports whether src, a program still streaming, is a first line that may
// yet become a library comment: a prefix of "// lib: NAME", or that comment without its line
// end.
func PartialDirective(src string) bool {
	if strings.Contains(src, "\n") {
		return false
	}
	for _, n := range Names {
		d := "// lib: " + n
		if strings.HasPrefix(d, src) || strings.HasPrefix(src, d) && strings.Trim(src[len(d):], " \t\r") == "" {
			return true
		}
	}
	return false
}

// DirectiveProblem describes a "// lib:" first line that names no library, or returns "" when
// there is none or it is valid. def is the library used instead (FromSource ignores the line).
func DirectiveProblem(src, def string) string {
	m := directive.FindStringSubmatch(src)
	if m == nil {
		return ""
	}
	for _, n := range Names {
		if n == m[1] {
			return ""
		}
	}
	line, _, _ := strings.Cut(src, "\n")
	return fmt.Sprintf("line 1 %q names no library (want %s); the %s library is used", strings.TrimRight(line, " \t\r"), strings.Join(Names, " or "), def)
}
