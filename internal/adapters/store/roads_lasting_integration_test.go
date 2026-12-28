//go:build integration

package store_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
)

// lastingSeed plants roads of the location-code list off the coast, where the
// fixture holds nothing: B9801 through two Gemeinden with a motorway
// junction near it, L9801 in Schleswig-Holstein with a car park and in
// Mecklenburg-Vorpommern with a charging site at it, S9801 with a filling
// station alone, and B9802 with two junctions.
//
// Of the roads the list does not hold, L9803 has two messages that ended
// weeks ago, the later one's place beside the car park; L9804 one whose course
// only its publication draws, in metres; L9805 one without a place and L9806
// one its publisher keeps to itself.
func lastingSeed() []string {
	point := func(lcd, group, next int, road, name, no string, lat, lon float64) string {
		after := "null"
		if next > 0 {
			after = fmt.Sprint(next)
		}
		return fmt.Sprintf(`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, road_lcd, pos_off_lcd, geom)
		 values (58, 1, %d, '22.0', 'P', 1, %d, '%s', nullif('%s', ''), '%s', %d, %s, st_setsrid(st_makepoint(%g, %g), 4326)::geography)`,
			lcd, map[bool]int{true: 3, false: 11}[road[0] == 'A'], road, no, name, group, after, lon, lat)
	}
	town := func(id, ags, name string, lat, lon float64) string {
		return fmt.Sprintf(`insert into public.gazetteer_places (kind, name, name_norm, admin_code, population, geom, source_id, external_id, first_seen_at, last_seen_at)
		 values ('city', '%[3]s', lower('%[3]s'), '%[2]s', 100, st_setsrid(st_makepoint(%[5]g, %[4]g), 4326)::geography, 'bkg_gvisys', 'lasting-%[1]s', now(), now())`, id, ags, name, lat, lon)
	}
	parking := func(feed, id, name string, lat, lon float64) string {
		return fmt.Sprintf(`insert into public.parking_facilities (id, source_feed, external_id, kind, name, attribution_id, geom, first_seen_at, last_seen_at, updated_at)
		 values (77000 + substr('%[2]s', 2)::int, '%[1]s', '%[2]s', 'car_park', '%[3]s', (select attribution_id from public.parking_facilities limit 1), st_setsrid(st_makepoint(%[4]g, %[5]g), 4326)::geography, now(), now(), now())`, feed, id, name, lon, lat)
	}
	message := func(family, id, road, geom, payload, confidentiality string) string {
		return fmt.Sprintf(`insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, geom, source_feed, first_seen_at, updated_at, last_seen_at, closed_at, confidentiality)
		 values ('%[1]s', 'lasting', '%[2]s', 1, '%[5]s', 'roadworks', '%[3]s', %[4]s, '%[1]s', now() - interval '40 days', now(), now() - interval '30 days', now() - interval '30 days', %[6]s)`, family, id, road, geom, payload, confidentiality)
	}
	return []string{
		`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s)
		 select f, 'p', f, (select licence_id from public.feed_catalog limit 1), 300 from unnest(array['roadworks_bayern', 'roadworks_mv']) f on conflict (feed_key) do nothing`,
		message("roadworks_bayern", "l1", "L9803", "st_setsrid(st_makepoint(5.10, 56.00), 4326)", "{}", "null"),
		message("roadworks_bayern", "l2", "L 9803", "st_setsrid(st_makepoint(5.00, 56.0206), 4326)", "{}", "'noRestriction'"),
		message("roadworks_mv", "l3", "L9804", "null", `{"situationRecord": [{"groupOfLocations": [{"linearExtension": [{"linearExtended": [{"gmlLineString": [{"posList": [{"#text": "250604.7 6213301.6 1 2"}], "srsName": [{"#text": "EPSG:25832"}]}]}]}]}]}]}`, "null"),
		message("roadworks_bayern", "l4", "L9805", "null", "{}", "null"),
		message("roadworks_bayern", "l5", "L9806", "st_setsrid(st_makepoint(5.10, 56.00), 4326)", "{}", "'internalUse'"),
		town("1", "01901001", "Westort", 56.00, 5.00), town("2", "01901002", "Mittelort", 56.00, 5.10), town("3", "13901001", "Ostort", 56.00, 6.00), town("4", "13901002", "Fernort", 56.00, 6.10),
		town("5", "14901001", "Suedort", 55.00, 5.00), town("6", "14901002", "Suedend", 55.00, 5.10),
		point(980001, 9801, 980002, "B9801", "Anfang", "", 56.00, 5.00), point(980002, 9801, 980003, "B9801", "Mitte", "", 56.00, 5.05), point(980003, 9801, 0, "B9801", "Ende", "", 56.00, 5.10),
		point(980009, 9809, 0, "A998", "Kreuzort", "7", 56.005, 5.00),
		point(980011, 9811, 980012, "L9801", "a", "", 56.02, 5.00), point(980012, 9811, 980013, "L9801", "b", "", 56.02, 5.05), point(980013, 9811, 0, "L9801", "c", "", 56.02, 5.10),
		point(980021, 9821, 980022, "L9801", "d", "", 56.02, 6.00), point(980022, 9821, 980023, "L9801", "e", "", 56.02, 6.05), point(980023, 9821, 0, "L9801", "f", "", 56.02, 6.10),
		point(980031, 9831, 980032, "S9801", "g", "", 55.00, 5.00), point(980032, 9831, 980033, "S9801", "h", "", 55.00, 5.05), point(980033, 9831, 0, "S9801", "i", "", 55.00, 5.10),
		point(980041, 9841, 980042, "B9802", "k", "", 56.00, 5.00), point(980042, 9841, 0, "B9802", "l", "", 56.00, 5.10),
		// Two sources' rows of one car park, one of a bicycle station, and
		// one too far off.
		parking("park_alpha", "l1", "Parkhaus Hafen", 56.0205, 5.00), parking("park_beta", "l2", "parkhaus hafen", 56.0206, 5.00),
		parking("park_alpha", "l3", "Fahrradstation", 56.0201, 5.05), parking("park_alpha", "l4", "Parkhaus Weit", 56.03, 5.00),
		`insert into public.charging_sites (source_feed, site_id, name, operator, city, geom, first_seen_at, last_seen_at, updated_at)
		 values ('charge_alpha', 'l1', 'Ladepark', 'Strom AG', 'Ostort', st_setsrid(st_makepoint(6.00, 56.0205), 4326)::geography, now(), now(), now()),
		        ('charge_alpha', 'l2', 'Nicht gelistet', 'Strom AG', 'Westort', st_setsrid(st_makepoint(5.05, 56.0205), 4326)::geography, now(), now(), now())`,
		`insert into public.energy_page_key_heads (kind, generation, total, feed_counts, content_md5, built_at, checked_at, build_ms)
		 values ('charging', 1, 1, '{}', 'lasting', now(), now(), 1) on conflict (kind) do nothing`,
		`insert into public.energy_page_keys (kind, generation, ord, source_feed, item_id, slug)
		 select 'charging', h.generation, 990001, 'charge_alpha', 'l1', 'ladepark-ostort' from public.energy_page_key_heads h where h.kind = 'charging'`,
		`insert into public.energy_page_slugs (kind, source_feed, item_id, slug, assigned_at) values ('charging', 'charge_alpha', 'l1', 'ladepark-ostort', now())`,
		`insert into public.fuel_stations (id, brand, name, city, geom, source, source_feed, first_seen_at, last_seen_at, updated_at)
		 values ('lasting-1', 'Marke', 'Tankstelle', 'Suedort', st_setsrid(st_makepoint(5.00, 55.0005), 4326)::geography, 'fuel_alpha', 'fuel_alpha', now(), now(), now())`,
	}
}

var lastingFams = []string{"bast_lcl", "bkg_gvisys", "park_alpha", "park_beta", "charge_alpha", "fuel_alpha", "roadworks_bayern", "roadworks_mv"}

// lastingSlugs are the planted ones of roads.
func lastingSlugs(rs []catalogue.LastingRoad) []string {
	out := []string{}
	for _, r := range rs {
		if strings.Contains(r.Slug, "980") {
			out = append(out, r.Slug+" by "+r.Family)
		}
	}
	return out
}

// TestTheLastingRoadsAreListedWhateverTheirSituations: a road with a course
// or a placed message is lasting, whatever lies at it and when that closes;
// two junctions make none. The road catalogue lists
// it with no situation and says so. The keeper says that the roads are not
// computed until each kind was read, follows other families, and answers
// the ones it holds until then.
func TestTheLastingRoadsAreListedWhateverTheirSituations(t *testing.T) {
	st, cp := private(t, lastingSeed()...)
	want := []string{"b9801 by ", "by/l9803 by roadworks_bayern", "mv/l9801 by ", "mv/l9804 by roadworks_mv", "sh/l9801 by ", "sn/s9801 by "}
	live, err := st.LastingRoads(lapped(t), lastingFams)
	if got := lastingSlugs(live); err != nil || !slices.Equal(got, want) {
		t.Fatalf("live %v, want %v: %v", got, want, err)
	}
	if none, err := st.LastingRoads(lapped(t), []string{"bkg_gvisys"}); err != nil || len(none) != 0 {
		t.Errorf("without the location-code list: %v %v", none, err)
	}
	// The only charging site and the only car parks at two of them close.
	ownerExec(t, cp, `update public.charging_sites set closed_at = now() where site_id like 'l%' and source_feed = 'charge_alpha'`,
		`update public.parking_facilities set closed_at = now() where external_id like 'l%'`)
	if closed, err := st.LastingRoads(lapped(t), lastingFams); err != nil || !slices.Equal(closed, live) {
		t.Errorf("after the sites closed %v: %v", lastingSlugs(closed), err)
	}
	q := catalogue.Query{Kind: catalogue.Roads, Limit: 50000, Lasting: &live}
	p, err := st.Catalogue(access.WithAudience(bounded(t), access.AudienceOwn), q, []string{"bast_lcl", "roadworks_mv"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	listed := 0
	for _, e := range p.Items {
		if e.Permanent == nil {
			t.Fatalf("%s says nothing", e.Slug)
		}
		if strings.Contains(e.Slug, "980") {
			listed++
			if !*e.Permanent || e.LastModified != nil {
				t.Errorf("%+v", e)
			}
		}
	}
	if listed != len(want) || !slices.Contains(p.Families, "bast_lcl") || !slices.Contains(p.Families, "roadworks_mv") || slices.Contains(p.Families, "roadworks_bayern") {
		t.Errorf("%d listed, credits %v", listed, p.Families)
	}

	st.WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).WithRoadsKeeper(24*time.Hour, 72*time.Hour, 30*time.Second, 90).WithKeptRoom(4000, 128<<20, 50)
	if _, err := st.LastingRoads(bounded(t), lastingFams); !errors.Is(err, catalogue.ErrNotComputed) {
		t.Fatalf("before the first read: %v", err)
	}
	if cold := st.WarmKept(lapped(t)); len(cold) > 0 {
		t.Fatalf("not read: %v", cold)
	}
	kept, err := st.LastingRoads(bounded(t), lastingFams)
	if err != nil || !slices.Equal(kept, live) {
		t.Fatalf("kept %v, live %v: %v", lastingSlugs(kept), want, err)
	}
	// Without one of the message sources the kept roads answer until the next step.
	fewer := []string{"bast_lcl", "bkg_gvisys", "roadworks_mv"}
	if held, err := st.LastingRoads(bounded(t), fewer); err != nil || !slices.Equal(held, live) {
		t.Errorf("other families before the step: %v %v", lastingSlugs(held), err)
	}
	keep, stop := context.WithCancel(lapped(t))
	go st.Keep(keep, 20*time.Millisecond)
	defer stop()
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		got, err := st.LastingRoads(bounded(t), fewer)
		if err == nil && slices.Equal(lastingSlugs(got), []string{"b9801 by ", "mv/l9801 by ", "mv/l9804 by roadworks_mv", "sh/l9801 by ", "sn/s9801 by "}) {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the other families are not followed: %v %v", lastingSlugs(got), err)
		}
	}
}

// TestTheFactsOfARoadAreReadAtItsPoints: a road's facts are its own points',
// in its Land for a Land's road, with what lies at them of the families
// asked; two sources' rows of one car park are one, and a road the list does
// not hold is told.
func TestTheFactsOfARoadAreReadAtItsPoints(t *testing.T) {
	st, _ := private(t, lastingSeed()...)
	read := func(key, land string, fams ...string) (catalogue.RoadFacts, bool) {
		t.Helper()
		f, ok, err := st.RoadFacts(access.WithAudience(bounded(t), access.AudienceOwn), catalogue.RoadPage{Key: key, Land: land}, fams)
		if err != nil {
			t.Fatal(err)
		}
		return f, ok
	}
	b, ok := read("B9801", "", lastingFams...)
	if !ok || b.From != "Anfang" || b.To != "Ende" || b.Junctions != 3 || !slices.Equal(b.Lands, []string{"01"}) || len(b.Towns) != 2 || b.Towns[0].Name != "Westort" ||
		!slices.Equal(b.Motorways, []catalogue.RoadMotorway{{Road: "A998", No: "7", Name: "Kreuzort"}}) || b.Parking.Total+b.Fuel.Total+b.Charging.Total != 0 {
		t.Errorf("B9801: %t %+v", ok, b)
	}
	sh, ok := read("L9801", "01", lastingFams...)
	if !ok || sh.From != "a" || sh.To != "c" || sh.Parking.Total != 1 || len(sh.Parking.Nearest) != 1 || *sh.Parking.Nearest[0].Name != "Parkhaus Hafen" || sh.Parking.Nearest[0].Slug != nil ||
		!strings.HasPrefix(sh.Parking.Nearest[0].ID, "p:") || !slices.Equal(sh.Parking.Families, []string{"park_alpha"}) || sh.Charging.Total != 0 {
		t.Errorf("L9801 in Schleswig-Holstein: %t %+v", ok, sh)
	}
	if !sh.Fuel.Known || !sh.Charging.Known || !sh.Parking.Known {
		t.Errorf("kinds the families have: %+v", sh)
	}
	if few, _ := read("L9801", "01", "bast_lcl", "bkg_gvisys", "charge_alpha"); few.Fuel.Known || !few.Charging.Known || few.Parking.Known {
		t.Errorf("kinds one charging source has: %+v", few)
	}
	mv, _ := read("L9801", "13", lastingFams...)
	if c := mv.Charging; c.Total != 1 || c.Nearest[0].ID != "charge_alpha:l1" || *c.Nearest[0].Slug != "ladepark-ostort" || *c.Nearest[0].Operator != "Strom AG" || *c.Nearest[0].Town != "Ostort" ||
		c.Nearest[0].Metres < 40 || c.Nearest[0].Metres > 70 {
		t.Errorf("L9801 in Mecklenburg-Vorpommern: %+v", c)
	}
	if s, _ := read("S9801", "14", lastingFams...); s.Fuel.Total != 1 || s.Fuel.Nearest[0].ID != "lasting-1" || *s.Fuel.Nearest[0].Operator != "Marke" || s.Fuel.Nearest[0].Slug != nil {
		t.Errorf("S9801: %+v", s.Fuel)
	}
	// Without the gazetteer no point has a Land, so a Land's road is not told
	// from another Land's of its number.
	if few, ok := read("L9801", "01", "bast_lcl"); ok || few.Junctions != 0 {
		t.Errorf("without the gazetteer: %t %+v", ok, few)
	}
	// A road of messages alone: their Gemeinden by name, and what lies at
	// their places.
	by, ok := read("L9803", "09", lastingFams...)
	if !ok || by.Junctions != 0 || len(by.Towns) != 2 || by.Towns[0].Name != "Mittelort" || by.Towns[1].Name != "Westort" || by.Parking.Total != 1 || len(by.Messages) != 2 ||
		by.Messages[0].Total != 1 || by.Messages[0].Family != "roadworks_bayern" || !by.Messages[0].First.Before(by.Messages[0].Last) {
		t.Errorf("L9803 in Bayern: %t %+v", ok, by)
	}
	if v, ok := read("L9804", "13", lastingFams...); !ok || len(v.Towns) != 1 || v.Towns[0].Name != "Westort" || len(v.Motorways) != 1 {
		t.Errorf("L9804, whose place only its publication draws: %t %+v", ok, v)
	}
	if v, ok := read("L9805", "09", lastingFams...); !ok || len(v.Towns) != 0 || len(v.Messages) != 1 {
		t.Errorf("L9805, without a place: %t %+v", ok, v)
	}
	for _, p := range []catalogue.RoadPage{{Key: "L9801", Land: "05"}, {Key: "B9899"}, {Key: "L9803", Land: "13"}, {Key: "L9806", Land: "09"}} {
		if f, ok := read(p.Key, p.Land, lastingFams...); ok || f.Junctions != 0 {
			t.Errorf("%+v: %+v", p, f)
		}
	}
}
