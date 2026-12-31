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

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// keptLandQueries are the Land questions kept off the request path (#365):
// the site's reads of a Land page, on the Land's motorways, first page. A
// question that is not one of them, on any field the key holds, is read
// live, as before.
//   - the situations in force, 100 (the page's motorways);
//   - the jams in force, 100;
//   - the roadworks starting in the next seven days, 100, and the roadworks
//     and closures starting in them, 100, which the site asks in its place
//     once it lists the closures of the week too;
//   - the closures in force for a day or more, 100;
//   - the situations in force, 1 (the index row: its lamp and counts).
//
// The two windows are the site's request parameters, in their wire units:
// horizon_days=7 and starting=true on the roadworks and min_age_h=24 on the closures, turned
// into a duration as the handler turns them (SituationWindow, StateConditionsInput).
const (
	siteRoadworksHorizonDays = 7
	siteClosureMinAgeH       = 24
)

var keptLandQueries = func() []roads.AreaQuery {
	motorways := func(f roads.Filter, limit int, minAge time.Duration) roads.AreaQuery {
		f.MinSeverity = roads.SeverityInfo
		// The site asks the week's works as starting ones (viafrei-web#100).
		return roads.AreaQuery{Classes: []roads.Class{roads.ClassMotorway}, Filter: f, Limit: limit, MinAge: minAge, Starting: f.Ahead}
	}
	return []roads.AreaQuery{
		motorways(roads.Filter{}, 100, 0),
		motorways(roads.Filter{Kinds: []roads.Kind{roads.KindJam}}, 100, 0),
		motorways(roads.Filter{Kinds: []roads.Kind{roads.KindRoadworks}, Horizon: time.Duration(siteRoadworksHorizonDays) * 24 * time.Hour, Ahead: true}, 100, 0),
		motorways(roads.Filter{Kinds: []roads.Kind{roads.KindRoadworks, roads.KindClosure}, Horizon: time.Duration(siteRoadworksHorizonDays) * 24 * time.Hour, Ahead: true}, 100, 0),
		motorways(roads.Filter{Kinds: []roads.Kind{roads.KindClosure}}, 100, time.Duration(siteClosureMinAgeH)*time.Hour),
		motorways(roads.Filter{}, 1, 0),
	}
}()

// keptNationalQueries are the whole country's questions kept beside
// keptLandQueries, of the whole country alone (nationalState), never of a
// Land: the site's News page's long closures (every road class, closures
// in force whose stated end lies a day or more ahead, 100 a page, the
// first page). Read live, its read took 1.1 to 2.0 s (2026-12-16: the
// list 0.35 s, the country's lamp 0.76 s, its motorways 0.33 s, all from
// memory), and it is asked rarely enough that every ask was such a read.
const siteNewsMinDurationH = 24

var keptNationalQueries = []roads.AreaQuery{
	{Filter: roads.Filter{Kinds: []roads.Kind{roads.KindClosure}, MinSeverity: roads.SeverityInfo}, Limit: 100,
		MinDuration: time.Duration(siteNewsMinDurationH) * time.Hour},
}

// keptLandVariants are the keys of keptLandQueries; keptNationalVariants
// those of keptNationalQueries.
var keptLandVariants, keptNationalVariants = variantsOf(keptLandQueries), variantsOf(keptNationalQueries)

func variantsOf(qs []roads.AreaQuery) map[string]bool {
	out := map[string]bool{}
	for _, q := range qs {
		out[variantKey(q)] = true
	}
	return out
}

// variantKey is the key of a Land question without its Land: every field of
// the question a Land's list reads but the Land, the offset and the window's
// instants (keyedAreaFields, checked by a test over the fields). The window
// is keyed by its horizon: a kept read moves it to its own read.
func variantKey(q roads.AreaQuery) string {
	join := func(list []string) string { return strings.Join(list, ",") }
	return fmt.Sprintf("classes=%s kinds=%s listed=%s severity=%s horizon=%s ahead=%t limit=%d min_duration=%s min_age=%s starting=%t",
		join(codes(q.Classes)), join(codes(q.Kinds)), join(codes(q.Listed)), q.MinSeverity, q.Horizon, q.Ahead, q.Limit, q.MinDuration, q.MinAge, q.Starting)
}

// nationalState is the whole country's code among the Länder (the national
// state page asks the Land questions of it).
const nationalState = "de"

// landVariant answers q's variant key when q is kept: a Land 01 to 16 or
// the whole country (de), the first page, a window that is none or a
// horizon, and one of keptLandQueries, or for the whole country one of
// keptNationalQueries. A window of days is read live.
func landVariant(q roads.AreaQuery) (string, bool) {
	land := len(q.State) == 2 && q.State >= "01" && q.State <= "16"
	if (!land && q.State != nationalState) || q.Offset != 0 {
		return "", false
	}
	if q.Horizon == 0 && (!q.From.IsZero() || !q.Until.IsZero()) {
		return "", false
	}
	k := variantKey(q)
	return k, keptLandVariants[k] || (q.State == nationalState && keptNationalVariants[k])
}

// landKey is a Land's kept key: the audience its rows are read for (the
// licence envelope's row rule: an own key reads rows a public one may not,
// so their reads are never shared), the Land, and the sorted families.
func landKey(aud access.Audience, state string, fams roads.Families) string {
	return string(aud) + "|" + landFamiliesKey(state, fams)
}

// landFamiliesKey is the Land and the families read, each set sorted.
// Nothing else of the request (the caller's key, a header, the language)
// is in a Land's key beside its audience: the read reads none of it.
func landFamiliesKey(state string, fams roads.Families) string {
	return fmt.Sprintf("state=%s roads=%s weather=%s", state,
		strings.Join(slices.Sorted(slices.Values(fams.Roads)), ","), strings.Join(slices.Sorted(slices.Values(fams.Weather)), ","))
}

// landRead is one kept read of a Land: its scope and every kept list asked
// of it, from one snapshot.
type landRead struct {
	// at is the instant the read filtered its rows at: its windows, and the
	// statements' now.
	at     time.Time
	scope  roads.Page
	stored []storedMessage
	lists  map[string]listRead
}

func (r landRead) readAt() time.Time { return r.at }

// landKeeper keeps the Land reads (#365).
type landKeeper struct {
	kept *kept[landRead]

	mu sync.Mutex
	// variants are, by Land key, the kept questions asked of it, by variant
	// key: what its next read reads.
	variants map[string]map[string]roads.AreaQuery
	// families are the family sets asked, by their key and kind (ahead or
	// not), and when their Länder were last registered: the first question
	// of a set, and the first after idle (when its Länder may have been
	// dropped), registers every Land with every kept question of its kind,
	// for the keeper's next step to read.
	families map[string]time.Time
	idle     time.Duration
}

// askEvery registers every Land, 01 to 16, with each of qs for fams, and
// answers each Land key's read.
func (s *Store) askEvery(aud access.Audience, fams roads.Families, qs []roads.AreaQuery) map[string]func(context.Context) (landRead, error) {
	var states []string
	for n := 1; n <= 16; n++ {
		states = append(states, fmt.Sprintf("%02d", n))
	}
	return s.askOf(aud, fams, qs, states...)
}

// askOf registers each of states with each of qs for fams, and answers each
// state key's read.
func (s *Store) askOf(aud access.Audience, fams roads.Families, qs []roads.AreaQuery, states ...string) map[string]func(context.Context) (landRead, error) {
	reads := map[string]func(context.Context) (landRead, error){}
	for _, state := range states {
		key := landKey(aud, state, fams)
		for _, q := range qs {
			q.State = state
			s.landKept.ask(key, variantKey(q), q)
		}
		reads[key] = s.landReader(aud, state, fams, key)
	}
	return reads
}

// registerFamilies answers whether the family set fams of the kind ahead
// was not registered within idle for area (the sixteen Länder: "", or the
// whole country: de); it is then marked registered at now.
func (l *landKeeper) registerFamilies(aud access.Audience, fams roads.Families, ahead bool, area string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	k := fmt.Sprintf("%s|ahead=%t", landKey(aud, area, fams), ahead)
	if at, ok := l.families[k]; ok && now.Sub(at) < l.idle {
		return false
	}
	l.families[k] = now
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
func (s *Store) keptLand(ctx context.Context, q roads.AreaQuery, fams roads.Families) (roads.Page, bool) {
	if s.landKept == nil {
		return roads.Page{}, false
	}
	v, ok := landVariant(q)
	if !ok {
		return roads.Page{}, false
	}
	// The first question of a family set (and the first after idle)
	// registers every Land with every kept question that reads that set (the
	// same kind of question: ahead or not), so the keeper's next step reads
	// them all: the lap. A question of the whole country registers the
	// whole country alone, one read: the Länder are not asked with it.
	aud := access.AudienceOf(ctx)
	area := ""
	if q.State == nationalState {
		area = nationalState
	}
	if s.landKept.registerFamilies(aud, fams, q.Ahead, area, s.nowFn()) {
		kept := keptLandQueries
		if area == nationalState {
			kept = append(slices.Clone(keptLandQueries), keptNationalQueries...)
		}
		var same []roads.AreaQuery
		for _, k := range kept {
			if k.Ahead == q.Ahead {
				same = append(same, k)
			}
		}
		var reads map[string]func(context.Context) (landRead, error)
		if area == nationalState {
			reads = s.askOf(aud, fams, same, nationalState)
		} else {
			reads = s.askEvery(aud, fams, same)
		}
		for key, read := range reads {
			s.landKept.kept.lookup(key, read, false)
		}
	}
	key := landKey(aud, q.State, fams)
	fresh := s.landKept.ask(key, v, q)
	r, at, ok := s.landKept.kept.lookup(key, s.landReader(aud, q.State, fams, key), fresh)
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
func (s *Store) landReader(aud access.Audience, state string, fams roads.Families, key string) func(context.Context) (landRead, error) {
	return func(ctx context.Context) (landRead, error) {
		ctx = access.WithAudience(ctx, aud)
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
		out := landRead{at: now, scope: roads.Page{Confirmations: map[string]ampel.Confirmation{}}, lists: map[string]listRead{}}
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

// SiteLandQuestions are the site's Land questions the keeper keeps, each
// without its Land: what the start lap asks, as the site does (#365).
func SiteLandQuestions() []roads.AreaQuery {
	return questionsOf(keptLandQueries)
}

// SiteNationalQuestions are the site's questions of the whole country alone
// the keeper keeps (keptNationalQueries), without the country: what the
// start lap asks of it, as the site does.
func SiteNationalQuestions() []roads.AreaQuery {
	return questionsOf(keptNationalQueries)
}

func questionsOf(qs []roads.AreaQuery) []roads.AreaQuery {
	out := make([]roads.AreaQuery, len(qs))
	for i, q := range qs {
		q.Classes, q.Kinds = slices.Clone(q.Classes), slices.Clone(q.Kinds)
		out[i] = q
	}
	return out
}
