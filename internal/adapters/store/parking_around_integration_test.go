//go:build integration

package store_test

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// aroundAt is a point no fixture row is near.
var aroundAt = geo.Point{Lat: 74.5, Lon: -19.5}

// aroundSeed: a café and a toilet near the site, a second café farther
// off, three car parks (one private, one for bicycles by its name), a
// street's bays (two of them inside 300 m) and a coach place of a feed
// checked now, and a bay rule of a feed not checked for a month.
var aroundSeed = []string{
	`insert into public.osm_pois (osm_type, osm_id, name, name_norm, category, category_value, geom, source_id, extract_date, access) values
	   ('node', 9101, 'Eck', 'eck', 'amenity', 'cafe', st_setsrid(st_makepoint(-19.5, 74.5001), 4326)::geography, 'osm', '2026-10-27', null),
	   ('node', 9102, 'Fern', 'fern', 'amenity', 'cafe', st_setsrid(st_makepoint(-19.5, 74.5003), 4326)::geography, 'osm', '2026-10-27', null),
	   ('node', 9103, 'WC', 'wc', 'amenity', 'toilets', st_setsrid(st_makepoint(-19.5, 74.5002), 4326)::geography, 'osm', '2026-10-27', null),
	   ('way', 9104, 'P+R Nord', 'p+r nord', 'amenity', 'parking', st_setsrid(st_makepoint(-19.5, 74.501), 4326)::geography, 'osm', '2026-10-27', 'yes'),
	   ('way', 9105, 'Hof', 'hof', 'amenity', 'parking', st_setsrid(st_makepoint(-19.5, 74.5005), 4326)::geography, 'osm', '2026-10-26', 'private; customers'),
	   ('way', 9106, 'Fahrradparken', 'fahrradparken', 'amenity', 'parking', st_setsrid(st_makepoint(-19.5, 74.5004), 4326)::geography, 'osm', '2026-10-26', null),
	   ('way', 9107, 'Markt', 'markt', 'amenity', 'parking', st_setsrid(st_makepoint(-19.5, 74.502), 4326)::geography, 'osm', '2026-10-26', '')`,
	`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s) select k, 'p', k, (select licence_id from public.feed_catalog limit 1), 3600
	   from unnest(array['ctx_now', 'ctx_old']) k on conflict (feed_key) do update set cadence_s = 3600, closed_at = null`,
	`insert into control.feed_state (ledger, key, updated_at, last_success_at) values ('feed', 'ctx_now', now(), now()), ('feed', 'ctx_old', now(), now() - interval '30 days')
	   on conflict (ledger, key) do update set last_success_at = excluded.last_success_at`,
	`insert into public.road_context_features (source_feed, source_publisher, feature_id, kind, variant, name, props, geom, anchor, content_hash, first_seen_at, last_seen_at, provider_updated_at) values
	   ('ctx_now', 'p', 'b1', 'street_parking', 'ticket', 'Hafenstraße', '{"fee": "yes"}',
	    st_setsrid(st_geomfromtext('MULTIPOINT((-19.5 74.5001), (-19.5 74.5002), (-19.5 74.51))'), 4326), st_setsrid(st_makepoint(-19.5, 74.5001), 4326), 'h1', now(), now(), null),
	   ('ctx_now', 'p', 'c1', 'coach_parking', 'parking', 'Busplatz', '{"valid_from": "2020-01-01"}',
	    st_setsrid(st_makepoint(-19.5, 74.505), 4326), st_setsrid(st_makepoint(-19.5, 74.505), 4326), 'h2', now(), now(), '2026-01-20T00:00:00Z'),
	   ('ctx_now', 'p', 'c2', 'coach_parking', 'parking', 'Später', '{"valid_from": "2999-01-01"}',
	    st_setsrid(st_makepoint(-19.5, 74.505), 4326), st_setsrid(st_makepoint(-19.5, 74.505), 4326), 'h3', now(), now(), null),
	   ('ctx_old', 'p', 'b2', 'street_parking', 'disc', 'Alt', '{}',
	    st_setsrid(st_makepoint(-19.5, 74.5001), 4326), st_setsrid(st_makepoint(-19.5, 74.5001), 4326), 'h4', now(), now(), null)`,
	// Bays the platform's live context view drops, a closed one and one
	// it may not answer, so a read that loses its filter lists them.
	`insert into public.road_context_features (source_feed, source_publisher, feature_id, kind, variant, name, props, geom, anchor, content_hash, first_seen_at, last_seen_at, closed_at, answerable) values
	   ('ctx_now', 'p', 'x1', 'street_parking', 'ticket', 'Geschlossen', '{}', st_setsrid(st_makepoint(-19.5, 74.5001), 4326), st_setsrid(st_makepoint(-19.5, 74.5001), 4326), 'h5', now(), now(), now(), true),
	   ('ctx_now', 'p', 'x2', 'street_parking', 'ticket', 'Unbeantwortbar', '{}', st_setsrid(st_makepoint(-19.5, 74.5001), 4326), st_setsrid(st_makepoint(-19.5, 74.5001), 4326), 'h6', now(), now(), null, false)`,
}

func TestParkingAroundReadsTheToolsStatements(t *testing.T) {
	st, pdb := private(t, aroundSeed...)
	q := parking.AroundQuery{At: aroundAt, Now: time.Now(), Sites: []geo.Point{aroundAt}, Radii: []float64{500}, OSMFamilies: []string{parking.OSMFamily},
		CarParks: true, CarParkRadiusM: 1000, CarParkFetch: 8, Context: true, ContextFamilies: []string{"ctx_now", "ctx_old"}}
	r, err := st.ParkingAround(bounded(t), q)
	if err != nil {
		t.Fatal(err)
	}
	// One per amenity, the nearest.
	if len(r.Nearby) != 2 || r.Nearby[0].Amenity != "cafe" || *r.Nearby[0].Name != "Eck" || r.Nearby[0].Site != 1 || r.Nearby[1].Amenity != "toilet" ||
		r.Nearby[0].ExtractDate == nil || *r.Nearby[0].ExtractDate != "2026-10-27" {
		t.Errorf("nearby %+v", r.Nearby)
	}
	// Those a visitor's car may use, nearest first, then the bicycle stand,
	// each with its rule and the number of all.
	var parks []string
	for _, c := range r.CarParks {
		parks = append(parks, fmt.Sprintf("%s %v %v %v %v %d", c.ID, c.Rule.Who, c.Rule.Vehicles, c.Rule.StatedBy, c.Rule.Closed, c.InRadius))
	}
	if want := []string{"way/9105 [customers private] [] [access] false 4", "way/9104 [public] [] [access] false 4", "way/9107 [] [] [] false 4",
		"way/9106 [] [bicycle] [name] true 4"}; !slices.Equal(parks, want) || r.CarParks[1].DistanceM < 100 {
		t.Errorf("car parks %q, want %q", parks, want)
	}
	// The count of all does not end with the rows read.
	few := q
	few.CarParkFetch = 1
	if v, err := st.ParkingAround(bounded(t), few); err != nil || len(v.CarParks) != 1 || v.CarParks[0].InRadius != 4 {
		t.Errorf("one read: %+v %v", v.CarParks, err)
	}
	// The bays count the parts inside 300 m; the coach place whose period
	// has not begun and the feed not checked are left out.
	if len(r.Context) != 2 || r.Context[0].Kind != "coach_parking" || r.Context[0].ID != "c1" || r.Context[1].ID != "b1" || r.Context[1].PartsIn != 2 ||
		r.Context[1].Total != 2 || r.Context[1].Variants["ticket"] != 2 || r.Context[1].Facts["fee"] != "yes" || r.Context[1].Flagged != nil ||
		r.Context[1].ProviderUpdatedAt != nil || r.Context[0].ProviderUpdatedAt == nil || !r.Context[0].ProviderUpdatedAt.Equal(time.Date(2026, 1, 20, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("context %+v", r.Context)
	}
	// A park and ride pattern keeps only the P+R.
	p := parking.OSMParkAndRidePattern
	q.Pattern, q.Sites, q.Context = &p, nil, false
	if r, err = st.ParkingAround(bounded(t), q); err != nil || len(r.CarParks) != 1 || r.Nearby != nil || r.Context != nil {
		t.Errorf("park and ride: %+v %v", r, err)
	}
	// A key without OpenStreetMap or the context families reads nothing.
	q.OSMFamilies, q.Context, q.ContextFamilies = nil, true, nil
	if r, err = st.ParkingAround(bounded(t), q); err != nil || r.CarParks != nil || r.Context != nil {
		t.Errorf("nothing permitted: %+v %v", r, err)
	}
	q = parking.AroundQuery{At: aroundAt, Now: time.Now(), Sites: []geo.Point{aroundAt}, Radii: []float64{500}, OSMFamilies: []string{parking.OSMFamily},
		CarParks: true, CarParkRadiusM: 1000, CarParkFetch: 8, Context: true, ContextFamilies: []string{"ctx_now"}}
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, fst, f, "ParkingAround", func(ctx context.Context, s *store.Store) error { _, err := s.ParkingAround(ctx, q); return err })
}

// TestTheCarParkRuleInSQLIsTheDomains: what the statement reads of a name and
// an access tag, over names as OpenStreetMap writes them: who may park, with
// what, and whether a visitor's car is kept out.
func TestTheCarParkRuleInSQLIsTheDomains(t *testing.T) {
	cases := []struct{ name, access, want string }{
		{"Kundenparkplatz", "", "[customers] [] open"},
		{"Kaufland", "customers", "[customers] [] open"},
		{"Bahnhof", "", "[] [] open"},
		{"Hof", "private", "[private] [] closed"},
		{"Schranke", "NO ", "[not_public] [] closed"},
		{"Ziel", "private;destination", "[visitors private] [] open"},
		{"Anwohnerparkplatz", "", "[residents] [] closed"},
		{"Lehrerparkplatz MPG", "permissive", "[employees] [] closed"},
		{"Parkplatz Lehrerstraße", "", "[] [] open"},
		{"Besucher und Mitarbeiter", "", "[visitors employees] [] open"},
		{"Mitarbeiter", "customers", "[customers employees] [] closed"},
		{"Behindertenparkplätze", "yes", "[disabled] [] closed"},
		// a tag that states nothing leaves the name to say it, and keeps nobody out
		{"Privatparkplatz A", "designated", "[private] [] closed"},
		{"Privatparkplatz B", "unknown", "[private] [] closed"},
		{"Privatparkplatz C", "foo", "[private] [] closed"},
		{"Privatparkplatz D", "permissive;foo", "[public] [] open"},
		{"Hof E", "private;foo", "[private] [] closed"},
		{"Hof F", "foo", "[] [] open"},
		// what the car park is for, not what it is named after
		{"Privatbrauerei", "", "[] [] open"},
		{"Privatklinik", "", "[] [] open"},
		{"Parkplatz Privat-Klinik", "", "[] [] open"},
		{"Privatschule", "", "[] [] open"},
		{"Private Schule", "", "[] [] open"},
		{"Parkplatz EDAG (Privat)", "", "[private] [] closed"},
		{"Private Parkplätze", "", "[private] [] closed"},
		{"privater Kirchenparkplatz", "", "[private] [] closed"},
		{"Privatgrundstück", "", "[private] [] closed"},
		{"Parkplatz an der Feuerwehr", "", "[] [] open"},
		{"Parkplatz Feuerwehrhaus", "", "[] [] open"},
		{"Alte Feuerwehr", "", "[] [] open"},
		{"Kindergarten / Feuerwehr", "", "[] [] open"},
		{"Parkplatz Feuerwehr+ Kindergarten", "", "[] [] open"},
		{"Polizeipräsidium", "", "[] [] open"},
		{"Parkplatz Polizei-Sportverein", "", "[] [] open"},
		{"Feuerwehrparkplatz", "", "[emergency_services] [] closed"},
		{"Polizei - Parkplatz", "", "[emergency_services] [] closed"},
		{"Freiwillige Feuerwehr Beispiel", "", "[emergency_services] [] closed"},
		{"Parkplatz der Feuerwehr", "", "[emergency_services] [] closed"},
		{"Parkplätze für Feuerwehr und Besucher", "", "[visitors emergency_services] [] open"},
		{"Alarmparkplatz", "", "[emergency_services] [] closed"},
		{"Nur für Einsatzkräfte", "", "[emergency_services other] [] closed"},
		{"Mieterparkplatz", "", "[residents] [] closed"},
		{"Autovermieter", "", "[] [] open"},
		{"Mitarbeitendenparkplatz", "", "[employees] [] closed"},
		{"Mitarbeiter:innen", "", "[employees] [] closed"},
		{"MitarbeiterInnen DRK", "", "[employees] [] closed"},
		{"Mitarbeiterparplatz", "", "[employees] [] closed"},
		{"Mitarbeiter-Tiefgarage", "", "[employees] [] closed"},
		{"Beschäftigte", "", "[employees] [] closed"},
		{"Schwerbehindertenparkplätze", "", "[disabled] [] closed"},
		{"Rollstuhlfahrerparkplatz", "", "[disabled] [] closed"},
		{"Werkstatt für Behinderte", "", "[] [] open"},
		{"Behindertengerechter Parkplatz", "", "[] [] open"},
		{"Gästehaus", "", "[] [] open"},
		{"Besucherbergwerk", "", "[] [] open"},
		{"Hotelgäste", "", "[visitors] [] open"},
		{"Kunden-Service", "", "[] [] open"},
		{"Arztpraxis, nicht für Kunden", "", "[other] [] closed"},
		{"Schülerparkplatz", "", "[other] [] closed"},
		{"Studentenwohnheim", "", "[] [] open"},
		// vehicles
		{"Fahrrad-Parkplatz", "", "[] [bicycle] closed"},
		{"Fahrrad Parkhaus", "", "[] [bicycle] closed"},
		{"Fahrradboxen", "", "[] [bicycle] closed"},
		{"Fahrradbügel", "", "[] [bicycle] closed"},
		{"Bike-Parking", "", "[] [bicycle] closed"},
		{"Am Fahrradparkhaus", "", "[] [] open"},
		{"Parkplatz Bikepark", "", "[] [] open"},
		{"Parkplatz am Radweg", "", "[] [] open"},
		{"Motorradparkplatz", "", "[other] [] closed"},
		{"Omnibusparkplatz", "", "[] [coach] closed"},
		{"Bus", "", "[] [coach] closed"},
		{"Busplatz", "", "[] [coach] closed"},
		{"Globus Parkplatz", "", "[] [] open"},
		{"Busbahnhof", "", "[] [] open"},
		{"Feuerwehrmuseum", "", "[] [] open"},
		{"Reserviert", "", "[other] [] closed"},
		{"Privatparkplatz Tennisclub", "customers", "[customers] [] open"},
		{"Privatparkplatz", "", "[private] [] closed"},
		{"LKW Parkplatz Industriestraße", "yes", "[public] [lorry] closed"},
		{"Pkw und Busparkplatz", "yes", "[public] [car coach] open"},
		{"Wilhelma Busparkplatz", "bus", "[] [coach] closed"},
		{"Elterntaxi-Haltestelle", "", "[] [] open"},
		{"Taxi", "", "[] [taxi] closed"},
		{"Carsharing", "yes", "[public] [shared_car] closed"},
		{"Wohnmobilstellplatz", "", "[] [motorhome] closed"},
		{"Fahrradparkhaus", "", "[] [bicycle] closed"},
		{"Fahrrad Hahne", "customers", "[customers] [] open"},
		{"Dienstfahrzeuge", "", "[] [service_vehicle] closed"},
		{"Bau", "motorcar", "[] [car] open"},
	}
	var rows []string
	for i, c := range cases {
		rows = append(rows, fmt.Sprintf("('way', %d, '%s', 'x', 'amenity', 'parking', st_setsrid(st_makepoint(-19.5, 74.5 + %d * 0.00005), 4326)::geography, 'osm', '2026-10-27', nullif('%s', ''))", 9200+i, c.name, i, c.access))
	}
	rows = append(rows, `('node', 9299, 'Hotel Privat', 'x', 'tourism', 'hotel', st_setsrid(st_makepoint(-19.5, 74.5), 4326)::geography, 'osm', '2026-10-27', 'private')`)
	st, pdb := private(t, `insert into public.osm_pois (osm_type, osm_id, name, name_norm, category, category_value, geom, source_id, extract_date, access) values `+strings.Join(rows, ", "))
	r, err := st.ParkingAround(bounded(t), parking.AroundQuery{At: aroundAt, Now: time.Now(), OSMFamilies: []string{parking.OSMFamily}, CarParks: true, CarParkRadiusM: 1000, CarParkFetch: 100})
	if err != nil || len(r.CarParks) != len(cases) {
		t.Fatalf("%d read: %v", len(r.CarParks), err)
	}
	got, closed := map[string]string{}, false
	for _, c := range r.CarParks {
		part := "open"
		if c.Rule.Closed {
			part, closed = "closed", true
		} else if closed {
			t.Errorf("%s stands after one a visitor may not use", *c.Name)
		}
		got[*c.Name] = fmt.Sprintf("%v %v %s", c.Rule.Who, c.Rule.Vehicles, part)
	}
	for _, c := range cases {
		if got[c.name] != c.want {
			t.Errorf("%s (%s): %s, want %s", c.name, c.access, got[c.name], c.want)
		}
	}
	// No name a rule reads is without the stem the statement asks first.
	conn, err := pgx.Connect(bounded(t), pdb.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	for i, r := range parking.OSMNameRules {
		var missed, matched int
		if err := conn.QueryRow(bounded(t), `select count(*) filter (where name !~* $2), count(*) from public.osm_pois where name ~* $1`, r.Pattern, r.Stem).Scan(&missed, &matched); err != nil || missed > 0 || matched == 0 {
			t.Errorf("rule %d: %d names, %d without its stem, %v", i+1, matched, missed, err)
		}
	}
	// The search of places by name and a place picked by its id state the
	// same rule, and none for a place of another kind.
	var pois []places.Poi
	for len(pois) <= len(cases) {
		page, err := st.Pois(bounded(t), places.PoiQuery{Name: "x", At: &aroundAt, RadiusM: 1000, Limit: 20, Offset: len(pois)}, []string{parking.OSMFamily})
		if err != nil || len(page) == 0 {
			t.Fatalf("%d places: %v", len(pois), err)
		}
		pois = append(pois, page[:min(len(page), 20)]...)
	}
	for _, p := range pois {
		picked, err := st.Poi(bounded(t), p.Key, []string{parking.OSMFamily})
		if err != nil || !reflect.DeepEqual(picked.Rule, p.Rule) || (p.Rule == nil) != (*p.Name == "Hotel Privat") {
			t.Fatalf("%s: %+v, picked %+v, %v", *p.Name, p.Rule, picked.Rule, err)
		}
		if p.Rule == nil {
			continue
		}
		part := map[bool]string{false: "open", true: "closed"}[p.Rule.Closed]
		if rule := fmt.Sprintf("%v %v %s", p.Rule.Who, p.Rule.Vehicles, part); rule != got[*p.Name] {
			t.Errorf("%s: the search says %s, the car parks %s", *p.Name, rule, got[*p.Name])
		}
	}
}
