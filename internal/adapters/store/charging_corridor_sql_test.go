package store

import (
	"strconv"
	"strings"
	"testing"
)

// panics is the message f panics with; "" when it returns.
func panics(f func()) (msg string) {
	defer func() {
		if r := recover(); r != nil {
			msg, _ = r.(string)
		}
	}()
	f()
	return ""
}

// The corridor is cut from the near read's text: an anchor found other than
// once, or a near set it no longer finds, stops the package loading rather
// than read a corridor that is not the near read's.
func TestTheChargingCorridorRefusesATextItNoLongerMatches(t *testing.T) {
	if got := swapOnce("a b c", "b", "x"); got != "a x c" {
		t.Errorf("swapped %q", got)
	}
	for _, sql := range []string{"a c", "a b b"} {
		if msg := panics(func() { swapOnce(sql, "b", "x") }); !strings.Contains(msg, "anchor occurs") {
			t.Errorf("%q: %q", sql, msg)
		}
	}
	if msg := panics(func() { chargingCorridorOf("select 1") }); !strings.Contains(msg, "no longer finds") {
		t.Errorf("no near set: %q", msg)
	}
	if !strings.Contains(chargingCorridor.SQL, "fetch first "+chargingCorridorSitesPerPoint+" rows with ties") {
		t.Error("the corridor takes no nearest sites per point")
	}
}

// The parking corridor reads its sites' ids and distances once
// (parkingCorridorNear): its where keeps the near ids, not the line's
// points matched once more, and its order reads their distance. The line is
// dumped once for each of the two tables the sites stand in: the platform's
// own and the offer's.
func TestTheParkingCorridorDumpsTheLineOnceATable(t *testing.T) {
	if n := strings.Count(parkingCorridor.SQL, "st_dumppoints"); n != 2 {
		t.Errorf("the corridor dumps the line %d times, want once a table", n)
	}
	for _, s := range []string{"f.raw_id = any(array(select n.id from near n))", "(select n.dist from near n where n.id = f.raw_id) nulls first, f.raw_id"} {
		if !strings.Contains(parkingCorridor.SQL, s) {
			t.Errorf("the corridor reads no %q", s)
		}
	}
}

// TestAUUIDCopyTestsTheBetterRankedSourcesAsAList: a page slug's copy of a
// point by its UUID tests the site's source against the better-ranked
// sources as a list, so the sites within 60 m are read on the location index
// alone, never joined to the ranked sources (whose generic plan read every
// site of each source by the site key), in the near read and in the corridor
// cut from it. The copy by the EVSE id keeps its join: one join is left.
func TestAUUIDCopyTestsTheBetterRankedSourcesAsAList(t *testing.T) {
	list := "and ST_DWithin(cs.geom, o.geom, 60) and cs.source_feed = any(array(select r."
	for _, s := range []stmt{chargingPlacesNear, chargingCorridor} {
		if strings.Count(s.SQL, list) != 1 {
			t.Errorf("%s: the UUID copy does not test the better-ranked sources as a list", s.Name)
		}
		if n := strings.Count(s.SQL, ") cr on cr."); n != 1 {
			t.Errorf("%s: %d joins to the ranked sources, want the EVSE copy's one", s.Name, n)
		}
	}
}

// TestRenumberedNumbersTheKeptParametersByTheirPlace: a statement built
// from another's text names its parameters by their place among those
// kept, and refuses a text that names one it does not keep.
func TestRenumberedNumbersTheKeptParametersByTheirPlace(t *testing.T) {
	if got := renumbered("$2 $10 $1 $2", []int{1, 2, 10}); got != "$2 $3 $1 $2" {
		t.Errorf("renumbered: %q", got)
	}
	if msg := panics(func() { renumbered("$1 $3", []int{1}) }); msg != "renumbered: $3 is not kept" {
		t.Errorf("a parameter not kept: %q", msg)
	}
}

// TestTheCorridorSitesReadLooksForNoReport: the sites-alone read of the
// corridor reads no report table, dumps the line once a table and names nine
// parameters, each one of its own.
func TestTheCorridorSitesReadLooksForNoReport(t *testing.T) {
	q := parkingCorridorSites
	if strings.Contains(q.SQL, "occupancy") || strings.Count(q.SQL, "st_dumppoints") != 2 || len(q.Types) != 9 {
		t.Errorf("the sites read: %d types, %d dumps", len(q.Types), strings.Count(q.SQL, "st_dumppoints"))
	}
	for n := 1; n <= 10; n++ {
		if has := strings.Contains(q.SQL, "$"+strconv.Itoa(n)+"::"); has != (n <= 9) {
			t.Errorf("parameter $%d named: %v", n, has)
		}
	}
}
