//go:build integration

package store_test

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
)

// lorrySeed is, at A101's junction Sausneskamp: in SEVAS, one height
// restriction of two rows (one route group) 30 m off the line, a weight
// restriction 1 km off it, a closed one, a priority section of a route,
// (the tables hold their own sources' rows only); in ivm, a priority
// section of a category and a ban of its sign layer (a separate layer, no
// ODbL network).
func lorrySeed() []string {
	pt := func(dLat float64) string {
		return "st_setsrid(st_makepoint(12.273215, " + strconv.FormatFloat(50.840925+dLat, 'f', -1, 64) + "), 4326)::geography"
	}
	sevas := func(feed, key, layer, group, kind, value, street, geom, closed string) string {
		return `insert into public.lorry_sevas (source_feed, feature_key, layer, group_id, kind, value, unit, sign, exceptions, times, street, municipality, geom, first_seen_at, closed_at, source_publisher)
		  values ('` + feed + `', '` + key + `', '` + layer + `', ` + group + `, ` + kind + `, ` + value + `, 'm', '265', array['Anlieger frei'], '6-22', ` + street + `, 'Sausneskamp', ` + geom + `, now(), ` + closed + `, 'p')`
	}
	ivm := func(feed, key, layer, kind, category, geom string) string {
		return `insert into public.lorry_ivm (source_feed, feature_key, layer, kind, category, geom, first_seen_at, source_publisher)
		  values ('` + feed + `', '` + key + `', '` + layer + `', ` + kind + `, ` + category + `, ` + geom + `, now(), 'p')`
	}
	return []string{
		sevas("lorry_sevas_nrw", "s1", "restriction", "'g1'", "'height'", "3.8", "'Hauptstraße'", pt(0.0003), "null"),
		sevas("lorry_sevas_nrw", "s2", "restriction", "'g1'", "'height'", "3.8", "'Hauptstraße'", pt(0.0002), "null"),
		sevas("lorry_sevas_nrw", "s3", "restriction", "null", "'weight'", "7.5", "null", pt(0.01), "null"),
		sevas("lorry_sevas_nrw", "s4", "restriction", "null", "'width'", "2", "null", pt(0.0001), "now()"),
		sevas("lorry_sevas_nrw", "s5", "priority_route", "'r1'", "null", "null", "null", pt(0.0004), "null"),
		ivm("lorry_ivm_beschilderung", "i1", "restriction", "'ban'", "null", pt(0.0001)),
		ivm("lorry_ivm_vorrangnetz", "i2", "priority_route", "null", "'Vorrangnetz'", pt(0.0005)),
	}
}

// The two ODbL networks along the motorway, each its own read: SEVAS's
// restriction counted once by its route group, the far and closed rows
// left out, its priority section with its route; ivm's section with its
// category, its sign layer left out; the register, and the junctions read
// for the entries. A road with no line or no family reads no row; a fault fails
// each read, carried as its network's error.
func TestMotorwayLorryReadsEachNetworkAlongTheLine(t *testing.T) {
	st, pdb := private(t, lorrySeed()...)
	// The road shapes are read cold first, under the keeper's own timeout,
	// as the server warms them: under one bound with the reads, the cold
	// read spent it under load and the networks' reads were refused.
	if err := st.WarmRoads(lapped(t)); err != nil {
		t.Fatal(err)
	}
	ctx := access.WithAudience(bounded(t), access.AudienceOwn)
	fams := []string{"lorry_sevas_nrw", "lorry_ivm_vorrangnetz"}
	r, err := st.MotorwayLorry(ctx, "A101", fams)
	if err != nil || len(r.Networks) != 2 || r.Networks[0].Err != nil || r.Networks[1].Err != nil {
		t.Fatalf("read %+v %v", r, err)
	}
	s, v := r.Networks[0].Row, r.Networks[1].Row
	if !slices.Equal(s.Kinds, []roads.LorryKindCount{{Kind: "height", N: 1}}) || len(s.Priority) != 1 || s.Priority[0].Segments != 1 || s.Priority[0].Routes != 1 ||
		*s.Priority[0].Category != "priority_route" || !slices.Equal(s.Families, []string{"lorry_sevas_nrw"}) || s.ItemsTotal != 1 || s.SectionsTotal != 1 {
		t.Errorf("sevas %+v", s)
	}
	if len(s.Items) != 1 || s.Items[0].Kind != "height" || *s.Items[0].Value != 3.8 || *s.Items[0].Street != "Hauptstraße" || *s.Items[0].Municipality != "Sausneskamp" ||
		!slices.Equal(s.Items[0].Exceptions, []string{"Anlieger frei"}) || *s.Items[0].Times != "6-22" || s.Items[0].Lat == nil || s.Items[0].K0 < 1 || len(s.Sections) != 1 {
		t.Errorf("sevas items %+v sections %+v", s.Items, s.Sections)
	}
	if len(v.Kinds) != 0 || *v.Priority[0].Category != "Vorrangnetz" || v.Priority[0].Routes != 1 || len(v.Items) != 0 || !slices.Equal(v.Families, []string{"lorry_ivm_vorrangnetz"}) ||
		len(v.Sections) != 1 || v.Sections[0].From.Lat == 0 {
		t.Errorf("ivm %+v", v)
	}
	if len(r.Register.Junctions) == 0 || len(r.Exits) == 0 {
		t.Errorf("register %d exits %d", len(r.Register.Junctions), len(r.Exits))
	}
	l := roads.LorryAlong(r, fams)
	if l.Outcome != roads.OutcomeOK || len(l.Blocks) != 2 || len(l.Blocks[0].Items) != 1 || l.Blocks[0].Items[0].From == nil {
		t.Errorf("judged %+v", l)
	}
	// one network's family: the other reads no row
	if r, err = st.MotorwayLorry(ctx, "A101", []string{"lorry_ivm_vorrangnetz"}); err != nil || len(r.Networks[0].Row.Families) != 0 || len(r.Networks[1].Row.Families) != 1 {
		t.Errorf("ivm alone %+v %v", r, err)
	}
	if r, err = st.MotorwayLorry(ctx, "A99", fams); err != nil || r.Networks[0].Row != nil || r.Exits != nil {
		t.Errorf("no line: %+v %v", r, err)
	}
	if r, err = st.MotorwayLorry(ctx, "A101", nil); err != nil || r.Networks[1].Row != nil || len(r.Register.Junctions) == 0 {
		t.Errorf("no family: %+v %v", r, err)
	}
	// no entry along the line: no junctions read
	if r, err = st.MotorwayLorry(ctx, "A101", []string{"lorry_none"}); err != nil || r.Exits != nil || r.Networks[0].Row == nil {
		t.Errorf("no entry: %+v %v", r, err)
	}
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, fst, f, "MotorwayLorry", func(ctx context.Context, s *store.Store) error {
		r, err := s.MotorwayLorry(access.WithAudience(ctx, access.AudienceOwn), "A101", fams)
		if err == nil {
			for _, n := range r.Networks {
				if n.Err != nil {
					return n.Err
				}
			}
		}
		return err
	})
}

// placeLorrySeed is lorrySeed with SEVAS's restrictions of the kinds the
// platform's place statement groups (max_height, max_weight).
func placeLorrySeed() []string {
	out := lorrySeed()
	for i, q := range out {
		q = strings.Replace(q, "'height'", "'max_height'", 1)
		out[i] = strings.Replace(q, "'weight'", "'max_weight'", 1)
	}
	return out
}

// The lorry facts around a place: each network's own read, SEVAS's height
// restriction once by its route group and named by its street, its
// priority section; ivm's priority section by category; Bremen's and the
// cities' networks covering nothing there; without a family, no network
// answers.
func TestPlaceLorryReadsEachNetworkAroundThePoint(t *testing.T) {
	st, _ := private(t, placeLorrySeed()...)
	at := geo.Point{Lat: 50.840925, Lon: 12.273215}
	fams := []string{"lorry_sevas_nrw", "lorry_ivm_vorrangnetz", "lorry_ivm_beschilderung", "lorry_hb_durchfahrtshoehen", "lorry_koeln_verbindungen"}
	r, err := st.PlaceLorry(bounded(t), at, fams)
	if err != nil || len(r.Networks) != len(roads.LorryPlaceNetworks) {
		t.Fatalf("read %+v %v", r, err)
	}
	s, v, hb, city := r.Networks[0], r.Networks[1], r.Networks[2], r.Networks[3]
	if !s.Covered || len(s.Groups) == 0 || len(s.Restrictions) == 0 || s.Restrictions[0].Street == nil || *s.Restrictions[0].Street != "Hauptstraße" ||
		len(s.Priority) != 1 || s.Priority[0].Routes != 1 || !slices.Equal(s.Credited(fams), []string{"lorry_sevas_nrw"}) {
		t.Errorf("sevas %+v", s)
	}
	if !v.Covered || len(v.Restrictions) != 0 || len(v.Priority) != 1 || !slices.Equal(v.Credited(fams), []string{"lorry_ivm_vorrangnetz"}) {
		t.Errorf("ivm %+v %v", v, v.Credited(fams))
	}
	if hb.Covered || city.Covered || len(hb.Credited(fams)) != 0 || len(city.Credited(fams)) != 0 || len(r.Long) != 0 {
		t.Errorf("hb %+v city %+v long %+v", hb, city, r.Long)
	}
	if r, err = st.PlaceLorry(bounded(t), at, nil); err != nil || r.Networks[0].Covered || len(r.Networks[0].Groups) != 0 {
		t.Errorf("no family: %+v %v", r.Networks[0], err)
	}
}

// manyRuns are a ledger as production has it: a few runs of each lorry source
// among very many of the others, and its statistics. They are planted without
// the trigger that bumps a feed's version for each run: it took ten seconds for
// them, and no plan asked about here reads the versions.
var manyRuns = []string{
	`alter table public.feed_runs disable trigger feed_versions_bump_insert`,
	`insert into public.feed_runs (feed_key, started_at, finished_at, status)
	 select 'busy_' || f, t, t, 'ok' from generate_series(1, 20) f, (select now() - make_interval(mins => m) t from generate_series(1, 1000) m) r`,
	`alter table public.feed_runs enable trigger feed_versions_bump_insert`,
	`analyze public.feed_runs`, //nolint:misspell // the SQL keyword
}

// TestEveryLorryStatementKeepsItsPlan: a connection plans a network's
// statement for its first five calls and then keeps one plan, whatever place
// is asked. Planned on every call, the two empty networks were measured to
// spend longer on the plan than on the read.
func TestEveryLorryStatementKeepsItsPlan(t *testing.T) {
	_, cp := private(t, manyRuns...)
	fams := roads.LorryFamilies()
	for _, r := range store.NamedReads() {
		for _, n := range roads.LorryPlaceNetworks {
			if r.Name != "api_lorry_place_"+n {
				continue
			}
			t.Run(n, func(t *testing.T) {
				keepsItsPlan(t, cp, r, func(i int) []any {
					args := []any{7.0 + float64(i%6), 48.0 + float64(i%5), float64(roads.LorryPlaceRadiusM), roads.LorryPlaceNamed, float64(roads.LorryPlaceCoverageM), fams}
					if len(r.Types) == 7 {
						args = append(args, roads.LorryFamiliesOf(n, fams))
					}
					return args
				})
			})
		}
	}
}

// keepsItsPlan runs r twelve times on one connection, with the arguments args
// gives for each, and wants the first five planned for their values and the
// others under the one plan the server keeps.
func keepsItsPlan(t *testing.T, cp *pgtest.DB, r store.NamedRead, args func(i int) []any) {
	t.Helper()
	ctx := bounded(t)
	c, err := pgx.Connect(ctx, cp.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(t.Context()) })
	if _, err := c.Prepare(ctx, r.Name, r.SQL); err != nil {
		t.Fatal(err)
	}
	for i := range 12 {
		if _, err := c.Exec(ctx, r.Name, args(i)...); err != nil {
			t.Fatal(err)
		}
	}
	var generic, custom int64
	if err := c.QueryRow(ctx, fmt.Sprintf("select generic_plans, custom_plans from pg_prepared_statements where name = '%s'", r.Name), pgx.QueryExecModeSimpleProtocol).Scan(&generic, &custom); err != nil || custom != 5 || generic != 7 {
		t.Errorf("%d generic and %d custom plans, %v; want 7 and 5", generic, custom, err)
	}
}

// TestTheMotorwayReadsKeepTheirPlan: the nearest motorways of a place and the
// two lorry networks along a motorway keep one plan, whatever is asked, on
// tables as production has them: thousands of motorway points, and source
// rules no statistics were ever taken of. Before, each was planned on every
// call, the nearest motorways for longer than they ran.
func TestTheMotorwayReadsKeepTheirPlan(t *testing.T) {
	_, cp := private(t, `insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, geom)
	 select 58, 1, 700000 + g, '22.0', 'P', 1, 3, 'A' || 700 + g % 90, g::text, 'Punkt ' || g, st_setsrid(st_makepoint(6 + (g % 80) * 0.1, 47.5 + (g / 80) * 0.18), 4326)::geography
	   from generate_series(1, 3000) g`,
		`analyze public.tmc_locations`, //nolint:misspell // the SQL keyword
		`update pg_class set reltuples = -1, relpages = 0 where oid = 'public.source_rules'::regclass`)
	along := func(i int) []any {
		var lons, lats []float64
		for k := range 200 {
			lons, lats = append(lons, 6.2+float64(i)+0.004*float64(k)), append(lats, 51.4)
		}
		return []any{lons, lats, []string{"lorry_sevas_nrw", "lorry_ivm_beschilderung", "lorry_ivm_vorrangnetz"}}
	}
	asked := map[string]func(int) []any{
		"api_nearby_motorways": func(i int) []any {
			return []any{6.5 + 0.6*float64(i), 48.0 + 0.4*float64(i), roads.NearestJunctionsRead, roads.NearestMotorwaysMax}
		},
		"api_motorway_lorry_ivm": along, "api_motorway_lorry_sevas": along,
	}
	for _, r := range store.NamedReads() {
		if args := asked[r.Name]; args != nil {
			delete(asked, r.Name)
			t.Run(r.Name, func(t *testing.T) { keepsItsPlan(t, cp, r, args) })
		}
	}
	if len(asked) > 0 {
		t.Errorf("no statement %v", asked)
	}
}
