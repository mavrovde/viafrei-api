package features

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// relayedJSON is what the national relay is to state of whom it relays: the
// publishers its messages' ids name, and that its licence covers all of them.
//
//go:embed testdata/nms_relayed.json
var relayedJSON []byte

const nationalRelay = "nms_events"

// relaying answers by the seeded facts with the relay's own from stated; the
// sources forbidding permit no translation.
func relaying(t *testing.T, stated map[string]json.RawMessage, forbidding ...string) {
	t.Helper()
	all := answerseed.Registered()
	i := slices.IndexFunc(all, func(r answers.Registered) bool { return r.Source == nationalRelay })
	facts := map[string]json.RawMessage{}
	if err := json.Unmarshal(all[i].Answers, &facts); err != nil {
		t.Fatal(err)
	}
	maps.Copy(facts, stated)
	all[i].Answers, _ = json.Marshal(facts)
	for i := range all {
		all[i].MayTranslate = all[i].MayTranslate && !slices.Contains(forbidding, all[i].Source)
	}
	set, wrong := answers.NewSet(all)
	if len(wrong) != 0 {
		t.Fatalf("facts of no known form: %v", wrong)
	}
	before := answers.Use(set)
	t.Cleanup(func() { answers.Use(before) })
}

// form is one form of the ids the relay's messages have and the Land its
// publisher is of, empty where the id names no publisher.
type form struct{ id, land string }

// relayedForms are an id of each form, their numbers made up.
var relayedForms = []form{
	{"LMS/r_LMS/100001_LMS-TH/58", "02"}, {"LMS-HB/r_LMS-HB/100002_LMS-HB/64", "04"}, {"LMS/r_LMS/100003_LMS-TH/65", "16"}, {"LMS/r_LMS/100004_LMS-TH/66", "15"},
	{"LMS/r_LMS/100005_LMS-TH/67", "13"}, {"LMS-HE/r_LMS-HE/100006_LMS-HE/54", "06"}, {"LMS-SN/r_LMS-SN/100007_LMS-SN/59", "14"}, {"LMS-BR/r_LMS-BR/100008_LMS-BR/72", "11"},
	{"LMS-BR/r_LMS-BR/100009_LMS-BR/61", "12"}, {"LMS-NI/r_LMS-NI/100010_D  NI LMS-NI  ", "03"}, {"LMS-NW/r_TIC-WZEX/42/adb-vzd/1-2-3-4#RW_D  NW LMS-NW", "05"},
	{"LMS-SH/r_LMS-SH/100012_D  SH LMS-SH", "01"}, {"LMS-BW/r_IVLZ Musterstadt/100013_TIC-IVLZ Musterstadt/1_D  BW LMS-BW", "08"}, {"LMS-BY/r_LMS-BY/100014_D  BY LMS-BY", "09"},
	{"LMS-SL/r_LMS-SL/100015_D  SL LMS-SL", "10"}, {"LMS-RP/r_LMS-RP/100016_D  RP LMS-RP", "07"},
	{"TIC-WZEX/22/DE-MDM-Landesbetrieb Mobilität Rheinland-Pfalz/GVMTEST_TST-26/01/001/1-100-01/md_BAUSITUATION_R_10000017", "07"},
	{"TIC-WZEX/42/adb-vzd/1-2-3-5", ""}, {"TIC-WZEX/42/DE-MIA/1-2-3-6#RW", ""}, {"LMS/100020", ""}, {"NTN/100021", ""}, {"VIZ.NRW/100022", ""}, {"S100023", ""}, {"20260101T0800/DE-MIA/1", ""},
}

// alongRoad are the messages of rows, each a source and its id, along a road
// whose points lie in the municipality of land, translated.
func alongRoad(t *testing.T, land string, rows ...[2]string) roads.Messages {
	t.Helper()
	road, closed, at := "A3", "roadClosed", time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC)
	r := roads.MessagesRead{}
	if land != "" {
		r.Munis = []roads.RelayMuni{{AGS: land + "111000", X: 8, Y: 50}}
	}
	for i, v := range rows {
		lat, lon, words := 50.0, 8.0, fmt.Sprintf("Hang abgerutscht, Stelle %d", i)
		r.Rows = append(r.Rows, roads.MessageRow{ReportRow: now.ReportRow{Origin: "road_event", Source: v[0], SourceID: "s", SourceKey: v[1], EventType: &closed, Road: &road, Title: &words, Lat: &lat, Lon: &lon, LastSeen: at}, DetailText: &words})
	}
	m, _ := roads.MessagesAlong(r, road, at)
	var fams []provenance.Family
	for _, f := range m.Credits {
		fams = append(fams, provenance.Family{Source: access.Source{Family: f}})
	}
	translating(&cacheFake{}, &fillFake{}).translateAlong(english(), &m, fams)
	return m
}

func familiesOf(m roads.Messages) []string {
	var out []string
	for _, v := range m.Items {
		out = append(out, v.Family)
	}
	slices.Sort(out)
	return out
}

// TestARelaysMessagesAreTranslatedUnderItsLicence: with the relay's stated
// facts a message of every form of id is shown once, translated and credited
// to the relay, with the publisher that asks a line of its own beside it and
// never an unknown one.
func TestARelaysMessagesAreTranslatedUnderItsLicence(t *testing.T) {
	var stated map[string]json.RawMessage
	if err := json.Unmarshal(relayedJSON, &stated); err != nil {
		t.Fatal(err)
	}
	relaying(t, stated)
	used := map[string]bool{}
	for _, f := range relayedForms {
		var by []string
		for _, p := range answers.Of(nationalRelay).Relayed {
			if p.ID.MatchString(f.id) {
				by = append(by, p.IDPattern)
				used[p.IDPattern] = true
				if p.Land != nil && *p.Land != f.land {
					t.Errorf("%q is of the Land %s, want %s", f.id, *p.Land, f.land)
				}
			}
		}
		if want := f.land != ""; len(by) > 1 || (len(by) == 1) != want {
			t.Errorf("%q is named by %q", f.id, by)
		}
		m := alongRoad(t, "", [2]string{nationalRelay, f.id})
		want := []string{nationalRelay}
		if f.land == "02" {
			want = append(want, "polizei_hamburg_lms")
		}
		if len(m.Items) != 1 || !slices.Equal(m.Items[0].Credits, want) || !slices.Equal(m.Credits, want) || m.Items[0].Author != want[len(want)-1] || m.Items[0].Translation == nil || slices.Contains(m.Items[0].Origins, roads.UnknownAuthor) {
			t.Errorf("%q: %+v", f.id, m)
		}
		if s := (&roads.Situation{Family: nationalRelay, OriginKey: f.id}); slices.Contains(s.Origins(), roads.UnknownAuthor) {
			t.Errorf("%q in a list: %q", f.id, s.Origins())
		}
	}
	if n := len(answers.Of(nationalRelay).Relayed); n != 17 || len(used) != n {
		t.Errorf("%d of %d patterns are tried", len(used), n)
	}
	if got := answers.Of(nationalRelay).CreditedWith(); !slices.Equal(got, []string{"polizei_hamburg_lms"}) {
		t.Errorf("credited beside the relay: %q", got)
	}
	// silent, the relay's licence says nothing of a publisher it does not name
	delete(stated, "licence_covers_relayed")
	relaying(t, stated)
	if m := alongRoad(t, "", [2]string{nationalRelay, "NTN/100021"}); len(m.Items) != 1 || m.Items[0].Translation != nil || !slices.Equal(m.Credits, []string{nationalRelay}) {
		t.Errorf("an unknown author: %+v", m)
	}
}

// TestTheRelaysFactsHideAndDoubleNoMessage: the stated Länder change nothing
// of which messages are listed, beside each Land's own source that answers,
// where a message lies in its own Land. Where a border's nearest municipality
// is another Land's, the message is listed now and was left to that Land's
// source before, which does not tell it.
func TestTheRelaysFactsHideAndDoubleNoMessage(t *testing.T) {
	var stated map[string]json.RawMessage
	if err := json.Unmarshal(relayedJSON, &stated); err != nil {
		t.Fatal(err)
	}
	type shown struct {
		families []string
		told     int
	}
	own := map[string]string{"traffic_bw": "08", "traffic_sh": "01", "traffic_lms_berlin": "11"}
	list := func(t *testing.T, muni, source, id string) shown {
		t.Helper()
		m := alongRoad(t, muni, [2]string{source, "own-1"}, [2]string{nationalRelay, id})
		return shown{familiesOf(m), m.ToldByLand}
	}
	for source, land := range own {
		t.Run(source, func(t *testing.T) {
			before := map[string]shown{}
			for _, f := range relayedForms {
				if f.land != "" {
					before[f.id] = list(t, f.land, source, f.id)
				}
			}
			relaying(t, stated)
			for _, f := range relayedForms {
				if f.land == "" {
					continue
				}
				t.Run(f.id, func(t *testing.T) {
					got, was := list(t, f.land, source, f.id), before[f.id]
					if !slices.Equal(got.families, was.families) || got.told != was.told || (got.told == 1) != (f.land == land) {
						t.Errorf("%q beside %s: %+v, before %+v", f.id, source, got, was)
					}
					// the same message in the Land's own source is one, and stays German
					// where that source forbids a change
					m := alongRoad(t, f.land, [2]string{source, f.id}, [2]string{nationalRelay, f.id})
					if len(m.Items) != 1 || m.Items[0].Family != source || m.ToldByLand != 0 || (m.Items[0].Translation != nil) != (source == "traffic_lms_berlin") || slices.Contains(m.Credits, roads.UnknownAuthor) {
						t.Errorf("%q in %s too: %+v", f.id, source, m)
					}
				})
			}
		})
	}
	t.Run("at a border", func(t *testing.T) {
		const border = "TIC-WZEX/22/DE-MDM-Landesbetrieb Mobilität Rheinland-Pfalz/GVMTEST_TST-26/01/001/1-100-01/md_BAUSITUATION_R_10000017"
		if got := list(t, "08", "traffic_bw", border); got.told != 1 || len(got.families) != 1 {
			t.Errorf("before, at a border: %+v", got)
		}
		relaying(t, stated)
		if got := list(t, "08", "traffic_bw", border); got.told != 0 || !slices.Equal(got.families, []string{nationalRelay, "traffic_bw"}) {
			t.Errorf("at a border: %+v", got)
		}
	})
}

// echoes holds a translation of every sentence asked.
type echoes struct{ *cacheFake }

func (echoes) Translations(_ context.Context, _, _ string, keys []string) (map[string]string, error) {
	out := map[string]string{}
	for _, k := range keys {
		out[k] = "the slope has slipped"
	}
	return out, nil
}

// relayedTexts are the translations of every text a relay's message id has,
// by the answer and the field that show it; also are the other sources that
// carry it. An answer that takes no other carrier is left out when there is
// one.
func relayedTexts(id string, also ...string) map[string]*translation.Result {
	s := New(Repositories{Translations: echoes{&cacheFake{}}, TranslationFill: &fillFake{}}, Settings{}, time.Now)
	by, words, where, road, at := roads.RelayedFrom(nationalRelay, id), "Hang abgerutscht", "zwischen Musterstadt und Neudorf", "A7", time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC)
	out := map[string]*translation.Result{}

	m := roads.Messages{Items: []roads.AlongMessage{{Family: nationalRelay, Origins: slices.Concat(by, also), Title: words, Place: &where, Detail: &words}}}
	q, _ := roads.RoadStatusQueryOf(road, roads.ClassMotorway, 5, at, time.Time{}, append([]string{nationalRelay}, also...))
	status := roads.RoadStatusAnswerOf(q, roads.RoadStatusRead{Planned: []roads.RoadStatusPlannedRow{{Family: nationalRelay, PublicationID: &id, Road: &road, DetailText: &words, Cause: &words, PlaceText: &where,
		SiteName: &where, SectionName: &where, LastSeenAt: at, Total: 1, Families: []string{nationalRelay}, AlsoFamilies: also, CopiedBy: also}}})
	status.Items[0].Title = &words
	tiles := []NowTile{{Reports: &now.ReportsFigures{Items: []now.Report{{Family: nationalRelay, SourceKey: id, Also: also, What: &words, WhereRaw: &where, Place: now.Place{Kind: now.PlaceNote, Text: &words}}}}},
		{Jams: &now.JamsFigures{Longest: []now.JamShown{{Line: now.JamLine{Family: nationalRelay, ID: nationalRelay + ":" + id, Also: also, Text: &words}}}}}}
	texts := append(roadStatusTexts(english(), &status), nowTexts(tiles)...)
	alone := len(also) == 0
	sits := []roads.Situation{{ID: "message:" + nationalRelay + ":" + id, OriginKey: id, Family: nationalRelay, Description: &words}}
	plans := roads.MotorwayPlans{Plans: []roads.Plan{{Family: nationalRelay, Origins: by, Title: &words, Where: &where}}, Strategies: []roads.Strategy{{Family: nationalRelay, Origins: by, Words: &words, Title: &words}}}
	bridges := roads.Bridges{Items: []roads.Bridge{{Family: nationalRelay, Origins: by, Text: words}}}
	if alone {
		m.Detours = []roads.Detour{{Family: nationalRelay, Origins: by, Title: words, Place: &where}}
		texts = append(append(texts, planTexts(english(), &plans)...), bridgeTexts(&bridges)...)
		s.translateSituations(english(), sits, "")
	}
	s.translateAlong(english(), &m, nil)
	s.translateTexts(english(), nil, texts)

	i, e, r := m.Items[0], status.Items[0], tiles[0].Reports.Items[0]
	out["a motorway's message, detail"], out["title"], out["place"] = i.Translation, i.TitleTranslation, i.PlaceTranslation
	out["a road's status, detail"], out["status title"], out["status cause"] = e.DetailTranslation, e.TitleTranslation, e.CauseTranslation
	out["status place"], out["status site"], out["status section"] = e.PlaceTranslation, e.SiteTranslation, e.SectionTranslation
	out["a report"], out["report place"], out["report line"] = r.WhatTranslation, r.WhereTranslation, r.Place.TextTranslation
	out["a jam"] = tiles[1].Jams.Longest[0].Line.TextTranslation
	if alone {
		out["a situation"], out["a detour"], out["detour place"] = sits[0].Translation, m.Detours[0].TitleTranslation, m.Detours[0].PlaceTranslation
		out["a plan"], out["plan place"] = plans.Plans[0].TitleTranslation, plans.Plans[0].WhereTranslation
		out["a strategy"], out["strategy title"], out["a bridge"] = plans.Strategies[0].WordsTranslation, plans.Strategies[0].TitleTranslation, bridges.Items[0].Translation
	}
	return out
}

// TestARelayedPoliceMessageIsTranslatedWhileItsPublisherPermits: a message of
// Hamburg's police that the relay alone carries is translated in every field,
// said to be a machine's where one wrote it. Where the row stands for the copy
// of Hamburg's own source too, whose licence permits no change, every field is
// German. Once the police permit none, theirs is German in every answer, and
// another Land's message of the same relay stays translated.
func TestARelayedPoliceMessageIsTranslatedWhileItsPublisherPermits(t *testing.T) {
	const police, hamburg, theirs, others = "polizei_hamburg_lms", "traffic_hamburg", "LMS/r_LMS/100001_LMS-TH/58", "LMS/r_LMS/100003_LMS-TH/65"
	var stated map[string]json.RawMessage
	if err := json.Unmarshal(relayedJSON, &stated); err != nil {
		t.Fatal(err)
	}
	expect := func(name string, got map[string]*translation.Result, translated bool) {
		t.Helper()
		for field, r := range got {
			if (r != nil) != translated || translated && r.State != translation.Done {
				t.Errorf("%s, %s: %+v", name, field, r)
			}
		}
		if translated && !got["a motorway's message, detail"].Machine {
			t.Errorf("%s: a machine's words are not said to be", name)
		}
	}
	relaying(t, stated)
	expect("the relay's alone", relayedTexts(theirs), true)
	expect("another Land's", relayedTexts(others), true)
	expect("beside Hamburg's own", relayedTexts(theirs, hamburg), false)
	if m := alongRoad(t, "", [2]string{nationalRelay, theirs}); len(m.Items) != 1 || !slices.Equal(m.Items[0].Credits, []string{nationalRelay, police}) || !slices.Equal(m.Credits, []string{nationalRelay, police}) {
		t.Errorf("credited %+v", m)
	}
	// Hamburg's own source is read for a road's status alone, so no other
	// answer has its line beside the relay's.
	for _, answer := range []string{answers.ReadMotorwayMessages, answers.ReadNational, answers.ReadJams, answers.ReadRoadPages} {
		if slices.Contains(answers.Current().Reading(answer), hamburg) {
			t.Errorf("%s reads %s", answer, hamburg)
		}
	}
	if !slices.Contains(answers.Current().Reading(answers.ReadRoadStatus), hamburg) {
		t.Errorf("no road's status reads %s", hamburg)
	}

	relaying(t, stated, police)
	expect("the police permit none", relayedTexts(theirs), false)
	expect("the police permit none, another Land's", relayedTexts(others), true)
}

// TestACopyThatForbidsKeepsTheOriginalGerman: the road status lists a national
// plan's row for the copies two other publishers have of it. Neither permits a
// translation, so a row that stands for either copy, or for both, is German
// and credits each once; the plan's own row is translated.
func TestACopyThatForbidsKeepsTheOriginalGerman(t *testing.T) {
	const plan = "roadworks_bast"
	at, road, id, words := time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC), "A7", "plan-1", "Hang abgerutscht"
	for _, copiedBy := range [][]string{nil, {"ald_14d"}, {"roadworks_akd"}, {"ald_14d", "roadworks_akd"}} {
		for _, f := range copiedBy {
			if c := answers.Of(f).Copies; !slices.Contains(c, answers.Copy{Source: plan, By: answers.ByNode}) {
				t.Errorf("%s copies %+v", f, c)
			}
		}
		q, _ := roads.RoadStatusQueryOf(road, roads.ClassMotorway, 5, at, time.Time{}, append([]string{plan}, copiedBy...))
		a := roads.RoadStatusAnswerOf(q, roads.RoadStatusRead{Planned: []roads.RoadStatusPlannedRow{{Family: plan, PublicationID: &id, Road: &road, DetailText: &words, Cause: &words, LastSeenAt: at,
			Total: 1, Families: []string{plan}, AlsoFamilies: copiedBy, CopiedBy: copiedBy}}})
		translating(&cacheFake{}, &fillFake{}).translateTexts(english(), nil, roadStatusTexts(english(), &a))
		var answered []string
		for _, f := range a.Answered {
			answered = append(answered, f.Family)
		}
		slices.Sort(answered)
		if want := slices.Sorted(slices.Values(append([]string{plan}, copiedBy...))); len(a.Items) != 1 || !slices.Equal(answered, want) {
			t.Fatalf("copied by %q: %+v", copiedBy, a)
		}
		v := a.Items[0]
		for what, r := range map[string]*translation.Result{"detail": v.DetailTranslation, "cause": v.CauseTranslation} {
			if (r != nil) != (copiedBy == nil) {
				t.Errorf("copied by %q, its %s: %+v", copiedBy, what, r)
			}
		}
	}
}
