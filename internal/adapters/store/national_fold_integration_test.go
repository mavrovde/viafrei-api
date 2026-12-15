//go:build integration

package store_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/national"
)

// TestTheNationalCountsFoldTheAutobahnSectionCopies: an Autobahn GmbH
// situation published once more for another motorway section (the key
// ending .de3, the same road, kind, headline and subtitle) counts as the one
// situation it is, in the situations, on the motorways and in the Länder; a
// situation with a headline of its own counts once more. A Land's own
// motorway message is counted among the situations, never on the motorways.
func TestTheNationalCountsFoldTheAutobahnSectionCopies(t *testing.T) {
	st, cp := private(t, append(slices.Clone(motorwaySeed[:3]),
		`update public.autobahn_events set land_code = '09' where road = 'A99'`,
		`insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, overall_start, overall_end, source_feed, first_seen_at, updated_at, last_seen_at)
		 values ('traffic_bw', 'vfr', 'bw-a99', 1, '{}', 'roadworks', 'A 99', now() - interval '1 hour', now() + interval '1 day', 'traffic_bw', now() - interval '1 hour', now(), now())`)...)
	fams := []string{"autobahn", "traffic_bw"}
	type count struct{ n, m, bavaria int }
	read := func() map[string]count {
		t.Helper()
		// Each read has its own bound: the test reads five times.
		r, err := st.National(access.WithAudience(bounded(t), access.AudienceOwn), "roads", fams, time.Now(), time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]count{}
		for _, row := range r.Rows {
			c := out[row.Family]
			switch {
			case row.Section == national.SectionSituations && row.Key == "roadworks":
				c.n += row.N
				if row.M != nil {
					c.m += *row.M
				}
			case row.Section == national.SectionStates && row.Key == "09":
				c.bavaria += row.N
			}
			out[row.Family] = c
		}
		return out
	}
	// A copy of the planted roadworks for another section, in the same sweep.
	plant := func(ext, title string) {
		t.Helper()
		var n int
		ownerOf(t, cp, `with i as (insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, abnormal_traffic_type, delay_s, geom, extent, raw, raw_hash, source, land_code)
  select observed_at, road, kind, '`+ext+`', coalesce(nullif('`+title+`', ''), title), subtitle, abnormal_traffic_type, delay_s, geom, extent, raw, raw_hash, source, land_code
  from public.autobahn_events where ext_id = 'r1.de1' returning 1) select count(*)::int from i`, &n)
		if n != 1 {
			t.Fatalf("planted %d copies of r1.de1", n)
		}
		// The Land is stored after the write, as the seed stores its own (a
		// trigger places a written row by its point).
		ownerOf(t, cp, `with u as (update public.autobahn_events set land_code = '09' where ext_id = '`+ext+`' returning 1)
  select count(*)::int from u`, &n)
		if n != 1 {
			t.Fatalf("planted %d copies of r1.de1", n)
		}
	}
	before := read()
	if a := before["autobahn"]; a.n == 0 || a.m != a.n || a.bavaria == 0 {
		t.Fatalf("the seed's roadworks: %+v", before)
	}
	if bw := before["traffic_bw"]; bw.n != 1 || bw.m != 0 {
		t.Errorf("the Land's own motorway roadworks: %+v, want counted among the situations alone", bw)
	}
	plant("r1.de3", "")
	if got := read()["autobahn"]; got != before["autobahn"] {
		t.Errorf("a section copy was counted again: %+v, before %+v", got, before["autobahn"])
	}
	plant("r1.de5", "A99 | Baustelle Nord")
	want := before["autobahn"]
	want.n, want.m, want.bavaria = want.n+1, want.m+1, want.bavaria+1
	if got := read()["autobahn"]; got != want {
		t.Errorf("a situation of its own: %+v, want %+v", got, want)
	}
	// A copy with the same headline that would be printed otherwise (its
	// delay) is a site of its own, as the motorway tiles count it.
	plant("r1.de7", "")
	var n int
	ownerOf(t, cp, `with u as (update public.autobahn_events set delay_s = 60 where ext_id = 'r1.de7' returning 1) select count(*)::int from u`, &n)
	want.n, want.m, want.bavaria = want.n+1, want.m+1, want.bavaria+1
	if got := read()["autobahn"]; got != want || n != 1 {
		t.Errorf("a copy printed otherwise: %+v, want %+v", got, want)
	}
	// The site key its writer stored is the one counted.
	ownerOf(t, cp, `with u as (update public.autobahn_events set derived_site_key = md5('r1')::uuid where ext_id in ('r1.de5', 'r1.de7') returning 1)
  select count(*)::int from u`, &n)
	want.n, want.m, want.bavaria = want.n-1, want.m-1, want.bavaria-1
	if got := read()["autobahn"]; got != want || n != 2 {
		t.Errorf("the stored site key: %+v, want %+v", got, want)
	}
}
