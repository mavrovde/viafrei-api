package features_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// cpTerms are an operator source, the register source and a status source.
var cpTerms = []access.Terms{
	{Family: "op", Domain: "energy", UseClasses: all, Version: "v1"},
	{Family: "lsr", Domain: "energy", UseClasses: all, Version: "v1"},
	{Family: "st", Domain: "energy", UseClasses: all, Version: "v1"},
}

var (
	cpCentre = geo.Point{Lat: 52.52, Lon: 13.405}
	twin100  = 100
	cpReg    = energy.SourceRegister{
		Sites:  []energy.SiteSource{{Key: "op", Rank: 1}, {Key: "lsr", Rank: 9, TwinRadiusM: &twin100}},
		Status: []energy.StatusSource{{Key: "st", StaleAfter: 15 * time.Minute, StatementMaxAge: time.Hour}},
	}
)

type cpFake struct {
	*fake
	recs   []energy.PlaceRecord
	atTown []int
	hits   []energy.AddressHit
	// hitsFor, by site id, are a record's hits in place of hits; addrShort
	// answers that many records fewer than asked.
	hitsFor                                            map[string][]energy.AddressHit
	addrShort                                          int
	addrCalls                                          int
	gotAddr                                            []energy.PlaceRecord
	elsewhere                                          map[string]energy.Elsewhere
	regErr, recErr, liveErr, townErr, addrErr, elseErr error
	gotFams                                            []string
	gotRead                                            energy.PlaceRead
	gotTown, gotElsewhere                              []energy.PlaceRecord
	// register stands for cpReg when set; lastBodies are what
	// ChargingLastBodies answers, lastErr fails it, gotLast its keys.
	register *energy.SourceRegister
	// regErrOn is the one call of ChargingRegister regErr fails, 0 each.
	regErrOn, regCalls int
	lastBodies         map[string]time.Time
	lastErr            error
	gotLast            [][]string
	// exits are what ChargingCorridor answers beside recs, corrErr fails
	// it, gotCorridor its road, radius and limit.
	exits       []roads.Junction
	corrErr     error
	gotCorridor string
	// keptAt, when set, is the kept read the corridor is answered from
	// (provenance.NoteKeptRead).
	keptAt time.Time
}

func (f *cpFake) ChargingCorridor(ctx context.Context, road string, radiusM float64, limit int, _ energy.SourceRegister, _ time.Time) ([]energy.PlaceRecord, []roads.Junction, error) {
	provenance.NoteKeptRead(ctx, f.keptAt)
	f.gotCorridor = fmt.Sprintf("%s %g %d", road, radiusM, limit)
	return f.recs, f.exits, f.corrErr
}

func (f *cpFake) ChargingLastBodies(_ context.Context, keys []string) (map[string]time.Time, error) {
	f.gotLast = append(f.gotLast, keys)
	return f.lastBodies, f.lastErr
}

func (f *cpFake) ChargingRegister(_ context.Context, fams []string) (energy.SourceRegister, error) {
	f.gotFams = fams
	f.regCalls++
	err := f.regErr
	if f.regErrOn != 0 && f.regErrOn != f.regCalls {
		err = nil
	}
	if f.register != nil {
		return *f.register, err
	}
	return cpReg, err
}

func (f *cpFake) ChargingPlaceRecords(_ context.Context, q energy.PlaceRead, _ energy.SourceRegister, _ time.Time) ([]energy.PlaceRecord, error) {
	f.gotRead = q
	return f.recs, f.recErr
}

func (f *cpFake) ChargingLiveness(context.Context, energy.SourceRegister, time.Time) ([]energy.SourceLiveness, error) {
	return nil, f.liveErr
}

func (f *cpFake) ChargingAtTownPoint(_ context.Context, recs []energy.PlaceRecord) ([]int, error) {
	f.gotTown = recs
	return f.atTown, f.townErr
}

func (f *cpFake) ChargingAddresses(_ context.Context, recs []energy.PlaceRecord) ([][]energy.AddressHit, error) {
	f.addrCalls++
	f.gotAddr = recs
	out := make([][]energy.AddressHit, len(recs)-f.addrShort)
	for i := range out {
		if h, ok := f.hitsFor[recs[i].SiteID]; ok {
			out[i] = h
		} else {
			out[i] = f.hits
		}
	}
	return out, f.addrErr
}

func (f *cpFake) ChargingRegisterElsewhere(_ context.Context, recs []energy.PlaceRecord, _ energy.SourceRegister, _ time.Time) (map[string]energy.Elsewhere, error) {
	f.gotElsewhere = recs
	return f.elsewhere, f.elseErr
}

func cpService(f *cpFake) *features.Service {
	if f.fake == nil {
		f.fake = &fake{}
	}
	f.reg = cpTerms
	return features.New(features.Repositories{Register: f, Charging: f, ChargingPlaces: f}, features.Settings{Language: "en"}, func() time.Time { return now })
}

func cpStr(s string) *string { return &s }

// A place whose asked terms another source's record states says them, and
// credits that source.
func TestAPlaceCreditsWhoStatesItsTerms(t *testing.T) {
	req.Covers(t, "FR-ENERGY-001", "LIC-017")
	f := &cpFake{recs: []energy.PlaceRecord{{Source: "op", SiteID: "a", Location: cpCentre, TermsBy: []string{"lsr"}}, {Source: "op", SiteID: "b", Location: geo.Point{Lat: 52.53, Lon: 13.5}, DistanceM: 900}}}
	a, err := cpService(f).ChargingPlaces(context.Background(), key("commercial", []access.Scope{"energy"}, "op", "lsr", "st"),
		features.PlaceQuery{At: cpCentre, RadiusM: 5000, Limit: 5, Terms: []string{"card"}})
	if err != nil || len(a.Items) != 2 {
		t.Fatalf("%+v %v", a.Items, err)
	}
	if first, second := a.Items[0].Members[0].Record, a.Items[1].Members[0].Record; !slices.Equal(first.HeldTerms, []string{"card"}) || second.HeldTerms != nil {
		t.Errorf("held %v, %v", first.HeldTerms, second.HeldTerms)
	}
	var fams []string
	for _, v := range a.Families {
		fams = append(fams, v.Source.Family)
	}
	if slices.Sort(fams); !slices.Equal(fams, []string{"lsr", "op"}) {
		t.Errorf("credited %v", fams)
	}
}

// cpRecords are an operator's site with a free point of the status source, a
// register row filed at its town's point, and a register row elsewhere.
func cpRecords() []energy.PlaceRecord {
	observed := now.Add(-time.Minute)
	return []energy.PlaceRecord{
		{Source: "op", SiteID: "a", Name: cpStr("Q-Park"), Location: cpCentre, DistanceM: 10,
			Points: []energy.PlacePoint{{PointKey: "p1", StatusSource: cpStr("st"), Status: cpStr("available"), ObservedAt: &observed}}},
		{Source: "lsr", SiteID: "r", Street: cpStr("Hauptstraße"), HouseNumber: cpStr("1"), City: cpStr("Berlin"), Location: cpCentre,
			DistanceM: 20, SourceVersion: cpStr("2026-09-01")},
		{Source: "lsr", SiteID: "q", Name: cpStr("Ladepark Süd"), Location: geo.Point{Lat: 52.53, Lon: 13.405}, DistanceM: 1100},
	}
}

func TestChargingPlacesFoldsReadsAndCredits(t *testing.T) {
	req.Covers(t, "FR-ENERGY-001", "SEC-030")
	k := key("commercial", []access.Scope{"energy"}, "op", "lsr", "st")
	moved := geo.Point{Lat: 52.538, Lon: 13.405}
	f := &cpFake{recs: cpRecords(), atTown: []int{0}, hits: []energy.AddressHit{{Street: "Hauptstraße", HouseNumber: "1", Location: moved,
		LiteralScore: 1, ByPostcode: true}}, elsewhere: map[string]energy.Elsewhere{}}
	a, err := cpService(f).ChargingPlaces(context.Background(), k, features.PlaceQuery{At: cpCentre, RadiusM: 5000, Limit: 2, MinKw: 50, Connector: "ccs2",
		MaxKw: 150, OperatorKey: "op", Terms: []string{"card"}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.gotFams, []string{"lsr", "op", "st"}) || f.gotRead.Scan != 13 || *f.gotRead.MinKw != 50 || *f.gotRead.MaxKw != 150 || f.gotRead.OperatorKey != "op" || !slices.Equal(f.gotRead.Terms, []string{"card"}) || f.gotRead.Connectors[0] != "iec62196T2COMBO" {
		t.Errorf("the read: %v %+v", f.gotFams, f.gotRead)
	}
	if len(f.gotTown) != 1 || f.gotTown[0].SiteID != "r" {
		t.Errorf("the town point read: %v", f.gotTown)
	}
	if len(a.Items) != 2 || a.Items[0].Members[0].Record.SiteID != "a" || a.Items[1].Members[0].Record.SiteID != "q" || !a.HasMore {
		t.Fatalf("the places: %+v", a.Items)
	}
	if a.Lang != "en" || a.RegisterReleasedOn != nil || a.InRadius != nil || a.Dropped != nil || !a.At.Equal(now) {
		t.Errorf("the answer: %+v", a)
	}
	var fams []string
	for _, c := range a.Families {
		fams = append(fams, c.Source.Family)
	}
	if !slices.Equal(fams, []string{"lsr", "op", "st"}) {
		t.Errorf("credits %v", fams)
	}
	// The moved register row lies 2 km off, the third line: past the limit.
	if len(f.gotElsewhere) != 2 {
		t.Errorf("the elsewhere read: %v", f.gotElsewhere)
	}

	// Only available: a free point alone answers; the rest are counted.
	f = &cpFake{recs: cpRecords()}
	a, err = cpService(f).ChargingPlaces(context.Background(), k, features.PlaceQuery{At: cpCentre, RadiusM: 5000, Limit: 5, OnlyAvailable: true})
	if err != nil || f.gotRead.Scan != 105 || f.gotRead.MinKw != nil || f.gotRead.MaxKw != nil || f.gotRead.Connectors != nil {
		t.Fatalf("only available: %v %+v", err, f.gotRead)
	}
	if len(a.Items) != 1 || a.Dropped == nil || *a.Dropped != (energy.Dropped{NoStatus: 2}) {
		t.Errorf("only available: %+v %+v", a.Items, a.Dropped)
	}

	// The register's release, when a register row is listed.
	f = &cpFake{recs: cpRecords()[1:2], fake: &fake{inRadius: 9}}
	if a, err = cpService(f).ChargingPlaces(context.Background(), k, features.PlaceQuery{At: cpCentre, RadiusM: 5000, Limit: 5}); err != nil ||
		a.RegisterReleasedOn == nil || *a.RegisterReleasedOn != "2026-09-01" || a.InRadius != nil || a.InRadiusAll != 9 {
		t.Errorf("the release: %+v %v", a, err)
	}

	// None: how many sites the circle holds.
	f = &cpFake{fake: &fake{inRadius: 7}}
	if a, err = cpService(f).ChargingPlaces(context.Background(), k, features.PlaceQuery{At: cpCentre, RadiusM: 5000, Limit: 5}); err != nil ||
		a.InRadius == nil || *a.InRadius != 7 || len(a.Items) != 0 || a.Items == nil {
		t.Errorf("none: %+v %v", a, err)
	}
}

// TestAPlaceStatesTheFactsOfItsRecords: a fact its records state alike.
func TestAPlaceStatesTheFactsOfItsRecords(t *testing.T) {
	req.Covers(t, "FR-ENERGY-001")
	recs := cpRecords()
	phone, wheelchair := cpStr("+49 30 5550100"), cpStr("yes")
	recs[0].Facts, recs[1].Facts = placefacts.Facts{Phone: phone, Wheelchair: wheelchair}, placefacts.Facts{Phone: phone}
	a, err := cpService(&cpFake{recs: recs}).ChargingPlaces(context.Background(), key("commercial", []access.Scope{"energy"}, "op", "lsr", "st"),
		features.PlaceQuery{At: cpCentre, RadiusM: 5000, Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range a.Items {
		var stated []placefacts.Facts
		for _, m := range p.Members {
			stated = append(stated, m.Record.Facts)
		}
		if !reflect.DeepEqual(p.Facts, placefacts.Common(stated)) || p.Members[0].Record.SiteID == "a" && p.Facts.Phone == nil {
			t.Errorf("%s states %+v of %+v", p.Label, p.Facts, stated)
		}
	}
}

func TestChargingPlacesStatusStates(t *testing.T) {
	req.Covers(t, "FR-ENERGY-001")
	k := key("commercial", []access.Scope{"energy"}, "op", "lsr", "st")
	recs := cpRecords()[:1]
	at := func(status string, age time.Duration) []energy.PlaceRecord {
		r := recs[0]
		observed := now.Add(-age)
		r.Points = []energy.PlacePoint{{StatusSource: cpStr("st"), Status: cpStr(status), ObservedAt: &observed}}
		return []energy.PlaceRecord{r}
	}
	for name, c := range map[string]struct {
		recs []energy.PlaceRecord
		want energy.Dropped
	}{
		"occupied": {at("occupied", time.Minute), energy.Dropped{NotFree: 1}},
		"stale":    {at("available", time.Hour), energy.Dropped{Stale: 1}},
	} {
		a, err := cpService(&cpFake{recs: c.recs}).ChargingPlaces(context.Background(), k, features.PlaceQuery{At: cpCentre, RadiusM: 5000, Limit: 5, OnlyAvailable: true})
		if err != nil || len(a.Items) != 0 || *a.Dropped != c.want {
			t.Errorf("%s: %+v %v", name, a.Dropped, err)
		}
	}
}

func TestChargingPlacesRefusals(t *testing.T) {
	req.Covers(t, "SEC-030", "SEC-033")
	full := key("commercial", []access.Scope{"energy"}, "op", "lsr", "st")
	town := func(f *cpFake) *cpFake { f.recs, f.atTown = cpRecords(), []int{0}; return f }
	for name, c := range map[string]struct {
		f    *cpFake
		k    access.Record
		want error
	}{
		"gate":       {&cpFake{fake: &fake{regErr: errStore}}, full, errStore},
		"none":       {&cpFake{}, key("commercial", []access.Scope{"energy"}, "x"), access.ErrNonePermitted},
		"register":   {&cpFake{regErr: errStore}, full, errStore},
		"records":    {&cpFake{recErr: errStore}, full, errStore},
		"liveness":   {&cpFake{liveErr: errStore}, full, errStore},
		"town point": {&cpFake{recs: cpRecords(), townErr: errStore}, full, errStore},
		"addresses":  {town(&cpFake{addrErr: errStore}), full, errStore},
		"elsewhere":  {&cpFake{recs: cpRecords(), elseErr: errStore}, full, errStore},
		"in radius":  {&cpFake{fake: &fake{inRadiusErr: errStore}}, full, errStore},
		"provenance": {&cpFake{fake: &fake{provErr: errStore}, recs: cpRecords()}, full, errStore},
		"post-check": {&cpFake{recs: []energy.PlaceRecord{{Source: "zz", SiteID: "z"}}}, full, features.ErrGateViolation},
	} {
		if _, err := cpService(c.f).ChargingPlaces(context.Background(), c.k, features.PlaceQuery{At: cpCentre, RadiusM: 5000, Limit: 5}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

func TestNearbyChargingByPlace(t *testing.T) {
	req.Covers(t, "FR-PLACE-001", "FR-ENERGY-001")
	k := key("commercial", []access.Scope{"energy", "places"}, "op", "lsr", "st")
	f := &cpFake{recs: cpRecords()[1:2]}
	q := features.NearbyQuery{At: places.NearbyQuery{At: cpCentre, RadiusM: 5000}, Categories: []string{"charging"}, ChargingByPlace: true}
	a, err := cpService(f).Nearby(context.Background(), k, q)
	if err != nil || a.Charging != nil || a.ChargingPlaces == nil || len(a.ChargingPlaces.Items) != 1 || f.gotRead.Scan != 3*energy.ScanPerLine+energy.MovedHeadroom {
		t.Fatalf("%+v %v", a, err)
	}
	if r := a.ChargingPlaces.RegisterReleasedOn; r == nil || *r != "2026-09-01" || len(a.Meta.Families) != 1 {
		t.Errorf("the register %v, credits %v", r, a.Meta.Families)
	}
	f = &cpFake{recErr: errStore}
	if a, _ := cpService(f).Nearby(context.Background(), k, q); a.ChargingPlaces != nil {
		t.Errorf("a failed read answers: %+v", a.ChargingPlaces)
	}
}

// A site of a source its publisher ended, still in its grace window, says
// so with the day the source last published, as the platform's charging
// card does: no report stands for its points, it has no page slug, and it
// yields 100 m in the order.
func TestAChargingSiteOfAnEndedSourceSaysSo(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	in, out := now.Add(time.Hour), now.Add(-time.Hour)
	last := now.Add(-48 * time.Hour)
	slug := "alt-berlin"
	avail := func() []energy.ChargePoint {
		return []energy.ChargePoint{{ID: "p", Availability: &energy.Availability{Family: "st", State: energy.StateAvailable, ObservedAt: now}}}
	}
	old := energy.Site{ID: "old-1", Family: "old", DistanceM: 10, Points: avail(), Slug: &slug}
	gone := energy.Site{ID: "gone-1", Family: "gone", DistanceM: 20, Points: avail()}
	op := energy.Site{ID: "op-1", Family: "op", DistanceM: 60, Points: avail()}
	reg := energy.SourceRegister{Sites: []energy.SiteSource{{Key: "op", Rank: 1}, {Key: "old", Rank: 2, AnswersUntil: &in}, {Key: "gone", Rank: 3, AnswersUntil: &out}}}
	f := &cpFake{fake: &fake{sites: []energy.Site{old, gone, op}}, register: &reg, lastBodies: map[string]time.Time{"old": last}}
	s := cpService(f)
	f.reg = append(slices.Clone(cpTerms), access.Terms{Family: "old", Domain: "energy", UseClasses: all, Version: "v1"},
		access.Terms{Family: "gone", Domain: "energy", UseClasses: all, Version: "v1"})
	k := key("commercial", []access.Scope{"energy"}, "op", "old", "gone", "st")
	a, err := s.Charging(context.Background(), k, energy.Query{Limit: 5})
	if err != nil || !slices.Equal(f.gotFams, []string{"gone", "old", "op"}) || len(f.gotLast) != 1 || !slices.Equal(f.gotLast[0], []string{"old"}) {
		t.Fatalf("read %v %v: %v", f.gotFams, f.gotLast, err)
	}
	var order []string
	for _, v := range a.Items {
		order = append(order, v.ID)
	}
	if !slices.Equal(order, []string{"gone-1", "op-1", "old-1"}) {
		t.Fatalf("order %v", order)
	}
	o := a.Items[2]
	if o.Ended == nil || o.Ended.LastBodyAt == nil || !o.Ended.LastBodyAt.Equal(last) || o.Slug != nil || o.Points[0].Availability != nil {
		t.Fatalf("ended %+v", o)
	}
	if a.Items[0].Ended != nil || a.Items[1].Ended != nil || a.Items[1].Points[0].Availability == nil {
		t.Fatalf("current %+v", a.Items[:2])
	}
	// no day known: none stated
	f.lastBodies = nil
	if a, err = s.Charging(context.Background(), k, energy.Query{Limit: 5}); err != nil || a.Items[2].Ended == nil || a.Items[2].Ended.LastBodyAt != nil {
		t.Fatalf("undated %+v %v", a.Items, err)
	}
	// none ended: no day read; no site: no register read
	f.register, f.gotLast = nil, nil
	if a, err = s.Charging(context.Background(), k, energy.Query{Limit: 5}); err != nil || f.gotLast != nil || a.Items[0].ID != "old-1" {
		t.Fatalf("none ended: %v %v", f.gotLast, err)
	}
	f.sites, f.gotFams = nil, nil
	if _, err = s.Charging(context.Background(), k, energy.Query{Limit: 5}); err != nil || f.gotFams != nil {
		t.Fatalf("no site: %v %v", f.gotFams, err)
	}
	f.sites, f.register = []energy.Site{old}, &reg
	f.lastErr = errStore
	if _, err = s.Charging(context.Background(), k, energy.Query{Limit: 5}); !errors.Is(err, errStore) {
		t.Fatalf("last bodies: %v", err)
	}
	f.lastErr, f.regErr = nil, errStore
	if _, err = s.Charging(context.Background(), k, energy.Query{Limit: 5}); !errors.Is(err, errStore) {
		t.Fatalf("register: %v", err)
	}
}

// #402: the records at their town's point are read in one address read,
// each relocated by its own hits; an answer that does not match the records
// asked is an error, never a relocation of another record.
func TestChargingPlacesReadTheAddressesOfAllRecordsAtOnce(t *testing.T) {
	k := key("commercial", []access.Scope{"energy"}, "op", "lsr", "st")
	recs := cpRecords()
	r2 := recs[1]
	r2.SiteID, r2.Street, r2.DistanceM = "r2", cpStr("Nebenstraße"), 30
	recs = append(recs, r2)
	hereR, hereR2 := geo.Point{Lat: 52.538, Lon: 13.405}, geo.Point{Lat: 52.49, Lon: 13.405}
	hit := func(street string, at geo.Point) []energy.AddressHit {
		return []energy.AddressHit{{Street: street, HouseNumber: "1", Location: at, LiteralScore: 1, ByPostcode: true}}
	}
	f := &cpFake{recs: recs, atTown: []int{0, 1}, elsewhere: map[string]energy.Elsewhere{},
		hitsFor: map[string][]energy.AddressHit{"r": hit("Hauptstraße", hereR), "r2": hit("Nebenstraße", hereR2)}}
	a, err := cpService(f).ChargingPlaces(context.Background(), k, features.PlaceQuery{At: cpCentre, RadiusM: 5000, Limit: 4})
	if err != nil {
		t.Fatal(err)
	}
	if f.addrCalls != 1 || len(f.gotAddr) != 2 || f.gotAddr[0].SiteID != "r" || f.gotAddr[1].SiteID != "r2" {
		t.Fatalf("%d address reads, asked %v", f.addrCalls, f.gotAddr)
	}
	at := map[string]geo.Point{}
	for _, p := range a.Items {
		for _, m := range p.Members {
			at[m.Record.SiteID] = m.Record.Location
		}
	}
	if at["r"] != hereR || at["r2"] != hereR2 {
		t.Errorf("relocated to %v, want r at %v and r2 at %v", at, hereR, hereR2)
	}
	short := &cpFake{recs: recs, atTown: []int{0, 1}, elsewhere: map[string]energy.Elsewhere{}, hits: hit("Hauptstraße", hereR), addrShort: 1}
	if _, err := cpService(short).ChargingPlaces(context.Background(), k, features.PlaceQuery{At: cpCentre, RadiusM: 5000, Limit: 4}); err == nil {
		t.Error("an address answer short of the records asked was used")
	}
	none := &cpFake{recs: recs, elsewhere: map[string]energy.Elsewhere{}}
	if _, err := cpService(none).ChargingPlaces(context.Background(), k, features.PlaceQuery{At: cpCentre, RadiusM: 5000, Limit: 4}); err != nil || none.addrCalls != 0 {
		t.Errorf("no record at its town's point: %d address reads (%v)", none.addrCalls, err)
	}
}
