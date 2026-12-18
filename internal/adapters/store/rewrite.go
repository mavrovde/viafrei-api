package store

import (
	"fmt"
	"strings"
)

// rewrite is one text of a statement to rewrite: old, the times it must
// stand in the statement, and what replaces each.
type rewrite struct {
	old   string
	times int
	new   string
}

// rewriteExactly rewrites q by rs, each old replaced wherever it stands in
// q, all at once as strings.NewReplacer does, and panics unless each old
// stands in q exactly its times: a statement or a frozen read built by
// rewriting another can never be left silently unrewritten when the text
// it rewrites changes, nor rewritten in a place it was not meant for. A
// statement rewritten at package init panics there, so no build with a
// stale rewrite starts.
func rewriteExactly(q string, rs ...rewrite) string {
	if len(rs) == 0 {
		panic("rewriteExactly: no rewrite")
	}
	pairs := make([]string, 0, 2*len(rs))
	for _, r := range rs {
		if n := strings.Count(q, r.old); n != r.times {
			panic(fmt.Sprintf("rewriteExactly: %q occurs %d times, want %d", r.old, n, r.times))
		}
		pairs = append(pairs, r.old, r.new)
	}
	return strings.NewReplacer(pairs...).Replace(q)
}

// replaceOnce is rewriteExactly of the text old, which must stand in q
// once.
func replaceOnce(q, old, repl string) string {
	return rewriteExactly(q, rewrite{old: old, times: 1, new: repl})
}

// sliceBetween is the text of q after the first open, from its last
// character (the parenthesis it opens with is kept off), up to close; it
// panics when either is missing, so an edited relation fails every test.
func sliceBetween(q, open, closing string) string {
	i := strings.Index(q, open)
	j := strings.Index(q, closing)
	if i < 0 || j < i {
		panic(fmt.Sprintf("store: %q ... %q is not in the relation", open, closing))
	}
	return q[i+1 : j]
}
