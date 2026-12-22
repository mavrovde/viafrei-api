//go:build integration

package store_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// TestATrafficMessageCarriesItsOwnWords: a traffic message's situation
// carries its publisher's description as its description, as the
// platform's road card shows it as the row's note, and what that card
// names the note's places by: the publisher's place words, the ends of its
// located stretch, its road as published, its stated type and the centre
// of its location; for a queue message, the platform's two tests its kind
// is read by. A message without a description keeps none, and the
// road operator's own read is untouched by it (the lamp's summary reads
// neither).
func TestATrafficMessageCarriesItsOwnWords(t *testing.T) {
	payload := `{"situationRecord": [{"generalPublicComment": [{"comment": {"values": {"value": [{"#text": "Vollsperrung zwischen Hainholz und Rosenhang."}]}}}]}],
  "headerInformation": {"headerInformationExtension": {"EventName": {"#text": "Ortsdurchfahrt Hainholz"}}}}`
	queue := `{"situationRecord": [{"generalPublicComment": [{"comment": {"values": {"value": [{"#text": "Baustelle, Fahrstreifen verengt."}]}}}]}]}`
	st, _ := private(t, `insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, geom,
    overall_start, overall_end, source_feed, feed_ts, first_seen_at, updated_at, last_seen_at, referent_from, referent_to)
  values ('note', 'note', 'n1', 1, '`+payload+`', 'roadworks', 'B 9901',
    st_setsrid(st_makepoint(9.5, 51.3), 4326), now() - interval '1 day', now() + interval '1 day', 'note', now(), now(), now(), now(), 'Hainholz', 'Rosenhang'),
         ('note', 'note', 'n2', 1, '{}', 'roadworks', null,
    st_setsrid(st_makepoint(9.6, 51.3), 4326), now() - interval '1 day', now() + interval '1 day', 'note', now(), now(), now(), now(), null, null),
         ('note', 'note', 'n3', 1, '`+queue+`', 'abnormalTraffic', 'A 5',
    st_setsrid(st_makepoint(9.7, 51.3), 4326), now() - interval '1 day', now() + interval '1 day', 'note', now(), now(), now(), now(), null, null)`)
	ctx := bounded(t)
	got, err := st.Situations(ctx, []string{"datex:note:n1", "datex:note:n2", "datex:note:n3"}, []string{"note"}, time.Now().Add(-time.Hour))
	if err != nil || len(got) != 3 {
		t.Fatalf("%d situations, %v", len(got), err)
	}
	slices.SortFunc(got, func(a, b roads.Situation) int { return strings.Compare(a.ID, b.ID) })
	v, n := got[0], got[0].Note
	if v.Description == nil || *v.Description != "Vollsperrung zwischen Hainholz und Rosenhang." ||
		n.PlaceWords == nil || *n.PlaceWords != "Ortsdurchfahrt Hainholz" || n.ReferentFrom == nil || *n.ReferentFrom != "Hainholz" ||
		n.ReferentTo == nil || *n.ReferentTo != "Rosenhang" || n.Road == nil || *n.Road != "B 9901" ||
		n.EventType == nil || *n.EventType != "roadworks" || n.At == nil || *n.At != (geo.Point{Lat: 51.3, Lon: 9.5}) {
		t.Errorf("situation %+v note %+v", v, n)
	}
	if w := got[1]; w.Description != nil || w.Note.PlaceWords != nil || w.Note.Road != nil || w.Note.At == nil || w.Note.JamRecord != nil || w.Note.WorksText != nil {
		t.Errorf("without words %+v", w)
	}
	// A queue message that states no active queue is no queue record, and
	// its words speak of works: the platform reads it as works.
	if q := got[2].Note; q.JamRecord == nil || *q.JamRecord || q.WorksText == nil || !*q.WorksText {
		t.Errorf("queue record %v, works words %v", q.JamRecord, q.WorksText)
	}
	near, err := st.SituationsNear(ctx, roads.AreaQuery{At: geo.Point{Lat: 51.3, Lon: 9.5}, RadiusM: 1000, Limit: 10},
		roads.Families{Roads: []string{"note"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(near.Items) != 1 || near.Items[0].Description == nil || near.Items[0].Note.PlaceWords == nil {
		t.Errorf("near %+v", near.Items)
	}
}

// Works whose first record names them are described by that name, where the
// street stands, above the kind of works; a name that says no more than the
// kind, or holds no word, leaves the first comment as it was.
func TestWorksAreDescribedByTheirName(t *testing.T) {
	comment := func(kind, text string) string {
		return `{"comment": [{"values": [{"value": [{"#text": "` + text + `"}]}]}],
      "commentExtension": [{"commentExtended": [{"commentType2": [{"#text": "` + kind + `"}]}]}]}`
	}
	cases := []struct{ key, kind, name, want string }{
		{"street", "Kanalisationsarbeiten", "Vollsperrung der Musterstraße", "Vollsperrung der Musterstraße\nKanalisationsarbeiten"},
		{"same", "Sonstiges", "Sonstiges", "Sonstiges"},
		{"year", "Vollausbau", "2026", "Vollausbau"},
	}
	rows := make([]string, len(cases))
	for i, c := range cases {
		rows[i] = `('note', 'note', '` + c.key + `', 1, '{"situationRecord": [{"generalPublicComment": [` + comment("roadworksType", c.kind) + `, ` +
			comment("routeRecommendation", "Richtung Neudorf") + `, ` + comment("roadworksName", c.name) + `]}]}', 'maintenanceWorks',
    st_setsrid(st_makepoint(9.5, 51.3), 4326), now() - interval '1 day', now() + interval '1 day', 'note', now(), now(), now(), now())`
	}
	st, _ := private(t, `insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, geom,
    overall_start, overall_end, source_feed, feed_ts, first_seen_at, updated_at, last_seen_at) values `+strings.Join(rows, ",\n"))
	near, err := st.SituationsNear(bounded(t), roads.AreaQuery{At: geo.Point{Lat: 51.3, Lon: 9.5}, RadiusM: 1000, Limit: 10},
		roads.Families{Roads: []string{"note"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, v := range near.Items {
		if v.Description != nil {
			got[strings.TrimPrefix(v.ID, "datex:note:")] = *v.Description
		}
	}
	for _, c := range cases {
		if got[c.key] != c.want {
			t.Errorf("%s: %q, want %q", c.key, got[c.key], c.want)
		}
	}
}
