package store

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// notKeyedAreaFields are the fields of a Land question its variant key does
// not hold, each for its reason; every other field of roads.AreaQuery and
// roads.Filter must change the key (#365 review, condition 2).
var notKeyedAreaFields = map[string]string{
	"State":     "the Land is the Land key's, not the variant's",
	"At":        "a Land's list does not read the position",
	"RadiusM":   "a Land's list does not read the radius",
	"Offset":    "only the first page is kept (landVariant)",
	"SectionsM": "a Land's list reads no city roadworks, the only ones told in sections",
	"Place":     "the store reads no place: it names only the notes' translations, set after the read",
	"From":      "the window is keyed by its horizon; a kept read moves it to its own read",
	"Until":     "the window is keyed by its horizon; a kept read moves it to its own read",
}

// nonZero sets v, a settable field, to a value other than its zero.
func nonZero(t *testing.T, v reflect.Value) {
	t.Helper()
	switch v.Kind() {
	case reflect.String:
		v.SetString("x")
	case reflect.Int, reflect.Int64:
		v.SetInt(3)
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Float64:
		v.SetFloat(1.5)
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 1, 1)
		nonZero(t, s.Index(0))
		v.Set(s)
	case reflect.Struct:
		if v.Type() == reflect.TypeFor[time.Time]() {
			v.Set(reflect.ValueOf(time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)))
			return
		}
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				nonZero(t, v.Field(i))
			}
		}
	default:
		t.Fatalf("no non-zero value for a %s", v.Kind())
	}
}

func TestEveryFieldALandListReadsIsInTheVariantKey(t *testing.T) {
	fields := func(typ reflect.Type) []string {
		var out []string
		for f := range typ.Fields() {
			if f.IsExported() && !f.Anonymous {
				out = append(out, f.Name)
			}
		}
		return out
	}
	base := keptLandQueries[0]
	check := func(name string, set func(q *roads.AreaQuery) reflect.Value) {
		q := base
		q.Classes, q.Kinds = slices.Clone(base.Classes), slices.Clone(base.Kinds)
		nonZero(t, set(&q))
		changed := variantKey(q) != variantKey(base)
		reason, unkeyed := notKeyedAreaFields[name]
		switch {
		case unkeyed && changed:
			t.Errorf("%s changes the key, but is listed as not keyed (%s)", name, reason)
		case !unkeyed && !changed:
			t.Errorf("%s is read by a Land's list but not in its variant key: a kept answer would answer another question", name)
		}
	}
	for _, name := range fields(reflect.TypeFor[roads.AreaQuery]()) {
		check(name, func(q *roads.AreaQuery) reflect.Value { return reflect.ValueOf(q).Elem().FieldByName(name) })
	}
	for _, name := range fields(reflect.TypeFor[roads.Filter]()) {
		check(name, func(q *roads.AreaQuery) reflect.Value { return reflect.ValueOf(&q.Filter).Elem().FieldByName(name) })
	}
}

func TestOnlyTheSiteLandQuestionsAreKept(t *testing.T) {
	at := time.Date(2026, 12, 3, 17, 0, 0, 0, time.UTC)
	for _, state := range []string{"09", "de"} {
		for _, q := range keptLandQueries {
			q.State = state
			if q.Horizon > 0 {
				q.From, q.Until = at, at.Add(q.Horizon)
			}
			if _, ok := landVariant(q); !ok {
				t.Errorf("a site question of %s is not kept: %s", state, variantKey(q))
			}
		}
	}
	land := func(edit func(q *roads.AreaQuery)) roads.AreaQuery {
		q := keptLandQueries[0]
		q.State = "05"
		edit(&q)
		return q
	}
	for name, q := range map[string]roads.AreaQuery{
		"a later page":             land(func(q *roads.AreaQuery) { q.Offset = 20 }),
		"another kind":             land(func(q *roads.AreaQuery) { q.Kinds = []roads.Kind{roads.KindAccident} }),
		"another class":            land(func(q *roads.AreaQuery) { q.Classes = []roads.Class{roads.ClassFederal} }),
		"another limit":            land(func(q *roads.AreaQuery) { q.Limit = 50 }),
		"another severity":         land(func(q *roads.AreaQuery) { q.MinSeverity = roads.SeverityMajor }),
		"another horizon":          land(func(q *roads.AreaQuery) { q.Horizon, q.Ahead = 3*24*time.Hour, true }),
		"a window of days":         land(func(q *roads.AreaQuery) { q.From, q.Until, q.Ahead = at, at.Add(48*time.Hour), true }),
		"a later page of de":       land(func(q *roads.AreaQuery) { q.State, q.Offset = "de", 20 }),
		"a window of days of de":   land(func(q *roads.AreaQuery) { q.State, q.From, q.Until, q.Ahead = "de", at, at.Add(48*time.Hour), true }),
		"another code":             land(func(q *roads.AreaQuery) { q.State = "DE" }),
		"no Land":                  land(func(q *roads.AreaQuery) { q.State = "" }),
		"a Land code out of range": land(func(q *roads.AreaQuery) { q.State = "17" }),
		"a Land code before 01":    land(func(q *roads.AreaQuery) { q.State = "00" }),
	} {
		if _, ok := landVariant(q); ok {
			t.Errorf("%s is kept; it must be read live", name)
		}
	}
}

func TestALandKeyIsTheLandAndTheSortedFamilies(t *testing.T) {
	a := landKey(access.AudiencePublic, "09", roads.Families{Roads: []string{"b", "a"}, Weather: []string{"y", "x"}})
	if a != landKey(access.AudiencePublic, "09", roads.Families{Roads: []string{"a", "b"}, Weather: []string{"x", "y"}}) {
		t.Error("the families' order changes the key")
	}
	for name, other := range map[string]string{
		"another Land":           landKey(access.AudiencePublic, "05", roads.Families{Roads: []string{"a", "b"}, Weather: []string{"x", "y"}}),
		"another road family":    landKey(access.AudiencePublic, "09", roads.Families{Roads: []string{"a"}, Weather: []string{"x", "y"}}),
		"another weather family": landKey(access.AudiencePublic, "09", roads.Families{Roads: []string{"a", "b"}, Weather: []string{"x"}}),
	} {
		if other == a {
			t.Errorf("%s shares the key", name)
		}
	}
}

func TestTheQuestionsOfOneLandShareOneKeptRead(t *testing.T) {
	s := (&Store{nowFn: time.Now}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2)
	fams := roads.Families{Roads: []string{"a"}}
	for _, q := range keptLandQueries[:2] {
		q.State = "09"
		if _, ok := s.keptLand(t.Context(), q, fams); ok {
			t.Fatal("answered before any read")
		}
	}
	if n := len(s.landKept.askedOf(landKey(access.AudiencePublic, "09", fams))); n != 4 {
		t.Fatalf("questions of one Land and family set: %d, want the 4 not ahead under one key", n)
	}
	// The first question of the family set registered every Land, one
	// kept read each, with the kept questions of its kind (not ahead).
	if len(s.landKept.kept.entries) != 16 {
		t.Fatalf("kept reads: %d, want one per Land", len(s.landKept.kept.entries))
	}
	if n := len(s.landKept.askedOf(landKey(access.AudiencePublic, "16", fams))); n != 4 {
		t.Fatalf("questions registered for another Land: %d, want the 4 not ahead", n)
	}
	q := keptLandQueries[0]
	q.State = "09"
	s.keptLand(t.Context(), q, roads.Families{Roads: []string{"b"}})
	if len(s.landKept.kept.entries) != 32 {
		t.Fatalf("another family set shares the reads: %d entries", len(s.landKept.kept.entries))
	}
	// A question asked again is not new.
	if s.landKept.ask(landKey(access.AudiencePublic, "09", fams), variantKey(keptLandQueries[0]), keptLandQueries[0]) {
		t.Fatal("a question asked again is new")
	}
}

func TestWithoutTheLandKeeperNothingIsKept(t *testing.T) {
	s := (&Store{nowFn: time.Now}).WithKeeper(0, 0, 0, 0, 2)
	q := keptLandQueries[0]
	q.State = "09"
	if _, ok := s.keptLand(t.Context(), q, roads.Families{}); ok || s.landKept != nil {
		t.Fatal("kept with the keeper off")
	}
	if s.WarmLands(t.Context(), []roads.Families{{}}) != nil {
		t.Fatal("warmed with the keeper off")
	}
	s.Keep(t.Context(), time.Second)
}

func TestAKeptReadWithoutTheQuestionIsReadLive(t *testing.T) {
	s := (&Store{nowFn: time.Now}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2)
	fams := roads.Families{Roads: []string{"a"}}
	q := keptLandQueries[1]
	q.State = "09"
	// The Land is held by a read that did not read this question (asked
	// after it, the family set already seen): the question reads live until
	// the next read.
	// The read is held first, then the family set registered: registering
	// keeps the held read's own reader.
	warmKeys(t.Context(), s.landKept.kept, map[string]func(context.Context) (landRead, error){
		landKey(access.AudiencePublic, "09", fams): func(context.Context) (landRead, error) { return landRead{lists: map[string]listRead{}}, nil },
	})
	s.landKept.registerFamilies(access.AudiencePublic, fams, q.Ahead, "", time.Now())
	if _, _, ok := s.landKept.kept.lookup(landKey(access.AudiencePublic, "09", fams), nil, false); !ok {
		t.Fatal("the Land holds no read: the question below would read live for another reason")
	}
	if _, ok := s.keptLand(t.Context(), q, fams); ok {
		t.Fatal("answered a question its read did not read")
	}
	if !s.landKept.kept.entries[landKey(access.AudiencePublic, "09", fams)].due {
		t.Fatal("a new question does not make its Land due")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s.Keep(ctx, time.Millisecond)
}

// A family set's Länder are registered again by its first question after
// idle, when they may have been dropped; within idle they are not (#365
// review nit). Plain and ahead questions of one set register apart.
func TestAFamilySetIsRegisteredAgainAfterIdle(t *testing.T) {
	s := (&Store{nowFn: time.Now}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2)
	fams := roads.Families{Roads: []string{"a"}}
	t0 := time.Date(2026, 12, 3, 21, 0, 0, 0, time.UTC)
	pub := access.AudiencePublic
	if !s.landKept.registerFamilies(pub, fams, false, "", t0) {
		t.Fatal("the first question did not register")
	}
	if s.landKept.registerFamilies(pub, fams, false, "", t0.Add(59*time.Minute)) {
		t.Fatal("registered again within idle")
	}
	if !s.landKept.registerFamilies(pub, fams, true, "", t0.Add(time.Minute)) {
		t.Fatal("the ahead questions share the plain ones' registration")
	}
	if !s.landKept.registerFamilies(pub, fams, false, "", t0.Add(time.Hour)) {
		t.Fatal("not registered again after idle")
	}
	// The whole country registers apart from the Länder of the same set.
	if !s.landKept.registerFamilies(pub, fams, false, nationalState, t0.Add(time.Hour)) {
		t.Fatal("the whole country shares the Länder's registration")
	}
}

// The whole country (de), the national state page, is kept as one read,
// registered by its own first question with every kept question of its
// kind: the Länder are not registered with it, nor it with them. The
// question reads live until the keeper's step has read it, then answers
// from that read for the audience that asked.
func TestTheWholeCountryIsKeptAsOneRead(t *testing.T) {
	s := (&Store{nowFn: time.Now}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2)
	fams := roads.Families{Roads: []string{"a"}}
	ctx := access.WithAudience(t.Context(), access.AudienceOwn)
	q := keptLandQueries[0]
	q.State = nationalState
	if _, ok := s.keptLand(ctx, q, fams); ok {
		t.Fatal("answered before any read")
	}
	if len(s.landKept.kept.entries) != 1 {
		t.Fatalf("registered %d reads, want the whole country's alone", len(s.landKept.kept.entries))
	}
	key := landKey(access.AudienceOwn, nationalState, fams)
	asked := s.landKept.askedOf(key)
	var want []string
	for _, k := range append(slices.Clone(keptLandQueries), keptNationalQueries...) {
		if k.Ahead == q.Ahead {
			k.State = nationalState
			want = append(want, variantKey(k))
		}
	}
	slices.Sort(want)
	if got := slices.Sorted(maps.Keys(asked)); !slices.Equal(got, want) {
		t.Fatalf("de asked %v, want every kept question of its kind %v", got, want)
	}
	// The keeper's read stands in for the store's (read here without storage).
	v, _ := landVariant(q)
	var readFor []access.Audience
	s.landKept.kept.entries[key].read = func(ctx context.Context) (landRead, error) {
		readFor = append(readFor, access.AudienceOf(ctx))
		return landRead{at: time.Now(), lists: map[string]listRead{v: {}}}, nil
	}
	s.landKept.kept.step(ctx, 10*time.Second)
	if p, ok := s.keptLand(ctx, q, fams); !ok || p.ReadAt.IsZero() || len(readFor) != 1 {
		t.Fatalf("de after the keeper's read: %+v %t, read %d times", p, ok, len(readFor))
	}
	if _, ok := s.keptLand(t.Context(), q, fams); ok {
		t.Fatal("an own key's kept read answered a public request")
	}
	// A Land's first question registers the Länder, never the whole country again.
	l := keptLandQueries[0]
	l.State = "09"
	s.keptLand(ctx, l, fams)
	if n := len(s.landKept.kept.entries); n != 1+1+16 {
		t.Fatalf("%d reads registered, want de (own and public) and the sixteen Länder", n)
	}
}

// The kept Land questions are the site's Land page reads as its requests
// state them, on the motorways, severity info and up: the situations
// (limit=100), the jams (kinds=jam), the roadworks of horizon_days=7
// (ahead) and the roadworks and closures of them, the closures of min_age_h=24, and the index row (limit=1). A
// question that differs in any field is read live, so each window is
// pinned here as the site sends it.
func TestTheKeptLandQuestionsAreTheSitesRequests(t *testing.T) {
	type asked struct {
		kinds       []roads.Kind
		horizonDays int
		ahead       bool
		minAgeH     int
		limit       int
	}
	want := []asked{
		{limit: 100},
		{kinds: []roads.Kind{roads.KindJam}, limit: 100},
		{kinds: []roads.Kind{roads.KindRoadworks}, horizonDays: 7, ahead: true, limit: 100},
		{kinds: []roads.Kind{roads.KindRoadworks, roads.KindClosure}, horizonDays: 7, ahead: true, limit: 100},
		{kinds: []roads.Kind{roads.KindClosure}, minAgeH: 24, limit: 100},
		{limit: 1},
	}
	qs := SiteLandQuestions()
	if len(qs) != len(want) {
		t.Fatalf("%d questions, want %d", len(qs), len(want))
	}
	for i, q := range qs {
		w := want[i]
		if !slices.Equal(q.Kinds, w.kinds) || q.Horizon != time.Duration(w.horizonDays)*24*time.Hour || q.Ahead != w.ahead ||
			q.MinAge != time.Duration(w.minAgeH)*time.Hour || q.Limit != w.limit || q.MinDuration != 0 ||
			!slices.Equal(q.Classes, []roads.Class{roads.ClassMotorway}) || q.MinSeverity != roads.SeverityInfo {
			t.Errorf("question %d: %+v, want the site's %+v", i, q, w)
		}
	}
}

// The whole country's own questions (the News page's long closures) are
// kept for de alone: a Land asking the same reads live.
func TestTheNationalQuestionsAreKeptForTheWholeCountryAlone(t *testing.T) {
	for _, q := range SiteNationalQuestions() {
		q.State = nationalState
		if _, ok := landVariant(q); !ok {
			t.Errorf("the whole country's question is not kept: %s", variantKey(q))
		}
		q.State = "09"
		if _, ok := landVariant(q); ok {
			t.Errorf("a Land's copy of the whole country's question is kept: %s", variantKey(q))
		}
	}
	qs := SiteNationalQuestions()
	if len(qs) != 1 || !slices.Equal(qs[0].Kinds, []roads.Kind{roads.KindClosure}) || qs[0].Classes != nil ||
		qs[0].MinDuration != 24*time.Hour || qs[0].Limit != 100 || qs[0].MinSeverity != roads.SeverityInfo ||
		qs[0].MinAge != 0 || qs[0].Horizon != 0 || qs[0].Ahead {
		t.Fatalf("national questions %+v, want the News page's: closures of every class, min_duration_h=24, limit=100", qs)
	}
	// The copy is the caller's: changing it leaves the kept list as it is.
	qs[0].Kinds[0] = roads.KindJam
	if keptNationalQueries[0].Kinds[0] != roads.KindClosure {
		t.Fatal("SiteNationalQuestions shares its slices with the kept list")
	}
}
