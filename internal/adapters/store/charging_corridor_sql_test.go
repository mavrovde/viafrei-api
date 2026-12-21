package store

import (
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
// points matched once more, and its order reads their distance.
func TestTheParkingCorridorDumpsTheLineOnce(t *testing.T) {
	if n := strings.Count(parkingCorridor.SQL, "st_dumppoints"); n != 1 {
		t.Errorf("the corridor dumps the line %d times", n)
	}
	for _, s := range []string{"f.raw_id = any(array(select n.id from near n))", "(select n.dist from near n where n.id = f.raw_id) nulls first, f.raw_id"} {
		if !strings.Contains(parkingCorridor.SQL, s) {
			t.Errorf("the corridor reads no %q", s)
		}
	}
}

// TestAUUIDCopyTestsTheBetterRankedFeedsAsAList: a page slug's copy of a
// point by its UUID tests the site's feed against the better-ranked feeds
// as a list, so the sites within 60 m are read on the location index alone,
// never joined to the feeds (whose generic plan read every site of each
// feed by the site key), in the near read and in the corridor cut from it.
func TestAUUIDCopyTestsTheBetterRankedFeedsAsAList(t *testing.T) {
	list := "and ST_DWithin(cs.geom, o.geom, 60) and cs.source_feed = any(array(select r.feed from unnest($12::text[], $13::int[]) as r(feed, rank) where r.feed = any($5::text[]) and r.rank < "
	joined := "as r(feed, rank) where r.feed = any($5::text[])) cr on cr.feed = cs.source_feed\n          join (select source_feed, site_id, point_key"
	for _, s := range []stmt{chargingPlacesNear, chargingCorridor} {
		if strings.Count(s.SQL, list) != 1 {
			t.Errorf("%s: the UUID copy does not test the better-ranked feeds as a list", s.Name)
		}
		if strings.Contains(s.SQL, joined) {
			t.Errorf("%s: the UUID copy joins the feeds", s.Name)
		}
	}
}
