package lang

import "strings"

// Port of parser/merge.ts: edits (language.md section 7).

type mergeStmt struct {
	id  string
	ast *Node
	raw string
}

// parseMergeStatements splits text with the parser's own statement splitter
// and keeps each statement's source text.
func parseMergeStatements(input string) []mergeStmt {
	var out []mergeStmt
	for _, s := range splitStatements(tokenize(input)) {
		out = append(out, mergeStmt{id: s.id, ast: parseExpression(s.tokens), raw: jsTrimEnd(input[s.start:s.end])})
	}
	return out
}

// MergeEdit merges an edit reply into the current program (section 7): a
// patch statement replaces the statement of the same name in place, a new
// name is appended, `name = null` deletes, and then statements the entry
// `root` can no longer reach are removed ($variables are always kept). With
// no `root` statement nothing is removed. Code fences are stripped from the
// patch only, as upstream does. Returns the merged program text.
func MergeEdit(current, patch string) string {
	existing := parseMergeStatements(current)
	patches := parseMergeStatements(StripFences(patch))
	if len(existing) == 0 {
		raws := make([]string, len(patches))
		for i, s := range patches {
			raws[i] = s.raw
		}
		return strings.Join(raws, "\n")
	}
	if len(patches) == 0 {
		return current
	}
	merged := map[string]string{}
	asts := map[string]*Node{}
	var order []string
	put := func(s mergeStmt) {
		if _, ok := merged[s.id]; !ok {
			order = append(order, s.id)
		}
		merged[s.id] = s.raw
		asts[s.id] = s.ast
	}
	for _, s := range existing {
		put(s)
	}
	for _, s := range patches {
		if s.ast.Kind == KNull {
			delete(merged, s.id)
			delete(asts, s.id)
			for i, id := range order {
				if id == s.id {
					order = append(order[:i], order[i+1:]...)
					break
				}
			}
			continue
		}
		put(s)
	}
	order = gcUnreachable(order, merged, asts, "root")
	var out []string
	for _, id := range order {
		if raw, ok := merged[id]; ok {
			out = append(out, raw)
		}
	}
	return strings.Join(out, "\n")
}

func gcUnreachable(order []string, merged map[string]string, asts map[string]*Node, rootID string) []string {
	if _, ok := asts[rootID]; !ok {
		return order
	}
	reachable := map[string]bool{rootID: true}
	queue := []string{rootID}
	for len(queue) > 0 {
		id := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		ast, ok := asts[id]
		if !ok {
			continue
		}
		ast.walk(func(n *Node) {
			if n.Kind != KRef && n.Kind != KRuntimeRef {
				return
			}
			if _, ok := asts[n.Name]; ok && !reachable[n.Name] {
				reachable[n.Name] = true
				queue = append(queue, n.Name)
			}
		})
	}
	var kept []string
	for _, id := range order {
		if reachable[id] || strings.HasPrefix(id, "$") {
			kept = append(kept, id)
		} else {
			delete(merged, id)
		}
	}
	return kept
}

// MergeEditDropped is MergeEdit that also returns the names of the patch's statements that are
// not in the result: new or replaced statements root no longer reaches, removed with the rest
// of the unreachable ones. Deletions (`name = null`) are not listed.
func MergeEditDropped(current, patch string) (string, []string) {
	merged := MergeEdit(current, patch)
	kept := map[string]bool{}
	for _, s := range parseMergeStatements(merged) {
		kept[s.id] = true
	}
	var dropped []string
	seen := map[string]bool{}
	for _, s := range parseMergeStatements(StripFences(patch)) {
		if s.ast.Kind == KNull || kept[s.id] || seen[s.id] {
			continue
		}
		seen[s.id] = true
		dropped = append(dropped, s.id)
	}
	return merged, dropped
}
