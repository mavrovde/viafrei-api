package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/national"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// keptValue is a kept answer and the instant its rows were read at.
type keptValue[T any] struct {
	at time.Time
	v  T
}

func (r keptValue[T]) readAt() time.Time { return r.at }

// affectedKeptLimit is the length of the kept affected-stations read: the
// largest limit the operation takes. A smaller limit answers its first
// stations, since the board's order is total (AffectedStations) and each
// station is named on its own.
const affectedKeptLimit = 50

// WithKeeper keeps the site's slow reads off the request path (#365): the
// Land questions (keptLandQueries), the national picture by domain, the
// affected stations, the exit catalogue's rows (#357), the motorway
// catalogue, its lamps, the Länder's service alerts and the provenance of
// the families those answers read (#402), and the reads of Germany now's
// tiles (nowKeptRead). Each key asked is read again
// every refreshAt, under timeout, and answered until staleFor; one not
// asked in idle is dropped (db.kept_*). The keepers together run at most
// readsAtOnce reads at once, at least one (#402): each read holds one of
// the storage pool's permits, admitted ahead of every request (a read with
// no caller is critical), so keepers stepping at the same tick took as many
// permits as there are keepers, and a page's requests then waited for the
// rest and were shed. A no-op with refreshAt 0.
func (s *Store) WithKeeper(refreshAt, staleFor, idle, timeout time.Duration, readsAtOnce int) *Store {
	if refreshAt <= 0 {
		return s
	}
	set := keptSettings{refreshAt: refreshAt, staleFor: max(staleFor, refreshAt), idle: idle, timeout: timeout,
		slots: make(chan struct{}, max(readsAtOnce, 1))}
	s.landKept = &landKeeper{
		kept:     newKept[landRead]("land_road_conditions", set, s.nowFn, s.log),
		idle:     idle,
		variants: map[string]map[string]roads.AreaQuery{},
		families: map[string]time.Time{},
	}
	s.nationalKept = newKept[keptValue[[]national.Row]]("national", set, s.nowFn, s.log)
	s.affectedKept = newKept[keptValue[transit.AffectedBoard]]("affected_stations", set, s.nowFn, s.log)
	s.exitsKept = newKept[keptValue[[]catalogue.ExitRow]]("catalogue_exits", set, s.nowFn, s.log)
	s.stopsKept = newKept[keptValue[[]stopPage]]("catalogue_stops", set, s.nowFn, s.log)
	s.motorwaysKept = newKept[keptValue[motorwayList]]("motorways", set, s.nowFn, s.log)
	s.lampsKept = newKept[keptValue[map[string]roads.Page]]("road_lamps", set, s.nowFn, s.log)
	s.alertsKept = newKept[keptValue[[]transit.StateAlertRow]]("state_alerts", set, s.nowFn, s.log)
	s.provKept = newKept[keptValue[[]provenance.Family]]("provenance", set, s.nowFn, s.log)
	s.nowKept = newKept[keptValue[any]]("germany_now", set, s.nowFn, s.log)
	return s
}

// Keep runs every keeper's steps every tick until ctx ends; a no-op without
// WithKeeper.
func (s *Store) Keep(ctx context.Context, tick time.Duration) {
	if s.landKept == nil {
		return
	}
	var wg sync.WaitGroup
	wg.Go(func() { s.landKept.kept.keep(ctx, tick) })
	wg.Go(func() { s.nationalKept.keep(ctx, tick) })
	wg.Go(func() { s.affectedKept.keep(ctx, tick) })
	wg.Go(func() { s.exitsKept.keep(ctx, tick) })
	wg.Go(func() { s.stopsKept.keep(ctx, tick) })
	wg.Go(func() { s.motorwaysKept.keep(ctx, tick) })
	wg.Go(func() { s.lampsKept.keep(ctx, tick) })
	wg.Go(func() { s.alertsKept.keep(ctx, tick) })
	wg.Go(func() { s.provKept.keep(ctx, tick) })
	wg.Go(func() { s.nowKept.keep(ctx, tick) })
	if s.motorwayKept != nil {
		wg.Go(func() { s.motorwayKept.keep(ctx, tick) })
	}
	if s.lastingKept != nil {
		wg.Go(func() { s.lastingKept.keep(ctx, tick) })
	}
	if s.indexKept != nil {
		wg.Go(func() { s.indexKept.keep(ctx, tick) })
	}
	if s.rulingsKept != nil {
		wg.Go(func() { s.rulingsKept.keep(ctx, tick) })
	}
	if s.sweepsKept != nil {
		wg.Go(func() { s.sweepsKept.keep(ctx, tick) })
		wg.Go(func() { s.alertNamesKept.keep(ctx, tick) })
	}
	if s.placesKept != nil {
		wg.Go(func() { s.placesKept.keep(ctx, s.nowKept.set.refreshAt) })
	}
	if s.pointsKept != nil {
		wg.Go(func() { s.pointsKept.keep(ctx, s.nowKept.set.refreshAt) })
	}
	wg.Wait()
}

// WarmKept reads every key registered with a keeper that holds no answer,
// one at a time, under the keeper's timeout each: the start lap, after the
// site's questions have registered their keys. It answers the keys, by read,
// it could not read before ctx ended. A no-op without WithKeeper.
func (s *Store) WarmKept(ctx context.Context) []string {
	if s.landKept == nil {
		return nil
	}
	var cold []string
	type keeper = struct {
		name string
		warm func(context.Context) []string
	}
	keepers := []keeper{
		{s.landKept.kept.name, s.landKept.kept.warm},
		{s.nationalKept.name, s.nationalKept.warm},
		{s.affectedKept.name, s.affectedKept.warm},
		{s.exitsKept.name, s.exitsKept.warm},
		{s.stopsKept.name, s.stopsKept.warm},
		// The catalogue's list before its lamps: the lamps' key is the roads
		// the list names, registered when the lap's question reads them.
		{s.motorwaysKept.name, s.motorwaysKept.warm},
		{s.lampsKept.name, s.lampsKept.warm},
		{s.alertsKept.name, s.alertsKept.warm},
		{s.provKept.name, s.provKept.warm},
		{s.nowKept.name, s.nowKept.warm},
	}
	// A motorway's reads are registered by their questions alone: the lap
	// warms the roads its questions asked, none when they asked none.
	if s.motorwayKept != nil {
		keepers = append(keepers, keeper{s.motorwayKept.name, s.motorwayKept.warm})
	}
	// Every read of the lap asks the rulings, and they make each of the reads
	// after them cheaper: first.
	if s.rulingsKept != nil {
		keepers = append([]keeper{{s.rulingsKept.name, s.rulingsKept.warm}}, keepers...)
	}
	if s.sweepsKept != nil {
		keepers = append(keepers, keeper{s.sweepsKept.name, s.sweepsKept.warm}, keeper{s.alertNamesKept.name, s.alertNamesKept.warm})
	}
	// The energy index and the lasting roads last: the longest reads of the lap.
	if s.indexKept != nil {
		keepers = append(keepers, keeper{s.indexKept.name, s.indexKept.warm})
	}
	if s.lastingKept != nil {
		keepers = append(keepers, keeper{s.lastingKept.name, s.lastingKept.warm})
	}
	for _, w := range keepers {
		for _, key := range w.warm(ctx) {
			cold = append(cold, w.name+":"+key)
		}
	}
	return cold
}

// familiesKey is a family list's key: sorted, so the order a caller lists
// them in never splits a kept read. Every kept key also holds the audience
// of the request that asked (access.AudienceOf), and its read runs for that
// audience: the licence envelope's row rule gives an own key rows a public
// one may not read, so an own key's kept read never answers a public one.
func familiesKey(families []string) string {
	f := slices.Clone(families)
	slices.Sort(f)
	return strings.Join(f, ",")
}

// keptNational answers one domain's rows from its kept read when it holds
// one; otherwise it registers the read for the keeper and answers false, and
// the caller reads live.
func (s *Store) keptNational(ctx context.Context, domain string, families []string, fuelWindow time.Duration,
	read func(ctx context.Context, now time.Time) ([]national.Row, error)) (national.Read, bool) {
	if s.nationalKept == nil {
		return national.Read{}, false
	}
	aud := access.AudienceOf(ctx)
	key := fmt.Sprintf("%s|%s|%d|%s", aud, domain, int(fuelWindow.Seconds()), familiesKey(families))
	r, at, ok := s.nationalKept.lookup(key, func(ctx context.Context) (keptValue[[]national.Row], error) {
		ctx = access.WithAudience(ctx, aud)
		now := s.nowFn()
		rows, err := read(ctx, now)
		return keptValue[[]national.Row]{at: now, v: rows}, err
	}, false)
	if !ok {
		return national.Read{}, false
	}
	return national.Read{Rows: slices.Clone(r.v), ReadAt: at}, true
}

// keptAffected answers the first limit affected stations of the state (every
// station when empty) from the kept read of the families when it holds one;
// otherwise it registers the read for the keeper and answers false, and the
// caller reads live.
func (s *Store) keptAffected(ctx context.Context, families []string, limit int, state string,
	read func(ctx context.Context, now time.Time, limit int) (transit.AffectedBoard, error)) (transit.AffectedBoard, bool) {
	if s.affectedKept == nil || limit > affectedKeptLimit {
		return transit.AffectedBoard{}, false
	}
	aud := access.AudienceOf(ctx)
	r, at, ok := s.affectedKept.lookup(string(aud)+"|"+familiesKey(families), func(ctx context.Context) (keptValue[transit.AffectedBoard], error) {
		ctx = access.WithAudience(ctx, aud)
		now := s.nowFn()
		b, err := read(ctx, now, affectedKeptLimit)
		return keptValue[transit.AffectedBoard]{at: now, v: b}, err
	}, false)
	if !ok {
		return transit.AffectedBoard{}, false
	}
	return transit.AffectedBoard{Stations: affectedCut(r.v.Stations, state, limit), Realtime: slices.Clone(r.v.Realtime), ReadAt: at}, true
}

// keptExits answers the exit catalogue's rows of the families from the kept
// read when it holds one (younger than staleFor); the caller cuts them at
// now (catalogue.ExitsAt), so a row the clock has taken off the list since
// the read is never answered. Otherwise it registers the read for the
// keeper and answers false, and the caller reads live.
func (s *Store) keptExits(ctx context.Context, families []string, now time.Time,
	read func(ctx context.Context, now time.Time) ([]catalogue.ExitRow, error)) ([]catalogue.ExitRow, time.Time, bool) {
	if s.exitsKept == nil {
		return nil, time.Time{}, false
	}
	aud := access.AudienceOf(ctx)
	r, at, ok := s.exitsKept.lookup(string(aud)+"|"+familiesKey(families), func(ctx context.Context) (keptValue[[]catalogue.ExitRow], error) {
		ctx = access.WithAudience(ctx, aud)
		now := s.nowFn()
		rows, err := read(ctx, now)
		return keptValue[[]catalogue.ExitRow]{at: now, v: rows}, err
	}, false)
	if !ok {
		return nil, time.Time{}, false
	}
	return r.v, at, true
}

// WithStopsKeeper reads the stop catalogue (keptStops) again every
// refreshAt and answers it until staleFor (at least refreshAt), in place of
// WithKeeper's cadence: its one read is the whole list (5.8 s on prod,
// 2026-12-21), and the list changes with the stop data alone. A sitemap is
// asked rarely, so a key is dropped only once neither idle nor staleFor saw
// it asked. Its read is bound by timeout, not WithKeeper's (the whole list
// took 9.1 s cold on prod, past db.kept_timeout; it runs off the request
// path); 0 keeps WithKeeper's. It shares WithKeeper's slots; call it
// before WithKeptRoom. A no-op without WithKeeper or with refreshAt 0.
func (s *Store) WithStopsKeeper(refreshAt, staleFor, timeout time.Duration) *Store {
	if s.stopsKept == nil || refreshAt <= 0 {
		return s
	}
	set := s.nowKept.set // WithKeeper's, whatever an earlier call set
	set.refreshAt, set.staleFor = refreshAt, max(staleFor, refreshAt)
	set.idle = max(set.idle, set.staleFor)
	if timeout > 0 {
		set.timeout = timeout
	}
	s.stopsKept = newKept[keptValue[[]stopPage]]("catalogue_stops", set, s.nowFn, s.log)
	return s
}

// keptStops answers the stop pages of the families from the kept read
// when it holds one; otherwise it registers the read for the keeper and
// answers false, and the caller reads live. The list changes with the
// data alone, so a kept read is answered as it is.
func (s *Store) keptStops(ctx context.Context, families []string,
	read func(ctx context.Context) ([]stopPage, error)) ([]stopPage, bool) {
	if s.stopsKept == nil {
		return nil, false
	}
	aud := access.AudienceOf(ctx)
	r, _, ok := s.stopsKept.lookup(string(aud)+"|"+familiesKey(families), func(ctx context.Context) (keptValue[[]stopPage], error) {
		ctx = access.WithAudience(ctx, aud)
		at := s.nowFn()
		rows, err := read(ctx)
		return keptValue[[]stopPage]{at: at, v: rows}, err
	}, false)
	if !ok {
		return nil, false
	}
	return r.v, true
}

// motorwayList is a kept motorway catalogue: its roads and the families its
// counts state (Motorways).
type motorwayList struct {
	ms      []roads.Motorway
	counted []string
}

// keptMotorways answers the catalogue q asks of the families from its kept
// read when it holds one (#402): a list of every road or of one Land's, not
// one road's, whose junctions a road page reads. Otherwise it registers the
// read for the keeper and answers false, and the caller reads live. The
// counts are as of the read: the motorway summary's freshness is judged at
// its instant (SummaryFresh), and the answer states it (ReadAt).
func (s *Store) keptMotorways(ctx context.Context, q roads.CatalogueQuery, families []string,
	read func(ctx context.Context, q roads.CatalogueQuery, families []string, now time.Time) ([]roads.Motorway, []string, error)) (keptValue[motorwayList], bool) {
	if s.motorwaysKept == nil || q.Road != "" {
		return keptValue[motorwayList]{}, false
	}
	aud := access.AudienceOf(ctx)
	key := fmt.Sprintf("%s|state=%s limit=%d exits=%t fresh=%d|%s", aud, q.State, q.Limit, q.WithExits, int(q.SummaryFresh.Seconds()), familiesKey(families))
	r, at, ok := s.motorwaysKept.lookup(key, func(ctx context.Context) (keptValue[motorwayList], error) {
		ctx = access.WithAudience(ctx, aud)
		now := s.nowFn()
		ms, counted, err := read(ctx, q, families, now)
		return keptValue[motorwayList]{at: now, v: motorwayList{ms: ms, counted: counted}}, err
	}, false)
	r.at = at
	return r, ok
}

// keptLamps answers the lamps of refs for fams from their kept read when it
// holds one (#402): the catalogue's lamps, read for every road it lists.
// Otherwise it registers the read for the keeper and answers false, and the
// caller reads live.
func (s *Store) keptLamps(ctx context.Context, refs []string, fams roads.Families,
	read func(ctx context.Context, refs []string, fams roads.Families, now time.Time) (map[string]roads.Page, error)) (keptValue[map[string]roads.Page], bool) {
	if s.lampsKept == nil {
		return keptValue[map[string]roads.Page]{}, false
	}
	aud := access.AudienceOf(ctx)
	refs, fams = slices.Clone(refs), roads.Families{Roads: slices.Clone(fams.Roads), Weather: slices.Clone(fams.Weather), MotorwayPlans: slices.Clone(fams.MotorwayPlans)}
	key := fmt.Sprintf("%s|refs=%s|roads=%s weather=%s plans=%s", aud, familiesKey(refs), familiesKey(fams.Roads), familiesKey(fams.Weather), familiesKey(fams.MotorwayPlans))
	r, at, ok := s.lampsKept.lookup(key, func(ctx context.Context) (keptValue[map[string]roads.Page], error) {
		ctx = access.WithAudience(ctx, aud)
		now := s.nowFn()
		pages, err := read(ctx, refs, fams, now)
		return keptValue[map[string]roads.Page]{at: now, v: pages}, err
	}, false)
	r.at = at
	return r, ok
}

// keptStateAlerts answers the alert rows of every Land for the families
// from their kept read when it holds one (#402): one read answers each
// Land's page. Otherwise it registers the read for the keeper and answers
// false, and the caller reads its Land live.
func (s *Store) keptStateAlerts(ctx context.Context, families []string,
	read func(ctx context.Context, now time.Time) ([]transit.StateAlertRow, error)) (keptValue[[]transit.StateAlertRow], bool) {
	if s.alertsKept == nil {
		return keptValue[[]transit.StateAlertRow]{}, false
	}
	aud := access.AudienceOf(ctx)
	r, at, ok := s.alertsKept.lookup(string(aud)+"|"+familiesKey(families), func(ctx context.Context) (keptValue[[]transit.StateAlertRow], error) {
		ctx = access.WithAudience(ctx, aud)
		now := s.nowFn()
		rows, err := read(ctx, now)
		return keptValue[[]transit.StateAlertRow]{at: now, v: rows}, err
	}, false)
	r.at = at
	return r, ok
}

// keptProvenance answers the provenance of the families in lang from their
// kept read when the read is marked provenance.WithKept and the kept read
// holds one (#402); otherwise it registers a marked read for the keeper and
// answers false, and the caller reads live. Only the marked answers register
// a key: their family sets are few and asked on every page, where an
// unmarked answer's are many.
func (s *Store) keptProvenance(ctx context.Context, families []string, lang string,
	read func(ctx context.Context, families []string, lang string) ([]provenance.Family, error)) ([]provenance.Family, bool) {
	if s.provKept == nil || !provenance.Kept(ctx) {
		return nil, false
	}
	aud := access.AudienceOf(ctx)
	families = slices.Clone(families)
	r, at, ok := s.provKept.lookup(string(aud)+"|"+lang+"|"+familiesKey(families), func(ctx context.Context) (keptValue[[]provenance.Family], error) {
		ctx = access.WithAudience(ctx, aud)
		now := s.nowFn()
		fams, err := read(ctx, families, lang)
		return keptValue[[]provenance.Family]{at: now, v: fams}, err
	}, false)
	if !ok {
		return nil, false
	}
	// The answer carrying this provenance is as of its read, never newer.
	provenance.NoteKeptRead(ctx, at)
	return slices.Clone(r.v), true
}
