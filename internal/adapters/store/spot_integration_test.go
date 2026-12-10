//go:build integration

package store_test

import (
	"context"
	"math"
	"slices"
	"strconv"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/spot"
)

// spotLat, spotLon is the position the spot test stands at, far from every
// fixture row.
const spotLat, spotLon = 54.3, 13.2

// north is the position m metres north of the spot, as "lon, lat".
func north(m float64) string {
	return strconv.FormatFloat(spotLon, 'f', -1, 64) + ", " + strconv.FormatFloat(spotLat+m/111195, 'f', 8, 64)
}

// own is a bounded context of the platform's own audience, the site's,
// which the fuel families' source rule gives their rows to.
func own(t *testing.T) context.Context {
	return access.WithAudience(bounded(t), access.AudienceOwn)
}

func spotPoint(m float64) string {
	return `st_setsrid(st_makepoint(` + north(m) + `), 4326)::geography`
}

// TestSpotCandidatesReadEachKindOnItsRules: around one position the read
// returns, nearest first and at most three a kind, the open fuel stations
// with their stored slug, the open register stations with their newest
// slug and category, the charging sites of the newest charging page list
// (not one off it, deleted or private), and the motorway service and rest
// areas (subtypes 3 and 4) of the location code list with their road; only
// of the families asked, each within its kind's largest radius.
func TestSpotCandidatesReadEachKindOnItsRules(t *testing.T) {
	st, _ := private(t,
		`insert into public.fuel_stations (id, name, brand, street, city, geom, source_feed) values
		 ('spot-f1', 'Tank Eins', 'Alpha', 'Hafenweg', 'Spotstadt', `+spotPoint(20)+`, 'tankerkoenig'),
		 ('spot-f2', 'Tank Zwei', null, null, null, `+spotPoint(30)+`, 'tankerkoenig'),
		 ('spot-f5', 'Tank Fern', null, null, null, `+spotPoint(90)+`, 'tankerkoenig')`,
		`insert into public.fuel_stations (id, name, geom, source_feed, deleted_at) values ('spot-f3', 'Tank Weg', `+spotPoint(10)+`, 'tankerkoenig', now())`,
		`insert into public.energy_page_slugs (kind, source_feed, item_id, slug, assigned_at) values ('fuel', '', 'spot-f1', 'alpha-spotstadt-hafenweg', now())`,
		`insert into public.db_stations (station_no, name, content_hash, first_seen_at, last_seen_at, updated_at, source_id, category, geom) values
		 ('999000771', 'Spotstadt Hbf', 'test', now(), now(), now(), 'db_stada', 2, `+spotPoint(200)+`),
		 ('999000772', 'Spotstadt Alt', 'test', now(), now(), now(), 'db_stada', 6, `+spotPoint(100)+`)`,
		`update public.db_stations set closed_at = now() where station_no = '999000772'`,
		`insert into public.station_slugs (slug, station_no, name, assigned_at) values
		 ('spotstadt-alt', '999000771', 'x', now() - interval '1 day'), ('spotstadt-hbf', '999000771', 'x', now()), ('spotstadt-zu', '999000772', 'x', now())`,
		`insert into public.charging_sites (source_feed, site_id, name, operator, street, city, geom) values
		 ('vfr_charge', 'c1', 'Laden', 'Volt', 'Kai', 'Spotstadt', `+spotPoint(15)+`),
		 ('vfr_charge', 'c2', 'Ungelistet', null, null, null, `+spotPoint(10)+`),
		 ('vfr_charge', 'c3', 'Privat', null, null, null, `+spotPoint(12)+`)`,
		`insert into public.energy_page_key_heads (kind, generation, total, feed_counts, content_md5, built_at, checked_at, build_ms)
		 values ('charging', 901, 2, '{"vfr_charge": 2}', 'x', now(), now(), 0)
		 on conflict (kind) do update set generation = 901, total = 2, feed_counts = excluded.feed_counts`,
		`insert into public.energy_page_keys (kind, generation, ord, source_feed, item_id, slug, day) values
		 ('charging', 901, 1, 'vfr_charge', 'c1', 'volt-spotstadt-kai', '2026-12-01'), ('charging', 901, 2, 'vfr_charge', 'c3', 'privat', '2026-12-01'),
		 ('charging', 900, 1, 'vfr_charge', 'c2', 'ungelistet', '2026-11-30')`,
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, name, geom) values
		 (58, 1, 990771, '22.0', 'P', 3, 3, 'A20', 'Spotstadt-Ost', vf_test.point(st_setsrid(st_makepoint(`+north(250)+`), 4326))),
		 (58, 1, 990772, '22.0', 'P', 3, 1, 'A20', 'Kreuz Spotstadt', vf_test.point(st_setsrid(st_makepoint(`+north(5)+`), 4326))),
		 (58, 1, 990773, '22.0', 'P', 3, 4, 'B96', 'Bundesstraße', vf_test.point(st_setsrid(st_makepoint(`+north(5)+`), 4326)))`,
	)
	all := []string{"tankerkoenig", "db_stada", "vfr_charge", "bast_lcl"}
	got, err := st.SpotCandidates(own(t), spotLat, spotLon, all, spotRules)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, c := range got {
		keys = append(keys, string(c.Kind)+":"+c.Key)
		if math.IsNaN(c.Metres) || c.Metres < 0 || c.Metres > spotRules.ReadM(c.Kind) {
			t.Errorf("%s at %v m", c.Key, c.Metres)
		}
		switch c.Key {
		case "spot-f1":
			if c.Slug == nil || *c.Slug != "alpha-spotstadt-hafenweg" || c.Who == nil || *c.Who != "Alpha" || *c.City != "Spotstadt" || c.Family != "tankerkoenig" {
				t.Errorf("fuel %+v", c)
			}
		case "spot-f2":
			if c.Slug != nil {
				t.Errorf("no stored slug: %v", *c.Slug)
			}
		case "999000771":
			if c.Slug == nil || *c.Slug != "spotstadt-hbf" || c.Category == nil || *c.Category != 2 || c.Family != "db_stada" {
				t.Errorf("station %+v", c)
			}
		case "vfr_charge:c1":
			if *c.Site != "c1" || *c.Who != "Volt" || c.Family != "vfr_charge" {
				t.Errorf("charging %+v", c)
			}
		case "990771":
			if c.Road == nil || *c.Road != "A20" || c.Family != "bast_lcl" || math.Abs(c.Metres-250) > 2 {
				t.Errorf("rest %+v", c)
			}
		}
	}
	slices.Sort(keys)
	want := []string{"charging:vfr_charge:c1", "fuel:spot-f1", "fuel:spot-f2", "motorway:990771", "station:999000771"}
	if !slices.Equal(keys, want) {
		t.Errorf("read %v, want %v", keys, want)
	}
	// the choice on the read: the fuel station first, at its stored slug
	if c, ok := spotRules.Choose(got, 10); !ok || c.Key != "spot-f1" {
		t.Errorf("chose %+v", c)
	}

	// only the families asked
	got, err = st.SpotCandidates(own(t), spotLat, spotLon, []string{"db_stada"}, spotRules)
	if err != nil || len(got) != 1 || got[0].Key != "999000771" {
		t.Errorf("stations only: %+v %v", got, err)
	}
	if got, err = st.SpotCandidates(own(t), spotLat, spotLon, nil, spotRules); err != nil || len(got) != 0 {
		t.Errorf("no family: %+v %v", got, err)
	}

	// the reach and the count are the settings': a wider fuel cap reads the
	// station at 90 m, one of a kind reads the nearest alone
	wide := spotRules
	wide.Fuel.Cap = 95
	if got, err = st.SpotCandidates(own(t), spotLat, spotLon, []string{"tankerkoenig"}, wide); err != nil || len(got) != 3 || !slices.ContainsFunc(got, func(c spot.Candidate) bool { return c.Key == "spot-f5" }) {
		t.Errorf("fuel cap 95: %+v %v", got, err)
	}
	wide.PerKind = 1
	if got, err = st.SpotCandidates(own(t), spotLat, spotLon, []string{"tankerkoenig"}, wide); err != nil || len(got) != 1 || got[0].Key != "spot-f1" {
		t.Errorf("one of a kind: %+v %v", got, err)
	}
}

// spotRules are the default reach of the spot.* settings.
var spotRules = spot.Rules{
	Fuel:        spot.Rule{Base: 40, Cap: 75, MaxAcc: 75},
	Charging:    spot.Rule{Base: 25, Cap: 50, MaxAcc: 50},
	StationHub:  spot.Rule{Base: 250, Cap: 300, MaxAcc: 150},
	StationMid:  spot.Rule{Base: 150, Cap: 200, MaxAcc: 150},
	StationHalt: spot.Rule{Base: 80, Cap: 120, MaxAcc: 150},
	Rest:        spot.Rule{Base: 200, Cap: 300, MaxAcc: 150},
	PerKind:     3,
}
