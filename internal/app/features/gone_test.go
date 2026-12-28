package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

const goneAfter = 14 * 24 * time.Hour

func ago(d time.Duration) *time.Time { t := now.Add(-d); return &t }

// TestAPageIsGoneOnlyOnTheWordOfASourceThatIsUpToDate: a site closed for
// longer than the wait is gone when its source has delivered since and is not
// stale, or has no schedule, or is ended itself; else it cannot be told.
func TestAPageIsGoneOnlyOnTheWordOfASourceThatIsUpToDate(t *testing.T) {
	site := key("commercial", append(slices.Clone(allScopes), access.ScopeSite), "op")
	closed := map[string]energy.Former{"old-street-1": {ID: "op:s1", Family: "op", ClosedAt: ago(2 * goneAfter)}}
	ended := energy.SourceRegister{Sites: []energy.SiteSource{{Key: "op", AnswersUntil: ago(time.Hour)}}}
	another := energy.SourceRegister{Sites: []energy.SiteSource{{Key: "else", AnswersUntil: ago(time.Hour)}, {Key: "op"}}}
	for name, c := range map[string]struct {
		readAt     *time.Time
		staleAfter time.Duration
		never      bool
		unlisted   bool
		register   *energy.SourceRegister
		provErr    error
		regErr     error
		want       error
	}{
		"up to date":                      {readAt: &now, staleAfter: time.Hour, want: energy.ErrGone},
		"stale":                           {readAt: ago(2 * time.Hour), staleAfter: time.Hour, want: features.ErrUnsure},
		"never read":                      {staleAfter: time.Hour, want: features.ErrUnsure},
		"not stale, no word since":        {readAt: ago(3 * goneAfter), staleAfter: 9 * goneAfter, want: features.ErrUnsure},
		"no schedule":                     {never: true, want: energy.ErrGone},
		"stale, and ended itself":         {staleAfter: time.Hour, register: &ended, want: energy.ErrGone},
		"stale, another ended":            {staleAfter: time.Hour, register: &another, want: features.ErrUnsure},
		"not in the register of sources":  {unlisted: true, want: features.ErrUnsure},
		"its freshness is not read":       {provErr: errStore, want: errStore},
		"the source register is not read": {regErr: errStore, want: errStore},
	} {
		f := &cpFake{fake: &fake{reg: cpTerms, formers: closed, readAt: c.readAt, staleAfter: c.staleAfter, neverStale: c.never, unlisted: c.unlisted, provErr: c.provErr}, register: c.register, regErr: c.regErr}
		s := features.New(features.Repositories{Register: f, Charging: f, ChargingPlaces: f}, features.Settings{Language: "en", GoneAfter: goneAfter}, func() time.Time { return now })
		if _, err := s.ChargingSite(context.Background(), site, "old-street-1", time.Hour); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

// TestASiteInTheWaitAnswersItsLastFacts: a page slug, present or former, of a
// site its source lists no more answers it, no point said to be free, under
// its last address; an id does not.
func TestASiteInTheWaitAnswersItsLastFacts(t *testing.T) {
	last, address := ago(48*time.Hour), "last-street-1"
	k := key("commercial", append(slices.Clone(allScopes), access.ScopeSite), everything...)
	read := func(f *fake, k access.Record, id string) (features.Answer[energy.Site], error) {
		f.sites = []energy.Site{{ID: "e1:s1", Family: "e1", LastReported: last, Points: []energy.ChargePoint{{ID: "p", Availability: &energy.Availability{State: "available", Family: "e1"}}}}}
		s := features.New(features.Repositories{Register: f, Charging: f}, features.Settings{Language: "en", GoneAfter: goneAfter}, func() time.Time { return now })
		return s.ChargingSite(context.Background(), k, id, time.Hour)
	}
	f := &fake{formers: map[string]energy.Former{"old-street-1": {ID: "e1:s1", Family: "e1", ClosedAt: last, LastSlug: &address}}}
	a, err := read(f, k, "old-street-1")
	if err != nil || len(a.Items) != 1 || a.Items[0].Slug == nil || *a.Items[0].Slug != address || a.Items[0].LastReported != last || a.Items[0].Points[0].Availability != nil ||
		!f.gotSince.Equal(now.Add(-goneAfter)) {
		t.Errorf("a former address: %+v %v, since %v", a.Items, err, f.gotSince)
	}
	if a, err := read(f, key("commercial", allScopes, everything...), "old-street-1"); err != nil || a.Items[0].Slug != nil {
		t.Errorf("a key that is told no address: %+v %v", a.Items, err)
	}
	f = &fake{slugs: map[string]string{address: "e1:s1"}}
	if _, err := read(f, k, address); err != nil || f.gotSince.IsZero() {
		t.Errorf("a present address: %v", err)
	}
	if _, err := read(f, k, "e1:s1"); err != nil || !f.gotSince.IsZero() {
		t.Errorf("an id reads an open site alone: %v, since %v", err, f.gotSince)
	}
	// A former address of an open site that is not to be shown now.
	f = &fake{formers: map[string]energy.Former{"old-street-1": {ID: "e1:s1", Family: "e1"}}}
	hidden := features.New(features.Repositories{Register: f, Charging: f}, features.Settings{Language: "en", GoneAfter: goneAfter}, func() time.Time { return now })
	if _, err := hidden.ChargingSite(context.Background(), k, "old-street-1", time.Hour); !errors.Is(err, energy.ErrNotFound) {
		t.Errorf("open and not shown: %v", err)
	}
	// A present address whose site is closed and not held: asked for then.
	f = &fake{slugs: map[string]string{address: "e1:s1"}, formerErr: errStore}
	s := features.New(features.Repositories{Register: f, Charging: f}, features.Settings{Language: "en", GoneAfter: goneAfter}, func() time.Time { return now })
	if _, err := s.ChargingSite(context.Background(), k, address, time.Hour); !errors.Is(err, errStore) {
		t.Errorf("a failed read: %v", err)
	}
}

// TestAStationInTheWaitAnswersItsLastRecord: with when the register last
// listed it.
func TestAStationInTheWaitAnswersItsLastRecord(t *testing.T) {
	f := koeln()
	f.recErr, f.closedAt, f.closedRec = transit.ErrNotFound, ago(24*time.Hour), f.record
	f.closedRec.LastReported = ago(25 * time.Hour)
	s := features.New(features.Repositories{Register: f, Transit: f}, features.Settings{Language: "en", AlertsRead: 12, PageLiftLimit: 500, PageBoardLimit: 1000, GoneAfter: goneAfter}, func() time.Time { return now })
	p, err := s.StationPage(context.Background(), pageKey, features.StationPageQuery{StationID: "koeln-hbf", Departures: 10})
	if err != nil || p.Record.StationNo != "8000207" || p.Record.LastReported == nil {
		t.Errorf("%+v %v", p.Record, err)
	}
	// After the wait a register that is not up to date does not say it ended.
	f.closedAt, f.readAt, f.staleAfter = ago(2*goneAfter), ago(2*time.Hour), time.Hour
	if _, err := s.StationPage(context.Background(), pageKey, features.StationPageQuery{StationID: "koeln-hbf", Departures: 10}); !errors.Is(err, features.ErrUnsure) {
		t.Errorf("a stale register: %v", err)
	}
}

// TestAPlaceTheGazetteerListsNoMore: its page slug answers its last row in the
// wait, then gone; a slug with no row at all cannot be told, one nobody has is
// not found, and an id never asks.
func TestAPlaceTheGazetteerListsNoMore(t *testing.T) {
	reg := append(slices.Clone(register), access.Terms{Family: places.KreisFamily, Domain: "places", UseClasses: all, Version: "v1"})
	k := key("commercial", allScopes, append(slices.Clone(everything), places.KreisFamily)...)
	old := places.Place{ID: "7", Name: "Altstadt", Family: places.KreisFamily, LastReported: ago(time.Hour)}
	for name, c := range map[string]struct {
		id     string
		key    access.Record
		former places.Place
		closed *time.Time
		known  bool
		err    error
		want   error
	}{
		"in the wait":           {"altstadt", k, old, ago(goneAfter), true, nil, nil},
		"after it":              {"altstadt", k, old, ago(goneAfter + time.Second), true, nil, places.ErrGone},
		"no row":                {"altstadt", k, places.Place{}, nil, true, nil, features.ErrUnsure},
		"nobody's":              {"altstadt", k, places.Place{}, nil, false, nil, places.ErrNotFound},
		"a failed read":         {"altstadt", k, places.Place{}, nil, false, errStore, errStore},
		"an id":                 {"7", k, old, ago(time.Hour), true, nil, places.ErrNotFound},
		"a key of no gazetteer": {"altstadt", key("commercial", allScopes, everything...), old, ago(time.Hour), true, nil, places.ErrNotFound},
	} {
		f := &fake{reg: reg, plErr: places.ErrNotFound, former: c.former, formerClosed: c.closed, formerKnown: c.known, fplErr: c.err, readAt: &now, staleAfter: time.Hour}
		s := features.New(features.Repositories{Register: f, Charging: f, Parking: f, Places: f}, features.Settings{Language: "en", GoneAfter: goneAfter, PartDeadline: time.Minute}, func() time.Time { return now })
		o, err := s.Overview(context.Background(), c.key, features.OverviewQuery{PlaceID: c.id, RadiusM: 1000, PerPartLimit: 1})
		if !errors.Is(err, c.want) || (c.want == nil && o.Place.LastReported == nil) {
			t.Errorf("%s: %+v %v, want %v", name, o.Place, err, c.want)
		}
		f.readAt = ago(2 * time.Hour)
		if _, err := s.Overview(context.Background(), c.key, features.OverviewQuery{PlaceID: c.id, RadiusM: 1000, PerPartLimit: 1}); name == "after it" && !errors.Is(err, features.ErrUnsure) {
			t.Errorf("%s, a stale gazetteer: %v", name, err)
		}
	}
}

// TestAnUnknownRoadIsNotAQuietOne: a road nothing is on now is asked for in
// the list its facts are read from, by a key that may read that list.
func TestAnUnknownRoadIsNotAQuietOne(t *testing.T) {
	reg := append(slices.Clone(rsRegister), access.Terms{Family: catalogue.ExitRegisterFamily, Domain: "roads", UseClasses: all, Version: "v1"})
	k := key("consumer", []access.Scope{"roads"}, "traffic_bw", catalogue.ExitRegisterFamily)
	b9999 := catalogue.RoadPage{Key: "B9999"}
	for name, c := range map[string]struct {
		set  func(*pagesFake)
		key  access.Record
		want error
		n    int
	}{
		"quiet":               {func(*pagesFake) {}, k, nil, 1},
		"unknown":             {func(f *pagesFake) { f.unheld = true }, k, roads.ErrUnknownRoad, 1},
		"the list not loaded": {func(f *pagesFake) { f.unheld, f.unloaded = true, true }, k, features.ErrUnsure, 1},
		"told by a message":   {func(f *pagesFake) { f.unloaded = true }, k, nil, 1},
		"a failed read":       {func(f *pagesFake) { f.heldErr = errStore }, k, errStore, 1},
		"something is on it": {func(f *pagesFake) {
			f.unheld, f.rsRows = true, []catalogue.RoadSituationRow{{Family: "traffic_bw", PublicationID: "p1"}}
		}, k, nil, 0},
		"a key without the list": {func(f *pagesFake) { f.unheld = true }, key("consumer", []access.Scope{"roads"}, "traffic_bw"), nil, 0},
	} {
		s, f := rsService(reg)
		c.set(f)
		a, err := s.RoadSituations(context.Background(), c.key, b9999, 5)
		if !errors.Is(err, c.want) || len(f.heldAsked) != c.n || (err == nil && a.Items == nil) {
			t.Errorf("%s: %v, want %v; asked %v", name, err, c.want, f.heldAsked)
		}
	}
}
