package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

func (f *fuFake) FuelStation(_ context.Context, id string, fams []string, _ time.Time, _ time.Duration) (energy.FuelStationPage, error) {
	f.gotFams = fams
	for _, s := range f.stations {
		if s.ID == id {
			return energy.FuelStationPage{FuelStation: s}, f.readErr
		}
	}
	if f.readErr != nil {
		return energy.FuelStationPage{}, f.readErr
	}
	return energy.FuelStationPage{}, energy.ErrNotFound
}

func TestFuelStationByIDIsGatedAndAttributed(t *testing.T) {
	f := &fuFake{stations: []energy.FuelStation{{ID: "a", Family: "f1"}, {ID: "x", Family: "zz"}}}
	s := fuService(f)
	k := key("commercial", []access.Scope{"energy"}, "f1", "f2")
	st, a, err := s.FuelStation(context.Background(), k, "a", time.Hour)
	if err != nil || st.ID != "a" || !slices.Equal(names(a.Families), []string{"f1"}) || !a.At.Equal(now) {
		t.Fatalf("station: %+v %+v %v", st, a, err)
	}
	if !slices.Equal(f.gotFams, []string{"f1"}) {
		t.Errorf("a consumer-only family is read for a commercial key: %v", f.gotFams)
	}
	if _, _, err := s.FuelStation(context.Background(), k, "nope", time.Hour); !errors.Is(err, energy.ErrNotFound) {
		t.Errorf("unknown id: %v", err)
	}
	if _, _, err := s.FuelStation(context.Background(), k, "x", time.Hour); !errors.Is(err, features.ErrGateViolation) {
		t.Errorf("a family outside the permitted set must abort: %v", err)
	}
	if _, _, err := s.FuelStation(context.Background(), key("commercial", []access.Scope{"energy"}, "nothing"), "a", time.Hour); err == nil {
		t.Error("a key with no energy family must be refused")
	}
	boom := errors.New("boom")
	f.readErr = boom
	if _, _, err := s.FuelStation(context.Background(), k, "a", time.Hour); !errors.Is(err, boom) {
		t.Errorf("read error: %v", err)
	}
	f.readErr = nil
	f.provErr = boom
	if _, _, err := s.FuelStation(context.Background(), k, "a", time.Hour); !errors.Is(err, boom) {
		t.Errorf("provenance error: %v", err)
	}
	f.provErr, f.regErr = nil, boom
	if _, _, err := s.FuelStation(context.Background(), k, "a", time.Hour); !errors.Is(err, boom) {
		t.Errorf("register error: %v", err)
	}
	f.regErr, f.feedErr = nil, boom
	if _, _, err := s.FuelStation(context.Background(), k, "a", time.Hour); !errors.Is(err, boom) {
		t.Errorf("feeding error: %v", err)
	}
}

// A station is read by its id, else by the page slug the id is, and is
// answered with its current slug: the slug's owner, read only when no
// station carries the id; a slug naming none, a non-slug id and a failed
// owner or slug read answer as the read does.
func TestFuelStationBySlugAnswersItsCurrentSlug(t *testing.T) {
	f := &fuFake{stations: []energy.FuelStation{{ID: "51d4b4-a0", Family: "f1"}, {ID: "tanke-alt", Family: "f1"}},
		owners: map[string]string{"aral-koeln-ring-1": "51d4b4-a0"}, slugs: map[string]string{"51d4b4-a0": "aral-koeln-ring-1"}}
	s := fuService(f)
	k := key("commercial", []access.Scope{"energy"}, "f1", "f2")
	st, _, err := s.FuelStation(context.Background(), k, "aral-koeln-ring-1", time.Hour)
	if err != nil || st.ID != "51d4b4-a0" || st.Slug == nil || *st.Slug != "aral-koeln-ring-1" || !slices.Equal(f.asked, []string{"aral-koeln-ring-1"}) {
		t.Fatalf("by slug: %+v %v, asked %v", st, err, f.asked)
	}
	// An id a station carries is never read as a slug, even one shaped like
	// one; a station with no slug answers none.
	f.asked = nil
	st, _, err = s.FuelStation(context.Background(), k, "tanke-alt", time.Hour)
	if err != nil || st.ID != "tanke-alt" || st.Slug != nil || f.asked != nil || !slices.Equal(f.slugIDs[len(f.slugIDs)-1], []string{"tanke-alt"}) {
		t.Fatalf("by id: %+v %v, asked %v", st, err, f.asked)
	}
	// A slug no station carries, and an id that is no slug, are not found;
	// the latter is never asked.
	for _, id := range []string{"no-such-page", "tk:1"} {
		if _, _, err := s.FuelStation(context.Background(), k, id, time.Hour); !errors.Is(err, energy.ErrNotFound) {
			t.Errorf("%s: %v", id, err)
		}
	}
	if !slices.Equal(f.asked, []string{"no-such-page"}) {
		t.Errorf("asked %v", f.asked)
	}
	boom := errors.New("boom")
	f.ownerErr = boom
	if _, _, err := s.FuelStation(context.Background(), k, "aral-koeln-ring-1", time.Hour); !errors.Is(err, boom) {
		t.Errorf("owner error: %v", err)
	}
	f.ownerErr, f.slugErr = nil, boom
	if _, _, err := s.FuelStation(context.Background(), k, "tanke-alt", time.Hour); !errors.Is(err, boom) {
		t.Errorf("slug error: %v", err)
	}
}

func TestChargingSiteByIDReadsOneSite(t *testing.T) {
	f := &fake{sites: []energy.Site{{ID: "e1:s1", Family: "e1"}}}
	s := service(f, nil)
	k := key("commercial", allScopes, everything...)
	a, err := s.ChargingSite(context.Background(), k, "e1:s1", time.Hour)
	if err != nil || len(a.Items) != 1 || a.HasMore || a.Partial || f.gotSiteID != "e1:s1" || f.gotSlugs {
		t.Fatalf("site: %+v %v, asked %q, slugs %v", a, err, f.gotSiteID, f.gotSlugs)
	}
	// Only the site's key reads the page slug (a read of its own).
	site := key("commercial", append(slices.Clone(allScopes), access.ScopeSite), everything...)
	if _, err := s.ChargingSite(context.Background(), site, "e1:s1", time.Hour); err != nil || !f.gotSlugs {
		t.Errorf("the site's key: %v, slugs %v", err, f.gotSlugs)
	}
	// A slug reads the site it names; one naming none is not found, and a
	// failed slug read surfaces.
	f.slugs = map[string]string{"tanke-koeln-ludwigstr-6": "e1:s1"}
	if _, err := s.ChargingSite(context.Background(), k, "tanke-koeln-ludwigstr-6", time.Hour); err != nil || f.gotSiteID != "e1:s1" {
		t.Errorf("by slug: %v, asked %q", err, f.gotSiteID)
	}
	f.gotSiteID = ""
	if _, err := s.ChargingSite(context.Background(), k, "no-such-page", time.Hour); !errors.Is(err, energy.ErrNotFound) || f.gotSiteID != "" {
		t.Errorf("unknown slug: %v, asked %q", err, f.gotSiteID)
	}
	f.slugErr = errors.New("slug")
	if _, err := s.ChargingSite(context.Background(), k, "tanke-koeln-ludwigstr-6", time.Hour); !errors.Is(err, f.slugErr) {
		t.Errorf("slug error: %v", err)
	}
	f.slugErr, f.sites = nil, nil
	if _, err := s.ChargingSite(context.Background(), k, "e1:s1", time.Hour); !errors.Is(err, energy.ErrNotFound) {
		t.Errorf("no site: %v", err)
	}
	f.regErr = errors.New("boom")
	if _, err := s.ChargingSite(context.Background(), k, "e1:s1", time.Hour); err == nil {
		t.Error("register error must surface")
	}
}

// TestAFormerChargingSlugAnswersItsSiteOrIsGone: a slug no site carries now
// is looked up among the retired ones, of the families the key may read. Its
// site is answered with the slug it has now; closed for longer than
// pages.gone_after it is gone, on the word of a source that is up to date;
// with no page now, or a slug nobody had, not found. A present slug and an id
// never ask, and a failed read surfaces.
func TestAFormerChargingSlugAnswersItsSiteOrIsGone(t *testing.T) {
	const after = 14 * 24 * time.Hour
	present := "new-street-1"
	site := key("commercial", append(slices.Clone(allScopes), access.ScopeSite), everything...)
	plain := key("commercial", allScopes, everything...)
	ago := func(d time.Duration) *time.Time { t := now.Add(-d); return &t }
	open := energy.Site{ID: "e1:s1", Family: "e1", Slug: &present}
	bare := energy.Site{ID: "e1:s1", Family: "e1"}
	past := func(at *time.Time) map[string]energy.Former {
		return map[string]energy.Former{"old-street-1": {ID: "e1:s1", Family: "e1", ClosedAt: at}}
	}
	ask := func(f *fake, k access.Record, id string) (features.Answer[energy.Site], error) {
		f.readAt, f.staleAfter = &now, time.Hour
		s := features.New(features.Repositories{Register: f, Charging: f}, features.Settings{Language: "en", GoneAfter: after}, func() time.Time { return now })
		return s.ChargingSite(context.Background(), k, id, time.Hour)
	}
	for name, c := range map[string]struct {
		f    *fake
		key  access.Record
		want error
	}{
		"open":                     {&fake{sites: []energy.Site{open}, formers: past(nil)}, site, nil},
		"open, a key of no slugs":  {&fake{sites: []energy.Site{bare}, formers: past(nil)}, plain, nil},
		"open, with no page":       {&fake{sites: []energy.Site{bare}, formers: past(nil)}, site, energy.ErrNotFound},
		"closed longer":            {&fake{formers: past(ago(after + time.Second))}, site, energy.ErrGone},
		"closed exactly as long":   {&fake{formers: past(ago(after))}, site, features.ErrUnsure}, // held no more, so its last facts are not known
		"closed, its place's open": {&fake{sites: []energy.Site{open}, formers: past(ago(2 * after))}, site, nil},
		"nobody's, or not theirs":  {&fake{}, site, energy.ErrNotFound},
		"a failed read":            {&fake{formerErr: errStore}, site, errStore},
		"the site's read fails":    {&fake{formers: past(nil), chErr: errStore}, site, errStore},
	} {
		a, err := ask(c.f, c.key, "old-street-1")
		if !errors.Is(err, c.want) || !slices.Equal(c.f.formerAsked, []string{"old-street-1"}) || !slices.Contains(c.f.formerFams, "e1") {
			t.Errorf("%s: %v, want %v; asked %v of %v", name, err, c.want, c.f.formerAsked, c.f.formerFams)
		}
		if c.want == nil && (len(a.Items) != 1 || a.Items[0].ID != "e1:s1") {
			t.Errorf("%s: %+v", name, a.Items)
		}
	}
	f := &fake{sites: []energy.Site{open}, slugs: map[string]string{present: "e1:s1"}}
	for _, id := range []string{present, "e1:s1"} {
		if _, err := ask(f, site, id); err != nil || f.formerAsked != nil {
			t.Errorf("%s: %v, asked %v", id, err, f.formerAsked)
		}
	}
	// Only the energy families the key may read are asked of; with none, the
	// slug is as one nobody had and nothing is asked.
	f = &fake{formers: past(ago(2 * after))}
	if _, err := ask(f, site, "old-street-1"); !errors.Is(err, energy.ErrGone) || !slices.Equal(f.formerFams, f.gotFamilies) || len(f.gotFamilies) == 0 {
		t.Errorf("asked of %v, the open read of %v: %v", f.formerFams, f.gotFamilies, err)
	}
	f = &fake{formers: past(ago(2 * after))}
	if _, err := ask(f, key("commercial", allScopes, "p1"), "old-street-1"); !errors.Is(err, energy.ErrNotFound) || f.formerAsked != nil {
		t.Errorf("a key of no energy family: %v, asked %v", err, f.formerAsked)
	}
	// A present slug whose site is not given is not found, once it is known
	// that the site is not closed either.
	f = &fake{slugs: map[string]string{present: "e1:s1"}}
	if _, err := ask(f, site, present); !errors.Is(err, energy.ErrNotFound) || !slices.Equal(f.formerAsked, []string{present}) {
		t.Errorf("a present slug of no site: %v, asked %v", err, f.formerAsked)
	}
}

func TestAChargingSitesPageNamesItsTownAndNearestExit(t *testing.T) {
	ctx := context.Background()
	slug, no := "koeln", "25"
	f := &fake{
		reg: append(slices.Clone(register),
			access.Terms{Family: places.KreisFamily, Domain: "places", UseClasses: all, Version: "v1"},
			access.Terms{Family: features.CorridorFamily, Domain: "roads", UseClasses: all, Version: "v1"}),
		siteTowns: []energy.TownCandidate{{AGS: "05315000", Name: "Köln", Slug: &slug, DistanceM: 800}},
		siteExit:  &energy.SiteExit{Road: "A3", JunctionNo: &no, Name: "Köln-Mülheim", DistanceM: 1200},
	}
	s := service(f, nil)
	site := energy.Site{ID: "e1:s1", Family: "e1", Location: geo.Point{Lat: 50.96, Lon: 7.0}, Address: energy.Address{City: sp("Köln")}}
	base := []provenance.Family{{Source: access.Source{Family: "e1"}}}
	both := key("commercial", allScopes, "e1", places.KreisFamily, features.CorridorFamily)
	got, fams, err := s.ChargingSitePlaces(ctx, both, site, base)
	if err != nil || got.Town == nil || got.Town.AGS != "05315000" || *got.Town.Slug != "koeln" || got.Exit == nil || got.Exit.Road != "A3" ||
		!slices.Equal(f.gotSiteCtx[0], []string{places.KreisFamily}) || !slices.Equal(f.gotSiteCtx[1], []string{features.CorridorFamily}) ||
		!slices.Equal(famNames(fams), []string{features.CorridorFamily, places.KreisFamily, "e1"}) {
		t.Fatalf("both: %+v %v %v, asked %v", got, famNames(fams), err, f.gotSiteCtx)
	}
	// A town the candidates do not confirm, and no exit: neither credited.
	f.siteExit = nil
	got, fams, err = s.ChargingSitePlaces(ctx, both, energy.Site{ID: "e1:s1", Address: energy.Address{City: sp("Bonn")}}, base)
	if err != nil || got.Town != nil || got.Exit != nil || !slices.Equal(famNames(fams), []string{"e1"}) {
		t.Fatalf("none named: %+v %v %v", got, famNames(fams), err)
	}
	// The gazetteer alone: the exit's family is not asked.
	got, _, err = s.ChargingSitePlaces(ctx, key("commercial", allScopes, "e1", places.KreisFamily), site, base)
	if err != nil || got.Town == nil || f.gotSiteCtx[1] != nil {
		t.Fatalf("gazetteer only: %+v %v, asked %v", got, err, f.gotSiteCtx)
	}
	// Neither family: nothing is read, nothing named, the families as given.
	f.gotSiteCtx = nil
	got, fams, err = s.ChargingSitePlaces(ctx, key("commercial", allScopes, "e1"), site, base)
	if err != nil || got != (energy.SiteContext{}) || f.gotSiteCtx != nil || !slices.Equal(famNames(fams), []string{"e1"}) {
		t.Fatalf("neither: %+v %v %v", got, fams, err)
	}
	// A failed read, a failed credit and a failed register surface.
	f.siteCtxErr = errors.New("ctx")
	if _, _, err := s.ChargingSitePlaces(ctx, both, site, base); !errors.Is(err, f.siteCtxErr) {
		t.Errorf("read error: %v", err)
	}
	f.siteCtxErr, f.siteExit = nil, &energy.SiteExit{Road: "A3", Name: "x"}
	f.provErr = errors.New("prov")
	if _, _, err := s.ChargingSitePlaces(ctx, both, site, base); !errors.Is(err, f.provErr) {
		t.Errorf("credit error: %v", err)
	}
	f.provErr, f.regErr = nil, errors.New("reg")
	if _, _, err := s.ChargingSitePlaces(ctx, both, site, base); err == nil {
		t.Error("register error must surface")
	}
}
