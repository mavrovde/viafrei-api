//go:build integration

package store_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/rules"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// errInjected is the fault a faultConn answers its armed statement with.
var errInjected = errors.New("injected: the connection is lost")

// fault counts the statements the store sends (a Bind of the extended
// protocol or a simple Query) and loses the connection at the armed one, so
// a test can fail each statement of a read in turn: the storage fault a
// later statement of a transaction meets in production (a lost connection,
// a server stopping) and that no ended context can stand in for.
type fault struct {
	mu    sync.Mutex
	at    int    // the statement to fail, counted from 1; 0 disarmed
	named string // or the named statement to fail, its nth run
	nth   int
	runs  int // the named statement's runs since arm
	seen  int
	fired bool
	// onFire, when set, runs as the armed statement fails: a test ends its
	// context there, the fault a read meets past its deadline.
	onFire func()
}

// fire runs onFire, if set.
func (f *fault) fire() {
	f.mu.Lock()
	h := f.onFire
	f.mu.Unlock()
	if h != nil {
		h()
	}
}

func (f *fault) arm(at int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.at, f.named, f.nth, f.runs, f.seen, f.fired = at, "", 0, 0, 0, false
}

// armNamed fails the first run of the named statement name.
func (f *fault) armNamed(name string) {
	f.armNamedAt(name, 1)
}

// armNamedAt fails the nth run of the named statement name; 0 only counts
// its runs (runsOf).
func (f *fault) armNamedAt(name string, nth int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.at, f.named, f.nth, f.runs, f.seen, f.fired = 0, name, nth, 0, 0, false
}

// runsOf is how many times the armed named statement ran since arm.
func (f *fault) runsOf() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.runs
}

// bound tells whether a Bind of the prepared statement stmt is the armed
// named one.
func (f *fault) bound(stmt string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.named == "" || f.fired || stmt != f.named {
		return false
	}
	f.runs++
	if f.runs != f.nth {
		return false
	}
	f.fired = true
	return true
}

// counted is how many statements were sent since arm; arm(-1) counts
// without failing any.
func (f *fault) counted() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.seen
}

func (f *fault) hasFired() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fired
}

// statement counts one statement and tells whether it is the armed one.
func (f *fault) statement() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.at == 0 {
		return false
	}
	f.seen++
	if f.seen == f.at {
		f.fired = true
		return true
	}
	return false
}

// faultConn reads the frontend messages it writes: the untyped start-up
// messages first, then typed ones.
type faultConn struct {
	net.Conn
	f       *fault
	started bool
}

func (c *faultConn) Write(b []byte) (int, error) {
	for p := b; len(p) >= 5; {
		if !c.started {
			n := int(binary.BigEndian.Uint32(p[:4]))
			c.started = n >= 8 && binary.BigEndian.Uint32(p[4:8]) == 196608 // protocol 3.0: the start-up message
			p = p[min(n, len(p)):]
			continue
		}
		if (p[0] == 'B' || p[0] == 'Q') && c.f.statement() {
			c.f.fire()
			_ = c.Close()
			return 0, errInjected
		}
		if p[0] == 'B' && c.f.bound(bindStatement(p)) {
			c.f.fire()
			_ = c.Close()
			return 0, errInjected
		}
		p = p[min(1+int(binary.BigEndian.Uint32(p[1:5])), len(p)):]
	}
	return c.Conn.Write(b)
}

// bindStatement is the prepared statement a Bind message names: after its
// type and length, the portal's name and then the statement's, each ended
// by a zero byte.
func bindStatement(p []byte) string {
	body := p[5:min(1+int(binary.BigEndian.Uint32(p[1:5])), len(p))]
	_, rest, _ := bytes.Cut(body, []byte{0})
	name, _, _ := bytes.Cut(rest, []byte{0})
	return string(name)
}

// faulty opens a store of one connection on the package's database whose
// statements f can fail.
func faulty(t *testing.T) (*store.Store, *fault) {
	t.Helper()
	return faultyOn(t, db.ReaderURL)
}

// faultyOn is faulty on the database the reader url names, under the
// settings env adds.
func faultyOn(t *testing.T, url string, env ...string) (*store.Store, *fault) {
	t.Helper()
	// The road snapshot and the status memos off: their reads are
	// statements of every call, so each statement of a read takes its
	// fault in turn.
	cfg, err := config.Load(config.Options{Environ: append([]string{"VFAPI_DB_URL=" + url, gatherNone, "VFAPI_DB_ROAD_SNAPSHOT_TTL=0s",
		"VFAPI_DB_PROVENANCE_STATUS_TTL=0s"}, env...), RequireSecrets: true})
	if err != nil {
		t.Fatal(err)
	}
	pc, err := store.PoolConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	f := &fault{}
	pc.MaxConns, pc.MinConns = 1, 0
	// The pool pings a connection that took long to open: a statement of its own, which no fault is meant for.
	pc.ShouldPing = func(context.Context, pgxpool.ShouldPingParams) bool { return false }
	var d net.Dialer
	pc.ConnConfig.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := d.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &faultConn{Conn: c, f: f}, nil
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), pc)
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(pool, cfg)
	t.Cleanup(st.Close)
	return st, f
}

// failEach fails each statement of call in turn, the first to the last:
// every one is the call's error. The call runs once more unfaulted and
// succeeds. Each run is a subtest of its own, held to TST-012's bound on
// each statement it runs: run k runs k statements (the last unfaulted run
// every one of them), so one bound over the whole call would refuse a long
// call on a loaded machine.
func failEach(t *testing.T, st *store.Store, f *fault, name string, call func(context.Context, *store.Store) error) {
	t.Helper()
	for k, more := 1, true; more; k++ {
		if k > 64 {
			t.Fatalf("%s: more than 64 statements", name)
		}
		t.Run(fmt.Sprintf("statement %d", k), func(t *testing.T) {
			f.arm(k)
			ctx, cancel := context.WithTimeout(context.Background(), time.Duration(k)*testBound)
			err := call(ctx, st)
			cancel()
			if more = f.hasFired(); !more {
				f.arm(0)
				if err != nil {
					t.Errorf("%s unfaulted: %v", name, err)
				}
				return
			}
			if err == nil {
				t.Errorf("%s: statement %d failed and the call succeeded", name, k)
			}
		})
	}
}

// failEnds fails, of a read that sends one statement per item after its
// first (the warm-up's junction read, a road a statement), the first
// statement, the first item's and the last's: the same statement each item,
// so failing every one of them adds a reconnect a road and no case, and its
// time grows with the square of the roads (TST-012: 4.9 s under -race).
// The unfaulted read and each failed statement are subtests of their own,
// each held to TST-012's bound on its own work: the four reads in one test
// took 2.24 s on a stalled CI runner under -race (#160).
func failEnds(t *testing.T, st *store.Store, f *fault, name string, call func(context.Context, *store.Store) error) {
	t.Helper()
	var n int
	t.Run("unfaulted", func(t *testing.T) {
		f.arm(-1)
		ctx, cancel := context.WithTimeout(context.Background(), testBound)
		err := call(ctx, st)
		cancel()
		n = f.counted()
		f.arm(0)
		if err != nil || n < 3 {
			t.Fatalf("%s unfaulted: %d statements, %v (at least one item is needed)", name, n, err)
		}
	})
	if n < 3 {
		return
	}
	for _, k := range []int{1, 2, n} {
		t.Run(fmt.Sprintf("statement %d of %d", k, n), func(t *testing.T) {
			f.arm(k)
			ctx, cancel := context.WithTimeout(context.Background(), testBound)
			err := call(ctx, st)
			cancel()
			fired := f.hasFired()
			f.arm(0)
			if !fired || err == nil {
				t.Errorf("%s: statement %d of %d failed (%v) and the call answered %v", name, k, n, fired, err)
			}
		})
	}
}

// Every statement of a read that fails fails the read: none is swallowed.
func TestEveryStatementFaultFailsTheRead(t *testing.T) {
	st, f := faulty(t)
	reg, err := seeded(t).Register(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var every []string
	for _, r := range reg {
		every = append(every, r.Family)
	}
	berlin := geo.Point{Lat: 52.52, Lon: 13.405}
	now := time.Now()
	// A station and a warn cell the fixtures hold, so each read runs to its
	// last statement.
	owner, err := db.Owner(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var station, cell, town string
	err = owner.QueryRow(context.Background(), `select (select stop_place_id from contract.stop_place where withdrawn_at is null limit 1),
		(select area_name from contract.weather_warning where area_name is not null limit 1),
		(select name from contract.admin_region where region_level = 'district' order by region_code limit 1)`).Scan(&station, &cell, &town)
	_ = owner.Close(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Two exits of A101, the ends of a stretch of it.
	a101, _, _, err := seeded(t).Motorways(context.Background(), roads.CatalogueQuery{Road: "A101", Limit: 1}, every, now)
	if err != nil || len(a101) != 1 || len(a101[0].Exits) < 3 {
		t.Fatalf("A101: %+v %v", a101, err)
	}
	// A station page slug the fixtures hold, as the catalogue lists it.
	pages, err := seeded(t).Catalogue(access.WithAudience(context.Background(), access.AudienceOwn), catalogue.Query{Kind: catalogue.Stations, Limit: 1}, every, now)
	if err != nil || len(pages.Items) == 0 {
		t.Fatalf("no station page: %+v %v", pages, err)
	}
	slug := pages.Items[0].Slug
	// A place of interest the search finds, one naming no town first, so
	// the pick runs to its town's read.
	found, err := seeded(t).Pois(context.Background(), places.PoiQuery{Name: "pharmacy", At: &geo.Point{Lat: 47.61, Lon: 7.9}, RadiusM: 50000, Limit: 50}, every)
	if err != nil || len(found) == 0 {
		t.Fatalf("no place of interest: %v", err)
	}
	var poiKey int64
	for _, p := range found {
		if p.Category == "highway" || p.Category == "railway" {
			continue
		}
		if poiKey == 0 || p.Place == nil || strings.TrimSpace(*p.Place) == "" {
			poiKey = p.Key
		}
		if p.Place == nil || strings.TrimSpace(*p.Place) == "" {
			break
		}
	}
	// A Land with situations on a road that runs on in another, so its read
	// runs to the count of its roads elsewhere.
	busy, _ := busiest(t)
	var land string
	for l := 1; l <= 16 && land == ""; l++ {
		p, err := seeded(t).SituationsNear(context.Background(), roads.AreaQuery{State: fmt.Sprintf("%02d", l), Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 5}, roads.Families{Roads: every}, busy)
		if err == nil && len(p.Elsewhere) > 0 {
			land = fmt.Sprintf("%02d", l)
		}
	}
	for name, call := range map[string]func(context.Context, *store.Store) error{
		"SituationsInState": func(ctx context.Context, s *store.Store) error {
			_, err := s.SituationsNear(ctx, roads.AreaQuery{State: land, Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 5}, roads.Families{Roads: every}, busy)
			return err
		},
		"PlacesCoverage": func(ctx context.Context, s *store.Store) error { _, err := s.PlacesCoverage(ctx, every); return err },
		"Location": func(ctx context.Context, s *store.Store) error {
			_, err := s.Location(ctx, places.LocationQuery{At: berlin}, every)
			return err
		},
		"Location abroad": func(ctx context.Context, s *store.Store) error {
			_, err := s.Location(ctx, places.LocationQuery{At: geo.Point{Lat: 55.9, Lon: 3.1}}, every)
			return err
		},
		"NeedPlaces": func(ctx context.Context, s *store.Store) error {
			_, err := s.NeedPlaces(ctx, places.NearbyQuery{At: berlin, RadiusM: 5000, Needs: []string{"toilets", "fuel"}, Limit: 5}, every)
			return err
		},
		"Station of a slug": func(ctx context.Context, s *store.Store) error {
			_, err := s.StationOfSlug(ctx, slug)
			return err
		},
		"RoadHeld": func(ctx context.Context, s *store.Store) error {
			_, _, err := s.RoadHeld(ctx, catalogue.RoadPage{Key: "B51"}, every, every)
			return err
		},
		"FormerPlace": func(ctx context.Context, s *store.Store) error {
			_, _, _, err := s.FormerPlace(ctx, "no-such-place")
			return err
		},
		"ClosedStation": func(ctx context.Context, s *store.Store) error {
			_, _, err := s.ClosedStation(ctx, "99001", every)
			return err
		},
		"Station slugs": func(ctx context.Context, s *store.Store) error {
			// a stop of no register station with a name and a point, so the
			// read runs to the near named stations
			_, err := s.StationSlugs(ctx, []transit.SlugAsk{{ID: station}, {ID: "1:none", Name: "Berlin Hbf", At: &berlin}}, every)
			return err
		},
		// at an instant a planted warning holds a junction of the road, so
		// the read reaches the road's junctions too
		"Motorway warnings": func(ctx context.Context, s *store.Store) error {
			at := time.Date(2026, 3, 29, 12, 0, 0, 0, time.UTC)
			_, err := s.MotorwayWarnings(ctx, "A101", every, at, at.Add(12*time.Hour), 20)
			return err
		},
		// a stretch: the road's situations, messages, warnings and Länder
		// read by their stretch statements
		"Motorway stretch": func(ctx context.Context, s *store.Store) error {
			_, err := s.SituationsOnRoad(ctx, roads.CorridorQuery{Road: "A101", Direction: roads.DirectionBoth, Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 5,
				Stretch: &roads.StretchQuery{From: a101[0].Exits[0].ID, To: a101[0].Exits[2].ID}}, roads.Families{Roads: every, Weather: every}, now)
			return err
		},
		"Motorway road weather": func(ctx context.Context, s *store.Store) error {
			_, err := s.MotorwayRoadWeather(ctx, "A101", every, now, now.Add(-time.Hour), now.Add(24*time.Hour), now.Add(-24*time.Hour))
			return err
		},
		"Motorway timeline": func(ctx context.Context, s *store.Store) error {
			_, err := s.Timeline(ctx, "A1", now.Add(-24*time.Hour), now)
			return err
		},
		"LastingRoads": func(ctx context.Context, s *store.Store) error {
			_, err := s.LastingRoads(ctx, every)
			return err
		},
		"RoadFacts": func(ctx context.Context, s *store.Store) error {
			_, _, err := s.RoadFacts(ctx, catalogue.RoadPage{Key: "B1"}, every)
			return err
		},
		"RoadSituations": func(ctx context.Context, s *store.Store) error {
			_, err := s.RoadSituations(ctx, catalogue.RoadPage{Key: "B1"}, every, time.Now(), 40)
			return err
		},
		"RoadWorks": func(ctx context.Context, s *store.Store) error {
			_, err := s.RoadWorks(ctx, catalogue.RoadPage{Key: "B1"}, every, every, time.Now())
			return err
		},
		"RoadWorkCounts": func(ctx context.Context, s *store.Store) error {
			_, err := s.RoadWorkCounts(ctx, catalogue.RoadPage{Key: "B1"}, every)
			return err
		},
		"MotorwayFuel": func(ctx context.Context, s *store.Store) error {
			_, _, err := s.MotorwayFuel(ctx, "A1", nil, every, time.Now(), 72*time.Hour)
			return err
		},
		"FuelBoard": func(ctx context.Context, s *store.Store) error {
			_, err := s.FuelBoard(ctx, time.Now(), 72*time.Hour, 30*time.Minute)
			return err
		},
		"LandsAt": func(ctx context.Context, s *store.Store) error {
			_, err := s.LandsAt(ctx, []geo.Point{berlin})
			return err
		},
		"PlaceLorry": func(ctx context.Context, s *store.Store) error {
			_, err := s.PlaceLorry(ctx, berlin, every)
			return err
		},
		"NearestMotorways": func(ctx context.Context, s *store.Store) error {
			_, err := s.NearestMotorways(ctx, berlin, 3, every)
			return err
		},
		"Junctions": func(ctx context.Context, s *store.Store) error {
			_, err := s.Junctions(ctx, places.NearbyQuery{At: berlin, RadiusM: 50000, Limit: 5}, every)
			return err
		},
		// The schema's facts forgotten, so each read reads them again, a
		// statement that fails the read too.
		"Places": func(ctx context.Context, s *store.Store) error {
			store.ForgetSchemaFacts(s)
			_, _, err := s.Places(ctx, places.Query{Text: "a", Limit: 5}, every, every, every)
			return err
		},
		"SpeedCameras": func(ctx context.Context, s *store.Store) error {
			_, err := s.SpeedCameras(ctx, roads.SpeedQuery{At: berlin, RadiusM: 50000, Today: now, Limit: 5}, every)
			return err
		}, "SpeedCameras past the last page": func(ctx context.Context, s *store.Store) error {
			_, err := s.SpeedCameras(ctx, roads.SpeedQuery{Offset: 9000, At: berlin, RadiusM: 50000, Today: now, Limit: 5}, every)
			return err
		},
		"StopFacilities": func(ctx context.Context, s *store.Store) error {
			_, err := s.StopFacilities(ctx, []string{station}, every, every, now)
			return err
		},
		"Station": func(ctx context.Context, s *store.Store) error { _, err := s.Station(ctx, station, every); return err },
		"Pois": func(ctx context.Context, s *store.Store) error {
			store.ForgetSchemaFacts(s)
			_, err := s.Pois(ctx, places.PoiQuery{Name: "ap"}, every)
			return err
		},
		"GemeindeByAGS": func(ctx context.Context, s *store.Store) error {
			_, err := s.GemeindeByAGS(ctx, "11000000", every)
			if errors.Is(err, places.ErrNotFound) {
				return nil
			}
			return err
		},
		"FormerChargingSite": func(ctx context.Context, s *store.Store) error {
			_, err := s.FormerChargingSite(ctx, "no-such-page", every, time.Now())
			return err
		},
		"FormerFuelStation": func(ctx context.Context, s *store.Store) error {
			_, err := s.FormerFuelStation(ctx, "no-such-page", every)
			return err
		},
		"WithdrawnFuelStation": func(ctx context.Context, s *store.Store) error {
			_, err := s.WithdrawnFuelStation(ctx, "no-such-station", every)
			if errors.Is(err, energy.ErrNotFound) {
				return nil
			}
			return err
		},
		"FuelStationOfSlug": func(ctx context.Context, s *store.Store) error {
			_, err := s.FuelStationOfSlug(ctx, "no-such-page-abcdefghij")
			return err
		},
		"Poi": func(ctx context.Context, s *store.Store) error {
			_, err := s.Poi(ctx, poiKey, every)
			return err
		},
		"Station EVA": func(ctx context.Context, s *store.Store) error {
			store.ForgetSchemaFacts(s)
			_, err := s.Lookup(ctx, store.LookupStationEVA, "Berlin")
			return err
		},
		"Stations": func(ctx context.Context, s *store.Store) error {
			store.ForgetSchemaFacts(s)
			_, _, err := s.Stations(ctx, transit.Query{Text: "a", Limit: 5}, every)
			return err
		},
		// A text no name holds, read as a town (a district of the seed) and
		// a stop: each statement of the town reading fails the read too.
		"Stations in a town": func(ctx context.Context, s *store.Store) error {
			_, _, err := s.Stations(ctx, transit.Query{Text: town + " Zzqxplatz", Limit: 5}, every)
			return err
		},
		"Departures": func(ctx context.Context, s *store.Store) error {
			_, err := s.Departures(ctx, transit.DepartureQuery{StationID: "x", From: now, Window: time.Hour, Limit: 5}, every)
			return err
		},
		"AffectedStations": func(ctx context.Context, s *store.Store) error {
			_, err := s.AffectedStations(ctx, every, now, 5, "")
			return err
		},
		"Disruptions": func(ctx context.Context, s *store.Store) error {
			_, err := s.Disruptions(ctx, transit.DisruptionQuery{Area: "09", Line: "RE45", Limit: 5, Now: now, LateOverMin: 5}, every)
			return err
		},
		"WarningsAt": func(ctx context.Context, s *store.Store) error {
			_, err := s.WarningsAt(ctx, weather.Query{LookAhead: lookAhead, At: berlin, MinLevel: 1, Limit: 5}, every, now)
			return err
		},
		"Motorways": func(ctx context.Context, s *store.Store) error {
			_, _, _, err := s.Motorways(ctx, roads.CatalogueQuery{Limit: 5}, every, now)
			return err
		},
		"RoadLamps": func(ctx context.Context, s *store.Store) error {
			_, err := s.RoadLamps(ctx, []string{"A101"}, roads.Families{Roads: every, Weather: every}, now)
			return err
		},
		"Topic": func(ctx context.Context, s *store.Store) error { _, err := s.Topic(ctx, "lez", "de"); return err },
		"Catalogue roads": func(ctx context.Context, s *store.Store) error {
			_, err := s.Catalogue(ctx, catalogue.Query{Kind: catalogue.Roads, Limit: 5}, every, now)
			return err
		},
		"Catalogue states": func(ctx context.Context, s *store.Store) error {
			_, err := s.Catalogue(ctx, catalogue.Query{Kind: catalogue.States, Limit: 5}, every, now)
			return err
		},
		"Catalogue exits": func(ctx context.Context, s *store.Store) error {
			_, err := s.Catalogue(ctx, catalogue.Query{Kind: catalogue.Exits, Limit: 5}, every, now)
			return err
		},
		// no stop keeper on this store: the uncached stop catalogue read takes the fault
		"Catalogue stops": func(ctx context.Context, s *store.Store) error {
			_, err := s.Catalogue(ctx, catalogue.Query{Kind: catalogue.Stops, Limit: 5}, every, now)
			return err
		},
		"Zones": func(ctx context.Context, s *store.Store) error {
			_, err := s.Zones(ctx, rules.ZoneQuery{At: &berlin}, every, now)
			return err
		},
		"CellWarnings named": func(ctx context.Context, s *store.Store) error {
			_, err := s.CellWarnings(ctx, weather.CellQuery{Cell: cell}, every, now)
			return err
		},
		"CellWarnings at": func(ctx context.Context, s *store.Store) error {
			_, err := s.CellWarnings(ctx, weather.CellQuery{At: &berlin}, every, now)
			if errors.Is(err, weather.ErrNoCell) {
				return nil
			}
			return err
		},
	} {
		// Each read fails at each of its statements in turn, a reconnect
		// each: one subtest per read (TST-012).
		t.Run(name, func(t *testing.T) { failEach(t, st, f, name, call) })
	}
	// The schema's facts (api_schema_facts) failing fail each read that
	// picks a statement by them, and the read after it answers.
	for name, call := range map[string]func(context.Context, *store.Store) error{
		"Pois": func(ctx context.Context, s *store.Store) error {
			_, err := s.Pois(ctx, places.PoiQuery{Name: "ap"}, every)
			return err
		},
		"A short text in Resolve": func(ctx context.Context, s *store.Store) error {
			_, err := s.ResolveReads(every).PoiRows(ctx, places.PoiRead{Statement: places.PoiAnywhere, Args: []any{"a1", "A1", 0.3, 5, nil, []string(nil)}})
			return err
		},
		"Places": func(ctx context.Context, s *store.Store) error {
			_, _, err := s.Places(ctx, places.Query{Text: town, Limit: 5}, every, every, every)
			return err
		},
		"Stations": func(ctx context.Context, s *store.Store) error {
			_, _, err := s.Stations(ctx, transit.Query{Text: town, Limit: 5}, every)
			return err
		},
		"Station EVA": func(ctx context.Context, s *store.Store) error {
			_, err := s.Lookup(ctx, store.LookupStationEVA, town)
			return err
		},
		"Feeding": func(ctx context.Context, s *store.Store) error {
			_, err := store.FeedingRows(ctx, s)
			return err
		},
		"Statements": func(ctx context.Context, s *store.Store) error {
			_, err := s.Statements(ctx)
			return err
		},
	} {
		t.Run("schema facts/"+name, func(t *testing.T) {
			store.ForgetSchemaFacts(st)
			f.armNamed("api_schema_facts")
			ctx, cancel := context.WithTimeout(context.Background(), testBound)
			err := call(ctx, st)
			cancel()
			fired := f.hasFired()
			f.arm(0)
			if !fired || err == nil {
				t.Errorf("the schema facts failed (%v) and the read answered %v", fired, err)
			}
			ctx, cancel = context.WithTimeout(context.Background(), testBound)
			defer cancel()
			if err := call(ctx, st); err != nil {
				t.Errorf("the read after: %v", err)
			}
		})
	}
	// A road's junction Länder and towns read cold, for the junction
	// register its situations are placed on: either failing fails the read.
	for _, name := range []string{"api_road_junction_lands", "api_road_junction_towns"} {
		t.Run("placing/"+name, func(t *testing.T) {
			f.armNamed(name)
			ctx, cancel := context.WithTimeout(context.Background(), testBound)
			defer cancel()
			_, err := st.SituationsOnRoad(ctx, roads.CorridorQuery{Road: "A101", Direction: roads.DirectionBoth, Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 5}, roads.Families{Roads: every}, now)
			fired := f.hasFired()
			f.arm(0)
			if !fired || err == nil {
				t.Errorf("%s failed (%v) and the read answered %v", name, fired, err)
			}
		})
	}
	// One situation read by its id fails when its row read fails.
	t.Run("Situation", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), testBound)
		defer cancel()
		page, err := st.SituationsOnRoad(ctx, roads.CorridorQuery{Road: "A101", Direction: roads.DirectionBoth, Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 1}, roads.Families{Roads: every}, now)
		if err != nil || len(page.Items) == 0 {
			t.Fatalf("no situation: %v", err)
		}
		f.armNamed("api_situation")
		_, err = st.Situation(ctx, page.Items[0].ID, every, time.Time{})
		fired := f.hasFired()
		f.arm(0)
		if !fired || err == nil {
			t.Errorf("api_situation failed (%v) and the read answered %v", fired, err)
		}
	})
	// The situations read by their ids fail when their rows' read fails.
	t.Run("Situations", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), testBound)
		defer cancel()
		page, err := st.SituationsOnRoad(ctx, roads.CorridorQuery{Road: "A101", Direction: roads.DirectionBoth, Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 1}, roads.Families{Roads: every}, now)
		if err != nil || len(page.Items) == 0 {
			t.Fatalf("no situation: %v", err)
		}
		f.armNamed("api_situations")
		_, err = st.Situations(ctx, []string{page.Items[0].ID}, every, time.Time{})
		fired := f.hasFired()
		f.arm(0)
		if !fired || err == nil {
			t.Errorf("api_situations failed (%v) and the read answered %v", fired, err)
		}
	})
	// A road with no station along it reads whether the forecast is
	// offered: that check failing fails the read.
	t.Run("api_road_forecast_checked", func(t *testing.T) {
		f.armNamed("api_road_forecast_checked")
		ctx, cancel := context.WithTimeout(context.Background(), testBound)
		defer cancel()
		_, err := st.MotorwayRoadWeather(ctx, "A101", every, now, now.Add(-time.Hour), now.Add(24*time.Hour), now.Add(-24*time.Hour))
		fired := f.hasFired()
		f.arm(0)
		if !fired || err == nil {
			t.Errorf("api_road_forecast_checked failed (%v) and the read answered %v", fired, err)
		}
	})
	t.Run("WarmRoads", func(t *testing.T) {
		failEnds(t, st, f, "WarmRoads", func(ctx context.Context, s *store.Store) error { return s.WarmRoads(ctx) })
	})
}
