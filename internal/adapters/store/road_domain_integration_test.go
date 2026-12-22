//go:build integration

package store_test

import (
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
}{
	{"bochum-baustellen", "Baustellen: Stadt Bochum, CC0 1.0 (https://opendata.ruhr/dataset/bochum-baustellen)", geo.Point{Lat: 51.4818, Lon: 7.2162}},
	{"rostock-baustellen", "Baustellen: Hanse- und Universitätsstadt Rostock, CC0 1.0 (https://www.opendata-hro.de/dataset/baustellen)", geo.Point{Lat: 54.0887, Lon: 12.1405}},
	{"norderstedt-baustellen", "Baustellen: Herausgeber: Stadtverwaltung Norderstedt, Datenlizenz Deutschland – Namensnennung – Version 2.0 (www.govdata.de/dl-de/by-2-0), bearbeitet (https://www.govdata.de/daten/-/details/baustelleninformation)", geo.Point{Lat: 53.7063, Lon: 9.9930}},
}

// The two other publishers a work may also be carried by: a road
// administration's traffic messages and a Land's portal.
const (
	adminFamily = "roadworks_nrw_lvz"
	landFamily  = "sh_baustellen"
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
			values ('`+s.family+`', 'test', '`+s.family+`', 'cc0-1.0', '`+label+`', '`+s.credit+`', 3600, true, 'ingestor')
			on conflict (feed_key) do update set enabled = true`)
	}
	for _, f := range []string{adminFamily, landFamily} {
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

// TestAWorkTwoPublishersCarryIsListedOnce: a city's work a road
// administration's message states too, or a Land's portal, is listed once, as
// the other publisher's situation, with both credited. A work on another
// street, one farther away and one of another time are listed beside it.
func TestAWorkTwoPublishersCarryIsListedOnce(t *testing.T) {
	req.Covers(t, "FR-ROAD-006", "SEC-030")
	bochum, norder := domainSources[0], domainSources[2]
	lon, lat := num(bochum.at.Lon), num(bochum.at.Lat)
	nlon, nlat := num(norder.at.Lon), num(norder.at.Lat)
	st, _ := private(t, domainSeed(
		`insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, geom,
		    overall_start, overall_end, source_feed, feed_ts, first_seen_at, updated_at, last_seen_at)
		 values ('`+adminFamily+`', 'adm', 'bridge', 1,
		  '{"situationRecord": [{"generalPublicComment": [{"comment": [{"values": [{"value": [{"#text": "Brückenneubau"}]}]}]},
		    {"comment": [{"values": [{"value": [{"#text": "L 651 / Bochum, Munscheider Straße\nErsatzneubau"}]}]}]}]}]}',
		  'constructionWorks', 'L651', st_setsrid(st_makepoint(`+lon+`, `+lat+`), 4326), `+yesterday+`, now() + interval '2 days', '`+adminFamily+`', now(), now(), now(), now())`,
		`insert into opendata_roadworks (source_feed, source_publisher, site_id, kind, title, closure, props, geom, anchor, content_hash,
		    first_seen_at, last_seen_at, starts_at, ends_at, place_text)
		 select '`+landFamily+`', 'Synthetic Land', 'land-1', 'roadworks', 'Deckenerneuerung', false, '{}', p.g, p.g, 'h', now(), now(), `+yesterday+`, `+nextWeek+`, 'L 82, Ulzburger Straße'
		 from (select st_setsrid(st_makepoint(`+nlon+`, `+nlat+`), 4326) g) p`,
		work(bochum.family, "twin:1", "Munscheider Str. 12 (Brücke) gem. Plan", "restricted", num(bochum.at.Lon+0.0013), lat, yesterday, nextWeek, "", ""),
		// the permit's other point, nearer to nothing: the permit is one work
		work(bochum.family, "twin:2", "Munscheider Str. 12 (Brücke) gem. Plan", "closed", num(bochum.at.Lon+0.02), lat, yesterday, nextWeek, "", ""),
		work(bochum.family, "street", "Hattinger Str. 3", "restricted", lon, lat, yesterday, nextWeek, "", ""),
		work(bochum.family, "away", "Munscheider Str. 99", "restricted", num(bochum.at.Lon+0.005), lat, yesterday, nextWeek, "", ""),
		work(bochum.family, "later", "Munscheider Str. 1", "restricted", lon, lat, `now() + interval '3 days'`, `now() + interval '4 days'`, "", ""),
		work(norder.family, "twin", "Ulzburger Str. 7", "restricted", nlon, nlat, yesterday, nextWeek, "", ""))...)
	svc, k := domainService(t, st)
	c := domainAnswer(t, svc, k, bochum.at, false)
	if got := domainIDs(c); !slices.Equal(got, []string{"roadworks:bochum-baustellen:away", "roadworks:bochum-baustellen:street"}) {
		t.Errorf("Bochum lists %v beside the administration's message", got)
	}
	if got := domainIDs(domainAnswer(t, svc, k, bochum.at, true)); !slices.Contains(got, "roadworks:bochum-baustellen:later") || slices.Contains(got, "roadworks:bochum-baustellen:twin") {
		t.Errorf("the week ahead lists %v: a work that begins after the message ends is another", got)
	}
	assertTwin(t, c, "datex:adm:bridge", bochum.family, bochum.credit)
	assertTwin(t, domainAnswer(t, svc, k, norder.at, false), "roadworks:"+landFamily+":land-1", norder.family, norder.credit)
	if got := domainIDs(domainAnswer(t, svc, k, norder.at, false)); len(got) != 0 {
		t.Errorf("Norderstedt lists %v beside the Land's site", got)
	}
	// A key that may not read the administration gets the city's own row.
	alone, ak := domainService(t, st, adminFamily)
	if got := domainIDs(domainAnswer(t, alone, ak, bochum.at, false)); !slices.Contains(got, "roadworks:bochum-baustellen:twin") {
		t.Errorf("without the administration Bochum lists %v", got)
	}
	// Nor is a work lost to a situation the question leaves out: the
	// closures alone list the city's closure, not the administration's works.
	closures, err := svc.RoadConditions(bounded(t), k, roads.AreaQuery{At: bochum.at, RadiusM: 3000, Limit: 50,
		Filter: roads.Filter{MinSeverity: roads.SeverityRoadClosed}})
	if err != nil || !slices.Equal(domainIDs(closures), []string{"roadworks:bochum-baustellen:twin"}) {
		t.Errorf("the closures alone list %v: %v", domainIDs(closures), err)
	}
}

// assertTwin checks that c lists the situation id once, standing for a work
// of family, and credits family by its line.
func assertTwin(t *testing.T, c features.Conditions, id, family, credit string) {
	t.Helper()
	n := 0
	for _, v := range c.Items {
		if v.ID == id {
			n++
			if !slices.Equal(v.AlsoFrom, []string{family}) {
				t.Errorf("%s stands for %v, want %s", id, v.AlsoFrom, family)
			}
		} else if len(v.AlsoFrom) > 0 {
			t.Errorf("%s stands for %v", v.ID, v.AlsoFrom)
		}
	}
	if n != 1 || credits(c)[family] != credit {
		t.Errorf("%s is listed %d times, %s credited %q", id, n, family, credits(c)[family])
	}
}
