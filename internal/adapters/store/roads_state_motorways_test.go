package store

import (
	"strings"
	"testing"
)

// TestTheLandsMotorwaysReadTheAutobahnRowsAlone: the Land's motorway counts
// read the Autobahn rows with the traffic messages' branch and its union
// cut out; a cut that finds no branch, or more than one, panics instead of
// reading the statement unchanged.
func TestTheLandsMotorwaysReadTheAutobahnRowsAlone(t *testing.T) {
	events := trafficEventsOf("$3", "$2::timestamptz")
	cut := cutMessagesBranch(events)
	if strings.Count(events, "\n  union all\n") != 1 || strings.Contains(cut, "\n  union all\n") ||
		strings.Contains(stateMotorways.SQL, "\n  union all\n") || !strings.Contains(stateMotorways.SQL, "from autobahn a") {
		t.Error("the Land's motorways do not read the events with the messages' branch cut out")
	}
	const ok = "x\n  from autobahn a\n  union all\n  messages)\nselect b.event_id"
	if got := cutMessagesBranch(ok); got != "x\n  from autobahn a)\nselect b.event_id" {
		t.Errorf("cut: %q", got)
	}
	for _, s := range []string{
		"x\n  from autobahn a)\nselect b.event_id",
		ok + "\n  union all\n",
		"x)\nselect b.event_id\n  from autobahn a\n  union all\n",
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%q: no panic", s)
				}
			}()
			cutMessagesBranch(s)
		}()
	}
}

// TestTheLandsMotorwaysCountTheAutobahnSites: the Land's motorway counts
// count each Autobahn row's site key, the one its writer stored or else the
// database's key of its payload, never a row or a coarser key; a statement
// that holds a fragment the key extends other than once panics.
func TestTheLandsMotorwaysCountTheAutobahnSites(t *testing.T) {
	s := stateMotorways.SQL
	for _, want := range []string{"count(distinct e.site_key)", "e.derived_site_key", "autobahn_site_key(", " site_key, ", "a.site_key, ", "b.site_key, "} {
		if !strings.Contains(s, want) {
			t.Errorf("the Land's motorway counts lack %q", want)
		}
	}
	if strings.Contains(s, "regexp_replace(e.origin_key") {
		t.Error("the Land's motorway counts fold by a coarser key than the site")
	}
	defer func() {
		if recover() == nil {
			t.Error("a statement with no Autobahn rows: no panic")
		}
	}()
	withAutobahnSiteKey("x")
}
