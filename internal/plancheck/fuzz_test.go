package plancheck

import (
	"bytes"
	"testing"
)

// FuzzParseRead: whatever is read as a read can be judged, and an exit is one
// of the three.
func FuzzParseRead(f *testing.F) {
	f.Fuzz(func(t *testing.T, raw []byte) {
		r, err := ParseRead(raw)
		if err != nil {
			return
		}
		if r.Seconds <= 0 || len(r.Seen()) != len(r.statements) {
			t.Fatalf("read as %+v", r)
		}
		if v := Judge(small(), r, DefaultRules); v.Code != Red && v.Code != Unchecked && v.Code != Green || len(v.Lines) < 3 {
			t.Fatalf("judged as %+v", v)
		}
	})
}

// FuzzParseList: a list that is accepted is written back as the same list,
// and every statement of an operation has a budget.
func FuzzParseList(f *testing.F) {
	f.Fuzz(func(t *testing.T, raw []byte) {
		l, err := ParseList(raw)
		if err != nil {
			return
		}
		out := l.Render()
		back, err := ParseList(out)
		if err != nil || !bytes.Equal(back.Render(), out) {
			t.Fatalf("written back as another list: %v\n%s", err, out)
		}
		for path, e := range l.Endpoints {
			for _, n := range e.Statements {
				if b := l.Budget(path, n); path != Background && (b == nil || *b <= 0) {
					t.Fatalf("%s %s has no budget", path, n)
				}
			}
		}
	})
}
