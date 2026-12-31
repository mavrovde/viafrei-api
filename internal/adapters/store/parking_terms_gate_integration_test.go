//go:build integration

package store_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/auth"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/buildinfo"
	"github.com/mavrovde/viafrei-api/internal/dbcontract"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/runtime/logging"
	"github.com/mavrovde/viafrei-api/internal/runtime/wire"
	"github.com/mavrovde/viafrei-api/internal/testkit/oascheck"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// The keys the terms gate is asked as. Three are ViaFrei's own (the
// audience of the site's and the MCP server's keys): a plan that carries
// every parking family, the same plan without the families whose terms need
// accepting, and a plan that carries no parking family at all. The fourth
// is a public key on the first plan: another business's key.
const (
	keyOwn     = "own"
	keyNoSID   = "nosid"
	keyNoParks = "noparks"
	keyPublic  = "public"
)

// unavailableSaid is what an answer says of a source switched off on the
// instance.
const unavailableSaid = "its data is unavailable, which is not the same as no data"

// planKeys answers each presented key with its principal.
type planKeys map[string]auth.Principal

func (k planKeys) Authenticate(_ context.Context, presented, _ string) (auth.Principal, error) {
	p, ok := k[presented]
	if !ok {
		return auth.Principal{}, auth.ErrUnknown
	}
	return p, nil
}

// lorryPark is one site of a parking answer, as far as the terms gate
// decides it.
type lorryPark struct {
	ID        string `json:"id"`
	Occupancy *struct {
		Free       *int      `json:"free"`
		Total      *int      `json:"total"`
		Percent    *float64  `json:"percent"`
		ObservedAt time.Time `json:"observedAt"`
	} `json:"occupancy"`
	TermsRequired bool   `json:"termsRequired"`
	SourceFamily  string `json:"sourceFamily"`
	CapacityTruck *int   `json:"capacityTruck"`
}

// statesItsStaticCapacity holds the planted site's static capacity and its
// credit (api#111 A1 as amended; data steward 2026-12-22): the capacity is
// the site's own family's static figure, so it is answered with that
// family's own line in meta.attribution whether or not a report of another
// family is given beside it.
func statesItsStaticCapacity(t *testing.T, name string, a lorryAnswer) {
	t.Helper()
	p := a.park(t, sidSite)
	if p.CapacityTruck == nil || *p.CapacityTruck != sidSiteCapacity {
		t.Errorf("%s: %s states the capacity %v, want %d", name, sidSite, p.CapacityTruck, sidSiteCapacity)
	}
	if p.SourceFamily == "" || p.SourceFamily == sidFamily || !a.credits(p.SourceFamily) {
		t.Errorf("%s: the capacity's family %q is not credited: %+v", name, p.SourceFamily, a.Meta.Attribution)
	}
}

// lorryAnswer is a parking answer: its sites, the terms it offers, the
// families it credits, their notes and its warnings.
type lorryAnswer struct {
	Data []lorryPark `json:"data"`
	Meta struct {
		Terms []struct {
			Parameter string `json:"parameter"`
			Accept    string `json:"accept"`
		} `json:"terms"`
		Attribution []struct {
			Family   string  `json:"family"`
			Text     string  `json:"text"`
			TermsURL *string `json:"termsUrl"`
		} `json:"attribution"`
		NotesByFamily map[string]json.RawMessage `json:"notesByFamily"`
		Warnings      []struct {
			Code   string `json:"code"`
			Detail string `json:"detail"`
		} `json:"warnings"`
	} `json:"meta"`
}

func (a lorryAnswer) park(t *testing.T, id string) lorryPark {
	t.Helper()
	for _, p := range a.Data {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("site %s is not listed: %+v", id, a.Data)
	return lorryPark{}
}

// credits reports whether the answer credits family.
func (a lorryAnswer) credits(family string) bool {
	for _, x := range a.Meta.Attribution {
		if x.Family == family {
			return true
		}
	}
	return false
}

// saysUnavailable reports whether the answer says that a source is
// switched off.
func (a lorryAnswer) saysUnavailable() bool {
	for _, x := range a.Meta.Warnings {
		if x.Code == "partial" && strings.Contains(x.Detail, unavailableSaid) {
			return true
		}
	}
	return false
}

// termsGateRig is the real handler, use cases and store over the planted
// database, asked as the four keys.
type termsGateRig struct {
	h    http.Handler
	st   *store.Store
	doc  *oascheck.Document
	log  *bytes.Buffer
	gate string
}

// newTermsGateRig plants the lorry parks and builds the handler; env are
// further settings of the instance, as its environment states them.
func newTermsGateRig(t *testing.T, env ...string) termsGateRig {
	t.Helper()
	return newTermsGateRigOn(t, nil, env...)
}

// newTermsGateRigOn is newTermsGateRig over a database further changed by
// rows, as its owner, before anything reads it.
func newTermsGateRigOn(t *testing.T, rows []string, env ...string) termsGateRig {
	t.Helper()
	st, cp, _ := sidPlanted(t)
	sidPlantedMore(t, cp)
	if len(rows) > 0 {
		ownerExec(t, cp, rows...)
	}
	reg, err := st.Register(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	var gated []string
	gate := ""
	for _, r := range reg {
		if r.Domain == "parking" && r.AcceptanceRequired {
			gated = append(gated, r.Family)
			if r.Family == sidFamily {
				gate = r.Version
			}
		}
	}
	if gate == "" {
		t.Fatalf("the register names no terms for %s", sidFamily)
	}
	parks := append(access.Answering(reg, "parking"), features.CorridorFamily)
	open := slices.DeleteFunc(slices.Clone(parks), func(f string) bool { return slices.Contains(gated, f) })
	principal := func(id string, audience access.Audience, sources []string) auth.Principal {
		return auth.Principal{Key: access.Record{
			ID: id, Environment: access.Live, ExpiresAt: time.Now().Add(time.Hour), Audience: audience,
			Plan: access.Plan{Name: "plan-" + id, UseClass: "consumer", Tier: "standard", Sources: sources, Scopes: []access.Scope{"parking"}},
		}}
	}
	cfg := readerConfig(t, env...)
	svc := features.New(features.Repositories{Register: st, Charging: st, ChargingPlaces: st, Parking: st, Places: st, Resolver: st, Roads: st, Weather: st, Rules: st, Transit: st, Fuel: st, Hydrogen: st, Speed: st, Sharing: st, Addresses: st, Pois: st, Locations: st, Disruptions: st, Nearby: st, Lorry: st, Catalogue: st, National: st, Affected: st, Coverage: st, States: st, TrainBoards: st, Bays: st, Pages: st, EnergyIndex: st, Now: st, Motorways: st, MapLayers: st}, wire.FeatureSettings(cfg), time.Now)
	var log bytes.Buffer
	h, err := httpapi.NewHandler(httpapi.Deps{
		Config: cfg, Build: buildinfo.Info{Version: "t", Commit: "c"}, ContractVersion: dbcontract.ContractVersion,
		Auth: planKeys{
			keyOwn:     principal(keyOwn, access.AudienceOwn, parks),
			keyNoSID:   principal(keyNoSID, access.AudienceOwn, open),
			keyNoParks: principal(keyNoParks, access.AudienceOwn, []string{"charge_alpha"}),
			keyPublic:  principal(keyPublic, access.AudiencePublic, parks),
		},
		Sources: st, Features: svc,
		Logger: logging.New(config.Log{Level: "debug", Format: "json"}, &log),
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(contractFile)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := oascheck.Load(raw)
	if err != nil {
		t.Fatal(err)
	}
	r := termsGateRig{h: h, st: st, doc: doc, log: &log, gate: gate}
	// The first read of each route prepares its statements: that is setup,
	// outside every case's own bound (TST-012).
	for _, target := range []string{"/v1/motorways/A96/parking-options", "/v1/parking-options?at=49.0,10.0"} {
		r.get(t, keyOwn, target)
	}
	return r
}

// contractFile is api/openapi.json, from this package.
var contractFile = filepath.Join("..", "..", "..", "api", "openapi.json")

// ask sends one GET as key.
func (r termsGateRig) ask(key, target string) *httptest.ResponseRecorder {
	ctx, cancel := context.WithTimeout(context.Background(), testBound)
	defer cancel()
	q := httptest.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	q.Header.Set("Authorization", "Bearer "+key)
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, q)
	return w
}

// get asks target as key and holds the answer to the published contract:
// its status, headers and body are those api/openapi.json states (K1).
func (r termsGateRig) get(t *testing.T, key, target string) *httptest.ResponseRecorder {
	t.Helper()
	w := r.ask(key, target)
	if err := r.doc.Check(http.MethodGet, target, w.Code, w.Header(), w.Body.Bytes()); err != nil {
		t.Errorf("%s as %s is not the contract's answer: %v", target, key, err)
	}
	return w
}

// answer is get for a 200.
func (r termsGateRig) answer(t *testing.T, key, target string) (lorryAnswer, *httptest.ResponseRecorder) {
	t.Helper()
	w := r.get(t, key, target)
	if w.Code != http.StatusOK {
		t.Fatalf("%s as %s: %d %s", target, key, w.Code, w.Body)
	}
	var a lorryAnswer
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
		t.Fatal(err)
	}
	return a, w
}

// refused is get for a problem of the given status and type.
func (r termsGateRig) refused(t *testing.T, key, target string, status int, slug string) *httptest.ResponseRecorder {
	t.Helper()
	w := r.get(t, key, target)
	var p struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || w.Code != status || !strings.HasSuffix(p.Type, "/problems/"+slug) {
		t.Fatalf("%s as %s: %d %s, want %d %s", target, key, w.Code, w.Body, status, slug)
	}
	return w
}

// tellsNoSIDFigure fails when the answer names the SID's family or carries
// one of its planted counts or percentages: the open family's report states
// 4 free and no percentage.
func tellsNoSIDFigure(t *testing.T, name string, w *httptest.ResponseRecorder) {
	t.Helper()
	body := w.Body.String()
	for _, leak := range []string{`"free":9`, `"free":12`, `"percent":75`, `"percent":85`, sidFamily} {
		if strings.Contains(body, leak) {
			t.Errorf("%s: the answer tells %s: %s", name, leak, body)
		}
	}
}

// keepsTheOpenReport holds an answer given without the SID: the site whose
// newest report is the SID's keeps the report of the open family, the sites
// only the SID reports have none, nothing is marked as waiting for terms
// and no terms are offered.
func keepsTheOpenReport(t *testing.T, name string, a lorryAnswer, w *httptest.ResponseRecorder) {
	t.Helper()
	tellsNoSIDFigure(t, name, w)
	p := a.park(t, sidSite)
	if p.TermsRequired || p.Occupancy == nil || p.Occupancy.Free == nil || *p.Occupancy.Free != openFree || p.Occupancy.Percent != nil {
		t.Errorf("%s: %s: %+v", name, sidSite, p)
	}
	for _, id := range []string{sidNoCount, sidOld} {
		if p := a.park(t, id); p.TermsRequired || p.Occupancy != nil {
			t.Errorf("%s: %s: %+v", name, id, p)
		}
	}
	if len(a.Meta.Terms) != 0 {
		t.Errorf("%s: terms offered: %+v", name, a.Meta.Terms)
	}
}

const (
	lorryRoad = "/v1/motorways/A96/parking-options?limit=50"
	lorryNear = "/v1/parking-options?at=49.0,10.0&radius_m=2000&kind=truck&limit=50"
)

// TestLorryParkOccupancyOverHTTP is viafrei-api#111 through the real handler,
// use cases and store on the pinned database: the Toll Collect SID's
// occupancy is given only to a request that states its end user's acceptance
// of the current terms, as one of ViaFrei's own keys whose plan carries the
// SID. Every answer is held to api/openapi.json (K1).
func TestLorryParkOccupancyOverHTTP(t *testing.T) {
	// one site of the SID's own table, which holds an address and a capacity
	r := newTermsGateRigOn(t, []string{`insert into public.parking_facilities_sid (id, source_feed, external_id, kind, name, geom, attribution_id, address, capacity_total,
	   provider_updated_at, last_seen_at, first_seen_at, updated_at)
	 values (970005, 'truckpark_sid_static', 'sid-970005', 'truck', 'Rastplatz des SID', st_setsrid(st_makepoint(10.002, 49.0), 4326)::geography, 'toll_collect_sid',
	   '{"street": "Am Markt"}', 30, now(), now(), now(), now())`})
	const road, near = lorryRoad, lorryNear
	accept := "&accept_terms=" + r.gate

	// A2 as amended: without the acceptance the answer is 200, the sites
	// are listed without the SID's report and the terms are offered.
	t.Run("A2 without the acceptance the figures are withheld and the terms offered", func(t *testing.T) {
		req.Covers(t, "FR-PARK-003", "SEC-030")
		for _, target := range []string{road, near} {
			a, w := r.answer(t, keyOwn, target)
			tellsNoSIDFigure(t, target, w)
			statesItsStaticCapacity(t, target+" before the acceptance", a)
			for _, id := range []string{sidSite, sidNoCount, sidOld} {
				if p := a.park(t, id); !p.TermsRequired || p.Occupancy != nil {
					t.Errorf("%s: %s before the acceptance: %+v", target, id, p)
				}
			}
			if len(a.Meta.Terms) != 1 || a.Meta.Terms[0].Accept != r.gate || a.Meta.Terms[0].Parameter != access.AcceptParameter {
				t.Errorf("%s: terms offered %+v, want %s", target, a.Meta.Terms, r.gate)
			}
			if w.Header().Get("X-Robots-Tag") != "" || a.saysUnavailable() {
				t.Errorf("%s: an answer without figures is sent noindex or says a source is switched off: %v %+v", target, w.Header(), a.Meta.Warnings)
			}
		}
	})

	// A2: terms that are not the current ones are refused with the current
	// ones; a malformed or repeated acceptance is an invalid parameter.
	t.Run("A2 an older terms version is refused and a malformed acceptance invalid", func(t *testing.T) {
		req.Covers(t, "FR-PARK-003", "SEC-030")
		for _, target := range []string{road, near} {
			w := r.refused(t, keyOwn, target+"&accept_terms=sid-terms-0", http.StatusForbidden, "terms-not-accepted")
			tellsNoSIDFigure(t, target, w)
			if !strings.Contains(w.Body.String(), `"accept":"`+r.gate+`"`) {
				t.Errorf("%s: the refusal does not offer the current terms: %s", target, w.Body)
			}
			r.refused(t, keyOwn, target+"&accept_terms=x", http.StatusBadRequest, "invalid-parameter")
			// A4: a refusal of an accepting request's query is personal too.
			for _, bad := range []string{accept + accept, accept + "&ids=p:970001"} {
				h := r.refused(t, keyOwn, target+bad, http.StatusBadRequest, "invalid-parameter").Header()
				if h.Get("Cache-Control") != "no-store" || h.Get("X-Robots-Tag") != "noindex" {
					t.Errorf("%s%s: Cache-Control %q, X-Robots-Tag %q", target, bad, h.Get("Cache-Control"), h.Get("X-Robots-Tag"))
				}
			}
		}
	})

	// A1, B4: after the acceptance each lorry park states its free spaces
	// and the instant they were reported, an old report with its own
	// instant; K4: the SID is credited with its terms' note.
	t.Run("A1 B4 K4 after the acceptance each lorry park states its free spaces and their age", func(t *testing.T) {
		req.Covers(t, "FR-PARK-002", "FR-PARK-003", "SEC-030")
		for _, target := range []string{road, near} {
			a, w := r.answer(t, keyOwn, target+accept)
			p := a.park(t, sidSite)
			if p.TermsRequired || p.Occupancy == nil || p.Occupancy.Free == nil || *p.Occupancy.Free != sidFree {
				t.Fatalf("%s: %s after the acceptance: %+v", target, sidSite, p)
			}
			// A1 as amended 2026-12-22: the percentage as stored, and
			// null where the report states none.
			if p.Occupancy.Percent == nil || *p.Occupancy.Percent != sidPercent {
				t.Errorf("%s: %s states the percentage %v, want %d", target, sidSite, p.Occupancy.Percent, sidPercent)
			}
			if n := a.park(t, sidNoCount); n.Occupancy == nil || n.Occupancy.Percent == nil || *n.Occupancy.Percent != sidNoCountPercent || n.Occupancy.Free != nil {
				t.Errorf("%s: a report of a percentage and no count: %+v", target, n.Occupancy)
			}
			if age := time.Since(p.Occupancy.ObservedAt); age < 4*time.Minute || age > 7*time.Minute {
				t.Errorf("%s: the report's age %s, want five minutes", target, age)
			}
			old := a.park(t, sidOld)
			if old.Occupancy == nil || old.Occupancy.Free == nil || *old.Occupancy.Free != sidOldFree || old.Occupancy.Percent != nil {
				t.Fatalf("%s: the old report: %+v", target, old)
			}
			if age := time.Since(old.Occupancy.ObservedAt); age < sidOldAge-time.Minute || age > sidOldAge+2*time.Minute {
				t.Errorf("%s: the old report's age %s, want %s", target, age, sidOldAge)
			}
			if len(a.Meta.Terms) != 0 {
				t.Errorf("%s: terms offered after the acceptance: %+v", target, a.Meta.Terms)
			}
			if _, ok := a.Meta.NotesByFamily[sidFamily]; !ok || !a.credits(sidFamily) {
				t.Errorf("%s: the SID is not credited with its note: %s", target, w.Body)
			}
			// Both lines: the report's family above, the capacity's here.
			statesItsStaticCapacity(t, target+" after the acceptance", a)
		}
	})

	// B3: a report that states no count is "not published" (null), never 0
	// free, and a site without a report has no occupancy at all.
	t.Run("B3 a lorry park without a current reading is not published, never 0 free", func(t *testing.T) {
		req.Covers(t, "FR-PARK-002")
		a, w := r.answer(t, keyOwn, road+accept)
		if p := a.park(t, sidNoCount); p.Occupancy == nil || p.Occupancy.Free != nil || p.Occupancy.Total == nil || *p.Occupancy.Total != 40 {
			t.Errorf("a report without a count: %+v in %s", p, w.Body)
		}
		if p := a.park(t, sidNoReport); p.Occupancy != nil || p.TermsRequired {
			t.Errorf("a site without a report: %+v", p)
		}
		before, _ := r.answer(t, keyOwn, road)
		if p := before.park(t, sidNoReport); p.Occupancy != nil || p.TermsRequired {
			t.Errorf("a site without a report, before the acceptance: %+v", p)
		}
	})

	// A3: a key whose plan does not carry the SID never gets a figure of
	// it, whatever the request accepts: the site keeps the report of the
	// family the plan does carry, the SID is neither offered nor credited.
	// It is answered as the platform answered a lorry-park question it had
	// no SID reading for: the list as it is, and nobody asked.
	t.Run("A3 a plan without the SID gets none of its figures whatever it accepts", func(t *testing.T) {
		req.Covers(t, "FR-PARK-003", "SEC-030", "SEC-033")
		for _, target := range []string{road, near, road + accept, near + accept} {
			a, w := r.answer(t, keyNoSID, target)
			keepsTheOpenReport(t, target, a, w)
		}
	})
	// A plan that carries no parking family is refused with the gate's
	// problem type, as every operation refuses a plan without its domain.
	t.Run("A3 a plan without a parking family is refused with the gate's problem type", func(t *testing.T) {
		req.Covers(t, "FR-PARK-003", "SEC-030", "SEC-033")
		for _, target := range []string{road, near, road + accept, near + accept} {
			tellsNoSIDFigure(t, target, r.refused(t, keyNoParks, target, http.StatusForbidden, "source-not-permitted"))
		}
	})

	// K5 B1 to B3: a key that is not ViaFrei's own gets no figure through
	// the API, although its plan carries the SID and whatever its request
	// accepts: the acceptance in the request alone yields none. It is not
	// offered terms it cannot accept either, and the SID is not said to be
	// switched off.
	t.Run("K5 B1 B2 B3 a public key gets no figure whatever its request accepts", func(t *testing.T) {
		req.Covers(t, "FR-PARK-003", "SEC-030", "SEC-034")
		for _, target := range []string{road, near, road + accept, near + accept} {
			a, w := r.answer(t, keyPublic, target)
			keepsTheOpenReport(t, target, a, w)
			if a.saysUnavailable() {
				t.Errorf("%s: a source is said to be switched off: %+v", target, a.Meta.Warnings)
			}
		}
	})

	// A4: every answer to a request that accepts terms is no-store and
	// noindex without a validator, and no log line names any part of a
	// request's query.
	t.Run("A4 an accepting request is answered no-store and noindex and its query is in no log line", func(t *testing.T) {
		req.Covers(t, "FR-PARK-003", "SEC-030")
		for _, c := range []struct{ key, target string }{
			{keyOwn, road + accept}, {keyOwn, near + accept}, {keyNoSID, near + accept}, {keyPublic, near + accept},
			{keyNoParks, near + accept}, {keyOwn, near + "&accept_terms=sid-terms-0"},
		} {
			h := r.get(t, c.key, c.target).Header()
			if h.Get("Cache-Control") != "no-store" || h.Get("X-Robots-Tag") != "noindex" || h.Get("ETag") != "" || h.Get("Last-Modified") != "" {
				t.Errorf("%s as %s: Cache-Control %q, X-Robots-Tag %q, ETag %q, Last-Modified %q", c.target, c.key,
					h.Get("Cache-Control"), h.Get("X-Robots-Tag"), h.Get("ETag"), h.Get("Last-Modified"))
			}
		}
		lines := strings.Count(r.log.String(), `"path":"/v1/parking-options"`)
		for _, leak := range []string{access.AcceptParameter, "sid-terms", "radius_m", "49.0,10.0"} {
			if strings.Contains(r.log.String(), leak) {
				t.Errorf("a log line names %q: %s", leak, r.log)
			}
		}
		if lines == 0 {
			t.Errorf("no access line of the parking read: %s", r.log)
		}
	})

	// K5 B4, B5: with a figure, the answer credits the SID with the
	// register's own line and terms link and states its notes, each
	// byte-equal to the register's, in every language asked; without a
	// figure it carries no line of the SID (the cases above).
	t.Run("K5 B4 B5 a figure comes with the SID's line and notes as the register states them", func(t *testing.T) {
		req.Covers(t, "FR-PARK-003", "ENV-003")
		for _, lang := range []string{"de", "en"} {
			a, w := r.answer(t, keyOwn, road+accept+"&lang="+lang)
			fams, err := r.st.Provenance(bounded(t), []string{sidFamily}, lang)
			if err != nil || len(fams) != 1 {
				t.Fatalf("%s: the register's row: %+v %v", lang, fams, err)
			}
			want := fams[0].Source
			credited := false
			for _, x := range a.Meta.Attribution {
				if x.Family != sidFamily {
					continue
				}
				credited = true
				if x.Text != want.AttributionText || want.AttributionText == "" || (x.TermsURL == nil) != (want.TermsURL == nil) || x.TermsURL != nil && *x.TermsURL != *want.TermsURL {
					t.Errorf("%s: the SID's line %+v, the register's %+v", lang, x, want)
				}
			}
			conditions := provenance.Notes(fams, provenance.Condition)
			if !credited || len(conditions) == 0 {
				t.Fatalf("%s: credited %v, the register's conditions %v", lang, credited, conditions)
			}
			notes := string(a.Meta.NotesByFamily[sidFamily])
			for _, note := range append(conditions, provenance.Notes(fams, provenance.Purpose)...) {
				quoted, _ := json.Marshal(note)
				if !strings.Contains(notes, string(quoted)) || !strings.Contains(w.Body.String(), string(quoted)) {
					t.Errorf("%s: the answer lacks the register's note %s: %s", lang, quoted, notes)
				}
			}
		}
	})

	// K5 B6, B7: only the listed fields leave, with or without a figure,
	// and the operations take only the listed parameters: none names a
	// vehicle, a person or a contact.
	t.Run("K5 B6 B7 only the listed fields leave and no parameter names a vehicle or a person", func(t *testing.T) {
		req.Covers(t, "FR-PARK-003")
		site := []string{"address", "addressText", "alsoSourceFamilies", "amenities", "capacityDisabled", "capacityTotal", "capacityTruck", "distanceM", "factsReadAt", "factsStatedOn", "factsUpdatedAt", "fee",
			"id", "kind", "location", "maxHeight", "maxStay", "moreFacts", "name", "nearbyAmenities", "note", "occupancy", "openUntil", "openingHours", "openingState", "opensAt", "operator", "payment", "phone", "road", "sourceFamily", "termsRequired",
			"website", "wheelchair"}
		// sourceFamily names the report's source, as the site's does its own:
		// the credit, no datum of the report
		reading := []string{"free", "observedAt", "percent", "sourceFamily", "state", "total"}
		own := 0
		for _, target := range []string{road, near, road + accept, near + accept} {
			_, w := r.answer(t, keyOwn, target)
			var raw struct {
				Data []map[string]json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
				t.Fatal(err)
			}
			for _, item := range raw.Data {
				if got := sortedKeys(item); !slices.Equal(got, site) {
					t.Errorf("%s: a site's fields %v, want %v", target, got, site)
				}
				// what a publisher states of its site is not given of the SID's own
				if strings.HasPrefix(string(item["id"]), `"sid:`) {
					own++
					for _, f := range []string{"address", "addressText", "capacityDisabled", "capacityTotal", "factsReadAt", "factsStatedOn", "factsUpdatedAt", "fee", "maxHeight", "maxStay",
						"moreFacts", "note", "openUntil", "openingHours", "opensAt", "payment", "phone", "website", "wheelchair"} {
						if string(item[f]) != "null" {
							t.Errorf("%s: %s states %s %s", target, item["id"], f, item[f])
						}
					}
					if string(item["openingState"]) != `"unknown"` {
						t.Errorf("%s: %s is %s", target, item["id"], item["openingState"])
					}
				}
				var o map[string]json.RawMessage
				if err := json.Unmarshal(item["occupancy"], &o); err != nil {
					t.Fatal(err)
				}
				if got := sortedKeys(o); o != nil && !slices.Equal(got, reading) {
					t.Errorf("%s: a report's fields %v, want %v", target, got, reading)
				}
			}
		}
		if own == 0 {
			t.Error("no site of the SID's own was listed")
		}
		for target, want := range map[string][]string{
			near: {"accept_terms", "at", "cursor", "facilities", "free_min", "include", "kind", "lang", "limit", "osm_cursor", "radius_m", "share_alike"},
			road: {"accept_terms", "facilities", "free_min", "kind", "lang", "limit"},
		} {
			if got := queryParameters(t, target); !slices.Equal(got, want) {
				t.Errorf("%s takes %v, want %v", target, got, want)
			}
		}
	})

	// B1, B2 as amended and K5 B10: the API takes no id list, a read is
	// bounded by its radius and limit, and there is no route that hands
	// out the reports in bulk, their history or the publisher's raw form.
	t.Run("B1 K5 B10 no id list, no bulk, history or raw route", func(t *testing.T) {
		req.Covers(t, "FR-PARK-003")
		tellsNoSIDFigure(t, "ids", r.refused(t, keyOwn, near+accept+"&ids=970001,970001", http.StatusBadRequest, "invalid-parameter"))
		for _, over := range []string{strings.Replace(near, "limit=50", "limit=101", 1), strings.Replace(near, "radius_m=2000", "radius_m=50001", 1), strings.Replace(road, "limit=50", "limit=101", 1)} {
			tellsNoSIDFigure(t, over, r.refused(t, keyOwn, over+accept, http.StatusBadRequest, "invalid-parameter"))
		}
		for _, target := range []string{
			"/v1/lorry-parking/occupancy?ids=970001", "/v1/parking-options/export?at=49.0,10.0", "/v1/parking-options/history?at=49.0,10.0",
			"/v1/parking-reports?at=49.0,10.0", "/v1/motorways/A96/parking-options/raw?limit=50",
		} {
			w := r.ask(keyOwn, target+accept)
			if w.Code != http.StatusNotFound {
				t.Errorf("%s: %d %s", target, w.Code, w.Body)
			}
			tellsNoSIDFigure(t, target, w)
		}
		bulk := regexp.MustCompile(`(?i)export|histor|bulk|dump|/raw|ticks|occupanc`)
		for _, path := range contractPaths(t) {
			if bulk.MatchString(path) {
				t.Errorf("the contract has a route %s", path)
			}
		}
	})
}

// servedLanguages are the seven languages the product serves.
var servedLanguages = []string{"de", "en", "ru", "bg", "uk", "ro", "tr"}

// purposeNotes are the purpose notes an answer states for family.
func purposeNotes(t *testing.T, a lorryAnswer, family string) []string {
	t.Helper()
	var n struct {
		Purpose []string `json:"purpose"`
	}
	if raw, ok := a.Meta.NotesByFamily[family]; ok {
		if err := json.Unmarshal(raw, &n); err != nil {
			t.Fatal(err)
		}
	}
	return n.Purpose
}

// unnotedSaid is what an answer says of a source whose figures are not
// given for want of a register note.
const unnotedSaid = "beside its register notes, and one of them is missing"

// TestAPurposeNoteIsReadFromTheGermanRow is K5 B5 as the steward ruled it
// on 2026-12-22, over a register whose two purpose rows differ: the purpose
// note is the provider's own German clause, read from the German row
// whatever language is asked, so an answer with a figure states it
// byte-equal in each of the seven languages the product serves, on both
// routes, and never the other row.
//
// The rig (a copy of the database with the SID planted, the handler, and
// the first read of each route, which prepares its statements) is setup,
// built before the case as in the tests above, so the case's own time is
// that of its fourteen answers (TST-012).
func TestAPurposeNoteIsReadFromTheGermanRow(t *testing.T) {
	r := newTermsGateRig(t)
	accept := "&accept_terms=" + r.gate
	t.Run("K5 B5 the German clause in each served language, on both routes", func(t *testing.T) {
		req.Covers(t, "FR-PARK-003", "ENV-003")
		for _, target := range []string{lorryRoad, lorryNear} {
			for _, lang := range servedLanguages {
				a, w := r.answer(t, keyOwn, target+accept+"&lang="+lang)
				if p := a.park(t, sidSite); p.Occupancy == nil || p.Occupancy.Percent == nil {
					t.Fatalf("%s in %s: no figure: %s", target, lang, w.Body)
				}
				if got := purposeNotes(t, a, sidFamily); len(got) != 1 || got[0] != sidPurpose {
					t.Errorf("%s in %s: the purpose note %q, want %q", target, lang, got, sidPurpose)
				}
				if strings.Contains(w.Body.String(), sidPurposeOther) || a.saysUnavailable() {
					t.Errorf("%s in %s: the answer states the other row or an unavailable source: %s", target, lang, w.Body)
				}
			}
		}
	})
}

// TestWithoutItsPurposeNoteTheSIDGivesNoFigure: the register states no
// purpose for the SID (its German row is not there; the row of another
// language does not stand in), so no key gets a figure of it, whatever it
// accepts: no state, no percentage, no count. The SID is not credited, and
// the answer says that a source's data is unavailable for want of a
// register note, which is neither "no data" nor a source switched off.
func TestWithoutItsPurposeNoteTheSIDGivesNoFigure(t *testing.T) {
	r := newTermsGateRigOn(t, []string{sidPurposeGone})
	accept := "&accept_terms=" + r.gate
	t.Run("no purpose note, no figure in any served language, on both routes", func(t *testing.T) {
		req.Covers(t, "FR-PARK-003", "SEC-030")
		for _, target := range []string{lorryRoad, lorryNear} {
			for _, lang := range servedLanguages {
				a, w := r.answer(t, keyOwn, target+accept+"&lang="+lang)
				tellsNoSIDFigure(t, target+" in "+lang, w)
				statesItsStaticCapacity(t, target+" in "+lang+" without the purpose note", a)
				for _, id := range []string{sidNoCount, sidOld} {
					if p := a.park(t, id); p.Occupancy != nil {
						t.Errorf("%s in %s: %s states a report: %+v", target, lang, id, p)
					}
				}
				if !a.saysUnavailable() || !strings.Contains(w.Body.String(), unnotedSaid) || strings.Contains(w.Body.String(), "switched off on this instance") {
					t.Errorf("%s in %s: the answer does not say that a source is unavailable for want of a note: %+v", target, lang, a.Meta.Warnings)
				}
			}
		}
	})
}

// TestAConditionInGermanAloneGivesNoFigureInEnglish (#584): the register
// states the condition for the SID in German alone. An English answer gives
// no figure of it, as the steward's ruling of 2026-12-22 asks the condition
// in the answer's language; a German one does. The note itself is told in
// German where the answer is English, as every source's is.
func TestAConditionInGermanAloneGivesNoFigureInEnglish(t *testing.T) {
	r := newTermsGateRigOn(t, []string{`delete from public.source_register_notes n using public.contract_sources c
	  where c.source_ref = '` + sidFamily + `' and n.source_id = c.register_id and n.note_kind = 'condition' and n.lang <> 'de'`})
	accept := "&accept_terms=" + r.gate
	t.Run("in English no figure, in German the figure", func(t *testing.T) {
		req.Covers(t, "FR-PARK-003", "SEC-030")
		for _, target := range []string{lorryRoad, lorryNear} {
			a, w := r.answer(t, keyOwn, target+accept+"&lang=en")
			tellsNoSIDFigure(t, target+" in en", w)
			if !a.saysUnavailable() || !strings.Contains(w.Body.String(), unnotedSaid) {
				t.Errorf("%s: the answer does not say that a source is unavailable for want of a note: %+v", target, a.Meta.Warnings)
			}
			a, w = r.answer(t, keyOwn, target+accept+"&lang=de")
			if p := a.park(t, sidSite); p.Occupancy == nil || p.Occupancy.Percent == nil {
				t.Errorf("%s in de: no figure: %s", target, w.Body)
			}
		}
	})
	t.Run("the note is told", func(t *testing.T) {
		told := map[string][]provenance.Note{}
		for _, lang := range []string{"de", "en"} {
			p, err := r.st.Provenance(bounded(t), []string{sidFamily}, lang)
			if err != nil || len(p) != 1 {
				t.Fatalf("%d sources, %v", len(p), err)
			}
			told[lang] = p[0].Notes
		}
		if len(provenance.Notes([]provenance.Family{{Notes: told["en"]}}, provenance.Condition)) != 1 || !slices.Equal(told["en"], told["de"]) {
			t.Errorf("in English %+v, in German %+v", told["en"], told["de"])
		}
	})
}

// TestTheSwitchTurnsTheSIDOffForEveryKey is K5 B9 over the database: with
// sources.terms_gated_off set, no key gets a figure, whatever
// its audience, plan and acceptance; the site keeps the report of another
// family, no terms are offered, and the answer says that a source's data
// is unavailable, which is not "no data".
func TestTheSwitchTurnsTheSIDOffForEveryKey(t *testing.T) {
	r := newTermsGateRig(t, "VFAPI_SOURCES_TERMS_GATED_OFF=true")
	accept := "&accept_terms=" + r.gate
	// A key whose plan does not carry the SID (A3) is answered as without
	// the switch: nothing of its plan is switched off, so nothing is said.
	t.Run("K5 B9 A3 switched off, a plan without the SID is told nothing of the switch", func(t *testing.T) {
		req.Covers(t, "FR-PARK-003", "SEC-033")
		for _, target := range []string{lorryRoad, lorryNear, lorryRoad + accept, lorryNear + accept} {
			a, w := r.answer(t, keyNoSID, target)
			keepsTheOpenReport(t, target, a, w)
			if a.saysUnavailable() {
				t.Errorf("%s: a plan without the SID is told a source is switched off: %+v", target, a.Meta.Warnings)
			}
		}
	})
	for _, key := range []string{keyOwn, keyPublic} {
		t.Run("K5 B9 switched off, a key that is "+key+" is told unavailable and gets no figure", func(t *testing.T) {
			req.Covers(t, "FR-PARK-003", "SEC-030")
			for _, target := range []string{lorryRoad, lorryNear, lorryRoad + accept, lorryNear + accept} {
				a, w := r.answer(t, key, target)
				keepsTheOpenReport(t, key+" "+target, a, w)
				if !a.saysUnavailable() {
					t.Errorf("%s as %s: the answer does not say that a source is unavailable: %+v", target, key, a.Meta.Warnings)
				}
			}
		})
	}
}

// sortedKeys are the member names of a JSON object, sorted.
func sortedKeys(o map[string]json.RawMessage) []string {
	out := make([]string, 0, len(o))
	for k := range o {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// contractRoutes is the part of api/openapi.json the cases above read: each
// route's operations with their parameters.
type contractRoutes struct {
	Paths map[string]map[string]struct {
		Parameters []struct {
			Name string `json:"name"`
			In   string `json:"in"`
		} `json:"parameters"`
	} `json:"paths"`
}

func readContractRoutes(t *testing.T) contractRoutes {
	t.Helper()
	raw, err := os.ReadFile(contractFile)
	if err != nil {
		t.Fatal(err)
	}
	var d contractRoutes
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// contractPaths are the routes of the contract.
func contractPaths(t *testing.T) []string {
	t.Helper()
	var out []string
	for p := range readContractRoutes(t).Paths {
		out = append(out, p)
	}
	slices.Sort(out)
	if len(out) == 0 {
		t.Fatal("the contract names no route")
	}
	return out
}

// queryParameters are the query parameters the contract gives the route of
// target, sorted.
func queryParameters(t *testing.T, target string) []string {
	t.Helper()
	path, _, _ := strings.Cut(target, "?")
	path = strings.Replace(path, "/A96/", "/{road}/", 1)
	op, ok := readContractRoutes(t).Paths[path]["get"]
	if !ok {
		t.Fatalf("the contract has no GET %s", path)
	}
	var out []string
	for _, p := range op.Parameters {
		if p.In == "query" {
			out = append(out, p.Name)
		}
	}
	slices.Sort(out)
	return out
}

// TestAFailedLorryParkReadIsUnavailableWithoutAReason is #111 B4's second
// half over the database: with the store gone, the accepting request is
// answered 503 as a problem, no-store and noindex, and the problem tells
// nothing of the failure itself.
func TestAFailedLorryParkReadIsUnavailableWithoutAReason(t *testing.T) {
	req.Covers(t, "FR-PARK-003", "NFR-RES-002")
	cfg := readerConfig(t)
	st, err := store.Open(bounded(t), cfg)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := st.Register(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	svc := features.New(features.Repositories{Register: st, Parking: st}, wire.FeatureSettings(cfg), time.Now)
	h, err := httpapi.NewHandler(httpapi.Deps{
		Config: cfg, ContractVersion: dbcontract.ContractVersion, Sources: st, Features: svc,
		Auth: planKeys{keyOwn: {Key: access.Record{ID: keyOwn, Environment: access.Live, ExpiresAt: time.Now().Add(time.Hour), Audience: access.AudienceOwn,
			Plan: access.Plan{Name: "plan", UseClass: "consumer", Tier: "standard", Sources: access.Answering(reg, "parking"), Scopes: []access.Scope{"parking"}}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	w := termsGateRig{h: h}.ask(keyOwn, "/v1/parking-options?at=49.0,10.0&kind=truck&accept_terms=sid-terms-1")
	body := w.Body.String()
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Content-Type") != httpapi.ProblemContentType {
		t.Fatalf("a failed read: %d %s", w.Code, body)
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Robots-Tag") != "noindex" {
		t.Errorf("a failed read's headers: %v", w.Header())
	}
	for _, reason := range []string{"pool", "closed", "pgx", "sql", "parking_", "conn"} {
		if strings.Contains(strings.ToLower(body), reason) {
			t.Errorf("the problem tells its reason (%q): %s", reason, body)
		}
	}
}
