//go:build integration

package store_test

import (
	"context"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// TestTheStopsStoredFoldAnswersAsTheFoldWorkedOut (mcp #210, #211, #213):
// on a database without stops.search_fold the station, place and EVA reads
// work out each stop's fold; once viafrei-database adds the stored column
// (the migration's text, here run on a private copy) they read it instead,
// taken without a restart, with the same answers.
func TestTheStopsStoredFoldAnswersAsTheFoldWorkedOut(t *testing.T) {
	st, pdb := private(t)
	st.WithReferenceVersions(0) // the schema read again on every read
	fams := families(t, st, "transit")
	var name string
	owner(t, `select name from stops where deleted_at is null and geom is not null and name is not null order by id limit 1`, &name)
	text := transit.Fold(name)[:4]
	type answers struct {
		stations, near, places []string
		eva                    string
	}
	read := func() answers {
		t.Helper()
		var a answers
		ss, _, err := st.Stations(bounded(t), transit.Query{Text: text, Limit: 30}, fams)
		if err != nil {
			t.Fatal(err)
		}
		a.stations = stationIDs(ss)
		if len(ss) > 0 {
			near, _, err := st.Stations(bounded(t), transit.Query{Text: text, At: &ss[0].Location, RadiusM: 50000, Limit: 30}, fams)
			if err != nil {
				t.Fatal(err)
			}
			a.near = stationIDs(near)
		}
		ps, _, err := st.Places(bounded(t), places.Query{Text: name, Limit: 10}, fams, fams, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range ps {
			a.places = append(a.places, p.ID)
		}
		if a.eva, err = st.Lookup(bounded(t), store.LookupStationEVA, name); err != nil {
			t.Fatal(err)
		}
		return a
	}
	plain := read()
	if len(plain.stations) == 0 || len(plain.places) == 0 {
		t.Fatalf("the fixture answers nothing for %q: %+v", text, plain)
	}
	if store.StopsFolded(st) {
		t.Fatal("folded before the column")
	}
	ctx := bounded(t)
	conn, err := pdb.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	if _, err := conn.Exec(ctx, `alter table public.stops add column search_fold text generated always as (contract_search_fold(name)) stored`); err != nil {
		t.Fatal(err)
	}
	folded := read()
	if !store.StopsFolded(st) {
		t.Fatal("the stored fold not taken")
	}
	if !slices.Equal(plain.stations, folded.stations) || !slices.Equal(plain.near, folded.near) || !slices.Equal(plain.places, folded.places) || plain.eva != folded.eva {
		t.Errorf("worked out %+v, stored %+v", plain, folded)
	}
}
