package httpapi_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/national"
	"github.com/mavrovde/viafrei-api/internal/domain/openinghours"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/runtime/logging"

	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/app/auth"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
)

// objectsFake holds the answers of the by-id and national reads.
type objectsFake struct {
	// sitePlaces is what ChargingSitePlaces names, its families appended
	// to the answer's; placesErr fails it; gotPlaces is the site asked.
	sitePlaces     energy.SiteContext
	sitePlacesFams []provenance.Family
	placesErr      error
	gotPlaces      *energy.Site
	fuel           energy.FuelStationPage
	fuelMeta       features.Answer[struct{}]
	gotID          string
	gotAge         time.Duration
	national       features.NationalAnswer
	affected       []transit.Affected
	page           catalogue.Page
	now            features.NowAnswer
	asked          []now.Topic
	gotPage        catalogue.Query
	gotLimit       int
	gotState       string
	coverage       places.Coverage
}

func (f *fakeFeatures) FuelStation(_ context.Context, _ access.Record, id string, held time.Duration) (energy.FuelStationPage, features.Answer[struct{}], error) {
	f.record(func() { f.objects.gotID, f.objects.gotAge = id, held })
	return f.objects.fuel, f.objects.fuelMeta, f.err
}

func (f *fakeFeatures) ChargingSite(_ context.Context, _ access.Record, id string, age time.Duration) (features.Answer[energy.Site], error) {
	f.record(func() { f.objects.gotID, f.objects.gotAge = id, age })
	return f.charging, f.err
}

func (f *fakeFeatures) ChargingSitePlaces(_ context.Context, _ access.Record, site energy.Site, fams []provenance.Family) (energy.SiteContext, []provenance.Family, error) {
	f.record(func() { f.objects.gotPlaces = &site })
	return f.objects.sitePlaces, append(slices.Clone(fams), f.objects.sitePlacesFams...), f.objects.placesErr
}

func TestFuelStationByID(t *testing.T) {
	yes := true
	f := everyAnswer()
	f.objects.fuel = energy.FuelStationPage{
		FuelStation: energy.FuelStation{ID: "fu:1", Name: sp("Tanke"), Family: "src-alpha-energy", Location: geo.Point{Lat: 52.5, Lon: 13.4},
			Hours:  openinghours.Hours{WholeDay: &yes},
			Prices: []energy.FuelPrice{{Product: "e10", Price: 1.789, ObservedAt: fixedNow.Add(-time.Minute)}, {Product: "diesel", Price: 1.659, ObservedAt: fixedNow.Add(-48 * time.Hour)}}},
		Address: energy.Address{Street: sp("Hauptstr."), HouseNumber: sp("1"), Postcode: sp("10115"), City: sp("Berlin")},
	}
	f.objects.fuelMeta = features.Answer[struct{}]{Families: []provenance.Family{fresh}, At: fixedNow}
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/fuel-options/fu:1", bearer)
	if w.Code != http.StatusOK || f.objects.gotID != "fu:1" {
		t.Fatalf("status %d, asked %q: %s", w.Code, f.objects.gotID, w.Body)
	}
	data, _ := decode(t, w)["data"].(map[string]any)
	addr, _ := data["address"].(map[string]any)
	prices, _ := data["prices"].([]any)
	if v, ok := data["slug"]; data["openingState"] != "open" || data["aroundTheClock"] != true || addr["place"] != "Berlin" || addr["number"] != "1" || len(prices) != 2 || !ok || v != nil {
		t.Fatalf("data %v", data)
	}
	if h, _ := data["openingHours"].(map[string]any); h["alwaysOpen"] != true || h["times"] != nil || h["text"] != nil || data["openUntil"] != nil {
		t.Errorf("hours around the clock: %v", data)
	}
	if p0, _ := prices[0].(map[string]any); p0["current"] != true {
		t.Errorf("a price a minute old is current: %v", p0)
	}
	if p1, _ := prices[1].(map[string]any); p1["current"] != false {
		t.Errorf("a price two days old is held, not current: %v", p1)
	}
	// A station its hours have shut is shown to the site with no price
	// (api#345), to every other key with its prices, as before.
	no := false
	f.objects.fuel.Hours = openinghours.Hours{WholeDay: &no, AsOf: &fixedNow, Times: []openinghours.OpeningTime{{Text: "Mo", Start: "08:00", End: "09:00"}}}
	data, _ = decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/fuel-options/fu:1", bearer))["data"].(map[string]any)
	if p, ok := data["prices"].([]any); data["openingState"] != "closed" || !ok || len(p) != 0 {
		t.Errorf("closed, the site: %v", data)
	}
	// fixedNow is Sunday, 29 March 2026: it opens on Monday at eight
	h, _ := data["openingHours"].(map[string]any)
	if data["opensAt"] != "2026-03-30T06:00:00Z" || data["openUntil"] != nil || h["alwaysOpen"] != false || h["text"] != "Mo 08:00-09:00" || h["publicHolidays"] != "not_stated" {
		t.Errorf("when it opens: %v", data)
	}
	// that it is not always open is no hours
	f.objects.fuel.Hours.Times = nil
	if none, _ := decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/fuel-options/fu:1", bearer))["data"].(map[string]any); none["openingHours"] != nil {
		t.Errorf("no hours: %v", none)
	}
	f.objects.fuel.Hours.Times = []openinghours.OpeningTime{{Text: "Mo", Start: "08:00", End: "09:00"}}
	// shut that Monday, and the next is Easter Monday, of which they say nothing
	f.objects.fuel.Hours.Exceptions = []string{"30.03.2026, 00:00:00 - 31.03.2026, 00:00:00: geschlossen"}
	data, _ = decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/fuel-options/fu:1", bearer))["data"].(map[string]any)
	h, _ = data["openingHours"].(map[string]any)
	if x, _ := h["exceptions"].([]any); data["opensAt"] != nil || len(x) != 1 || x[0].(map[string]any)["open"] != false || x[0].(map[string]any)["from"] != "2026-03-29T22:00:00Z" {
		t.Errorf("an exception: %v", data)
	}
	f.objects.fuel.Hours.Exceptions = nil
	data, _ = decode(t, do(t, featureHandlerAs(t, config.Defaults(), f, nil, noSiteScopes()), http.MethodGet, "/v1/fuel-options/fu:1", bearer))["data"].(map[string]any)
	if p, _ := data["prices"].([]any); data["openingState"] != "closed" || len(p) != 2 {
		t.Errorf("closed, a key without site: %v", data)
	}
	// Asked by its page slug: the slug is passed on, and the station's own
	// slug answered.
	f.objects.fuel.Slug = sp("tanke-berlin-hauptstr-1")
	data, _ = decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/fuel-options/tanke-berlin-hauptstr-1", bearer))["data"].(map[string]any)
	if f.objects.gotID != "tanke-berlin-hauptstr-1" || data["slug"] != "tanke-berlin-hauptstr-1" {
		t.Errorf("by slug: asked %q, %v", f.objects.gotID, data)
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: energy.ErrNotFound}, nil), http.MethodGet, "/v1/fuel-options/nope", bearer), 404, "not-found")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/fuel-options/a%20b", bearer), 400, "invalid-parameter")
}

func TestChargingSiteByID(t *testing.T) {
	f := everyAnswer()
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/charging-options/cs-01-0000", bearer)
	if w.Code != http.StatusOK || f.objects.gotID != "cs-01-0000" || f.objects.gotAge != config.Defaults().Charging.StatusMaxAge {
		t.Fatalf("status %d, asked %q %v: %s", w.Code, f.objects.gotID, f.objects.gotAge, w.Body)
	}
	data, _ := decode(t, w)["data"].(map[string]any)
	if data["id"] != "cs-01-0000" || data["distanceM"] != 0.0 {
		t.Fatalf("data %v", data)
	}
	// The page slug, the published address and each point's plugs, named
	// once in the answer's language with the point's power.
	kw := 150.0
	f.charging.Items[0].Slug = sp("tanke-koeln-ludwigstr-6")
	f.charging.Items[0].Address = energy.Address{Street: sp("Ludwigstr."), HouseNumber: sp("6"), City: sp("Köln")}
	f.charging.Items[0].Points = []energy.ChargePoint{{ID: "p1", MaxPowerKw: &kw, ConnectorTypes: []string{"iec62196T2COMBO", "IEC62196T2COMBO", "iec62196T2"}}, {ID: "p2"}}
	w = do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/charging-options/tanke-koeln-ludwigstr-6?lang=de", bearer)
	data, _ = decode(t, w)["data"].(map[string]any)
	addr, _ := data["address"].(map[string]any)
	pts, _ := data["chargePoints"].([]any)
	if f.objects.gotID != "tanke-koeln-ludwigstr-6" || data["slug"] != "tanke-koeln-ludwigstr-6" || addr["street"] != "Ludwigstr." || addr["number"] != "6" ||
		addr["postcode"] != nil || addr["city"] != "Köln" || len(pts) != 2 {
		t.Fatalf("asked %q, data %v", f.objects.gotID, data)
	}
	p0, _ := pts[0].(map[string]any)
	p1, _ := pts[1].(map[string]any)
	if got := fmt.Sprint(p0["connectors"]); got != "[map[count:1 powerKw:150 type:CCS2] map[count:1 powerKw:150 type:Typ 2]]" {
		t.Errorf("plugs %s", got)
	}
	if got := fmt.Sprint(p1["connectors"]); got != "[]" {
		t.Errorf("no plugs %s", got)
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: energy.ErrNotFound}, nil), http.MethodGet, "/v1/charging-options/nope", bearer), 404, "not-found")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: energy.ErrGone}, nil), http.MethodGet, "/v1/charging-options/tanke-alt", bearer), 410, "gone")
	if data["town"] != nil || data["nearestExit"] != nil || f.objects.gotPlaces == nil || f.objects.gotPlaces.ID != f.charging.Items[0].ID {
		t.Fatalf("no places: %v, asked %+v", data, f.objects.gotPlaces)
	}
	// The places the page names beside the site, each family they came
	// from credited after the site's own.
	no, slug := "25", "koeln"
	f.objects.sitePlaces = energy.SiteContext{
		Town: &energy.SiteTown{AGS: "05315000", Name: "Köln", Slug: &slug},
		Exit: &energy.SiteExit{Road: "A3", JunctionNo: &no, Name: "Köln-Mülheim", DistanceM: 1200},
	}
	f.objects.sitePlacesFams = []provenance.Family{{Source: access.Source{Family: "bast_lcl", AttributionText: "BASt", Licence: "dl-de/by-2-0", LicenceURL: "https://www.govdata.de/dl-de/by-2-0"}}}
	w = do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/charging-options/cs-01-0000", bearer)
	body := decode(t, w)
	data, _ = body["data"].(map[string]any)
	if got := fmt.Sprint(data["town"], data["nearestExit"]); w.Code != http.StatusOK ||
		got != "map[ags:05315000 name:Köln slug:koeln] map[distanceM:1200 junctionNo:25 name:Köln-Mülheim road:A3 slug:exit-25-koeln-muelheim]" {
		t.Fatalf("places: %d %s", w.Code, got)
	}
	if meta := fmt.Sprint(body["meta"]); !strings.Contains(meta, "bast_lcl") {
		t.Errorf("the exit's family is not credited: %s", meta)
	}
	f.objects.placesErr = errors.New("places")
	if w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/charging-options/cs-01-0000", bearer); w.Code < 500 {
		t.Errorf("a failed places read: %d", w.Code)
	}
	f.objects.placesErr, f.objects.sitePlaces, f.objects.sitePlacesFams = nil, energy.SiteContext{}, nil
	// A site's id is its family and the provider's key, as the list answers
	// it: a key holds a comma (a position), a space, an umlaut or a sign.
	for _, id := range []string{"bnetza_lsr:54.323293,10.122765:1a6a82f4cba3", "afir_x:Lade (Süd) & Co@1+2"} {
		f := everyAnswer()
		w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/charging-options/"+url.PathEscape(id), bearer)
		if w.Code != http.StatusOK || f.objects.gotID != id {
			t.Errorf("%q: status %d, asked %q: %s", id, w.Code, f.objects.gotID, w.Body)
		}
	}
	for _, bad := range []string{"a%0Ab", "a%FFb", "a%C2%85b"} { // a C0 control, a byte that is no UTF-8, a C1 control
		f := everyAnswer()
		assertProblem(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/charging-options/"+bad, bearer), 400, "invalid-parameter")
		if f.objects.gotID != "" {
			t.Errorf("%s reached the store as %q", bad, f.objects.gotID)
		}
	}
}

type pressureFake bool

func (p pressureFake) Saturated() bool { return bool(p) }

// ExpectedWait is 500 ms a tier, and 7 ms more for a caller with a key.
func (p pressureFake) ExpectedWait(c admission.Caller) time.Duration {
	if !p {
		return 0
	}
	w := time.Duration(c.Tier+1) * 500 * time.Millisecond
	if c.Key != "" {
		w += 7 * time.Millisecond
	}
	return w
}

// The wait is the presented key's own: its plan's tier; the standard tier's
// without a key or with one that cannot be checked, which is never refused.
func TestPressureStatesTheWaitOfTheKeysTier(t *testing.T) {
	keyed := func(tier string) *fakeAuth {
		p := principal("consumer")
		p.Key.Plan.Tier = tier
		return &fakeAuth{p: p}
	}
	for _, c := range []struct {
		name string
		auth httpapi.Authenticator
		h    http.Header
		want float64
		logs bool
	}{
		{"a critical key", keyed("critical"), bearer, 507, false},
		{"a standard key", keyed("standard"), bearer, 1007, false},
		{"a bulk key", keyed("bulk"), bearer, 1507, false},
		{"a key in its own header", keyed("critical"), http.Header{"X-Api-Key": {"x"}}, 507, false},
		{"no key", keyed("critical"), nil, 1000, false},
		{"a key that is not valid", &fakeAuth{err: access.ErrInvalid}, bearer, 1000, false},
		{"an address with too many failed checks", &fakeAuth{err: auth.ErrLimited}, bearer, 1000, false},
		{"a store that does not answer", &fakeAuth{err: fmt.Errorf("%w: store down", auth.ErrUnavailable)}, bearer, 1000, true},
		{"keyed operations off", nil, bearer, 1000, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var log bytes.Buffer
			h, err := httpapi.NewHandler(httpapi.Deps{Config: config.Defaults(), ContractVersion: "0.1", Now: func() time.Time { return fixedNow }, Auth: c.auth, Pressure: pressureFake(true), Logger: logging.New(config.Log{Level: "warn", Format: "json"}, &log)})
			if err != nil {
				t.Fatal(err)
			}
			w := do(t, h, http.MethodGet, "/v1/pressure", c.h)
			data, _ := decode(t, w)["data"].(map[string]any)
			if w.Code != http.StatusOK || data["expectedWaitMs"] != c.want {
				t.Errorf("%d %v, want %v ms", w.Code, data, c.want)
			}
			if told := strings.Contains(log.String(), "store down"); told != c.logs || (!c.logs && log.Len() > 0) {
				t.Errorf("logged %q", log.String())
			}
		})
	}
}

func TestPressureSaysOneWord(t *testing.T) {
	for _, c := range []struct {
		p    httpapi.Pressure
		want string
		wait float64
	}{{nil, "ok", 0}, {pressureFake(false), "ok", 0}, {pressureFake(true), "saturated", 1000}} {
		h, err := httpapi.NewHandler(httpapi.Deps{Config: config.Defaults(), ContractVersion: "0.1", Now: func() time.Time { return fixedNow }, Pressure: c.p})
		if err != nil {
			t.Fatal(err)
		}
		w := do(t, h, http.MethodGet, "/v1/pressure", nil)
		data, _ := decode(t, w)["data"].(map[string]any)
		if w.Code != http.StatusOK || data["state"] != c.want || data["expectedWaitMs"] != c.wait || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%v: %d %v %q", c.p, w.Code, data, w.Header().Get("Cache-Control"))
		}
	}
}

func (f *fakeFeatures) National(_ context.Context, _ access.Record, window time.Duration) (features.NationalAnswer, error) {
	f.record(func() { f.objects.gotAge = window })
	return f.objects.national, f.err
}

func TestNationalSummarySortsTheSections(t *testing.T) {
	two, late := 2, 5
	low, mid, delay := 1.599, 1.689, 240.0
	name, city, slug := "Bayern", "Köln", "koeln"
	f := everyAnswer()
	f.objects.national = features.NationalAnswer{Rows: []national.Row{
		{Section: national.SectionSituations, Key: "closure", Family: "r", N: 3, M: &two},
		{Section: national.SectionStates, Key: "09", Family: "r", N: 1},
		{Section: national.SectionFuel, Key: "e10", Family: "f", N: 4, Low: &low, Mid: &mid},
		{Section: national.SectionCharging, Key: "c", Family: "c", N: 2, M: &two},
		{Section: national.SectionCharging, Key: energy.RegisterFamily, Family: energy.RegisterFamily, N: 9, M: &two},
		{Section: national.SectionParking, Key: "truck", Family: "p", N: 7, M: &late},
		{Section: national.SectionFacilities, Key: "elevator/inactive", Family: "t", N: 2, M: &two},
		{Section: national.SectionPunctuality, Key: "land:09", Name: &name, Family: "t", N: 40, M: &late, Mid: &delay},
		{Section: national.SectionPunctuality, Key: "city:05315", Name: &city, Family: "t", N: 12, Slug: &slug},
		{Section: national.SectionWarnings, Key: "2", Family: "w", N: 6, M: &two},
		{Section: "other", Key: "x", Family: "x"},
	}, Meta: features.Answer[struct{}]{Families: []provenance.Family{fresh}, At: fixedNow}}
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/germany", bearer)
	if w.Code != http.StatusOK || f.objects.gotAge != config.Defaults().Fuel.PriceFresh {
		t.Fatalf("status %d window %v: %s", w.Code, f.objects.gotAge, w.Body)
	}
	data, _ := decode(t, w)["data"].(map[string]any)
	for k, n := range map[string]int{"situations": 1, "states": 1, "fuel": 1, "charging": 2, "parking": 1, "facilities": 1, "punctuality": 2, "warnings": 1} {
		if l, _ := data[k].([]any); len(l) != n {
			t.Errorf("%s: %v", k, data[k])
		}
	}
	fac := data["facilities"].([]any)[0].(map[string]any)
	pun := data["punctuality"].([]any)[0].(map[string]any)
	fuel := data["fuel"].([]any)[0].(map[string]any)
	if fac["kind"] != "elevator" || fac["state"] != "inactive" || pun["level"] != "land" || pun["code"] != "09" || pun["late"] != 5.0 || fuel["cheapestEur"] != 1.599 {
		t.Errorf("fields: %v %v %v", fac, pun, fuel)
	}
	// The Ladesäulenregister is a register; a live source is none.
	if ch := data["charging"].([]any); ch[0].(map[string]any)["register"] != false || ch[1].(map[string]any)["register"] != true {
		t.Errorf("register: %v", ch)
	}
	// A kreisfreie Stadt's row names its place slug; every other row null.
	if cit := data["punctuality"].([]any)[1].(map[string]any); cit["level"] != "city" || cit["slug"] != "koeln" {
		t.Errorf("city row: %v", cit)
	}
	if v, ok := pun["slug"]; !ok || v != nil {
		t.Errorf("Land row slug: %v %v", v, ok)
	}
	// The motorway share is a situation row's alone, the spaces a parking
	// row's alone: null on every other row.
	sit := data["situations"].([]any)[0].(map[string]any)
	sta := data["states"].([]any)[0].(map[string]any)
	par := data["parking"].([]any)[0].(map[string]any)
	if sit["onMotorways"] != 2.0 || sit["spaces"] != nil || sta["onMotorways"] != nil || sta["spaces"] != nil || par["spaces"] != 5.0 || par["onMotorways"] != nil {
		t.Errorf("motorways and spaces: %v %v %v", sit, sta, par)
	}
	f.objects.national = features.NationalAnswer{Rows: []national.Row{{Section: national.SectionFuel, Key: "e5", Family: "f"}, {Section: national.SectionCharging, Family: "c"}}, Meta: f.objects.national.Meta}
	w = do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/germany", bearer)
	data, _ = decode(t, w)["data"].(map[string]any)
	if fu := data["fuel"].([]any)[0].(map[string]any); fu["cheapestEur"] != 0.0 || data["charging"].([]any)[0].(map[string]any)["chargePoints"] != 0.0 {
		t.Errorf("a missing figure reads 0: %v", data)
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: access.ErrNonePermitted}, nil), http.MethodGet, "/v1/germany", bearer), 403, "source-not-permitted")
}

func (f *fakeFeatures) AffectedStations(_ context.Context, _ access.Record, limit int, state string) ([]transit.Affected, features.Answer[struct{}], error) {
	f.record(func() { f.objects.gotState = state })
	f.record(func() { f.objects.gotLimit = limit })
	return f.objects.affected, f.objects.fuelMeta, f.err
}

func (f *fakeFeatures) CataloguePage(_ context.Context, key access.Record, q catalogue.Query) (catalogue.Page, features.Answer[struct{}], error) {
	f.record(func() { f.objects.gotPage = q })
	if q.Kind == catalogue.Charging && !key.Plan.Has("energy") {
		return catalogue.Page{}, features.Answer[struct{}]{}, features.ErrScopeDenied
	}
	return f.objects.page, f.objects.fuelMeta, f.err
}

// TestCatalogueListsOneKindByCursor: the page of a kind with its total, a
// cursor to the next page, null instants kept; an unknown kind, a limit
// past the most, a cursor that is no number, a negative place floor and a
// place floor on another kind are refused.
func TestCatalogueListsOneKindByCursor(t *testing.T) {
	f := everyAnswer()
	at := fixedNow
	f.objects.page = catalogue.Page{Total: 3, HasMore: true, Items: []catalogue.Entry{{Slug: "aachen-hbf", LastModified: &at, Land: sp("Nordrhein-Westfalen"), Municipality: sp("05334002")}, {Slug: "koeln-hbf"}}}
	f.objects.fuelMeta = features.Answer[struct{}]{Families: []provenance.Family{fresh}, At: fixedNow}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/catalogue/stations?limit=2", bearer)
	if w.Code != http.StatusOK || f.objects.gotPage != (catalogue.Query{Kind: catalogue.Stations, Limit: 2}) {
		t.Fatalf("status %d query %+v: %s", w.Code, f.objects.gotPage, w.Body)
	}
	body := decode(t, w)
	data := body["data"].(map[string]any)
	items := data["items"].([]any)
	if data["kind"] != "stations" || data["total"] != 3.0 || len(items) != 2 || items[0].(map[string]any)["slug"] != "aachen-hbf" ||
		items[1].(map[string]any)["lastModified"] != nil || items[0].(map[string]any)["land"] != "Nordrhein-Westfalen" ||
		items[0].(map[string]any)["municipalityCode"] != "05334002" || items[1].(map[string]any)["land"] != nil {
		t.Errorf("data %v", data)
	}
	if p := body["meta"].(map[string]any)["page"].(map[string]any); p["nextCursor"] != "2" || p["hasMore"] != true {
		t.Errorf("page %v", p)
	}
	if do(t, h, http.MethodGet, "/v1/catalogue/stations?cursor=2", bearer); f.objects.gotPage != (catalogue.Query{Kind: catalogue.Stations, Limit: 1000, Offset: 2}) {
		t.Errorf("cursor %+v", f.objects.gotPage)
	}
	// The place floor: 10,000 when not asked, the asked one (0 too).
	for path, floor := range map[string]int{"/v1/catalogue/places": catalogue.PlacesMinPopulation, "/v1/catalogue/places?min_population=0": 0, "/v1/catalogue/places?min_population=50000": 50000} {
		if w := do(t, h, http.MethodGet, path, bearer); w.Code != http.StatusOK || f.objects.gotPage != (catalogue.Query{Kind: catalogue.Places, Limit: 1000, MinPopulation: floor}) {
			t.Errorf("%s: %d %+v", path, w.Code, f.objects.gotPage)
		}
	}
	assertProblem(t, do(t, h, http.MethodGet, "/v1/catalogue/stations?min_population=10000", bearer), 400, "invalid-parameter")
	for _, path := range []string{"/v1/catalogue/junctions", "/v1/catalogue/stations?limit=50001", "/v1/catalogue/stations?cursor=x", "/v1/catalogue/places?min_population=-1", "/v1/catalogue/roads?min_population=0"} {
		if w := do(t, h, http.MethodGet, path, bearer); w.Code != http.StatusUnprocessableEntity && w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	// A station the OpenStreetMap match alone decided names OpenStreetMap
	// among its ODbL databases, and the page states the offer once, in the
	// language asked; a page naming none has no offer.
	if v, ok := data["odblOffer"]; !ok || v != nil || len(items[0].(map[string]any)["odblDatabases"].([]any)) != 0 {
		t.Errorf("no OSM-decided entry: %v", data)
	}
	f.objects.page.Items[1].OSMDecided = true
	for lang, want := range map[string]string{"de": "Kontakt im Impressum.", "en": "contact in the Impressum."} {
		data = decode(t, do(t, h, http.MethodGet, "/v1/catalogue/stations?lang="+lang, bearer))["data"].(map[string]any)
		items = data["items"].([]any)
		dbs := items[1].(map[string]any)["odblDatabases"].([]any)
		offer, _ := data["odblOffer"].(string)
		if len(dbs) != 1 || dbs[0] != "OpenStreetMap" || len(items[0].(map[string]any)["odblDatabases"].([]any)) != 0 || !strings.HasSuffix(offer, want) {
			t.Errorf("%s: %v %q", lang, dbs, offer)
		}
	}
	f.err = errors.New("boom")
	if w := do(t, h, http.MethodGet, "/v1/catalogue/roads", bearer); w.Code < 500 {
		t.Errorf("a read error: %d", w.Code)
	}
	f.err = features.ErrScopeDenied
	assertProblem(t, do(t, h, http.MethodGet, "/v1/catalogue/charging", bearer), 403, "scope-denied")
}

func (f *fakeFeatures) Now(_ context.Context, _ access.Record, topics []now.Topic) (features.NowAnswer, error) {
	f.record(func() { f.objects.asked = topics })
	return f.objects.now, f.err
}

// TestGermanyNowAnswersEachTileOnItsOwn: the asked tiles only, each with
// its outcome, age and credits; figures only on an ok tile (an ok station
// tile with its stations); a Land's age, a city's none; an unknown tile
// refused; a read error a 5xx; the reads' scope refusal a 403 (the
// operation's own scope check comes first, in the server's operation
// table).
func TestGermanyNowAnswersEachTileOnItsOwn(t *testing.T) {
	f := everyAnswer()
	seenAt := fixedNow.Add(-2 * time.Minute)
	nine := 9
	berlin, slug := "Berlin", "berlin"
	land := now.Seen{At: seenAt, StaleAfter: 15 * time.Minute}
	f.objects.now = features.NowAnswer{Meta: features.Answer[struct{}]{Families: []provenance.Family{fresh}, At: fixedNow}, Tiles: []features.NowTile{
		{Topic: now.Punctuality, Outcome: now.OutcomeOK, Cadence: time.Minute, Seen: land, Sources: []string{"tripupdates"}, Missing: []string{},
			Punctuality: &now.PunctualityFigures{Reporting: 1, Trips: &nine, Stops: 4,
				Lands:  []now.Area{{Code: "11", Observed: 9, Late: 1, SharePct: 11, Seen: &land}, {Code: "04", Untimed: 5, Withheld: "untimed", Seen: &now.Seen{StaleAfter: 15 * time.Minute}}},
				Cities: []now.Area{{Code: "11000", Name: &berlin, Observed: 9, Slug: &slug}}}},
		{Topic: now.Station, Outcome: now.OutcomeUnavailable, Cadence: time.Minute, Seen: now.Seen{StaleAfter: 15 * time.Minute}, Sources: []string{}, Missing: []string{"delfi_static"},
			Stations: &now.StationFigures{}},
	}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/germany/now?needs=punctuality,station", bearer)
	if w.Code != http.StatusOK || len(f.objects.asked) != 2 {
		t.Fatalf("status %d asked %v: %s", w.Code, f.objects.asked, w.Body)
	}
	topics := decode(t, w)["data"].(map[string]any)["topics"].(map[string]any)
	p := topics["punctuality"].(map[string]any)
	if p["outcome"] != "ok" || p["cadenceSeconds"] != 60.0 || p["seen"].(map[string]any)["ageS"] != 120.0 || p["seen"].(map[string]any)["stale"] != false {
		t.Errorf("punctuality %v", p)
	}
	fig := p["figures"].(map[string]any)
	lands, cities := fig["lands"].([]any), fig["cities"].([]any)
	if fig["windowMinutes"] != 30.0 || fig["trips"] != 9.0 || len(lands) != 2 || lands[1].(map[string]any)["withheld"] != "untimed" ||
		lands[1].(map[string]any)["seen"].(map[string]any)["stale"] != true || lands[0].(map[string]any)["withheld"] != nil {
		t.Errorf("figures %v", fig)
	}
	if c := cities[0].(map[string]any); c["slug"] != "berlin" || c["seen"] != nil || c["name"] != "Berlin" {
		t.Errorf("city %v", c)
	}
	st := topics["station"].(map[string]any)
	if _, has := st["figures"]; has || st["outcome"] != "unavailable" || st["seen"].(map[string]any)["at"] != nil || len(st["missingSources"].([]any)) != 1 {
		t.Errorf("station %v", st)
	}
	if do(t, h, http.MethodGet, "/v1/germany/now?needs=station", bearer); len(f.objects.asked) != 1 || f.objects.asked[0] != now.Station {
		t.Errorf("asked %v", f.objects.asked)
	}
	if do(t, h, http.MethodGet, "/v1/germany/now", bearer); len(f.objects.asked) != 4 {
		t.Errorf("by default %v", f.objects.asked)
	}
	if w := do(t, h, http.MethodGet, "/v1/germany/now?needs=fuel", bearer); w.Code != http.StatusUnprocessableEntity && w.Code != http.StatusBadRequest {
		t.Errorf("fuel: %d", w.Code)
	}
	hbf, typical := "berlin-hbf", 4
	f.objects.now.Tiles = []features.NowTile{{Topic: now.Station, Outcome: now.OutcomeOK, Cadence: time.Minute, Seen: land, Sources: []string{"tripupdates", "db_stada"}, Missing: []string{},
		Stations: &now.StationFigures{Reporting: 1, Stations: []now.MainStation{
			{Dhid: "de:11000:900003201", Name: "Berlin Hbf", Observed: 20, Late: 5, SharePct: 25, TypicalDelayMin: &typical, StopsKnown: 12, Slug: &hbf},
			{Dhid: "de:02000:10950", Name: "Hamburg Hbf", Untimed: 9, Withheld: "untimed"}}}}}
	st = decode(t, do(t, h, http.MethodGet, "/v1/germany/now?needs=station", bearer))["data"].(map[string]any)["topics"].(map[string]any)["station"].(map[string]any)
	sf, _ := st["figures"].(map[string]any)
	if st["outcome"] != "ok" || sf == nil || sf["reporting"] != 1.0 || sf["windowMinutes"] != 30.0 {
		t.Fatalf("an ok station tile %v", st)
	}
	b, hh := sf["stations"].([]any)[0].(map[string]any), sf["stations"].([]any)[1].(map[string]any)
	if b["slug"] != "berlin-hbf" || b["sharePct"] != 25.0 || b["typicalDelayMin"] != 4.0 || b["stopsKnown"] != 12.0 || b["withheld"] != nil ||
		hh["withheld"] != "untimed" || hh["slug"] != nil || hh["typicalDelayMin"] != nil {
		t.Errorf("stations %v", sf["stations"])
	}
	f.err = errors.New("boom")
	if w := do(t, h, http.MethodGet, "/v1/germany/now", bearer); w.Code < 500 {
		t.Errorf("a read error: %d", w.Code)
	}
	f.err = features.ErrScopeDenied
	assertProblem(t, do(t, h, http.MethodGet, "/v1/germany/now", bearer), 403, "scope-denied")
}

// TestGermanyNowAnswersTheReports: each ranked report with its words, its
// place and exit pages, its direction and point when the publisher gives
// them, its age and its credits; times in UTC.
func TestGermanyNowAnswersTheReports(t *testing.T) {
	f := everyAnswer()
	berlin := time.FixedZone("Berlin", 3600)
	since, seen := fixedNow.Add(-time.Hour).In(berlin), fixedNow.Add(-time.Minute)
	road, what, slug, lat, lon, delay := "A1", "Sperrung", "exit-1-holz", 50.5, 7.25, 600
	f.objects.now = features.NowAnswer{Meta: features.Answer[struct{}]{Families: []provenance.Family{fresh}, At: fixedNow}, Tiles: []features.NowTile{
		{Topic: now.Reports, Outcome: now.OutcomeOK, Cadence: time.Minute, Seen: now.Seen{At: seen, StaleAfter: 30 * time.Minute},
			Sources: []string{"autobahn", "bast_lcl"}, Missing: []string{}, Reports: &now.ReportsFigures{Items: []now.Report{
				{Rank: 1, Kind: "closure", What: &what, WhatVerbatim: "A1 Sperrung", Road: &road,
					Place:     now.Place{Kind: now.PlaceJunction, Name: &what, ExitSlugs: []*string{&slug, nil}},
					Direction: &now.Direction{From: "Nord", To: "Süd"}, Since: &since, DelayS: &delay,
					Seen: now.Seen{At: seen, StaleAfter: 30 * time.Minute}, Family: "autobahn", Also: []string{"nms_events"}, Lat: &lat, Lon: &lon},
				{Rank: 2, Kind: "jam", WhatVerbatim: "Stau", Place: now.Place{Kind: now.PlaceNone, ExitSlugs: []*string{}},
					Seen: now.Seen{At: seen, StaleAfter: 30 * time.Minute}, Family: "nms_events", Also: []string{}},
			}}},
	}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/germany/now?needs=reports", bearer)
	if w.Code != http.StatusOK || len(f.objects.asked) != 1 || f.objects.asked[0] != now.Reports {
		t.Fatalf("status %d asked %v: %s", w.Code, f.objects.asked, w.Body)
	}
	tile := decode(t, w)["data"].(map[string]any)["topics"].(map[string]any)["reports"].(map[string]any)
	items := tile["figures"].(map[string]any)["items"].([]any)
	first, second := items[0].(map[string]any), items[1].(map[string]any)
	place := first["place"].(map[string]any)
	slugs := place["exitSlugs"].([]any)
	if tile["outcome"] != "ok" || len(items) != 2 || first["rank"] != 1.0 || first["what"] != "Sperrung" || first["delaySeconds"] != 600.0 ||
		first["since"] != "2026-03-29T00:30:00Z" || first["until"] != nil || first["direction"].(map[string]any)["to"] != "Süd" ||
		first["location"].(map[string]any)["lat"] != 50.5 || first["alsoSourceFamilies"].([]any)[0] != "nms_events" ||
		first["seen"].(map[string]any)["ageS"] != 60.0 || place["kind"] != "junction" || len(slugs) != 2 || slugs[0] != "exit-1-holz" || slugs[1] != nil {
		t.Errorf("first %v", first)
	}
	if second["direction"] != nil || second["location"] != nil || second["what"] != nil || len(second["alsoSourceFamilies"].([]any)) != 0 {
		t.Errorf("second %v", second)
	}
}

// TestGermanyNowAnswersTheJams: each city's count and place, the longest
// jams with their words, queue, delay and credits; times in UTC.
func TestGermanyNowAnswersTheJams(t *testing.T) {
	f := everyAnswer()
	since := fixedNow.Add(-time.Hour).In(time.FixedZone("Berlin", 3600))
	place, text, toward, queue, delay := "86276", "A100 Stau Richtung Wedding", "Wedding", 2.5, 300
	f.objects.now = features.NowAnswer{Meta: features.Answer[struct{}]{Families: []provenance.Family{fresh}, At: fixedNow}, Tiles: []features.NowTile{
		{Topic: now.Jams, Outcome: now.OutcomeOK, Cadence: time.Minute, Seen: now.Seen{At: fixedNow, StaleAfter: 30 * time.Minute},
			Sources: []string{"nms_events", "bkg_gvisys"}, Missing: []string{}, Jams: &now.JamsFigures{Current: true, RVWD: true,
				Cities: []now.JamCityCount{{Key: "berlin", PlaceID: &place, Count: 1}},
				Longest: []now.JamShown{
					{City: "berlin", Line: now.JamLine{Police: true, Family: "nms_events", Roads: []string{"A100"}, Where: text, Text: &text, Since: &since,
						DistanceM: 900, Direction: &toward, QueueKm: &queue, DelayS: &delay, Also: []string{"traffic_bw"}}},
					{City: "berlin", Line: now.JamLine{Family: "autobahn", Roads: []string{"A10"}, Where: "A10"}},
				}}},
	}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/germany/now?needs=jams", bearer)
	if w.Code != http.StatusOK || len(f.objects.asked) != 1 || f.objects.asked[0] != now.Jams {
		t.Fatalf("status %d asked %v: %s", w.Code, f.objects.asked, w.Body)
	}
	fig := decode(t, w)["data"].(map[string]any)["topics"].(map[string]any)["jams"].(map[string]any)["figures"].(map[string]any)
	city := fig["cities"].([]any)[0].(map[string]any)
	longest := fig["longest"].([]any)
	police, warning := longest[0].(map[string]any), longest[1].(map[string]any)
	if fig["current"] != true || fig["radiusKm"] != 25.0 || fig["rvwd"] != true || city["placeId"] != "86276" || city["count"] != 1.0 ||
		police["origin"] != "police" || police["since"] != "2026-03-29T00:30:00Z" || police["queueKm"] != 2.5 || police["direction"] != "Wedding" ||
		police["alsoSourceFamilies"].([]any)[0] != "traffic_bw" || warning["origin"] != "autobahn" || warning["text"] != nil ||
		len(warning["alsoSourceFamilies"].([]any)) != 0 || warning["since"] != nil {
		t.Errorf("%v", fig)
	}
}

func TestAffectedStationsAreRanked(t *testing.T) {
	f := everyAnswer()
	slug, display := "koeln-hbf", "Köln Hbf"
	f.objects.affected = []transit.Affected{{Station: transit.Station{ID: "st:1", Name: "Köln Hbf Bstg", Modes: []transit.Mode{"rail"}, Family: "t"}, Cancelled: 2, Late: 3, Alerts: 1, LiftsOut: 4, Families: []string{"t", "rt"}, Slug: &slug, DisplayName: &display},
		{Station: transit.Station{ID: "st:2", Name: "Halt", Family: "t"}}}
	f.objects.fuelMeta = features.Answer[struct{}]{Families: []provenance.Family{fresh}, At: fixedNow}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/affected-stations", bearer)
	if w.Code != http.StatusOK || f.objects.gotLimit != 10 {
		t.Fatalf("status %d limit %d: %s", w.Code, f.objects.gotLimit, w.Body)
	}
	data, _ := decode(t, w)["data"].([]any)
	if len(data) != 2 {
		t.Fatalf("data %v", data)
	}
	if s := data[0].(map[string]any); s["id"] != "st:1" || s["cancelled"] != 2.0 || s["late"] != 3.0 || s["alerts"] != 1.0 || s["liftsOut"] != 4.0 || s["slug"] != "koeln-hbf" || s["displayName"] != "Köln Hbf" {
		t.Errorf("station %v", s)
	}
	// viafrei-web#100: each row names its families; none is an empty list.
	if f0, _ := data[0].(map[string]any)["families"].([]any); len(f0) != 2 || f0[0] != "t" || f0[1] != "rt" {
		t.Errorf("families %v", data[0])
	}
	if f1, ok := data[1].(map[string]any)["families"].([]any); !ok || len(f1) != 0 {
		t.Errorf("no families %v", data[1])
	}
	// A stop the register holds no station of: both null, never left out.
	if s := data[1].(map[string]any); s["slug"] != nil || s["displayName"] != nil || len(s) < 3 {
		t.Errorf("unregistered %v", s)
	} else if _, ok := s["slug"]; !ok {
		t.Errorf("slug left out: %v", s)
	}
	if w := do(t, h, http.MethodGet, "/v1/affected-stations?limit=3", bearer); w.Code != http.StatusOK || f.objects.gotLimit != 3 || f.objects.gotState != "" {
		t.Errorf("limit 3: %d %d %q", w.Code, f.objects.gotLimit, f.objects.gotState)
	}
	// viafrei-web#100: a Land's own stations, by its two-digit key.
	if w := do(t, h, http.MethodGet, "/v1/affected-stations?limit=5&state=03", bearer); w.Code != http.StatusOK || f.objects.gotLimit != 5 || f.objects.gotState != "03" {
		t.Errorf("state 03: %d %d %q", w.Code, f.objects.gotLimit, f.objects.gotState)
	}
	for _, bad := range []string{"3", "033", "de", "00", "17"} {
		if w := do(t, h, http.MethodGet, "/v1/affected-stations?state="+bad, bearer); w.Code != http.StatusBadRequest {
			t.Errorf("state %q: %d, want 400", bad, w.Code)
		}
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: access.ErrNonePermitted}, nil), http.MethodGet, "/v1/affected-stations", bearer), 403, "source-not-permitted")
}

func (f *fakeFeatures) PlacesCoverage(context.Context, access.Record) (places.Coverage, features.Answer[struct{}], error) {
	return f.objects.coverage, f.objects.fuelMeta, f.err
}

func TestPlacesCoverageNamesKindsLandsAndAddresses(t *testing.T) {
	f := everyAnswer()
	at := fixedNow.Add(-time.Hour).In(time.FixedZone("x", 3600))
	berlin := "Berlin"
	loaded := time.Date(2026, 3, 28, 2, 0, 0, 0, time.FixedZone("x", 3600))
	f.objects.coverage = places.Coverage{
		Kinds:     []places.KindCount{{Family: "g", Kind: "city", Rows: 3, EnglishNames: 1, NewestLoad: &loaded}, {Family: "g", Kind: "junction", Rows: 2}},
		Lands:     []places.Land{{Code: "05", Name: "Nordrhein-Westfalen", Family: "b"}},
		Addresses: []places.AddressLand{{Land: &berlin, DataAsOf: &at, Family: "o"}, {Family: "o"}},
	}
	f.objects.fuelMeta = features.Answer[struct{}]{Families: []provenance.Family{fresh}, At: fixedNow}
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/places/coverage", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	data, _ := decode(t, w)["data"].(map[string]any)
	kinds, lands, addrs := data["kinds"].([]any), data["lands"].([]any), data["addresses"].([]any)
	if len(kinds) != 2 || len(lands) != 1 || len(addrs) != 2 || addrs[1].(map[string]any)["land"] != nil {
		t.Fatalf("data %v", data)
	}
	if k := kinds[0].(map[string]any); k["englishNames"] != 1.0 || k["sourceFamily"] != "g" || k["newestLoad"] != "2026-03-28T01:00:00Z" || kinds[1].(map[string]any)["newestLoad"] != nil {
		t.Errorf("kinds %v", kinds)
	}
	if addrs[0].(map[string]any)["land"] != "Berlin" || lands[0].(map[string]any)["code"] != "05" {
		t.Errorf("lands %v addresses %v", lands, addrs)
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: access.ErrNonePermitted}, nil), http.MethodGet, "/v1/places/coverage", bearer), 403, "source-not-permitted")
}

func TestTheObjectOperationsAreSwitchedOffWithTheFeatures(t *testing.T) {
	off := featureHandler(t, config.Defaults(), nil, nil)
	for _, target := range []string{"/v1/germany", "/v1/affected-stations", "/v1/places/coverage",
		"/v1/fuel-options/00000000-0000-4000-8000-000000000002", "/v1/charging-options/charge_alpha:cs-01-0002"} {
		assertProblem(t, do(t, off, http.MethodGet, target, bearer), 404, "feature-disabled")
	}
}
