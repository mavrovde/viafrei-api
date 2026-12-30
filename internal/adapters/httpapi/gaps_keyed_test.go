package httpapi_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/app/metering"
	"github.com/mavrovde/viafrei-api/internal/app/ratelimit"
	"github.com/mavrovde/viafrei-api/internal/buildinfo"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// meterLog keeps the usage events a handler records.
type meterLog struct{ events []metering.Event }

func (m *meterLog) Record(e metering.Event) { m.events = append(m.events, e) }

// A keyed operation whose key's quota or rate is spent is refused as such,
// and every keyed request is metered with its operation and refusal.
func TestAKeyedOperationIsGatedAndMetered(t *testing.T) {
	key := featureScopes()
	key.Key.Plan.Rate, key.Key.Plan.Burst = 10, 10
	gate, meter := &verdictGate{v: ratelimit.Verdict{Refused: ratelimit.QuotaExceeded, RetryAfter: time.Hour}}, &meterLog{}
	h, err := httpapi.NewHandler(httpapi.Deps{Config: config.Defaults(), Build: buildinfo.Info{Version: "t", Commit: "c"}, ContractVersion: "0.1",
		Now: func() time.Time { return fixedNow }, At: func() time.Time { return fixedNow }, Auth: &fakeAuth{p: key}, Sources: &fakeSources{register: fixtureRegister},
		Features: everyAnswer(), Keys: gate, Meter: meter})
	if err != nil {
		t.Fatal(err)
	}
	assertProblem(t, raw(h, http.MethodGet, "/v1/sources", bearer), http.StatusTooManyRequests, "quota-exceeded")
	gate.v = ratelimit.Verdict{Refused: ratelimit.RateLimited, RetryAfter: time.Second}
	assertProblem(t, raw(h, http.MethodGet, "/v1/sources", bearer), http.StatusTooManyRequests, "rate-limited")
	gate.v = ratelimit.Verdict{}
	if w := raw(h, http.MethodGet, "/v1/sources", bearer); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if len(meter.events) != 3 || meter.events[0].Refused != metering.QuotaExceeded || meter.events[1].Refused != metering.RateLimited || meter.events[2].Refused != "" ||
		meter.events[2].Operation != "listSources" || meter.events[0].Key != key.Key.ID {
		t.Errorf("metered %+v", meter.events)
	}
}

// The sources list each family's status: grey never known current, green
// inside its freshness window (a family dated after the answer too), red
// past it; a never-stale family states no window.
func TestSourcesStateEachFamilysStatus(t *testing.T) {
	f := everyAnswer()
	fam := func(name string, asOf *time.Time, never bool) provenance.Family {
		return provenance.Family{Source: access.Source{Family: name, Domain: "roads", Publisher: "p", AttributionText: "© " + name, Licence: "CC BY 4.0", LicenceURL: "https://example.org/licence"},
			StaleAfter: time.Hour, NeverStale: never, DataAsOf: asOf, Version: name}
	}
	old, fresh, later := fixedNow.Add(-2*time.Hour), fixedNow.Add(-time.Minute), fixedNow.Add(time.Hour)
	fams := []provenance.Family{fam("a_grey", nil, true), fam("b_green", &fresh, false), fam("c_red", &old, false), fam("d_later", &later, false)}
	f.sourcesMeta = features.Answer[struct{}]{Families: fams[1:2:2], At: fixedNow}
	f.sourcesMeta.Families = append(f.sourcesMeta.Families, fams[3])
	for _, v := range fams {
		f.sources = append(f.sources, features.ListedSource{Family: v, Shown: true})
	}
	body := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/sources", bearer).Body.String()
	for _, want := range []string{`"family":"a_grey"`, `"status":"grey"`, `"family":"b_green"`, `"status":"green"`, `"family":"c_red"`, `"status":"red"`, `"staleAfterS":3600`} {
		if !strings.Contains(body, want) {
			t.Errorf("sources lack %s: %s", want, body)
		}
	}
	if !strings.Contains(body, `"sourceUrl":null,"dataAsOf":null,"status":"grey"`) {
		t.Errorf("never stale: %s", body)
	}
}

// A source states what is held of its terms; what is not held is null, never
// made up from another field.
func TestSourcesStateTheirTerms(t *testing.T) {
	f := everyAnswer()
	text := func(s string) *string { return &s }
	day := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	full := features.ListedSource{Shown: false, DatabaseName: "Network DB",
		Family: provenance.Family{NeverStale: true, Source: access.Source{Family: "full", Licence: "ODbL 1.0", LicenceURL: "https://example.org/odbl", ShareAlike: true, ShareAlikeOffer: text("https://example.org/export"), AttributionText: "© full"},
			Notes: []provenance.Note{{Kind: provenance.TranslatedCredit, Text: "Based on full"}}},
		Legal: provenance.Legal{SourceName: text("Network"), PublisherName: text("City"), TextURL: text("https://example.org/text"), URLKind: text("licence_text"), ChangesNote: text("changed"),
			NoRedistribution: true, CheckedOn: &day, Notes: []provenance.LegalNote{{Kind: provenance.Condition, Lang: "de", Body: "Nur so."}}},
		Terms:       []access.TermsText{{Gate: "g", Lang: "de", Body: "Bitte zustimmen.", URL: "https://example.org/terms"}},
		CreditParts: []features.CreditPart{{Family: "codes", AttributionText: "© codes"}, {Family: "other"}},
	}
	bare := features.ListedSource{Shown: true, Family: provenance.Family{NeverStale: true, Source: access.Source{Family: "bare", Licence: "x", LicenceURL: "https://example.org/x"}}}
	f.sources = []features.ListedSource{bare, full}
	f.sourcesMeta = features.Answer[struct{}]{At: fixedNow}
	body := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/sources", bearer).Body.String()
	for _, want := range []string{
		`"shown":true,"sourceName":null,"publisherName":null,"databaseName":null,"creditPlacement":null,"creditPlacementBasis":null,"licenceTextUrl":null,"licenceUrlKind":null,"changesNote":null,"conditions":[],"exportUrl":null,"termsCheckedAt":null,"creditParts":[]`, `"summaryText":null`,
		`"usage":{"scope":"city","precedence":1000,"role":"reference","motorwayOperator":false,"plannedOnly":false,"programme":false,"strategy":false,"permit":false,"endIsNextRead":false,"timeIsPublication":false,"liveCaveat":false,"basis":"list","mapUse":true,"modes":[]}`, `"mapUse":false`,
		`"shown":false,"sourceName":"Network","publisherName":"City","databaseName":"Network DB","creditPlacement":null,"creditPlacementBasis":null,"licenceTextUrl":"https://example.org/text","licenceUrlKind":"licence_text","changesNote":"changed"`,
		`"conditions":[{"kind":"no_redistribution","text":null,"textLanguage":null,"url":null},{"kind":"accept_terms","text":"Bitte zustimmen.","textLanguage":"de","url":"https://example.org/terms"},{"kind":"verbatim_note","text":"Nur so.","textLanguage":"de","url":null},{"kind":"share_alike","text":"Unsere daraus abgeleitete Fassung steht unter derselben Lizenz: ODbL 1.0.","textLanguage":"de","url":"https://example.org/odbl"}`,
		`"exportUrl":"https://example.org/export","termsCheckedAt":"2026-11-03","creditParts":[{"family":"codes","attribution":"© codes"},{"family":"other","attribution":null}]`, `"summaryText":"Based on full"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("sources lack %s: %s", want, body)
		}
	}
}

// A charging operator whose name names no brand has no operator key.
func TestAChargingOperatorWithoutABrandHasNoKey(t *testing.T) {
	f := everyAnswer()
	f.charging.Items = slices.Clone(f.charging.Items)
	op := "AB"
	f.charging.Items[0].Operator = &op
	if _, ok := energy.OperatorKey(op); ok {
		t.Fatal("the name names a brand")
	}
	body := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/charging-options?at=52.52,13.405", bearer).Body.String()
	if !strings.Contains(body, `"operator":"AB","operatorKey":null`) {
		t.Errorf("operator: %s", body)
	}
}

// A long-lorry rule states no direction; a priority route its version date.
func TestLorryRulesStateTheLayersFields(t *testing.T) {
	f := everyAnswer()
	dir, day := "Nord", fixedNow
	f.lorry = features.LorryAnswer{Rules: []roads.LorryRule{
		{ID: "1", Layer: "long_lorry", Family: "rd", Direction: &dir, VersionDate: &day},
		{ID: "2", Layer: "restriction", Family: "rd", Direction: &dir, VersionDate: &day}}}
	body := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/lorry-rules?vehicle=lorry&at=51.2,6.98", bearer).Body.String()
	if !strings.Contains(body, `"layer":"long_lorry"`) || strings.Count(body, `"direction":null`) != 1 || strings.Count(body, `"versionDate":null`) != 1 {
		t.Errorf("lorry: %s", body)
	}
}

// The old address of the OpenAPI document sends to the versioned one.
func TestTheOpenAPIDocumentsOldAddressRedirects(t *testing.T) {
	cfg := config.Defaults()
	cfg.Docs.Enabled = true
	w := raw(featureHandler(t, cfg, everyAnswer(), nil), http.MethodGet, "/openapi.json", nil)
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/v1/openapi.json" {
		t.Errorf("%d %v", w.Code, w.Header())
	}
}
