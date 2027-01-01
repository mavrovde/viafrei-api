package placefacts

import "testing"

func TestOperatorMark(t *testing.T) {
	for want, more := range map[string]map[string]any{
		OperatorWithheld: {"operator_withheld": "yes", "operator_private": "yes"}, OperatorPrivate: {"operator_private": "yes"}, "": {"operator_withheld": "no"},
	} {
		if got := (Facts{More: more}).OperatorMark(); got != want {
			t.Errorf("%v: %q, want %q", more, got, want)
		}
	}
}
