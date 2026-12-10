package libs

import "testing"

// Only a first line of exactly "// lib: NAME" picks a library; other comments are comments.
func TestDirective(t *testing.T) {
	for _, c := range []struct{ src, lib, problem string }{
		{"// lib: chat\nroot = Card([])", "chat", ""},
		{"// lib: chat  \r\nroot = Card([])", "chat", ""},
		{"// lib: chat", "chat", ""},
		{"// library: chat widgets\nroot = Stack([])", "default", ""},
		{"// library: sales dashboard\n", "default", ""},
		{"# lib: chat\n", "default", ""},
		{"// note\n// lib: chat\n", "default", ""},
		{"  // lib: chat\n", "default", ""},
		{"// lib: chat widgets\n", "default", ""},
		{"// lib: charts\nroot = Stack([])", "default", `line 1 "// lib: charts" names no library (want default or chat); the default library is used`},
	} {
		if got := FromSource(c.src, "default"); got != c.lib {
			t.Errorf("FromSource(%q) = %q, want %q", c.src, got, c.lib)
		}
		if got := DirectiveProblem(c.src, "default"); got != c.problem {
			t.Errorf("DirectiveProblem(%q) = %q, want %q", c.src, got, c.problem)
		}
	}
	if got := DirectiveProblem("// lib: x\n", "chat"); got != `line 1 "// lib: x" names no library (want default or chat); the chat library is used` {
		t.Errorf("fallback name: %q", got)
	}
}

// A streamed first line that may still become a library comment keeps the page's library.
func TestPartialDirective(t *testing.T) {
	for src, want := range map[string]bool{
		"": true, "/": true, "// lib:": true, "// lib: ": true, "// lib: c": true, "// lib: chat": true,
		"// lib: chat ": true, "// lib: def": true,
		"// lib: chat\n": false, "// lib: x": false, "// note": false, "root = ": false, "// lib: chatty": false,
	} {
		if got := PartialDirective(src); got != want {
			t.Errorf("PartialDirective(%q) = %v, want %v", src, got, want)
		}
	}
}
