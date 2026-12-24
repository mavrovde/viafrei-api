//go:build integration

package store_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/app/auth"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/app/translate"
	"github.com/mavrovde/viafrei-api/internal/buildinfo"
	"github.com/mavrovde/viafrei-api/internal/dbcontract"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
	"github.com/mavrovde/viafrei-api/internal/runtime/wire"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// askedFill keeps every sentence handed to the translator.
type askedFill struct{ texts []string }

func (f *askedFill) Enqueue(j translation.Job) (r translate.Result) {
	f.texts = append(f.texts, j.Text)
	return r
}

func (*askedFill) Touch(string, string, []string) {}

func (*askedFill) Early([]string, []translation.Job) {}
func (*askedFill) Renew(translation.Job)             {}

// TestNoNameOfAWorkIsAnsweredOrTranslated: a name and a telephone number a
// publisher writes into any text of a city roadwork (its street, its place
// where it states no street, its title, its description) are nowhere in the
// answer, German or translated, nor in what the translator is asked; the
// words before them are in both. So is a work of the older city store, which
// is not translated.
func TestNoNameOfAWorkIsAnsweredOrTranslated(t *testing.T) {
	req.Covers(t, "FR-ROAD-006", "SEC-030")
	s := domainSources[0]
	planted := func(id, street, place string) string {
		return `insert into domains.road_works (source_id, external_id, title, description, street, place_text, municipality, geom, starts_at, ends_at)
			values ('` + s.family + `', '` + id + `', 'Kanalbau, Bauherr: Erika Mustermann', 'Aufbau einer Behelfsampel. Bauleitung Erika Mustermann, 030.23125000', ` +
			street + `, ` + place + `, 'Musterstadt', st_setsrid(st_makepoint(` + num(s.at.Lon) + `, ` + num(s.at.Lat) + `), 4326), ` + yesterday + `, ` + nextWeek + `)`
	}
	st, _ := private(t, domainSeed(
		planted("street", `'Musterweg 3, Inhaberin Erika Mustermann'`, `'bei Erika Mustermann'`),
		planted("place", `null`, `'Beispielallee, Kontakt Erika Mustermann 030.23125000'`),
		`insert into vf_seed.source (source_ref, domain, licence_code, attribution_text, terms_url, use_classes, freshness_target_s, stale_after_s, register_version)
			select 'kiel_baustellen', 'roads', 'CC BY 4.0', 'Synthetic works.', 'https://example.org/kiel', '{consumer,non_commercial,commercial}', 900, 2700, current_date
			where not exists (select 1 from contract_sources where source_ref = 'kiel_baustellen')`,
		`insert into opendata_roadworks (source_feed, source_publisher, site_id, kind, title, detail_text, organisation, props, geom, anchor, content_hash, first_seen_at, last_seen_at, starts_at, ends_at, place_text)
			select 'kiel_baustellen', 'Synthetic city', 'older', 'roadworks', 'Gleisbau, Auftragnehmer Erika Mustermann', 'Halbseitig gesperrt. Kontakt Erika Mustermann +49 (0)30 23125000', 'Synthetic city', '{}',
			       p, p, md5('older'), `+yesterday+`, now(), `+yesterday+`, `+nextWeek+`, 'Probekai 7, Bauleiter Erika Mustermann'
			from st_setsrid(st_makepoint(`+num(s.at.Lon)+`, `+num(s.at.Lat)+`), 4326) p`)...)
	reg, err := st.Register(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	var fams []string
	for _, r := range reg {
		fams = append(fams, r.Family)
	}
	cfg, fill := readerConfig(t), &askedFill{}
	h, err := httpapi.NewHandler(httpapi.Deps{
		Config: cfg, Build: buildinfo.Info{Version: "t", Commit: "c"}, ContractVersion: dbcontract.ContractVersion,
		Auth: planKeys{"k": auth.Principal{Key: access.Record{ID: "k", Environment: access.Live, ExpiresAt: time.Now().Add(time.Hour), Audience: access.AudienceOwn,
			Plan: access.Plan{Name: "t", UseClass: "consumer", Tier: "standard", Sources: fams, Scopes: []access.Scope{"roads", "weather"}}}}},
		Sources:  st,
		Features: features.New(features.Repositories{Register: st, Roads: st, Translations: st, TranslationFill: fill}, wire.FeatureSettings(cfg), time.Now),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"", "&lang=en"} {
		ctx, cancel := context.WithTimeout(context.Background(), testBound)
		q := httptest.NewRequestWithContext(ctx, http.MethodGet, "/v1/road-conditions?at="+num(s.at.Lat)+","+num(s.at.Lon)+lang, nil)
		q.Header.Set("Authorization", "Bearer k")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, q)
		cancel()
		body := w.Body.String()
		if w.Code != http.StatusOK {
			t.Fatalf("%q: %d %s", lang, w.Code, body)
		}
		for _, name := range []string{"Erika", "Mustermann", "23125"} {
			if strings.Contains(body, name) {
				t.Errorf("%q: the answer holds %q: %s", lang, name, body)
			}
		}
		for _, words := range []string{"Musterweg 3 · Aufbau einer Behelfsampel", "Beispielallee · Aufbau einer Behelfsampel", `"headline":"Kanalbau"`, `"place":"Musterweg 3"`, `"place":"Beispielallee"`,
			`"headline":"Gleisbau"`, `"description":"Halbseitig gesperrt."`, `"place":"Probekai 7"`} {
			if !strings.Contains(body, words) {
				t.Errorf("%q: the answer lacks %q: %s", lang, words, body)
			}
		}
	}
	asked := strings.Join(fill.texts, "\n")
	if !strings.Contains(asked, "Behelfsampel") || strings.Contains(asked, "Erika") || strings.Contains(asked, "Mustermann") || strings.Contains(asked, "23125") {
		t.Errorf("the translator is asked %q", asked)
	}
}

func (*askedFill) Mark() uint64 { return 0 }

func (*askedFill) Landed(uint64, string, []string) bool { return false }
