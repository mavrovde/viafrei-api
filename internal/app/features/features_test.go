package features_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

var now = time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC)

var all = []access.UseClass{"consumer", "non_commercial", "commercial"}

// register: two energy families (one consumer only), two parking families
// (one behind acceptance), one places family.
var register = []access.Terms{
	{Family: "e1", Domain: "energy", UseClasses: all, Version: "v1"},
	{Family: "e2", Domain: "energy", UseClasses: []access.UseClass{"consumer"}, Version: "v1"},
	{Family: "p1", Domain: "parking", UseClasses: all, Version: "v1"},
	{Family: "p2", Domain: "parking", UseClasses: all, AcceptanceRequired: true, Version: "p2-terms-1"},
	{Family: "pl", Domain: "places", UseClasses: all, Version: "v1"},
	{Family: "st", Domain: "transit", UseClasses: all, Version: "v1"},
	{Family: "rd", Domain: "roads", UseClasses: all, Version: "v1"},
}

var errStore = errors.New("store down")

type fake struct {
	streets    []*string
	streetsErr error
	gotStreets []geo.Point
	// cutParks is whether the sites are cut to the limit asked, as the store does.
	cutParks bool
	// world are the car parks a radius holds, in the read's order, of which each
	// read answers as many as it asks (fetches); the failFetch-th fails. streetAt is
	// the street at a point.
	world     []parking.OSMCarPark
	fetches   []int
	failFetch int
	streetAt  func(geo.Point) *string
	gotKeys   []int64
	// mu guards the recordings: an answer's parts read on goroutines of their own (the station page's, LCP 3)
	mu                                   sync.Mutex
	agsGemeinde                          places.AgsGemeinde
	agsErr                               error
	gotAGSFams                           []string
	gotGemAGS                            []string
	carParks                             roads.CarParksAlong
	carParksErr                          error
	gotCarRoad                           string
	gotCarFams                           []string
	regErr, provErr, chErr, pkErr, plErr error
	// formers are what FormerChargingSite says a retired slug named.
	formers map[string]energy.Former
	// formerAt is when it was asked.
	formerAt time.Time
	// staleAfter and neverStale are every family's.
	staleAfter time.Duration
	neverStale bool
	// unlisted: no source is in the provenance register.
	unlisted bool
	// former is what FormerPlace reads, closed when; formerKnown is false
	// for a slug nobody has.
	former       places.Place
	formerClosed *time.Time
	formerKnown  bool
	fplErr       error
	formerErr    error
	formerAsked  []string
	formerFams   []string
	// slugs are the site ids of ChargingSiteOfSlug; slugErr fails it;
	// gotSiteID is the site id ChargingNear was asked.
	slugs    map[string]string
	gotSince time.Time // the ClosedSince ChargingNear was asked
	slugErr  error
	// siteTowns and siteExit are what ChargingSiteContext reads; siteCtxErr
	// fails it; gotSiteCtx are its town and exit families.
	siteTowns  []energy.TownCandidate
	siteExit   *energy.SiteExit
	siteCtxErr error
	gotSiteCtx [][]string
	gotSiteID  string
	gotSlugs   bool
	// scope is what ParkingRoadScope counts; scopeErr fails it; gotScope are
	// its listed and occupancy families.
	scope      parking.Scope
	scopeErr   error
	scopeCalls int
	gotScope   [][]string
	// gotWithheld and gotScopeWithheld are the withheld families of the
	// list's and the scope's query.
	gotWithheld, gotScopeWithheld []string
	// around is what ParkingAround reads; aroundErr fails it; gotAround is
	// the query it was asked.
	around    parking.AroundRead
	aroundErr error
	gotAround *parking.AroundQuery
	// forecast is what ParkingForecast reads; forecastErr fails it;
	// gotForecast is what it was asked.
	forecast    []parking.ForecastRow
	forecastErr error
	gotForecast []string
	// regFailAt fails the register's read from that call on.
	regFailAt int
	provCalls int
	// gotProvKept is, by provenance read, whether it was marked one a kept
	// read may answer (#402).
	gotProvKept []bool
	// provAt, when set, is the instant a kept read answered every
	// provenance read marked kept (#402).
	provAt        time.Time
	provErrOnCall int
	// held, when set, is called by the parking read and the location read
	// as they begin.
	held func()
	// gotParking is the last parking query read.
	gotParking    parking.Query
	sites         []energy.Site
	inRadius      int
	nearCount     *int
	inRadiusCalls int
	inRadiusErr   error
	gotInRadius   *energy.Query
	parks         []parking.Site
	shared        []parking.Site
	sharedErr     error
	lands         map[geo.Point]string
	landsErr      error
	gotLandsAt    [][]geo.Point
	// gotCircles are the circles read together, gotFamiliesOf the coverage
	// reads.
	gotCircles                           [][]parking.Query
	gotFamiliesOf                        []parking.Query
	gotTables                            []parking.Tables
	place                                places.Place
	gotFamilies, gotListed, gotOccupancy []string
	// gotNear are the families whose sites each parking read lists.
	gotNear                     [][]string
	gotStops                    []string
	gotPlaceFams, gotPlaceStops []string
	gotPlaceQ                   places.Query
	gotPlaceRoads               []string
	// postcode is what Postcode reads, pcErr fails it; gotPostcodeQ and
	// gotPostcodeFams are what it was asked.
	postcode        *places.Postcode
	pcErr           error
	gotPostcodeQ    *places.PostcodeQuery
	gotPostcodeFams []string
	gotNow          time.Time
	gotLang         string
	gotProv         [][]string
	chDelay         bool
	reg             []access.Terms // replaces register when set
	regCalls        int
	termsErr        error
	legal           []provenance.Legal
	legalErr        error
	gotTerms        []string
	notes           map[string][]provenance.Note
	texts           map[string]string
	licences        map[string]string
	readAt          *time.Time
	next            *time.Time                      // the earliest future report both reads return
	feeding         map[provenance.Dataset][]string // the families of each dataset; nil holds every family
	feedErr         error
	feedErrOn       provenance.Dataset // the dataset feedErr fails; empty fails every one
	gotFeeding      []provenance.Dataset
}

func (f *fake) Feeding(_ context.Context, d provenance.Dataset, fams []string) ([]string, error) {
	f.gotFeeding = append(f.gotFeeding, d)
	if f.feedErr != nil && (f.feedErrOn == "" || f.feedErrOn == d) {
		return nil, f.feedErr
	}
	if f.feeding == nil {
		return slices.Clone(fams), nil
	}
	out := []string{}
	for _, x := range fams {
		if slices.Contains(f.feeding[d], x) {
			out = append(out, x)
		}
	}
	return out, nil
}

func (f *fake) Register(context.Context) ([]access.Terms, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.regCalls++
	if f.regFailAt > 0 && f.regCalls >= f.regFailAt {
		return nil, errStore
	}
	if f.reg != nil {
		return f.reg, f.regErr
	}
	return register, f.regErr
}

func (f *fake) SourceLegal(context.Context, []string) ([]provenance.Legal, error) {
	return f.legal, f.legalErr
}

func (f *fake) TermsTexts(_ context.Context, gates []string) ([]access.TermsText, error) {
	f.gotTerms = slices.Clone(gates)
	out := make([]access.TermsText, len(gates))
	for i, g := range gates {
		out[i] = access.TermsText{Gate: g, Lang: "de", Binding: true, Heading: g + " heading", Body: g + " body"}
	}
	return out, f.termsErr
}

func (f *fake) Provenance(ctx context.Context, fams []string, lang string) ([]provenance.Family, error) {
	if f.unlisted {
		return nil, nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.provCalls++
	f.gotProvKept = append(f.gotProvKept, provenance.Kept(ctx))
	provenance.NoteKeptRead(ctx, f.provAt)
	f.gotLang = lang
	f.gotProv = append(f.gotProv, slices.Clone(fams))
	if f.provErr != nil && (f.provErrOnCall == 0 || f.provErrOnCall == f.provCalls) {
		return nil, f.provErr
	}
	notes := f.notes
	if notes == nil {
		// The family whose terms need accepting states both of its notes,
		// as the register does, unless a test states its own.
		notes = gatedNotes
	}
	out := make([]provenance.Family, len(fams))
	for i, s := range fams {
		out[i] = provenance.Family{Source: access.Source{Family: s, AttributionText: f.texts[s], Licence: f.licences[s]}, Notes: notes[s], ReadAt: f.readAt, StaleAfter: f.staleAfter, NeverStale: f.neverStale}
	}
	return out, nil
}

// gatedNotes are the register notes of p2, the family whose terms need
// accepting: a figure of it is given only beside both.
var gatedNotes = map[string][]provenance.Note{"p2": {{Kind: provenance.Condition, Text: "p2 condition", Lang: "en"}, {Kind: provenance.Purpose, Text: "p2 purpose", Lang: "de"}}}

func (f *fake) ChargingNear(ctx context.Context, q energy.Query, fams []string, at time.Time) ([]energy.Site, bool, *time.Time, *int, error) {
	f.gotSince = q.ClosedSince
	f.gotFamilies, f.gotNow, f.gotSiteID, f.gotSlugs = fams, at, q.SiteID, q.PageSlugs
	if f.chDelay {
		<-ctx.Done()
		return nil, false, nil, nil, ctx.Err()
	}
	return slices.Clone(f.sites), true, f.next, f.nearCount, f.chErr
}

func (f *fake) ChargingInRadius(_ context.Context, q energy.Query, fams []string) (int, error) {
	f.gotInRadius = &q
	f.inRadiusCalls++
	return f.inRadius, f.inRadiusErr
}

func (f *fake) ChargingSiteOfSlug(_ context.Context, slug string) (string, error) {
	return f.slugs[slug], f.slugErr
}

func (f *fake) FormerChargingSite(_ context.Context, slug string, fams []string, at time.Time) (energy.Former, error) {
	f.formerAt = at
	f.formerAsked = append(f.formerAsked, slug)
	f.formerFams = fams
	return f.formers[slug], f.formerErr
}

func (f *fake) ChargingSiteContext(_ context.Context, _ geo.Point, towns, exits []string) ([]energy.TownCandidate, *energy.SiteExit, error) {
	f.gotSiteCtx = [][]string{towns, exits}
	return f.siteTowns, f.siteExit, f.siteCtxErr
}

func (f *fake) ParkingNear(_ context.Context, q parking.Query, listed, occ []string, at time.Time) ([]parking.Site, bool, *time.Time, error) {
	if f.held != nil {
		f.held()
	}
	f.gotTables = append(f.gotTables, q.Tables)
	f.gotParking = q
	if q.Tables == parking.TablesShareAlike {
		return slices.Clone(f.shared), false, nil, f.sharedErr
	}
	f.gotListed, f.gotOccupancy, f.gotNow, f.gotWithheld = listed, occ, at, q.Withheld
	f.gotNear = append(f.gotNear, listed)
	parks := askedOf(f.parks, q, listed)
	if f.cutParks && len(parks) > q.Limit {
		return parks[:q.Limit], true, f.next, f.pkErr
	}
	return parks, false, f.next, f.pkErr
}

// askedOf are sites without those of a withheld family the read is not asked
// for, as the store keeps them.
func askedOf(sites []parking.Site, q parking.Query, listed []string) []parking.Site {
	return slices.DeleteFunc(slices.Clone(sites), func(v parking.Site) bool {
		return slices.Contains(q.Withheld, v.Family) && !slices.Contains(listed, v.Family)
	})
}

func (f *fake) ParkingCircles(ctx context.Context, qs []parking.Query, listed, occ []string, at time.Time) ([]parking.Near, error) {
	f.gotCircles = append(f.gotCircles, qs)
	out := make([]parking.Near, len(qs))
	for i, q := range qs {
		sites, more, next, err := f.ParkingNear(ctx, q, listed, occ, at)
		if err != nil {
			return nil, err
		}
		out[i] = parking.Near{Sites: sites, More: more, Next: next}
	}
	return out, nil
}

func (f *fake) ParkingFamilies(ctx context.Context, q parking.Query, listed []string) ([]string, error) {
	f.gotFamiliesOf = append(f.gotFamiliesOf, q)
	var out []string
	for _, site := range f.parks {
		out = append(out, site.Family)
	}
	return out, f.pkErr
}

func (f *fake) LandsAt(_ context.Context, at []geo.Point) ([]string, error) {
	f.gotLandsAt = append(f.gotLandsAt, at)
	out := make([]string, len(at))
	for i, p := range at {
		out[i] = f.lands[p]
	}
	return out, f.landsErr
}

func (f *fake) ParkingRoadScope(_ context.Context, q parking.Query, listed, occ []string, at time.Time) (parking.Scope, error) {
	f.scopeCalls++
	f.gotScope, f.gotScopeWithheld = [][]string{listed, occ}, q.Withheld
	return f.scope, f.scopeErr
}

func (f *fake) CarParksAlong(_ context.Context, road string, fams []string) (roads.CarParksAlong, error) {
	f.gotCarRoad, f.gotCarFams = road, fams
	return f.carParks, f.carParksErr
}

func (f *fake) ParkingForecast(_ context.Context, ids []string, dayType string, fams []string, at time.Time) ([]parking.ForecastRow, error) {
	f.gotForecast = append(slices.Clone(ids), dayType, strings.Join(fams, "+"), at.Format(time.RFC3339))
	return f.forecast, f.forecastErr
}

func (f *fake) NearStreets(_ context.Context, at []geo.Point, _ []string) ([]*string, error) {
	f.gotStreets = at
	if f.streetAt != nil {
		out := make([]*string, len(at))
		for i, p := range at {
			out[i] = f.streetAt(p)
		}
		return out, nil
	}
	return f.streets, f.streetsErr
}

func (f *fake) CarParkDetails(ctx context.Context, keys []int64, at []geo.Point, _ []string) (parking.Details, error) {
	f.gotKeys = keys
	streets, err := f.NearStreets(ctx, at, nil)
	return parking.Details{Streets: streets}, err
}

func (f *fake) ParkingAround(_ context.Context, q parking.AroundQuery) (parking.AroundRead, error) {
	f.gotAround = &q
	if f.world != nil {
		f.fetches = append(f.fetches, q.CarParkFetch)
		if len(f.fetches) == f.failFetch {
			return parking.AroundRead{}, errStore
		}
		return parking.AroundRead{CarParks: f.world[:min(q.CarParkFetch, len(f.world))]}, nil
	}
	return f.around, f.aroundErr
}

func (f *fake) Place(_ context.Context, _ string, fams, stops []string) (places.Place, error) {
	f.gotPlaceFams, f.gotPlaceStops = fams, stops
	return f.place, f.plErr
}

func (f *fake) FormerPlace(context.Context, string) (places.Place, *time.Time, bool, error) {
	return f.former, f.formerClosed, f.formerKnown, f.fplErr
}

func (f *fake) GemeindeByAGS(_ context.Context, ags string, fams []string) (places.AgsGemeinde, error) {
	f.gotGemAGS, f.gotAGSFams = append(f.gotGemAGS, ags), fams
	return f.agsGemeinde, f.agsErr
}

func (f *fake) Postcode(_ context.Context, q places.PostcodeQuery, fams []string) (*places.Postcode, error) {
	f.gotPostcodeQ, f.gotPostcodeFams = &q, fams
	return f.postcode, f.pcErr
}

func (f *fake) Places(_ context.Context, q places.Query, fams, stops, roads []string) ([]places.Place, bool, error) {
	f.gotPlaceQ, f.gotPlaceRoads = q, roads
	f.gotFamilies, f.gotStops = fams, stops
	if f.place.ID == "" {
		return nil, false, f.plErr
	}
	return []places.Place{f.place}, true, f.plErr
}

func service(f *fake, isTimeout func(error) bool) *features.Service {
	return features.New(features.Repositories{Register: f, Charging: f, Parking: f, Places: f},
		features.Settings{Language: "en", PartDeadline: 50 * time.Millisecond, IsTimeout: isTimeout, StreetLookups: 60},
		func() time.Time { return now })
}

func key(use access.UseClass, scopes []access.Scope, sources ...string) access.Record {
	return access.Record{Plan: access.Plan{UseClass: use, Scopes: scopes, Sources: sources}}
}

// ownKey is key for one of ViaFrei's own keys (the site's, the MCP
// server's): the only keys that read a family whose terms need accepting.
func ownKey(use access.UseClass, scopes []access.Scope, sources ...string) access.Record {
	k := key(use, scopes, sources...)
	k.Audience = access.AudienceOwn
	return k
}

var everything = []string{"e1", "e2", "p1", "p2", "pl"}

var allScopes = []access.Scope{"places", "energy", "parking"}

func names(fams []provenance.Family) []string {
	var out []string
	for _, f := range fams {
		out = append(out, f.Source.Family)
	}
	return out
}

func site(fam string, points ...string) energy.Site {
	s := energy.Site{ID: "s-" + fam, Family: fam}
	for _, p := range points {
		s.Points = append(s.Points, energy.ChargePoint{Availability: &energy.Availability{Family: p}})
	}
	return s
}

func TestChargingIsGatedAndAttributed(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004", "SEC-030", "SEC-032", "ENV-003")
	f := &fake{sites: []energy.Site{site("e1", "e1"), site("e1")}}
	a, err := service(f, nil).Charging(context.Background(), key("commercial", allScopes, everything...), energy.Query{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.gotFamilies, []string{"e1"}) || !a.Partial || !a.HasMore || !a.At.Equal(now) || !f.gotNow.Equal(now) {
		t.Errorf("read %v, partial %v, more %v, at %v", f.gotFamilies, a.Partial, a.HasMore, a.At)
	}
	if !slices.Equal(names(a.Families), []string{"e1"}) || f.gotLang != "en" || len(a.Items) != 2 {
		t.Errorf("attributed %v in %q, %d items", names(a.Families), f.gotLang, len(a.Items))
	}

	f = &fake{}
	a, err = service(f, nil).Charging(context.Background(), key("consumer", allScopes, everything...), energy.Query{})
	if err != nil || a.Partial || len(a.Families) != 0 {
		t.Errorf("an empty answer credits none, as the platform's charging search: %v, %v, %v", names(a.Families), a.Partial, err)
	}
}

// Every answer states its credits as the platform prints them: the year of
// retrieval of the answer's clock, and a dated condition with the day its
// family was read; one with no read is refused, never stated undated.
func TestAnswersFillTheRegisterPlaceholders(t *testing.T) {
	req.Covers(t, "LIC-002")
	read := time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC)
	f := &fake{sites: []energy.Site{site("e1")}, texts: map[string]string{"e1": "© Stadt ({Jahr})"},
		notes: map[string][]provenance.Note{"e1": {{Kind: provenance.Condition, Text: "read on {date}"}}}, readAt: &read}
	a, err := service(f, nil).Charging(context.Background(), key("commercial", allScopes, everything...), energy.Query{})
	if err != nil || len(a.Families) != 1 || a.Families[0].Source.AttributionText != "© Stadt ("+now.In(berlinZone).Format("2006")+")" ||
		a.Families[0].Notes[0].Text != "read on 2026-03-01" || a.Families[0].FilledUntil.IsZero() {
		t.Fatalf("credited %+v, %v", a.Families, err)
	}
	f.readAt = nil
	if _, err := service(f, nil).Charging(context.Background(), key("commercial", allScopes, everything...), energy.Query{}); !errors.Is(err, provenance.ErrUndated) {
		t.Errorf("an undated condition: %v", err)
	}
	f = &fake{sites: []energy.Site{site("e1")}, provErr: errStore}
	if _, err := service(f, nil).Charging(context.Background(), key("commercial", allScopes, everything...), energy.Query{}); !errors.Is(err, errStore) {
		t.Errorf("a failed register read: %v", err)
	}
}

var berlinZone, _ = time.LoadLocation("Europe/Berlin")

// An empty charging answer states the sites of its circle, every filter
// dropped, counted over the families the key may read; one that lists a site
// states none as inRadius but still counts them (mcp #292). A failed count
// is the answer's error.
func TestAnEmptyChargingAnswerCountsTheSitesOfItsCircle(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	ctx := context.Background()
	q := energy.Query{RadiusM: 3000, MinKw: 150}
	f := &fake{inRadius: 12}
	a, err := service(f, nil).Charging(ctx, key("commercial", allScopes, everything...), q)
	if err != nil || a.InRadius == nil || *a.InRadius != 12 || f.gotInRadius == nil || f.gotInRadius.RadiusM != 3000 || !slices.Equal(f.gotFamilies, []string{"e1"}) {
		t.Errorf("empty: in radius %v, asked %+v over %v, %v", a.InRadius, f.gotInRadius, f.gotFamilies, err)
	}
	f = &fake{sites: []energy.Site{site("e1")}, inRadius: 37}
	if a, err = service(f, nil).Charging(ctx, key("commercial", allScopes, everything...), q); err != nil || a.InRadius != nil || a.InRadiusAll != 37 || f.gotInRadius == nil {
		t.Errorf("a site listed: in radius %v of %d, asked %v, %v", a.InRadius, a.InRadiusAll, f.gotInRadius, err)
	}
	f = &fake{inRadiusErr: errStore}
	if _, err = service(f, nil).Charging(ctx, key("commercial", allScopes, everything...), q); !errors.Is(err, errStore) {
		t.Errorf("a failed count: %v", err)
	}
	// The list's statement carried the count: no read apart.
	carried := 41
	f = &fake{sites: []energy.Site{site("e1")}, nearCount: &carried, inRadiusErr: errStore}
	if a, err = service(f, nil).Charging(ctx, key("commercial", allScopes, everything...), q); err != nil || a.InRadiusAll != 41 || a.InRadius != nil || f.inRadiusCalls != 0 {
		t.Errorf("carried: %d, in radius %v, %d counts apart, %v", a.InRadiusAll, a.InRadius, f.inRadiusCalls, err)
	}
}

func TestTheAnswersCarryTheEarliestReportAfterNow(t *testing.T) {
	req.Covers(t, "NFR-PERF-005")
	next := now.Add(7 * time.Minute)
	f := &fake{place: berlin, sites: []energy.Site{site("e1")}, parks: []parking.Site{{Family: "p1"}}, next: &next}
	k := key("commercial", allScopes, everything...)
	c, err := service(f, nil).Charging(context.Background(), k, energy.Query{})
	if err != nil || c.NextReport != &next {
		t.Errorf("charging: next report %v, %v", c.NextReport, err)
	}
	p, err := service(f, nil).Parking(context.Background(), k, parking.Query{})
	if err != nil || p.NextReport != &next {
		t.Errorf("parking: next report %v, %v", p.NextReport, err)
	}
	o, err := service(f, nil).Overview(context.Background(), k, features.OverviewQuery{PlaceID: "pl-1"})
	if err != nil || o.Charging == nil || o.Charging.NextReport != &next || o.Parking == nil || o.Parking.NextReport != &next {
		t.Errorf("overview: %+v, %v", o, err)
	}
}

func TestChargingRefusals(t *testing.T) {
	req.Covers(t, "SEC-030", "SEC-033")
	cases := []struct {
		name string
		f    *fake
		key  access.Record
		want error
	}{
		{"register", &fake{regErr: errStore}, key("consumer", allScopes, everything...), errStore},
		{"none permitted", &fake{}, key("consumer", allScopes, "p1"), access.ErrNonePermitted},
		{"store", &fake{chErr: errStore}, key("consumer", allScopes, everything...), errStore},
		{"a site of a withheld family", &fake{sites: []energy.Site{site("e2")}}, key("commercial", allScopes, everything...), features.ErrGateViolation},
		{"a report of a withheld family", &fake{sites: []energy.Site{site("e1", "e2")}}, key("commercial", allScopes, everything...), features.ErrGateViolation},
		{"provenance", &fake{provErr: errStore, sites: []energy.Site{site("e1")}}, key("consumer", allScopes, everything...), errStore},
	}
	for _, c := range cases {
		if _, err := service(c.f, nil).Charging(context.Background(), c.key, energy.Query{}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
}

func free(n int, fam string) *parking.Occupancy {
	return &parking.Occupancy{Free: &n, State: parking.StateFree, Family: fam}
}

func TestParkingDoesNotListPendingFamilies(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "FR-PARK-003", "SEC-030")
	f := &fake{parks: []parking.Site{
		{ID: "a", Family: "p1", Occupancy: free(3, "p1")},
		{ID: "b", Family: "p2", Occupancy: free(5, "p2")},
		{ID: "c", Family: "p1"},
	}}
	a, err := service(f, nil).Parking(context.Background(), ownKey("commercial", allScopes, everything...), parking.Query{})
	if err != nil {
		t.Fatal(err)
	}
	// The list is read without p2's sites, which are looked for apart.
	if !reflect.DeepEqual(f.gotNear, [][]string{{"p1"}, {"p2"}}) || !slices.Equal(f.gotOccupancy, []string{"p1", "p2"}) {
		t.Errorf("listed %v, occupancy from %v", f.gotNear, f.gotOccupancy)
	}
	// p2's terms are not accepted: its site is not listed, as the platform
	// lists no Toll Collect site before its terms are accepted.
	if !a.Partial || len(a.Items) != 2 || a.Items[0].ID != "a" || a.Items[0].Occupancy == nil || a.Items[1].ID != "c" || a.Items[1].TermsRequired {
		t.Errorf("items %+v, partial %v", a.Items, a.Partial)
	}
	if !slices.Equal(names(a.Families), []string{"p1"}) || a.HasMore || !a.At.Equal(now) {
		t.Errorf("attributed %v", names(a.Families))
	}

	if len(a.Terms) != 1 || a.Terms[0].Gate != "p2-terms-1" || a.Terms[0].Body != "p2-terms-1 body" {
		t.Errorf("the pending family's terms: %+v", a.Terms)
	}

	accepted := access.WithAccepted(context.Background(), []string{"p2-terms-1"})
	// Accepted, p2's site is listed with its reading beside another site,
	// named without a distance as the platform names a Toll Collect site.
	f = &fake{parks: []parking.Site{{ID: "a", Family: "p1"}, {ID: "b", Family: "p2", Occupancy: free(5, "p2")}}}
	if a, err := service(f, nil).Parking(accepted, ownKey("commercial", allScopes, everything...), parking.Query{}); err != nil || a.Partial || a.Items[1].Occupancy == nil || !a.Items[1].Unranged || a.Items[0].Unranged || a.Terms != nil || f.gotTerms != nil {
		t.Errorf("after acceptance: %+v, %v", a, err)
	}
	// It is listed as well where no other site is (#562): the person has
	// accepted its terms. Without the acceptance it is not named there
	// either, and its terms are offered.
	f = &fake{parks: []parking.Site{{ID: "b", Family: "p2", Occupancy: free(5, "p2")}}}
	if a, err := service(f, nil).Parking(accepted, ownKey("commercial", allScopes, everything...), parking.Query{}); err != nil || len(a.Items) != 1 || a.Items[0].Occupancy == nil || !slices.Equal(names(a.Families), []string{"p2"}) {
		t.Errorf("an accepted gated site alone: %+v, %v", a, err)
	}
	if a, err := service(f, nil).Parking(context.Background(), ownKey("commercial", allScopes, everything...), parking.Query{}); err != nil || len(a.Items) != 0 || len(a.Families) != 0 || len(a.Terms) != 1 {
		t.Errorf("a pending gated site alone: %+v, %v", a, err)
	}
	f = &fake{}
	if a, err := service(f, nil).Parking(context.Background(), ownKey("commercial", allScopes, "p1"), parking.Query{}); err != nil || len(a.Families) != 0 {
		t.Errorf("an empty answer over an empty scope credits none: %v, %v", names(a.Families), err)
	}
}

func TestParkingStatesAPendingFamilysConditionOnlyOnceAccepted(t *testing.T) {
	req.Covers(t, "FR-PARK-003", "SEC-030")
	cond := provenance.Note{Kind: provenance.Condition, Text: "p2 condition", Lang: "en"}
	purpose := provenance.Note{Kind: provenance.Purpose, Text: "p2 purpose", Lang: "de"}
	other := provenance.Note{Kind: provenance.Condition, Text: "p1 condition"}
	notes := map[string][]provenance.Note{"p1": {other}, "p2": {cond, purpose}}
	parks := []parking.Site{{ID: "a", Family: "p1", Occupancy: free(3, "p1")}, {ID: "b", Family: "p2", Occupancy: free(5, "p2")}}
	ask := func(ctx context.Context) features.Answer[parking.Site] {
		t.Helper()
		a, err := service(&fake{parks: parks, notes: notes}, nil).Parking(ctx, ownKey("commercial", allScopes, everything...), parking.Query{})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	// Pending: p2 is neither listed nor credited, so none of its notes is
	// stated; another family's condition is kept.
	a := ask(context.Background())
	if got := provenance.Notes(a.Families, provenance.Condition); !slices.Equal(got, []string{"p1 condition"}) {
		t.Errorf("pending: conditions %v", got)
	}
	if got := provenance.Notes(a.Families, provenance.Purpose); len(got) != 0 {
		t.Errorf("pending: purposes %v", got)
	}
	if !slices.Equal(names(a.Families), []string{"p1"}) {
		t.Errorf("pending: credited %v", names(a.Families))
	}
	// Accepted: the reading is shown and its condition with it.
	a = ask(access.WithAccepted(context.Background(), []string{"p2-terms-1"}))
	if got := provenance.Notes(a.Families, provenance.Condition); !slices.Equal(got, []string{"p1 condition", "p2 condition"}) {
		t.Errorf("accepted: conditions %v", got)
	}
	if notes["p2"][0] != cond || len(notes["p2"]) != 2 {
		t.Errorf("the register's notes were changed: %v", notes["p2"])
	}
}

func TestParkingAttributesOccupancyOfAnotherFamily(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "SEC-032", "ENV-003")
	// A site of p1 whose occupancy is reported by p3, a third permitted
	// family: the report is gate-checked and attributed as p3's.
	reg := append(slices.Clone(register), access.Terms{Family: "p3", Domain: "parking", UseClasses: all, Version: "v1"})
	f := &fake{reg: reg, parks: []parking.Site{{ID: "a", Family: "p1", Occupancy: free(2, "p3")}}}
	a, err := service(f, nil).Parking(context.Background(), key("commercial", allScopes, "p1", "p3"), parking.Query{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(names(a.Families), []string{"p1", "p3"}) || !slices.Equal(f.gotProv[0], []string{"p1", "p3"}) || a.Items[0].Occupancy == nil {
		t.Errorf("attributed %v, provenance asked for %v", names(a.Families), f.gotProv)
	}
	// The same report from a family outside the key is still refused.
	f = &fake{reg: reg, parks: []parking.Site{{ID: "a", Family: "p1", Occupancy: free(2, "p3")}}}
	if _, err := service(f, nil).Parking(context.Background(), key("commercial", allScopes, "p1"), parking.Query{}); !errors.Is(err, features.ErrGateViolation) {
		t.Errorf("a report of a family outside the key: %v", err)
	}
}

func TestParkingListsAKeyWhoseFamiliesAreAllPending(t *testing.T) {
	req.Covers(t, "FR-PARK-003", "SEC-030")
	// Every parking family that could answer waits for its terms: the answer
	// is partial and offers the terms rather than refusing, and lists no site.
	reg := []access.Terms{
		{Family: "p2", Domain: "parking", UseClasses: all, AcceptanceRequired: true, Version: "p2-terms-1"},
		{Family: "p4", Domain: "parking", UseClasses: all, AcceptanceRequired: true, Version: "v1"},
	}
	f := &fake{reg: reg, parks: []parking.Site{{ID: "b", Family: "p2", Occupancy: free(5, "p2")}, {ID: "d", Family: "p4"}}}
	a, err := service(f, nil).Parking(context.Background(), ownKey("commercial", allScopes, "p2", "p4"), parking.Query{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.gotListed, []string{"p2", "p4"}) || !slices.Equal(f.gotOccupancy, []string{"p2", "p4"}) || !slices.Equal(f.gotWithheld, []string{"p2", "p4"}) {
		t.Errorf("listed %v, occupancy from %v", f.gotListed, f.gotOccupancy)
	}
	if !a.Partial || len(a.Items) != 0 || len(a.Terms) != 2 || len(a.Families) != 0 {
		t.Errorf("items %+v, partial %v, attributed %v", a.Items, a.Partial, names(a.Families))
	}
	// Pending and otherwise refused together: the pending one is read, not listed.
	f = &fake{parks: []parking.Site{{ID: "b", Family: "p2"}}}
	if a, err := service(f, nil).Parking(context.Background(), ownKey("commercial", allScopes, "p2"), parking.Query{}); err != nil || !a.Partial || !slices.Equal(f.gotListed, []string{"p2"}) {
		t.Errorf("a pending family beside a refused one: %+v, %v", a, err)
	}
}

// TestParkingWithholdsAPendingFamilysReport: a site of a family that needs
// no terms whose newest report is of a family whose terms are not accepted
// (a Toll Collect SID report of a site of the national lorry-parking table,
// viafrei-web#54) is listed without that report and marked; its report is
// read from the pending family too, so no older report of another family
// stands in for it. Accepted, the report is shown and credited.
func TestParkingWithholdsAPendingFamilysReport(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "FR-PARK-003", "SEC-030")
	cond := provenance.Note{Kind: provenance.Condition, Text: "p2 condition", Lang: "en"}
	notes := map[string][]provenance.Note{"p2": {cond, {Kind: provenance.Purpose, Text: "p2 purpose", Lang: "de"}}}
	parks := func() []parking.Site {
		return []parking.Site{{ID: "a", Family: "p1", Occupancy: free(3, "p1")}, {ID: "s", Family: "p1", Occupancy: free(7, "p2")}}
	}
	k := ownKey("commercial", allScopes, everything...)
	f := &fake{parks: parks(), notes: notes}
	a, err := service(f, nil).Parking(context.Background(), k, parking.Query{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.gotOccupancy, []string{"p1", "p2"}) || !slices.Equal(f.gotWithheld, []string{"p2"}) {
		t.Errorf("reports read from %v, withheld %v", f.gotOccupancy, f.gotWithheld)
	}
	if len(a.Items) != 2 || a.Items[0].ID != "a" || a.Items[0].Occupancy == nil || a.Items[0].TermsRequired ||
		a.Items[1].ID != "s" || a.Items[1].Occupancy != nil || !a.Items[1].TermsRequired {
		t.Fatalf("pending: items %+v", a.Items)
	}
	if !a.Partial || !slices.Equal(names(a.Families), []string{"p1"}) || len(provenance.Notes(a.Families, provenance.Condition)) != 0 {
		t.Errorf("pending: partial %v, credited %v", a.Partial, names(a.Families))
	}
	if len(a.Terms) != 1 || a.Terms[0].Gate != "p2-terms-1" {
		t.Errorf("pending: terms %+v", a.Terms)
	}
	// Accepted: nothing is withheld; the report is shown, credited and its
	// condition stated.
	f = &fake{parks: parks(), notes: notes}
	a, err = service(f, nil).Parking(access.WithAccepted(context.Background(), []string{"p2-terms-1"}), k, parking.Query{FreeMin: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Items) != 2 || a.Items[1].TermsRequired || a.Items[1].Occupancy == nil || *a.Items[1].Occupancy.Free != 7 || a.Items[1].Occupancy.Family != "p2" {
		t.Fatalf("accepted: items %+v", a.Items)
	}
	if a.Partial || !slices.Equal(names(a.Families), []string{"p1", "p2"}) || !slices.Equal(provenance.Notes(a.Families, provenance.Condition), []string{"p2 condition"}) || a.Terms != nil || len(f.gotWithheld) != 0 {
		t.Errorf("accepted: partial %v, credited %v, terms %+v, withheld %v", a.Partial, names(a.Families), a.Terms, f.gotWithheld)
	}
}

// TestAWithheldReportDecidesNoFold: twins are folded over what may be shown
// only, so the answer (its items, their twins and lent reports, whether
// there are more, the next report) is the same whatever a withheld report
// says, its count or its age: a pending report (p2) of the NRW bundle's
// row, the Köln operator's own row its twin with an older report of its
// own (p1).
func TestAWithheldReportDecidesNoFold(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "SEC-030")
	reg := append(slices.Clone(register),
		access.Terms{Family: "park_nrw_parken", Domain: "parking", UseClasses: all, Version: "v1"},
		access.Terms{Family: "park_koeln_static", Domain: "parking", UseClasses: all, Version: "v1"})
	k := key("commercial", allScopes, "p1", "p2", "park_nrw_parken", "park_koeln_static")
	at, id := geo.Point{Lat: 50.9, Lon: 6.9}, str("K1")
	next := now.Add(time.Hour)
	answer := func(o *parking.Occupancy) features.Answer[parking.Site] {
		t.Helper()
		own := free(2, "p1")
		own.ObservedAt = now.Add(-3 * time.Hour)
		f := &fake{reg: reg, next: &next, parks: []parking.Site{
			{ID: "p:1", Family: "park_nrw_parken", StoredKind: "car_park", ExternalID: id, Location: at, Occupancy: o},
			{ID: "p:2", Family: "park_koeln_static", StoredKind: "car_park", ExternalID: id, Location: at, Occupancy: own},
			{ID: "p:3", Family: "p1", Location: at},
		}}
		a, err := service(f, nil).Parking(context.Background(), k, parking.Query{At: at, RadiusM: 1000, Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	pending := func(n int, age time.Duration, stale bool) *parking.Occupancy {
		o := free(n, "p2")
		o.ObservedAt, o.Stale = now.Add(-age), stale
		return o
	}
	base := answer(pending(1, time.Minute, false))
	if len(base.Items) != 1 || base.Items[0].ID != "p:2" || !slices.Equal(base.Items[0].Also, []string{"park_nrw_parken"}) ||
		base.Items[0].Occupancy == nil || base.Items[0].Occupancy.Family != "p1" || base.Items[0].TermsRequired || !base.HasMore || base.NextReport == nil {
		t.Fatalf("the folded list %+v, more %v", base.Items, base.HasMore)
	}
	for _, o := range []*parking.Occupancy{pending(50, time.Minute, false), pending(0, 47*time.Hour, true)} {
		if got := answer(o); !reflect.DeepEqual(got, base) {
			t.Errorf("a withheld report %+v changed the answer:\n%+v\nwant\n%+v", o, got, base)
		}
	}
}

func TestParkingRefusals(t *testing.T) {
	req.Covers(t, "SEC-030", "SEC-033")
	k := key("commercial", allScopes, everything...)
	cases := []struct {
		name string
		f    *fake
		key  access.Record
		want error
	}{
		{"register", &fake{regErr: errStore}, k, errStore},
		{"nothing permitted", &fake{}, key("commercial", allScopes, "e1"), access.ErrNonePermitted},
		{"store", &fake{pkErr: errStore}, k, errStore},
		{"a site of an unlisted family", &fake{parks: []parking.Site{{Family: "e1"}}}, k, features.ErrGateViolation},
		{"occupancy of an unlisted family", &fake{parks: []parking.Site{{Family: "p1", Occupancy: free(1, "x9")}}}, k, features.ErrGateViolation},
		{"provenance", &fake{provErr: errStore}, k, errStore},
	}
	for _, c := range cases {
		if _, err := service(c.f, nil).Parking(context.Background(), c.key, parking.Query{}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
}

var berlin = places.Place{ID: "pl-1", Name: "B", Kind: "locality", Location: geo.Point{Lat: 52.5, Lon: 13.4}, Family: "pl"}

func statuses(o features.Overview) []features.Status {
	var out []features.Status
	for _, p := range o.Parts {
		out = append(out, p.Status)
	}
	return out
}

func TestOverviewComposesTheParts(t *testing.T) {
	req.Covers(t, "FR-BRIEF-008", "FR-BRIEF-002", "ENV-004")
	f := &fake{place: berlin, sites: []energy.Site{site("e1")}, parks: []parking.Site{{Family: "p2"}}}
	o, err := service(f, nil).Overview(context.Background(), ownKey("commercial", allScopes, everything...), features.OverviewQuery{PlaceID: "pl-1"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(statuses(o), []features.Status{features.StatusOK, features.StatusOK}) || o.Charging == nil || o.Parking == nil {
		t.Fatalf("parts %v", statuses(o))
	}
	// The pending p2 lists no site, and its gated site is no coverage: the
	// parking part credits none.
	if !o.Partial || !slices.Equal(names(o.Families), []string{"e1", "pl"}) || o.Place.ID != "pl-1" {
		t.Errorf("partial %v, families %v", o.Partial, names(o.Families))
	}

	accepted := access.WithAccepted(context.Background(), []string{"p2-terms-1"})
	f = &fake{place: berlin}
	o, err = service(f, nil).Overview(accepted, ownKey("consumer", allScopes, everything...), features.OverviewQuery{Needs: []features.Part{features.PartParking}})
	if err != nil || !slices.Equal(statuses(o), []features.Status{features.StatusNotRequested, features.StatusOK}) || o.Charging != nil || o.Partial {
		t.Errorf("needs parking: %v, %v, partial %v", statuses(o), err, o.Partial)
	}
}

// A station the place search lists is of the station register, a transit
// family: the overview reads its place with the transit families too, so the
// search's id opens here.
// The place alone reads no part, and a key with no part's scope has it.
func TestOverviewOfThePlaceAloneReadsNoPart(t *testing.T) {
	req.Covers(t, "FR-BRIEF-008")
	f := &fake{place: berlin, chErr: errStore, pkErr: errStore}
	o, err := service(f, nil).Overview(context.Background(), key("commercial", []access.Scope{"places"}, everything...), features.OverviewQuery{PlaceOnly: true})
	if err != nil || o.Place.ID != berlin.ID || o.Charging != nil || o.Parking != nil || o.Partial {
		t.Fatalf("%+v, %v", o, err)
	}
	for _, p := range o.Parts {
		if p.Status != features.StatusNotRequested || p.Err != nil {
			t.Errorf("part %+v", p)
		}
	}
	if len(o.Families) != 1 || o.Families[0].Source.Family != berlin.Family {
		t.Errorf("credits %+v", o.Families)
	}
}

func TestOverviewOpensAStationOfTheSearch(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	f := &fake{place: berlin}
	if _, err := service(f, nil).Overview(context.Background(), key("commercial", allScopes, append(slices.Clone(everything), "st")...), features.OverviewQuery{PlaceID: "95658"}); err != nil {
		t.Fatal(err)
	}
	// The transit families open a station only, so they go apart from the
	// places families (a stop row of a transit family stays closed).
	if !slices.Contains(f.gotPlaceStops, "st") || slices.Contains(f.gotPlaceFams, "st") || !slices.Contains(f.gotPlaceFams, "pl") {
		t.Fatalf("place read with families %v and stops %v, want the places families and the transit ones apart", f.gotPlaceFams, f.gotPlaceStops)
	}
}

func TestOverviewStatesAPendingFamilysConditionOnlyOnceAccepted(t *testing.T) {
	req.Covers(t, "FR-BRIEF-008", "SEC-030")
	notes := map[string][]provenance.Note{
		"p2": {{Kind: provenance.Condition, Text: "p2 condition", Lang: "en"}, {Kind: provenance.Purpose, Text: "p2 purpose", Lang: "de"}},
		"pl": {{Kind: provenance.Condition, Text: "pl condition"}},
	}
	ask := func(ctx context.Context) features.Overview {
		t.Helper()
		f := &fake{place: berlin, parks: []parking.Site{{ID: "a", Family: "p1"}, {ID: "b", Family: "p2", Occupancy: free(5, "p2")}}, notes: notes}
		o, err := service(f, nil).Overview(ctx, ownKey("commercial", allScopes, everything...), features.OverviewQuery{PlaceID: "pl-1", Needs: []features.Part{features.PartParking}})
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	// Pending: p2's site is not listed and p2 is not credited, so none of its
	// notes is stated; p1's site and the place's condition are kept.
	o := ask(context.Background())
	if got := provenance.Notes(o.Families, provenance.Condition); !slices.Equal(got, []string{"pl condition"}) {
		t.Errorf("pending: conditions %v", got)
	}
	if got := provenance.Notes(o.Families, provenance.Purpose); len(got) != 0 || !slices.Equal(names(o.Families), []string{"p1", "pl"}) {
		t.Errorf("pending: purposes %v, credited %v", got, names(o.Families))
	}
	if !slices.Equal(o.Parking.Withheld, []string{"p2"}) {
		t.Errorf("pending: withheld %v", o.Parking.Withheld)
	}
	// Accepted: the reading is shown, and its condition with it.
	o = ask(access.WithAccepted(context.Background(), []string{"p2-terms-1"}))
	if got := provenance.Notes(o.Families, provenance.Condition); !slices.Equal(got, []string{"p2 condition", "pl condition"}) {
		t.Errorf("accepted: conditions %v", got)
	}
}

func TestOverviewReadsTheRegisterOnce(t *testing.T) {
	req.Covers(t, "FR-BRIEF-002", "FR-BRIEF-008")
	f := &fake{place: berlin, sites: []energy.Site{site("e1")}, parks: []parking.Site{{Family: "p1"}}}
	if _, err := service(f, nil).Overview(context.Background(), key("commercial", allScopes, everything...), features.OverviewQuery{}); err != nil {
		t.Fatal(err)
	}
	if f.regCalls != 1 {
		t.Errorf("the register was read %d times for one overview", f.regCalls)
	}
}

func TestOverviewPartOutcomes(t *testing.T) {
	req.Covers(t, "FR-BRIEF-005", "FR-BRIEF-003")
	k := key("commercial", allScopes, everything...)
	isStore := func(err error) bool { return errors.Is(err, errStore) }
	cases := []struct {
		name      string
		f         *fake
		key       access.Record
		isTimeout func(error) bool
		want      []features.Status
	}{
		{"no energy scope", &fake{place: berlin}, key("commercial", []access.Scope{"places", "parking"}, everything...), nil,
			[]features.Status{features.StatusNotPermitted, features.StatusOK}},
		{"no energy family", &fake{place: berlin}, key("commercial", allScopes, "pl", "p1"), nil,
			[]features.Status{features.StatusNotPermitted, features.StatusOK}},
		{"charging past its deadline", &fake{place: berlin, chDelay: true}, k, nil,
			[]features.Status{features.StatusTimeout, features.StatusOK}},
		{"a store timeout", &fake{place: berlin, chErr: errStore}, k, isStore,
			[]features.Status{features.StatusTimeout, features.StatusOK}},
		{"a store failure", &fake{place: berlin, pkErr: errStore}, k, func(error) bool { return false },
			[]features.Status{features.StatusOK, features.StatusUnavailable}},
	}
	for _, c := range cases {
		o, err := service(c.f, c.isTimeout).Overview(context.Background(), c.key, features.OverviewQuery{})
		if err != nil || !slices.Equal(statuses(o), c.want) {
			t.Errorf("%s: %v, %v", c.name, statuses(o), err)
		}
		for _, p := range o.Parts {
			if (p.Status == features.StatusOK) != (p.Err == nil) {
				t.Errorf("%s: %s carries %v", c.name, p.Part, p.Err)
			}
		}
	}
}

func TestOverviewRefusals(t *testing.T) {
	req.Covers(t, "FR-BRIEF-005", "SEC-033")
	k := key("commercial", allScopes, everything...)
	cases := []struct {
		name string
		f    *fake
		key  access.Record
		want error
	}{
		{"register", &fake{regErr: errStore}, k, errStore},
		{"no places family", &fake{}, key("commercial", allScopes, "e1"), access.ErrNonePermitted},
		{"not found", &fake{plErr: places.ErrNotFound}, k, places.ErrNotFound},
		{"a place of another family", &fake{place: places.Place{Family: "x"}}, k, features.ErrGateViolation},
		{"a part's gate violation", &fake{place: berlin, sites: []energy.Site{site("x")}}, k, features.ErrGateViolation},
		{"no part ok", &fake{place: berlin, chErr: errStore, pkErr: errStore}, k, features.ErrNoPart},
		{"nothing permitted", &fake{place: berlin}, key("commercial", []access.Scope{"places"}, everything...), features.ErrNoPart},
		{"provenance of the whole", &fake{place: berlin, provErr: errStore, provErrOnCall: 2}, k, errStore},
	}
	for _, c := range cases {
		if _, err := service(c.f, nil).Overview(context.Background(), c.key, features.OverviewQuery{}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	o, err := service(&fake{place: berlin}, nil).Overview(context.Background(), key("commercial", []access.Scope{"places"}, everything...), features.OverviewQuery{})
	if !errors.Is(err, features.ErrNoPart) || len(o.Parts) != 2 || !errors.Is(o.Parts[0].Err, features.ErrScopeDenied) {
		t.Errorf("a failed overview keeps its parts: %+v", o.Parts)
	}
}

// TestAWrongTermsVersionIsRefusedWithTheCurrentTexts: a request that accepts
// terms which are not the current ones is refused, by parking and the
// overview alike, and the refusal carries the current texts; a failing
// read of the texts fails the answer (owner 2026-11-16).
func TestAWrongTermsVersionIsRefusedWithTheCurrentTexts(t *testing.T) {
	req.Covers(t, "FR-PARK-003", "SEC-030")
	stale := access.WithAccepted(context.Background(), []string{"p2-terms-0"})
	k := ownKey("commercial", allScopes, everything...)
	check := func(name string, err error, f *fake) {
		t.Helper()
		var r *features.TermsRefusal
		if !errors.Is(err, access.ErrTermsVersion) || !errors.As(err, &r) || len(r.Texts) != 1 || r.Texts[0].Gate != "p2-terms-1" || err.Error() != access.ErrTermsVersion.Error() {
			t.Errorf("%s: %v", name, err)
		}
		if !slices.Equal(f.gotTerms, []string{"p2-terms-1"}) {
			t.Errorf("%s: texts read for %v", name, f.gotTerms)
		}
	}
	f := &fake{parks: []parking.Site{{ID: "b", Family: "p2", Occupancy: free(5, "p2")}}}
	_, err := service(f, nil).Parking(stale, k, parking.Query{})
	check("parking", err, f)
	f = &fake{place: berlin}
	_, err = service(f, nil).Overview(stale, k, features.OverviewQuery{PlaceID: "pl-1"})
	check("overview", err, f)

	boom := errors.New("terms unreadable")
	if _, err := service(&fake{termsErr: boom}, nil).Parking(stale, k, parking.Query{}); !errors.Is(err, boom) {
		t.Errorf("a failed read of the current texts: %v", err)
	}
	if _, err := service(&fake{termsErr: boom, parks: []parking.Site{{ID: "b", Family: "p2"}}}, nil).Parking(context.Background(), k, parking.Query{}); !errors.Is(err, boom) {
		t.Errorf("a failed read of the pending family's texts: %v", err)
	}
	// Elsewhere the parameter is ignored: charging answers whatever it says.
	if _, err := service(&fake{sites: []energy.Site{site("e1")}}, nil).Charging(stale, k, energy.Query{}); err != nil {
		t.Errorf("charging with a stale acceptance: %v", err)
	}
}

func TestChargingOnlyAvailable(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004", "ENV-003")
	report := func(fam string, s energy.State, at time.Time) energy.Site {
		return energy.Site{ID: "s-" + fam + string(s), Family: fam,
			Points: []energy.ChargePoint{{Availability: &energy.Availability{State: s, ObservedAt: at, Family: fam}}}}
	}
	sites := []energy.Site{report("e1", energy.StateAvailable, now), report("e1", energy.StateOccupied, now),
		report("e2", energy.StateAvailable, now.Add(-time.Minute)), site("e2"), report("e1", energy.StateAvailable, now)}
	q := energy.Query{Limit: 1, Filter: energy.Filter{OnlyAvailable: true, StatusMaxAge: time.Hour}}
	a, err := service(&fake{sites: sites}, nil).Charging(context.Background(), key("consumer", allScopes, everything...), q)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Items) != 1 || !a.HasMore || *a.Dropped != (energy.Dropped{NotFree: 1, Stale: 1, NoStatus: 1}) || !slices.Equal(names(a.Families), []string{"e1"}) {
		t.Errorf("kept %+v more %v dropped %+v credited %v", a.Items, a.HasMore, a.Dropped, names(a.Families))
	}
	a, err = service(&fake{sites: sites[1:2]}, nil).Charging(context.Background(), key("consumer", allScopes, everything...), q)
	if err != nil || len(a.Items) != 0 || a.HasMore || !slices.Equal(names(a.Families), []string{"e1"}) {
		t.Errorf("none free names the consulted: %+v %v", a, err)
	}
}

func TestStatusLimits(t *testing.T) {
	req.Covers(t, "FR-ENERGY-005")
	limit := features.StatusLimits(time.Hour, []provenance.Family{
		{Source: access.Source{Family: "short"}, StaleAfter: time.Minute}, {Source: access.Source{Family: "none"}, NeverStale: true}})
	if limit("short") != time.Minute || limit("none") != time.Hour || limit("unknown") != 0 {
		t.Errorf("limits %v %v %v", limit("short"), limit("none"), limit("unknown"))
	}
}

func TestARoadParkingAnswerCountsItsScopeAsTheListKeepsIt(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "SEC-030")
	ctx := context.Background()
	f := &fake{parks: []parking.Site{{ID: "a", Family: "p1"}}, scope: parking.Scope{Sites: 7, WithoutOccupancy: 3}}
	a, err := service(f, nil).Parking(ctx, ownKey("commercial", allScopes, everything...), parking.Query{Road: "A7", Limit: 1})
	if err != nil || a.Scope == nil || *a.Scope != f.scope {
		t.Fatalf("scope %+v, %v", a.Scope, err)
	}
	// The pending family p2's sites are not counted; its reports are read
	// as the list reads them, each counted as none (withheld).
	if want := [][]string{{"p1"}, {"p1", "p2"}}; !reflect.DeepEqual(f.gotScope, want) || !slices.Equal(f.gotScopeWithheld, []string{"p2"}) {
		t.Errorf("scope read over %v, withheld %v", f.gotScope, f.gotScopeWithheld)
	}
	// Around a position there is no scope, and none is read.
	f.scopeCalls = 0
	if a, err = service(f, nil).Parking(ctx, ownKey("commercial", allScopes, everything...), parking.Query{}); err != nil || a.Scope != nil || f.scopeCalls != 0 {
		t.Errorf("around a position: %+v, %d reads, %v", a.Scope, f.scopeCalls, err)
	}
	// A key that may use the location-code points is credited with their
	// register on every road search, whatever the corridor found.
	f.reg = append(slices.Clone(register), access.Terms{Family: features.CorridorFamily, Domain: "places", UseClasses: all, Version: "v1"})
	f.gotProv = nil
	if a, err = service(f, nil).Parking(ctx, ownKey("commercial", allScopes, append(slices.Clone(everything), features.CorridorFamily)...), parking.Query{Road: "A7"}); err != nil ||
		!slices.Contains(f.gotProv[len(f.gotProv)-1], features.CorridorFamily) {
		t.Errorf("corridor credit: %v, %v", f.gotProv, err)
	}
	f.reg = nil
	f.scopeErr = errStore
	if _, err = service(f, nil).Parking(ctx, ownKey("commercial", allScopes, everything...), parking.Query{Road: "A7"}); !errors.Is(err, errStore) {
		t.Errorf("a failed count: %v", err)
	}
}

// Only the site's key reads the charging sites' page slugs in the overview's
// charging part; every other key reads none.
func TestOverviewChargingReadsSlugsForTheSiteAlone(t *testing.T) {
	for _, asSite := range []bool{false, true} {
		scopes := slices.Clone(allScopes)
		if asSite {
			scopes = append(scopes, access.ScopeSite)
		}
		f := &fake{place: berlin, sites: []energy.Site{site("e1")}}
		q := features.OverviewQuery{PlaceID: "pl-1", Needs: []features.Part{features.PartCharging}}
		if _, err := service(f, nil).Overview(context.Background(), key("commercial", scopes, everything...), q); err != nil || f.gotSlugs != asSite {
			t.Errorf("site %v: %v, slugs %v", asSite, err, f.gotSlugs)
		}
	}
}
