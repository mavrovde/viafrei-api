//go:build integration

package store_test

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/wire"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// The sources of domains.road_works, each with the credit line of its
// register row, and the place each is asked about.
var domainSources = []struct {
	family, credit string
	at             geo.Point
	cadence        string // seconds, as the platform's catalogue states it
}{
	{"bochum-baustellen", "Baustellen: Stadt Bochum, CC0 1.0 (https://opendata.ruhr/dataset/bochum-baustellen)", geo.Point{Lat: 51.4818, Lon: 7.2162}, "3600"},
	{"rostock-baustellen", "Baustellen: Hanse- und Universitätsstadt Rostock, CC0 1.0 (https://www.opendata-hro.de/dataset/baustellen)", geo.Point{Lat: 54.0887, Lon: 12.1405}, "86400"},
	{"norderstedt-baustellen", "Baustellen: Herausgeber: Stadtverwaltung Norderstedt, Datenlizenz Deutschland – Namensnennung – Version 2.0 (www.govdata.de/dl-de/by-2-0), bearbeitet (https://www.govdata.de/daten/-/details/baustelleninformation)", geo.Point{Lat: 53.7063, Lon: 9.9930}, "86400"},
}

// The two other publishers a work may also be carried by: a road
// administration's traffic messages and a Land's portal.
const (
	adminFamily = "roadworks_nrw_lvz"
	landFamily  = "sh_baustellen"
	// a Land's roadworks messages, and the police's of every Land
	landMessages   = "roadworks_mv"
	policeMessages = "nms_events"
)

// domainSeed registers the sources as the platform does (their catalogue
// rows; the register rows are the database release's), the two other
// publishers, and plants works.
func domainSeed(works ...string) []string {
	rows := []string{}
	for _, s := range domainSources {
		label := "Creative Commons Zero 1.0 Universal (CC0 1.0)"
		if s.family == "norderstedt-baustellen" {
			label = "Datenlizenz Deutschland – Namensnennung – Version 2.0"
		}
		rows = append(rows, `insert into public.feed_catalog (feed_key, provider, display_name, licence_id, licence_label, attribution, cadence_s, enabled, published_by)
			values ('`+s.family+`', 'test', '`+s.family+`', 'cc0-1.0', '`+label+`', '`+s.credit+`', `+s.cadence+`, true, 'ingestor')
			on conflict (feed_key) do update set enabled = true`)
	}
	for _, f := range []string{adminFamily, landFamily, landMessages, policeMessages} {
		rows = append(rows, `insert into vf_seed.source (source_ref, domain, licence_code, attribution_text, terms_url, use_classes, freshness_target_s, stale_after_s, register_version)
			select '`+f+`', 'roads', 'CC BY 4.0', 'Synthetic works of `+f+`.', 'https://example.org/`+f+`', '{consumer,non_commercial,commercial}', 900, 2700, current_date
			where not exists (select 1 from contract_sources where source_ref = '`+f+`')`)
	}
	return append(rows, works...)
}

// work is a row of domains.road_works as its writer leaves it: the source,
// the publisher's key, the street, the restriction ("" for none), the point,
// the period (SQL) and more columns with their values.
func work(source, id, street, restriction string, lon, lat, from, until, more, values string) string {
	return `insert into domains.road_works (source_id, external_id, title, description, street, municipality, restriction, geom, starts_at, ends_at` + more + `)
		values ('` + source + `', '` + id + `', 'Leitungsarbeiten', 'laut Plan', '` + street + `', 'Musterstadt', nullif('` + restriction + `', ''),
		        st_setsrid(st_makepoint(` + lon + `, ` + lat + `), 4326), ` + from + `, ` + until + values + `)`
}

// num is v as SQL writes it.
func num(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

const (
	yesterday = `now() - interval '1 day'`
	nextWeek  = `now() + interval '7 days'`
)

// domainService is the road answers over st for a key that may read every
// family of its register but those without.
func domainService(t *testing.T, st *store.Store, without ...string) (*features.Service, access.Record) {
	t.Helper()
	reg, err := st.Register(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	var fams []string
	for _, r := range reg {
		if !slices.Contains(without, r.Family) {
			fams = append(fams, r.Family)
		}
	}
	k := access.Record{Plan: access.Plan{Name: "t", UseClass: "consumer", Tier: "standard", Sources: fams, Scopes: []access.Scope{"roads", "weather"}}}
	return features.New(features.Repositories{Register: st, Roads: st}, wire.FeatureSettings(readerConfig(t)), time.Now), k
}

// domainAnswer is the answer around at within 3 km, now or over the week
// ahead.
func domainAnswer(t *testing.T, svc *features.Service, k access.Record, at geo.Point, ahead bool) features.Conditions {
	t.Helper()
	f := roads.Filter{MinSeverity: roads.SeverityInfo}
	if ahead {
		now := time.Now()
		f.From, f.Until, f.Ahead = now, now.Add(7*24*time.Hour), true
	}
	c, err := svc.RoadConditions(bounded(t), k, roads.AreaQuery{At: at, RadiusM: 3000, Filter: f, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// credits are the credit lines of an answer by family.
func credits(c features.Conditions) map[string]string {
	out := map[string]string{}
	for _, f := range c.Families {
		out[f.Source.Family] = f.Source.AttributionText
	}
	return out
}

// domainIDs are the ids of the works of domains.road_works an answer lists.
func domainIDs(c features.Conditions) []string {
	var out []string
	for _, s := range c.Items {
		if strings.HasSuffix(s.Family, "-baustellen") {
			out = append(out, s.ID)
		}
	}
	slices.Sort(out)
	return out
}

// TestAWorkOfAnUnreadSourceIsMarkedStale: a source with no good read (ok,
// unchanged) within three of its cadences keeps its open works in the
// answer, as every store of the list does, and the answer marks it stale; a
// failing read is no good read. One read within them is not stale, whether
// or not that read changed anything, by its own cadence.
func TestAWorkOfAnUnreadSourceIsMarkedStale(t *testing.T) {
	req.Covers(t, "FR-ROAD-006")
	rows := []string{}
	for _, s := range domainSources {
		rows = append(rows, work(s.family, "open", "Musterstr. 5", "closed", num(s.at.Lon), num(s.at.Lat), yesterday, nextWeek, "", ""))
	}
	rows = append(domainSeed(rows...), `insert into public.feed_runs (feed_key, started_at, finished_at, status) values
		('bochum-baustellen', now() - interval '4 hours', now() - interval '4 hours', 'ok'),
		('bochum-baustellen', now() - interval '1 hour', now() - interval '1 hour', 'error'),
		('rostock-baustellen', now() - interval '4 days', now() - interval '4 days', 'ok'),
		('rostock-baustellen', now() - interval '1 hour', now() - interval '1 hour', 'unchanged'),
		('norderstedt-baustellen', now() - interval '4 hours', now() - interval '4 hours', 'ok')`)
	st, _ := private(t, rows...)
	svc, k := domainService(t, st)
	for i, stale := range []bool{true, false, false} {
		s := domainSources[i]
		c := domainAnswer(t, svc, k, s.at, false)
		if got := domainIDs(c); !slices.Equal(got, []string{"roadworks:" + s.family + ":open"}) {
			t.Errorf("%s lists %v", s.family, got)
		}
		j := slices.IndexFunc(c.Families, func(f provenance.Family) bool { return f.Source.Family == s.family })
		if j < 0 {
			t.Errorf("%s is not credited", s.family)
			continue
		}
		if f := c.Families[j].Assess(time.Now()); f.Stale != stale {
			t.Errorf("%s: stale %v, want %v (%+v)", s.family, f.Stale, stale, f)
		}
	}
}

// TestAPlaceListsTheDomainsRoadworks: each source's open roadworks are
// listed around its place, now and over a window ahead, with its own credit
// line, and in no other place, which does not cite it. A closed row, an ended
// one, one its writer holds back, one that does not touch traffic, and one
// outside the radius are not listed. A closure is a closure, a restricted
// road a lane closed, and a work with no effect stated only information.
func TestAPlaceListsTheDomainsRoadworks(t *testing.T) {
	req.Covers(t, "FR-ROAD-006")
	var works []string
	for _, s := range domainSources {
		lon, lat := num(s.at.Lon), num(s.at.Lat)
		works = append(works,
			work(s.family, "closed-road", "Musterstr. 5", "closed", lon, lat, yesterday, nextWeek, "", ""),
			work(s.family, "narrowed", "Beispielweg", "restricted", lon, lat, yesterday, nextWeek, "", ""),
			work(s.family, "beside", "Probeallee", "other", lon, lat, yesterday, nextWeek, "", ""),
			work(s.family, "unstated", "Testgasse", "", lon, lat, yesterday, nextWeek, "", ""),
			work(s.family, "gone", "Altweg", "closed", lon, lat, yesterday, nextWeek, ", closed_at", ", now()"),
			work(s.family, "ended", "Altweg", "closed", lon, lat, yesterday, `now() - interval '1 hour'`, "", ""),
			work(s.family, "held-back", "Altweg", "closed", lon, lat, yesterday, nextWeek, ", answerable", ", false"),
			work(s.family, "no-traffic", "Altweg", "closed", lon, lat, yesterday, nextWeek, ", affects_traffic", ", false"),
			work(s.family, "far", "Altweg", "closed", lon, num(s.at.Lat+0.1), yesterday, nextWeek, "", ""),
		)
	}
	st, _ := private(t, domainSeed(works...)...)
	svc, k := domainService(t, st)
	want := map[string]struct {
		kind     roads.Kind
		severity roads.Severity
		street   string
	}{
		"closed-road": {roads.KindClosure, roads.SeverityRoadClosed, "Musterstr. 5"},
		"narrowed":    {roads.KindRoadworks, roads.SeverityLaneClosed, "Beispielweg"},
		"beside":      {roads.KindRoadworks, roads.SeverityInfo, "Probeallee"},
		"unstated":    {roads.KindRoadworks, roads.SeverityInfo, "Testgasse"},
	}
	for _, s := range domainSources {
		for _, ahead := range []bool{false, true} {
			c := domainAnswer(t, svc, k, s.at, ahead)
			prefix := "roadworks:" + s.family + ":"
			if got := domainIDs(c); !slices.Equal(got, []string{prefix + "beside", prefix + "closed-road", prefix + "narrowed", prefix + "unstated"}) {
				t.Errorf("%s (ahead %v) lists %v", s.family, ahead, got)
			}
			for _, v := range c.Items {
				w, ok := want[strings.TrimPrefix(v.ID, prefix)]
				if v.Family != s.family || !ok {
					continue
				}
				if v.Kind != w.kind || v.Severity != w.severity || v.Blocked != (w.kind == roads.KindClosure) || v.Location == nil || v.DistanceM == nil ||
					v.Description == nil || *v.Description != w.street+" · laut Plan" || v.Headline != "Leitungsarbeiten" {
					t.Errorf("%s: %+v", v.ID, v)
				}
				// Its note is read at its point, with its street as a name, so it is translated.
				if v.Note.At == nil || *v.Note.At != *v.Location || v.Note.PlaceWords == nil || *v.Note.PlaceWords != w.street || !roads.NoteTranslated(v) {
					t.Errorf("%s: the note %+v", v.ID, v.Note)
				}
			}
			cited := credits(c)
			if cited[s.family] != s.credit {
				t.Errorf("%s (ahead %v) is credited %q", s.family, ahead, cited[s.family])
			}
			for _, other := range domainSources {
				if _, ok := cited[other.family]; ok && other.family != s.family {
					t.Errorf("the place of %s cites %s", s.family, other.family)
				}
			}
			if c.Counts[s.family] != 4 {
				t.Errorf("%s (ahead %v) counts %v", s.family, ahead, c.Counts)
			}
		}
	}
	// A place none of them covers lists none and cites none.
	c := domainAnswer(t, svc, k, geo.Point{Lat: 50.1, Lon: 8.7}, false)
	for _, s := range domainSources {
		if _, ok := credits(c)[s.family]; ok || len(domainIDs(c)) > 0 {
			t.Errorf("a place outside every source lists %v and cites %v", domainIDs(c), credits(c))
		}
	}
}

// TestASwitchedOffSourceGivesNoRoadworks: a source its owner switched off
// gives nothing and is not cited, whatever rows it left open, while the
// others answer on; nor does one the key may not read.
func TestASwitchedOffSourceGivesNoRoadworks(t *testing.T) {
	req.Covers(t, "FR-ROAD-006", "SEC-030")
	s := domainSources[0]
	other := domainSources[1]
	st, cp := private(t, domainSeed(
		work(s.family, "a", "Musterstr.", "closed", num(s.at.Lon), num(s.at.Lat), yesterday, nextWeek, "", ""),
		work(other.family, "b", "Musterstr.", "closed", num(s.at.Lon), num(s.at.Lat), yesterday, nextWeek, "", ""))...)
	svc, k := domainService(t, st)
	if got := domainIDs(domainAnswer(t, svc, k, s.at, false)); len(got) != 2 {
		t.Fatalf("both sources on: %v", got)
	}
	refused, rk := domainService(t, st, s.family)
	ownerless := domainAnswer(t, refused, rk, s.at, false)
	ownerExec(t, cp, `update public.feed_catalog set enabled = false where feed_key = '`+s.family+`'`)
	for name, c := range map[string]features.Conditions{"a key that may not read it": ownerless, "switched off": domainAnswer(t, svc, k, s.at, false)} {
		if _, cited := credits(c)[s.family]; cited || !slices.Equal(domainIDs(c), []string{"roadworks:" + other.family + ":b"}) {
			t.Errorf("%s: lists %v, cites %v", name, domainIDs(c), credits(c))
		}
	}
}

// TestAPermitOfSeveralPointsIsOneWork: a permit's points, each a row, are one
// work with the strongest restriction of them, though a weaker one is
// nearer; its distance is to its nearest point. A period stated in days
// (midnight UTC) runs to the end of its last Berlin day.
func TestAPermitOfSeveralPointsIsOneWork(t *testing.T) {
	req.Covers(t, "FR-ROAD-006")
	s := domainSources[0]
	day := `((now() at time zone 'Europe/Berlin')::date::timestamp at time zone 'UTC')`
	lat := num(s.at.Lat)
	st, _ := private(t, domainSeed(
		work(s.family, "12/2026:1:1", "Musterstr.", "", num(s.at.Lon), lat, day+` - interval '3 days'`, day, "", ""),
		work(s.family, "12/2026:2:2", "Musterstr.", "restricted", num(s.at.Lon+0.002), lat, day+` - interval '3 days'`, day, "", ""),
		work(s.family, "12/2026:3:3", "Musterstr.", "closed", num(s.at.Lon+0.004), lat, day+` - interval '3 days'`, day, "", ""),
		work(s.family, "13/2026:1:1", "Musterstr.", "restricted", num(s.at.Lon), lat, day+` - interval '3 days'`, day+` - interval '1 day'`, "", ""))...)
	svc, k := domainService(t, st)
	c := domainAnswer(t, svc, k, s.at, false)
	if got := domainIDs(c); !slices.Equal(got, []string{"roadworks:bochum-baustellen:12/2026"}) {
		t.Fatalf("lists %v: one permit in force on its last day, none that ended yesterday", got)
	}
	i := slices.IndexFunc(c.Items, func(v roads.Situation) bool { return v.Family == s.family })
	v := c.Items[i]
	if v.Kind != roads.KindClosure || v.DistanceM == nil || *v.DistanceM != 0 || v.Location == nil || v.Location.Lon < s.at.Lon+0.003 || c.Counts[s.family] != 1 {
		t.Errorf("the permit reads %+v, counts %v", v, c.Counts)
	}
	from, until := v.From.In(berlin(t)), v.Until
	if until == nil || from.Hour() != 0 || until.In(berlin(t)).Hour() != 0 || !until.After(time.Now()) {
		t.Errorf("the days read %s to %v", from, until)
	}
}

// titled is the row of work with the title its publisher gives it.
func titled(row, title string) string { return strings.Replace(row, "Leitungsarbeiten", title, 1) }

// message is a road administration's roadworks message, which names its place
// and works in a comment, as the platform stores it.
func message(id, comment, lon, lat, from, until string) string {
	return `insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, geom,
	    overall_start, overall_end, source_feed, feed_ts, first_seen_at, updated_at, last_seen_at)
	 values ('` + adminFamily + `', 'adm', '` + id + `', 1,
	  '{"situationRecord": [{"generalPublicComment": [{"comment": [{"values": [{"value": [{"#text": "` + comment + `"}]}]}]}]}]}',
	  'constructionWorks', 'L651', st_setsrid(st_makepoint(` + lon + `, ` + lat + `), 4326), ` + from + `, ` + until + `, '` + adminFamily + `', now(), now(), now(), now())`
}

// portal is a site of a Land's roadworks portal.
func portal(id, title, place, lon, lat, from, until string) string {
	return `insert into opendata_roadworks (source_feed, source_publisher, site_id, kind, title, closure, props, geom, anchor, content_hash,
	    first_seen_at, last_seen_at, starts_at, ends_at, place_text)
	 select '` + landFamily + `', 'Synthetic Land', '` + id + `', 'roadworks', '` + title + `', false, '{}', p.g, p.g, 'h', now(), now(), ` + from + `, ` + until + `, '` + place + `'
	 from (select st_setsrid(st_makepoint(` + lon + `, ` + lat + `), 4326) g) p`
}

// TestAWorkTwoPublishersCarryIsListedOnce: a city's work a road
// administration's message states too (one bridge), or a Land's portal (one
// kind of works over the same days), is listed once with both credited, and
// as the stricter of the two: a closure is never hidden behind a message of a
// lane closed. A dig beside the bridge on the same street, a work on another
// street, one farther away and one of another time are listed beside it.
func TestAWorkTwoPublishersCarryIsListedOnce(t *testing.T) {
	req.Covers(t, "FR-ROAD-006", "SEC-030")
	bochum, norder := domainSources[0], domainSources[2]
	lon, lat := num(bochum.at.Lon), num(bochum.at.Lat)
	nlon, nlat := num(norder.at.Lon), num(norder.at.Lat)
	const bridge = "Munscheider Str. 12 (Musterbachbrücke) gem. Plan"
	st, _ := private(t, domainSeed(
		message("bridge", `Brückenneubau L 651 / Bochum, Munscheider Straße\nErsatzneubau Musterbachbrücke`, lon, lat, yesterday, `now() + interval '2 days'`),
		portal("land-1", "Leitungsarbeiten Gas", "L 82, Ulzburger Straße", nlon, nlat, yesterday, nextWeek),
		titled(work(bochum.family, "twin:1", bridge, "restricted", num(bochum.at.Lon+0.0013), lat, yesterday, nextWeek, "", ""), "Brückenbauarbeiten"),
		// the permit's other point, nearer to nothing: the permit is one work
		titled(work(bochum.family, "twin:2", bridge, "closed", num(bochum.at.Lon+0.02), lat, yesterday, nextWeek, "", ""), "Brückenbauarbeiten"),
		work(bochum.family, "dig", "Munscheider Str. 14 (Musterbachbrücke)", "restricted", lon, lat, yesterday, nextWeek, "", ""),
		work(bochum.family, "street", "Hattinger Str. 3", "restricted", lon, lat, yesterday, nextWeek, "", ""),
		titled(work(bochum.family, "away", bridge, "restricted", num(bochum.at.Lon+0.005), lat, yesterday, nextWeek, "", ""), "Brückenbauarbeiten"),
		titled(work(bochum.family, "later", bridge, "restricted", lon, lat, `now() + interval '3 days'`, `now() + interval '4 days'`, "", ""), "Brückenbauarbeiten"),
		work(norder.family, "twin", "Ulzburger Str. 7", "restricted", nlon, nlat, yesterday, nextWeek, "", ""),
	)...)
	svc, k := domainService(t, st)
	const closure, land = "roadworks:bochum-baustellen:twin", "roadworks:" + landFamily + ":land-1"
	c := domainAnswer(t, svc, k, bochum.at, false)
	if got := domainIDs(c); !slices.Equal(got, []string{"roadworks:bochum-baustellen:away", "roadworks:bochum-baustellen:dig", "roadworks:bochum-baustellen:street", closure}) {
		t.Errorf("Bochum lists %v beside the administration's message", got)
	}
	if slices.ContainsFunc(c.Items, func(v roads.Situation) bool { return v.ID == "datex:adm:bridge" }) {
		t.Error("the message of the milder state is listed beside the closure it states too")
	}
	assertTwin(t, c, closure, adminFamily, "Synthetic works of "+adminFamily+".", "Brückenneubau", "Ersatzneubau")
	if i := slices.IndexFunc(c.Items, func(v roads.Situation) bool { return v.ID == closure }); i < 0 || c.Items[i].Kind != roads.KindClosure || !c.Items[i].Blocked {
		t.Error("the closure is not shown as a closure")
	}
	if got := domainIDs(domainAnswer(t, svc, k, bochum.at, true)); !slices.Contains(got, "roadworks:bochum-baustellen:later") {
		t.Errorf("the week ahead lists %v: a work that begins after the message ends is another", got)
	}
	n := domainAnswer(t, svc, k, norder.at, false)
	assertTwin(t, n, land, norder.family, norder.credit, "Ulzburger Str. 7", "laut Plan")
	if got := domainIDs(n); len(got) != 0 {
		t.Errorf("Norderstedt lists %v beside the Land's site of the same state", got)
	}
	// A key that may not read the administration gets the city's own row.
	alone, ak := domainService(t, st, adminFamily)
	if a := domainAnswer(t, alone, ak, bochum.at, false); !slices.Contains(domainIDs(a), closure) || credits(a)[adminFamily] != "" {
		t.Errorf("without the administration Bochum lists %v, credits %v", domainIDs(a), credits(a))
	}
	closures, err := svc.RoadConditions(bounded(t), k, roads.AreaQuery{At: bochum.at, RadiusM: 3000, Limit: 50,
		Filter: roads.Filter{MinSeverity: roads.SeverityRoadClosed}})
	if err != nil || !slices.Equal(domainIDs(closures), []string{closure}) {
		t.Errorf("the closures alone list %v: %v", domainIDs(closures), err)
	}
}

// TestACityWorkAMessageStatesIsListedOnce: a city's closure the messages of
// its Land (Rostock) or of the police (Bochum) state too, on the same street
// over the same days, is listed once, as the city's row, with both credited.
// The other city has no such work and lists none. It cites the source of the
// messages, one of those asked for them, as every answer without a situation
// does, and never the first city.
func TestACityWorkAMessageStatesIsListedOnce(t *testing.T) {
	req.Covers(t, "FR-ROAD-006", "SEC-030")
	for _, c := range []struct {
		city, elsewhere int // of domainSources
		messages        string
	}{{1, 0, landMessages}, {0, 1, policeMessages}} {
		city, elsewhere := domainSources[c.city], domainSources[c.elsewhere]
		t.Run(city.family, func(t *testing.T) {
			lon, lat := num(city.at.Lon), num(city.at.Lat)
			st, _ := private(t, domainSeed(
				strings.ReplaceAll(message("twin", "Musterallee, Leitungsarbeiten", lon, lat, yesterday, nextWeek), adminFamily, c.messages),
				work(city.family, "twin", "Musterallee 3", "closed", num(city.at.Lon+0.001), lat, yesterday, nextWeek, "", ""),
			)...)
			svc, k := domainService(t, st)
			got := domainAnswer(t, svc, k, city.at, false)
			assertTwin(t, got, "roadworks:"+city.family+":twin", c.messages, "Synthetic works of "+c.messages+".")
			if len(got.Items) != 1 || credits(got)[city.family] != city.credit {
				t.Errorf("lists %d situations, credits %v", len(got.Items), credits(got))
			}
			other := domainAnswer(t, svc, k, elsewhere.at, false)
			if cited := credits(other); len(other.Items) != 0 || cited[city.family] != "" || cited[c.messages] == "" {
				t.Errorf("the place of %s lists %v and cites %v", elsewhere.family, domainIDs(other), cited)
			}
		})
	}
}

// TestTwoWorksOnOneStreetStayTwo: a street, a distance and overlapping days
// are no evidence that two publishers mean one work. A dig beside a
// resurfacing stays two, over other days or over the same; so do bridge works
// on a bridge named by its kind alone, and two works over the same days whose
// titles share only words any works may carry.
func TestTwoWorksOnOneStreetStayTwo(t *testing.T) {
	req.Covers(t, "FR-ROAD-006")
	s := domainSources[0]
	lon, lat := num(s.at.Lon), num(s.at.Lat)
	st, _ := private(t, domainSeed(
		portal("surface", "Deckenerneuerung", "Musterallee", lon, lat, yesterday, nextWeek),
		portal("footbridge", "Brückensanierung an der Fußgängerbrücke", "Beispielallee", lon, lat, yesterday, nextWeek),
		portal("generic", "Leitungsarbeiten: Vollsperrung der Fahrbahn, Straßenbauarbeiten", "Probenallee", lon, lat, yesterday, nextWeek),
		titled(work(s.family, "generic", "Probenallee 9", "closed", lon, lat, yesterday, nextWeek, "", ""), "Kranarbeiten, Straßenbauarbeiten, Vollsperrung der Fahrbahn"),
		work(s.family, "dig-same-days", "Musterallee 3", "closed", lon, lat, yesterday, nextWeek, "", ""),
		titled(work(s.family, "surface-other-days", "Musterallee 5", "restricted", lon, lat, `now() - interval '20 days'`, `now() + interval '30 days'`, "", ""), "Deckenerneuerung"),
		titled(work(s.family, "footbridge", "Beispielallee 1 (Fußgängerbrücke)", "restricted", lon, lat, `now() - interval '20 days'`, nextWeek, "", ""), "Brückenbauarbeiten"),
	)...)
	svc, k := domainService(t, st)
	assertUnfolded(t, domainAnswer(t, svc, k, s.at, false), []string{"roadworks:" + landFamily + ":footbridge", "roadworks:" + landFamily + ":generic", "roadworks:" + landFamily + ":surface",
		"roadworks:bochum-baustellen:dig-same-days", "roadworks:bochum-baustellen:footbridge", "roadworks:bochum-baustellen:generic", "roadworks:bochum-baustellen:surface-other-days"})
}

// TestASituationNeverStandsForTwoWorks: when two works match one situation
// neither is folded, so no work's title or period is lost.
func TestASituationNeverStandsForTwoWorks(t *testing.T) {
	req.Covers(t, "FR-ROAD-006")
	s := domainSources[1]
	lon, lat := num(s.at.Lon), num(s.at.Lat)
	st, _ := private(t, domainSeed(
		portal("land-2", "Leitungsarbeiten", "Musterallee", lon, lat, yesterday, nextWeek),
		work(s.family, "one", "Musterallee 3", "closed", lon, lat, yesterday, nextWeek, "", ""),
		work(s.family, "two", "Musterallee 40", "restricted", lon, lat, yesterday, nextWeek, "", ""),
	)...)
	svc, k := domainService(t, st)
	assertUnfolded(t, domainAnswer(t, svc, k, s.at, false), []string{"roadworks:" + landFamily + ":land-2", "roadworks:rostock-baustellen:one", "roadworks:rostock-baustellen:two"})
}

// assertUnfolded checks that c lists each city roadwork of want and no other,
// none standing for another.
func assertUnfolded(t *testing.T, c features.Conditions, want []string) {
	t.Helper()
	var got []string
	for _, v := range c.Items {
		if strings.HasPrefix(v.ID, "roadworks:") {
			got = append(got, v.ID)
		}
		if len(v.AlsoFrom) > 0 {
			t.Errorf("%s stands for %v", v.ID, v.AlsoFrom)
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("lists %v, want %v", got, want)
	}
}

// assertTwin checks that c lists the situation id once, standing for a work
// of family, credits family by its line and shows none of that work's words
// (theirs): what is shown is the text of the one source the item is of.
func assertTwin(t *testing.T, c features.Conditions, id, family, credit string, theirs ...string) {
	t.Helper()
	n := 0
	for _, v := range c.Items {
		if v.ID == id {
			n++
			if !slices.Equal(v.AlsoFrom, []string{family}) {
				t.Errorf("%s stands for %v, want %s", id, v.AlsoFrom, family)
			}
			shown, err := json.Marshal(v)
			for _, words := range theirs {
				if err != nil || strings.Contains(string(shown), words) {
					t.Errorf("%s shows %q of %s: %s %v", id, words, family, shown, err)
				}
			}
		} else if len(v.AlsoFrom) > 0 {
			t.Errorf("%s stands for %v", v.ID, v.AlsoFrom)
		}
	}
	if n != 1 || credits(c)[family] != credit {
		t.Errorf("%s is listed %d times, %s credited %q", id, n, family, credits(c)[family])
	}
}
