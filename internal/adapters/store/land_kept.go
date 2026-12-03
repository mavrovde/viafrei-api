package store

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// keptLandQueries are the Land questions kept off the request path (#365):
// the site's reads of a Land page, on the Land's motorways, first page. A
// question that is not one of them, on any field the key holds, is read
// live, as before.
//   - the situations in force, 100 (the page's motorways);
//   - the jams in force, 100;
//   - the roadworks of the next seven days, 100;
//   - the closures in force for a day or more, 100;
//   - the situations in force, 1 (the index row: its lamp and counts).
var keptLandQueries = func() []roads.AreaQuery {
	motorways := func(f roads.Filter, limit int, minAge time.Duration) roads.AreaQuery {
		f.MinSeverity = roads.SeverityInfo
		return roads.AreaQuery{Classes: []roads.Class{roads.ClassMotorway}, Filter: f, Limit: limit, MinAge: minAge}
	}
	return []roads.AreaQuery{
		motorways(roads.Filter{}, 100, 0),
		motorways(roads.Filter{Kinds: []roads.Kind{roads.KindJam}}, 100, 0),
		motorways(roads.Filter{Kinds: []roads.Kind{roads.KindRoadworks}, Horizon: 7 * 24 * time.Hour, Ahead: true}, 100, 0),
		motorways(roads.Filter{Kinds: []roads.Kind{roads.KindClosure}}, 100, 24*time.Hour),
		motorways(roads.Filter{}, 1, 0),
	}
}()

// keptLandVariants are the keys of keptLandQueries.
var keptLandVariants = func() map[string]bool {
	out := map[string]bool{}
	for _, q := range keptLandQueries {
		out[variantKey(q)] = true
	}
	return out
}()

// variantKey is the key of a Land question without its Land: every field of
// the question a Land's list reads but the Land, the offset and the window's
// instants (keyedAreaFields, checked by a test over the fields). The window
// is keyed by its horizon: a kept read moves it to its own read.
func variantKey(q roads.AreaQuery) string {
	join := func(list []string) string { return strings.Join(list, ",") }
	return fmt.Sprintf("classes=%s kinds=%s listed=%s severity=%s horizon=%s ahead=%t limit=%d min_duration=%s min_age=%s",
		join(codes(q.Classes)), join(codes(q.Kinds)), join(codes(q.Listed)), q.MinSeverity, q.Horizon, q.Ahead, q.Limit, q.MinDuration, q.MinAge)
}

// landVariant answers q's variant key when q is kept: a Land 01 to 16, the
// first page, a window that is none or a horizon, and one of
// keptLandQueries. de and a window of days are read live.
func landVariant(q roads.AreaQuery) (string, bool) {
	if len(q.State) != 2 || q.State < "01" || q.State > "16" || q.Offset != 0 {
		return "", false
	}
	if q.Horizon == 0 && (!q.From.IsZero() || !q.Until.IsZero()) {
		return "", false
	}
	k := variantKey(q)
	return k, keptLandVariants[k]
}

// landKey is the key of a Land's kept read: the Land and the families read,
// each set sorted. Nothing else of the request (the caller's key, a header,
// the language) is in it: the read reads none of it.
func landKey(state string, fams roads.Families) string {
	return fmt.Sprintf("state=%s roads=%s weather=%s", state,
		strings.Join(slices.Sorted(slices.Values(fams.Roads)), ","), strings.Join(slices.Sorted(slices.Values(fams.Weather)), ","))
}

// landRead is one kept read of a Land: its scope and every kept list asked
// of it, from one snapshot.
type landRead struct {
	scope  roads.Page
	stored []storedMessage
	lists  map[string]listRead
}

// landKeeper keeps the Land reads (#365).
type landKeeper struct {
	kept *kept[landRead]

	mu sync.Mutex
	// variants are, by Land key, the kept questions asked of it, by variant
	// key: what its next read reads.
	variants map[string]map[string]roads.AreaQuery
	// families are the family sets asked, by their key: the first question
	// of a set registers every Land with every kept question of its kind,
	// for the keeper's next step to read.
	families map[string]bool
}

// WithLandKeeper keeps the site's Land questions (keptLandQueries) off the
// request path: each Land and family set asked is read again every
// refreshAt, under timeout, and answered until staleFor; one not asked in
// idle is dropped (keep.land_*). A no-op with refreshAt 0.
func (s *Store) WithLandKeeper(refreshAt, staleFor, idle, timeout time.Duration) *Store {
	if refreshAt <= 0 {
		return s
	}
	s.landKept = &landKeeper{
		kept:     newKept[landRead]("land_road_conditions", keptSettings{refreshAt: refreshAt, staleFor: max(staleFor, refreshAt), idle: idle, timeout: timeout}, s.nowFn, s.log),
		variants: map[string]map[string]roads.AreaQuery{},
		families: map[string]bool{},
	}
	return s
}

// KeepLands runs the Land keeper's steps every tick until ctx ends; a no-op
// without WithLandKeeper.
func (s *Store) KeepLands(ctx context.Context, tick time.Duration) {
	if s.landKept == nil {
		return
	}
	s.landKept.kept.keep(ctx, tick)
}

// WarmLands reads every Land, 01 to 16, with every kept question, for each
// family set of fams, one at a time, under the keeper's timeout each: the
// start lap. It answers the Land keys it could not read before ctx ended. A
// no-op without WithLandKeeper.
func (s *Store) WarmLands(ctx context.Context, fams []roads.Families) []string {
	if s.landKept == nil {
		return nil
	}
	reads := map[string]func(context.Context) (landRead, error){}
	for _, f := range fams {
		maps.Copy(reads, s.askEvery(f, keptLandQueries))
	}
	return s.landKept.kept.warm(ctx, reads)
}

// askEvery registers every Land, 01 to 16, with each of qs for fams, and
// answers each Land key's read.
func (s *Store) askEvery(fams roads.Families, qs []roads.AreaQuery) map[string]func(context.Context) (landRead, error) {
	reads := map[string]func(context.Context) (landRead, error){}
	for n := 1; n <= 16; n++ {
		state := fmt.Sprintf("%02d", n)
		key := landKey(state, fams)
		for _, q := range qs {
			q.State = state
			s.landKept.ask(key, variantKey(q), q)
		}
		reads[key] = s.landReader(state, fams, key)
	}
	return reads
}

// firstOfFamilies answers whether fams is a family set no question asked
// before; it is then marked asked.
func (l *landKeeper) firstOfFamilies(fams roads.Families) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	k := landKey("", fams)
	if l.families[k] {
		return false
	}
	l.families[k] = true
	return true
}

// ask registers the question q (its variant key v) for the Land key; it
// answers whether the question is new to it.
func (l *landKeeper) ask(key, v string, q roads.AreaQuery) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	asked := l.variants[key]
	if asked == nil {
		asked = map[string]roads.AreaQuery{}
		l.variants[key] = asked
	}
	if _, has := asked[v]; has {
		return false
	}
	asked[v] = q
	return true
}

// askedOf are the questions registered for the Land key.
func (l *landKeeper) askedOf(key string) map[string]roads.AreaQuery {
	l.mu.Lock()
	defer l.mu.Unlock()
	return maps.Clone(l.variants[key])
}

// keptLand answers q from its Land's kept read when q is kept and that read
// holds it; otherwise it registers q for the keeper and answers false, and
// the caller reads live.
func (s *Store) keptLand(q roads.AreaQuery, fams roads.Families) (roads.Page, bool) {
	if s.landKept == nil {
		return roads.Page{}, false
	}
	v, ok := landVariant(q)
	if !ok {
		return roads.Page{}, false
	}
	// The first question of a family set registers every Land with every
	// kept question that reads that set (the same kind of question: ahead
	// or not), so the keeper's next step reads them all: the lap.
	if s.landKept.firstOfFamilies(fams) {
		var same []roads.AreaQuery
		for _, k := range keptLandQueries {
			if k.Ahead == q.Ahead {
				same = append(same, k)
			}
		}
		for key, read := range s.askEvery(fams, same) {
			s.landKept.kept.lookup(key, read, false)
		}
	}
	key := landKey(q.State, fams)
	fresh := s.landKept.ask(key, v, q)
	r, at, ok := s.landKept.kept.lookup(key, s.landReader(q.State, fams, key), fresh)
	if !ok {
		return roads.Page{}, false
	}
	l, ok := r.lists[v]
	if !ok {
		return roads.Page{}, false
	}
	p := pageOf(r.scope, l, r.stored, q.Limit)
	p.ReadAt = at
	return p, true
}

// landReader reads the Land state for fams: its scope once and every
// question registered for key, in one snapshot, at the instant of the read.
func (s *Store) landReader(state string, fams roads.Families, key string) func(context.Context) (landRead, error) {
	return func(ctx context.Context) (landRead, error) {
		return s.readLand(ctx, state, fams, s.landKept.askedOf(key))
	}
}

func (s *Store) readLand(ctx context.Context, state string, fams roads.Families, asked map[string]roads.AreaQuery) (landRead, error) {
	now := s.nowFn()
	shapes, err := s.roadShapes(ctx)
	if err != nil {
		return landRead{}, err
	}
	sc := stateScope(state, fams, now)
	start := time.Now()
	r, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (landRead, error) {
		out := landRead{scope: roads.Page{Confirmations: map[string]ampel.Confirmation{}}, lists: map[string]listRead{}}
		for _, v := range slices.Sorted(maps.Keys(asked)) {
			q := asked[v]
			if q.Horizon > 0 {
				q.From, q.Until = now, now.Add(q.Horizon)
			}
			l, err := s.readList(ctx, tx, shapes, situationsInStateList, stateListArgs(q, fams, now), sc)
			if err != nil {
				return landRead{}, err
			}
			out.lists[v] = l
		}
		stored, err := s.readScope(ctx, tx, fams, now, sc, &out.scope)
		if err != nil {
			return landRead{}, err
		}
		out.stored = stored
		return out, nil
	})
	if err == nil {
		rows := 0
		for _, l := range r.lists {
			rows += len(l.items)
		}
		s.log.Debug("kept: land read", slog.String("state", state), slog.Int("lists", len(r.lists)), slog.Int("rows", rows), slog.Int64("took_ms", time.Since(start).Milliseconds()))
	}
	return r, err
}
