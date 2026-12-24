//go:build integration

package store_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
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

// TestAWorkIsToldByItsRecordInForce: a work of many records is told by the one
// in force, else by the next to begin, else by the last that ended; of several
// in force by the one that began last, and of several that share their times by
// the first of their words. A record that says nothing tells no work while
// another beside it does. The order the publisher sends them in changes
// nothing, so a publication that only sorts them anew asks no translation. The
// kind of works is given apart from the name it stands under.
func TestAWorkIsToldByItsRecordInForce(t *testing.T) {
	type rec struct {
		name, kind string
		from, to   int // hours from now
	}
	at := time.Now().UTC().Truncate(time.Hour)
	stamp := func(h int) string { return at.Add(time.Duration(h) * time.Hour).Format(time.RFC3339) }
	cases := []struct {
		key  string
		recs []rec
		want string
	}{
		{"in-force", []rec{{"Bauphase eins", "Asphalt", -90, -50}, {"Bauphase zwei", "Sperrung", -40, 40}, {"Bauphase drei", "Asphalt", 50, 90}}, "Bauphase zwei\nSperrung"},
		{"began-last", []rec{{"Bauphase lang", "Asphalt", -90, 90}, {"Bauphase kurz", "Asphalt", -5, 5}}, "Bauphase kurz\nAsphalt"},
		{"next", []rec{{"Bauphase eins", "Asphalt", -90, -50}, {"Bauphase drei", "Asphalt", 70, 90}, {"Bauphase zwei", "Asphalt", 50, 60}}, "Bauphase zwei\nAsphalt"},
		{"last", []rec{{"Bauphase eins", "Asphalt", -90, -50}, {"Bauphase zwei", "Asphalt", -40, -10}}, "Bauphase zwei\nAsphalt"},
		{"same-times", []rec{{"Rampe B", "Asphalt", -5, 5}, {"Rampe A", "Sperrung", -5, 5}, {"Rampe A", "Asphalt", -5, 5}}, "Rampe A\nAsphalt"},
		{"wordless-began-last", []rec{{"Bauphase eins", "Asphalt", -90, 90}, {"", "", -20, 90}}, "Bauphase eins\nAsphalt"},
		{"wordless-next", []rec{{"Bauphase eins", "Asphalt", -90, -50}, {"", "", 20, 90}, {"Bauphase zwei", "Asphalt", 40, 90}}, "Bauphase zwei\nAsphalt"},
		{"wordless-last", []rec{{"Bauphase eins", "Asphalt", -90, -50}, {"", "", -40, -10}}, "Bauphase eins\nAsphalt"},
		{"own-words", []rec{{"", "Vollsperrung bis morgen.", -90, -50}, {"", "Einspurig befahrbar.", -5, 5}}, "Einspurig befahrbar."},
	}
	comment := func(kind, text string) string {
		ext := ""
		if kind != "" {
			ext = `, "commentExtension": [{"commentExtended": [{"commentType2": [{"#text": "` + kind + `"}]}]}]`
		}
		return `{"comment": [{"values": [{"value": [{"#text": "` + text + `"}]}]}]` + ext + `}`
	}
	row := func(key string, recs []rec) string {
		var full []string
		for _, v := range recs {
			words := ""
			if v.kind != "" {
				words = comment("", v.kind)
			}
			if v.name != "" {
				words = comment("roadworksName", v.name) + ", " + comment("roadworksType", v.kind)
			}
			full = append(full, fmt.Sprintf(`{"validity": [{"validityTimeSpecification": [{"overallStartTime": [{"#text": %q}], "overallEndTime": [{"#text": %q}]}]}], "generalPublicComment": [%s]}`,
				stamp(v.from), stamp(v.to), words))
		}
		return `('note', 'note', '` + key + `', 1, '{"situationRecord": [` + strings.Join(full, ", ") + `]}', 'maintenanceWorks',
    st_setsrid(st_makepoint(9.5, 51.3), 4326), now() - interval '90 days', now() + interval '90 days', 'note', now(), now(), now(), now())`
	}
	var rows []string
	for _, c := range cases {
		rows = append(rows, row(c.key, c.recs))
		back := slices.Clone(c.recs)
		slices.Reverse(back)
		rows = append(rows, row(c.key+"-resorted", back))
	}
	st, _ := private(t, `insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, geom,
    overall_start, overall_end, source_feed, feed_ts, first_seen_at, updated_at, last_seen_at) values `+strings.Join(rows, ",\n"))
	near, err := st.SituationsNear(bounded(t), roads.AreaQuery{At: geo.Point{Lat: 51.3, Lon: 9.5}, RadiusM: 1000, Limit: 50},
		roads.Families{Roads: []string{"note"}}, time.Now())
	if err != nil || len(near.Items) != 2*len(cases) {
		t.Fatalf("%d situations, %v", len(near.Items), err)
	}
	for _, v := range near.Items {
		key, _ := strings.CutSuffix(strings.TrimPrefix(v.ID, "datex:note:"), "-resorted")
		c := cases[slices.IndexFunc(cases, func(c struct {
			key  string
			recs []rec
			want string
		}) bool {
			return c.key == key
		})]
		name, kind, named := strings.Cut(c.want, "\n")
		if v.Description == nil || *v.Description != c.want {
			t.Errorf("%s is told as %+v, want %q", v.ID, v, c.want)
		}
		if named != (v.Note.WorksKind != nil) || named && *v.Note.WorksKind != kind {
			t.Errorf("%s: the kind apart from %q is %v, want %q", v.ID, name, v.Note.WorksKind, kind)
		}
	}
}

// TestEveryReadTellsAWorkByItsRecordInForce: the road page's list and a
// motorway's plans tell a work by the record the situation read tells it by:
// its words there, its name here.
func TestEveryReadTellsAWorkByItsRecordInForce(t *testing.T) {
	record := func(name string, from, to int) string {
		at := func(h int) string { return time.Now().UTC().Add(time.Duration(h) * time.Hour).Format(time.RFC3339) }
		value := func(text string) string { return `[{"values": [{"value": [{"#text": "` + text + `"}]}]}]` }
		return `{"validity": [{"validityTimeSpecification": [{"overallStartTime": [{"#text": "` + at(from) + `"}], "overallEndTime": [{"#text": "` + at(to) + `"}]}]}],
  "generalPublicComment": [{"comment": ` + value(name) + `, "commentExtension": [{"commentExtended": [{"commentType2": [{"#text": "roadworksName"}]}]}]}]}`
	}
	st, _ := private(t, append(plansSeed, `insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number,
    overall_start, overall_end, source_feed, first_seen_at, updated_at, last_seen_at)
  values ('roadworks_akd', 'a', 'phases', 1, '{"situationRecord": [`+record("Bauphase eins", -90, -50)+`, `+record("Bauphase zwei", -40, 40)+`]}',
    'MaintenanceWorks', 'A101', now() - interval '90 hours', now() + interval '90 hours', 'roadworks_akd', now(), now(), now())`)...)
	plans, err := st.MotorwayPlans(bounded(t), "A101", roads.PlanReadFamilies(), time.Now(), false)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(plans.Rows, func(r roads.StrategyRow) bool { return r.PublicationID == "phases" })
	if i < 0 || plans.Rows[i].Name == nil || *plans.Rows[i].Name != "Bauphase zwei" {
		t.Errorf("the plan at %d of %+v", i, plans.Rows)
	}
	page, err := st.RoadSituations(bounded(t), catalogue.RoadPage{Key: "A101"}, []string{"roadworks_akd"}, time.Now(), 40)
	if err != nil {
		t.Fatal(err)
	}
	j := slices.IndexFunc(page, func(r catalogue.RoadSituationRow) bool { return r.PublicationID == "phases" })
	if j < 0 || page[j].DetailText == nil || *page[j].DetailText != "Bauphase zwei" {
		t.Errorf("the road page's row at %d of %+v", j, page)
	}
}
