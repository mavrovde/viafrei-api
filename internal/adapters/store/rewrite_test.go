package store

import (
	"strings"
	"testing"
)

// TestRewriteExactlyRewritesEveryPlaceAtOnce: each old is rewritten
// wherever it stands, all at once, so a new text holding a later old one
// is not rewritten again; replaceOnce rewrites a text that stands once.
func TestRewriteExactlyRewritesEveryPlaceAtOnce(t *testing.T) {
	if got := rewriteExactly("a b a c", rewrite{"a", 2, "b x"}, rewrite{"b", 1, "y"}); got != "b x y b x c" {
		t.Fatalf("rewriteExactly = %q, want %q", got, "b x y b x c")
	}
	if got := replaceOnce("a b", "b", "c"); got != "a c" {
		t.Fatalf("replaceOnce = %q, want %q", got, "a c")
	}
}

// TestRewriteExactlyPanicsOnAStaleRewrite: a text that is gone, or that
// stands more or fewer times than the rewrite says, or no rewrite at all,
// panics and names the fault.
func TestRewriteExactlyPanicsOnAStaleRewrite(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func()
		want string
	}{
		{"gone", func() { rewriteExactly("a b", rewrite{"a", 1, "x"}, rewrite{"c", 1, "y"}) }, `"c" occurs 0 times, want 1`},
		{"more", func() { replaceOnce("a a", "a", "x") }, `"a" occurs 2 times, want 1`},
		{"fewer", func() { rewriteExactly("a a", rewrite{"a", 3, "x"}) }, `"a" occurs 2 times, want 3`},
		{"none", func() { rewriteExactly("a") }, "no rewrite"},
	} {
		t.Run(c.name, func(t *testing.T) {
			defer func() {
				msg, _ := recover().(string)
				if !strings.Contains(msg, c.want) {
					t.Fatalf("panic %q, want it to name %q", msg, c.want)
				}
			}()
			c.do()
		})
	}
}

// TestTheArrivalsRewriteLeavesNoDepartureRule: none of the departure
// side's rules the arrivals' relation rewrites survives in it, and its own
// columns stand.
func TestTheArrivalsRewriteLeavesNoDepartureRule(t *testing.T) {
	out := arrivalsOfWindow("$2", "$3")
	for _, gone := range []string{siriPick, "IS NULL AND sc.call_at IS NOT NULL AS no_forecast", "abs(sc.delay_s) > 21600 OR tu.delay_s", "COALESCE(pl.dep, pl.arr)", siriFresh} {
		if strings.Contains(out, gone) {
			t.Errorf("the arrivals' relation still holds %q", gone)
		}
	}
	if !strings.Contains(out, "st.drop_off_type AS board_drop_off") || strings.Count(out, "COALESCE(pl.arr, pl.dep)") != 3 {
		t.Error("the arrivals' relation lost its own columns")
	}
}

// TestSliceBetweenPanicsOnAMissingBound: the text between two bounds,
// the opening parenthesis left off; a bound the text lacks panics.
func TestSliceBetweenPanicsOnAMissingBound(t *testing.T) {
	if got := sliceBetween("x (a b) c", "(a", ") c"); got != "a b" {
		t.Fatalf("sliceBetween = %q, want %q", got, "a b")
	}
	for _, c := range [][2]string{{"(z", ")"}, {"(a", ") z"}, {"c", "(a"}} {
		func() {
			defer func() {
				if msg, _ := recover().(string); !strings.Contains(msg, "is not in the relation") {
					t.Errorf("sliceBetween(%q, %q) panic %q", c[0], c[1], msg)
				}
			}()
			sliceBetween("x (a b) c", c[0], c[1])
		}()
	}
}

// TestStopBoardsReadTheSiriRefsOncePerStop: the stop boards' relation reads
// a stop point's stop refs beside the stop (sref), and the call's lateral
// only unnests them (#338).
func TestStopBoardsReadTheSiriRefsOncePerStop(t *testing.T) {
	out := stopBoardsDepartures("$3", "$4")
	if strings.Count(out, siriRefs) != 1 || strings.Count(out, "FROM unnest(sref.refs, sref.bridged) refs(ref, bridged)") != 1 {
		t.Fatal("the stop refs are not read once per stop point")
	}
	if !strings.Contains(out, stopsOfDeparture+"     CROSS JOIN LATERAL ( SELECT array_agg(u.ref) AS refs") {
		t.Fatal("the stop refs are not read beside the stop")
	}
}
