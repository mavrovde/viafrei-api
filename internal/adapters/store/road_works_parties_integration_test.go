//go:build integration

package store_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestACityRoadworkCarriesItsPlaceAndParties: each source's own field is read
// for its own role, only a reviewed name is answered and every other is
// counted, the publishing authority is never taken for a party, and the
// place is the published one, a no-stopping zone's house number with it, up to
// a party's name.
func TestACityRoadworkCarriesItsPlaceAndParties(t *testing.T) {
	req.Covers(t, "FR-ROAD-006", "SEC-030")
	at := geo.Point{Lat: 51.2, Lon: 9.2}
	works := []struct {
		family, props, place string
		wantPlace            string
		want                 []roads.WorksParty
		unlisted             int
	}{
		{"aachen_baustellen", `{"bauherr": "Regionetz  Betrieb", "firma": "Erika Mustermann"}`, "Musterstraße 1", "Musterstraße 1",
			[]roads.WorksParty{{Role: roads.WorksClient, Name: "Regionetz Betrieb", Kind: roads.WorksCompany}}, 1},
		{"freiburg_baustellen", `{"bauherr": "Regierungspräsidium Freiburg"}`, "Musterweg", "Musterweg",
			[]roads.WorksParty{{Role: roads.WorksClient, Name: "Regierungspräsidium Freiburg", Kind: roads.WorksPublic}}, 0},
		{"dortmund_baustellen", `{"auftraggeber": "Stadt Dortmund"}`, "Musterallee", "Musterallee",
			[]roads.WorksParty{{Role: roads.WorksClient, Name: "Stadt Dortmund", Kind: roads.WorksPublic}}, 0},
		{"kiel_baustellen", `{"Verantwortlich": "SW Kiel"}`, "Musterkai", "Musterkai",
			[]roads.WorksParty{{Role: roads.WorksResponsible, Name: "SW Kiel", Kind: roads.WorksCompany}}, 0},
		{"karlsruhe_baustellen", `{"verursacher": "Tiefbauamt"}`, "Musterring", "Musterring",
			[]roads.WorksParty{{Role: roads.WorksRequester, Name: "Tiefbauamt", Kind: roads.WorksPublic}}, 0},
		{"karlsruhe_veranstaltungen", `{"verursacher": "Erika Mustermann"}`, "Musterplatz", "Musterplatz", nil, 1},
		{"muenchen_baustellen", `{"art": "Vorübergehendes Haltverbot"}`, "Musterstraße 12", "Musterstraße 12", nil, 0},
		{"stuttgart_baustellen", `{"bauherr": "Stadt Dortmund", "art": "Haltverbot"}`, "Musterstraße 7, Bauherr: Erika Mustermann", "Musterstraße 7", nil, 0},
	}
	fams := []string{"hh_bauweiser"}
	for _, w := range works {
		fams = append(fams, w.family)
	}
	var rows []string
	for _, f := range fams {
		rows = append(rows, `insert into vf_seed.source (source_ref, domain, licence_code, attribution_text, terms_url, use_classes, freshness_target_s, stale_after_s, register_version)
			select '`+f+`', 'roads', 'CC BY 4.0', 'Synthetic works of `+f+`.', 'https://example.org/`+f+`', '{consumer,non_commercial,commercial}', 900, 2700, current_date
			where not exists (select 1 from contract_sources where source_ref = '`+f+`')`)
	}
	for _, w := range works {
		rows = append(rows, `insert into opendata_roadworks (source_feed, source_publisher, site_id, kind, title, organisation, props, geom, anchor, content_hash, first_seen_at, last_seen_at, starts_at, ends_at, place_text)
			values ('`+w.family+`', 'Synthetic city', 'one', 'roadworks', 'Leitungsarbeiten', 'Stadt Dortmund', '`+w.props+`',
			        st_setsrid(st_makepoint(9.2, 51.2), 4326), st_setsrid(st_makepoint(9.2, 51.2), 4326), md5('`+w.family+`'), `+yesterday+`, now(), `+yesterday+`, `+nextWeek+`, '`+w.place+`')`)
	}
	rows = append(rows, `insert into hh_roadworks (site_id, title, organisation, released, props, geom, content_hash, first_seen_at, last_seen_at, source_feed, source_publisher, starts_on, ends_on)
		values ('one', 'Musterdamm', 'HAMBURG WASSER', true, '{}', st_setsrid(st_makepoint(9.2, 51.2), 4326), md5('hh'), `+yesterday+`, now(), 'hh_bauweiser', 'Synthetic city', current_date - 1, current_date + 7)`)
	st, _ := private(t, rows...)
	svc, k := domainService(t, st)
	got := map[string]roads.Situation{}
	for _, s := range domainAnswer(t, svc, k, at, false).Items {
		if strings.HasSuffix(s.ID, ":one") {
			got[s.Family] = s
		}
	}
	for _, w := range works {
		s, ok := got[w.family]
		if !ok || s.PlaceText == nil || *s.PlaceText != w.wantPlace || !slices.Equal(s.Works, w.want) || s.WorksUnlisted != w.unlisted {
			t.Errorf("%s: listed %v, place %v, parties %v, %d not listed", w.family, ok, s.PlaceText, s.Works, s.WorksUnlisted)
		}
	}
	if s := got["hh_bauweiser"]; s.PlaceText != nil || !slices.Equal(s.Works, []roads.WorksParty{{Role: roads.WorksClient, Name: "HAMBURG WASSER", Kind: roads.WorksCompany}}) {
		t.Errorf("Hamburg: place %v, parties %v", s.PlaceText, s.Works)
	}
}
