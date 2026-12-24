package features_test

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	live "github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// TestEveryAnswerCreditsThePublisherARelayNames: an answer that shows a
// relayed message credits the relay and the publisher its id names, whom the
// key's own plan need not name; a message of a publisher that asks no line of
// its own credits the relay alone. The answers are named by their operation,
// and every operation whose answer can hold such a message is among them
// (holdsRelayed).
func TestEveryAnswerCreditsThePublisherARelayNames(t *testing.T) {
	const relay, police = "relay", "polizei_hamburg_lms"
	facts := `{"reads": ["road_pages", "national", "motorway_messages"], "plan": "plans_only", "police": "relay", "scope": "national", "relayed": [{"id_pattern": "_LMS-TH/58$", "credit": "` + police + `"}, {"id_pattern": "_LMS-HE/54$", "credit": "", "land": "06"}]}`
	before := answers.Use(answerseed.Set(answers.Registered{Source: relay, MayTranslate: true, Answers: []byte(facts)}, answers.Registered{Source: police, MayTranslate: true}))
	t.Cleanup(func() { answers.Use(before) })
	words, road, closed := "Hang abgerutscht", "A7", "roadClosed"
	reg := append(slices.Clone(roadRegister), access.Terms{Family: relay, Domain: "roads", UseClasses: all, Version: "v1"})
	k := key("commercial", []access.Scope{access.ScopeSite, "roads"}, relay)
	for id, want := range map[string]bool{"LMS/r_LMS/100001_LMS-TH/58": true, "LMS-HE/r_LMS-HE/100006_LMS-HE/54": false} {
		got := map[string][]string{}

		n := &nowFake{fake: &fake{reg: reg}, reports: []live.ReportRow{{Origin: relay, Source: relay, SourceID: "s", SourceKey: id, EventType: sp("closure"), Title: &words, Road: &road, LastSeen: now}}}
		s := features.New(features.Repositories{Register: n, Now: n}, features.Settings{Language: "en", NowCadence: time.Minute, NowStale: 15 * time.Minute}, func() time.Time { return now })
		a, err := s.Now(context.Background(), k, []live.Topic{live.Reports})
		if err != nil {
			t.Fatal(err)
		}
		got["Now"] = a.Tiles[0].Sources

		pages := &pagesFake{fake: &fake{reg: reg}}
		pages.rsRows = []catalogue.RoadSituationRow{{Family: relay, PublicationID: id, EventType: &closed, DetailText: &words}}
		s = features.New(features.Repositories{Register: pages, Pages: pages}, features.Settings{}, func() time.Time { return now })
		page, err := s.RoadSituations(context.Background(), k, catalogue.RoadPage{Key: "B10"}, 2)
		if err != nil || len(page.Items) != 1 {
			t.Fatalf("%+v %v", page, err)
		}
		got["RoadSituations"] = names(page.Meta.Families)

		f := &roadFake{fake: &fake{reg: reg}, sits: []roads.Situation{{ID: "message:" + relay + ":" + id, Family: relay, OriginKey: id, Description: &words}}}
		s = features.New(features.Repositories{Register: f, Roads: f}, features.Settings{}, func() time.Time { return now })
		c, err := s.RoadConditions(context.Background(), k, roads.AreaQuery{})
		if err != nil || len(c.Items) != 1 {
			t.Fatalf("%+v %v", c, err)
		}
		got["RoadConditions"] = names(c.Families)
		one, err := s.RoadSituation(context.Background(), k, "message:"+relay+":"+id)
		if err != nil || len(one.Items) != 1 {
			t.Fatalf("%+v %v", one, err)
		}
		got["RoadSituation"] = names(one.Families)

		f.road = roads.Road{Ref: road, Class: roads.ClassMotorway}
		if c, err = s.MotorwayConditions(context.Background(), k, roads.CorridorQuery{Road: road, Limit: 3}); err != nil || len(c.Items) != 1 {
			t.Fatalf("%+v %v", c, err)
		}
		got["MotorwayConditions"] = names(c.Families)

		m := &motorwaysFake{plans: roads.MotorwayPlansRead{Rows: []roads.StrategyRow{{Family: relay, SourceID: "s", PublicationID: id, Road: road, Facts: map[string]any{"pri": 1.0}}}},
			messages: roads.MessagesRead{Rows: []roads.MessageRow{{ReportRow: live.ReportRow{Origin: "road_event", Source: relay, SourceID: "s", SourceKey: id, EventType: &closed, Road: &road, Title: &words, Lat: ptr(50.1), Lon: ptr(9.0), LastSeen: now}, DetailText: &words}},
				Checks: map[string]ampel.Confirmation{relay: {At: ptr(now), IntervalS: ptr(60.0)}}}}
		s = motorwayViews(f, m)
		f.reg = append(slices.Clone(motorwayRegister), access.Terms{Family: relay, Domain: "roads", UseClasses: all, Version: "v1"})
		p, err := s.MotorwayPlans(context.Background(), k, road)
		if err != nil || len(p.Plans) != 1 {
			t.Fatalf("%+v %v", p, err)
		}
		got["MotorwayPlans"] = names(p.Meta.Families)

		near := &nmFake{catFake: &catFake{roadFake: f}, near: []roads.NearestMotorway{{Road: road, Code: 7}}}
		s = nmService(near, m)
		f.reg = append(f.reg, access.Terms{Family: relay, Domain: "roads", UseClasses: all, Version: "v1"})
		nk := key("commercial", []access.Scope{"roads"}, relay, roads.MotorwayFamily, features.CorridorFamily)
		by, err := s.Nearby(context.Background(), nk, nbQuery("motorways"))
		if err != nil || by.Motorways == nil || len(by.Motorways.Items) != 1 || by.Motorways.Items[0].Plans == nil || len(by.Motorways.Items[0].Plans.Plans) != 1 {
			t.Fatalf("%+v %v", by, err)
		}
		got["Nearby"] = names(by.Meta.Families)

		s = features.New(features.Repositories{Register: f, Roads: f, Motorways: m}, features.Settings{PartDeadline: time.Second, AlongPartDeadline: time.Second}, func() time.Time { return now })
		along, err := s.MotorwayAlong(context.Background(), nk, road, features.AlongQuery{Needs: []string{roads.AlongMessages}})
		if err != nil || along.Messages == nil || len(along.Messages.Items) != 1 {
			t.Fatalf("%+v %v", along, err)
		}
		got["MotorwayAlong"] = names(along.Meta.Families)

		park, read := &cpFake{}, now.Add(-time.Minute)
		s, _, r := aroundService(park, &motorwaysFake{exit: roads.ExitRead{Register: exitRegister(),
			Live:    roads.ExitLiveInput{Summary: &roads.ExitSummary{ReadAt: &read, Tick: &read, Closures: 1}},
			Listing: []roads.RoadStatusLiveRow{{Road: "A3", Kind: "closure", ID: "c1", Title: &words, Lat: ptr(50.11), Lon: ptr(9.0)}}}})
		park.reg = append(park.reg, access.Terms{Family: relay, Domain: "roads", UseClasses: all, Version: "v1"})
		r.sits = []roads.Situation{{Family: relay, OriginKey: id, Description: &words}}
		ak := aroundKey()
		ak.Plan.Sources = append(ak.Plan.Sources, relay)
		around, err := s.MotorwayAround(context.Background(), ak, features.AroundQuery{Road: "A3", At: &roads.LatLon{Lat: 50.1, Lon: 9}, RadiusM: 5000})
		if err != nil || len(around.Situations) != 1 {
			t.Fatalf("%+v %v", around.Situations, err)
		}
		got["MotorwayAround"] = names(around.Meta.Families)

		held := 0
		for op := range reflect.TypeFor[*features.Service]().Methods() {
			if !holdsRelayed(op.Type) {
				continue
			}
			held++
			if _, asked := got[op.Name]; !asked {
				t.Errorf("%s can hold a relayed message and is not asked here", op.Name)
			}
		}
		if held != len(got) {
			t.Errorf("%d operations hold a relayed message, %d are asked", held, len(got))
		}

		for answer, by := range got {
			if !slices.Contains(by, relay) || slices.Contains(by, police) != want || slices.Contains(by, roads.UnknownAuthor) {
				t.Errorf("%s of %s credits %q", answer, id, by)
			}
		}
	}
}

// holdsRelayed says whether an answer of the operation holds, at any depth, a
// record that names its other authors (Origins) or keeps the publisher's own
// id of a message, by which a relay names them.
func holdsRelayed(op reflect.Type) bool {
	seen := map[reflect.Type]bool{}
	var in func(reflect.Type) bool
	in = func(v reflect.Type) bool {
		switch v.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
			return in(v.Elem())
		case reflect.Struct:
		default:
			return false
		}
		if seen[v] {
			return false
		}
		seen[v] = true
		if _, named := reflect.PointerTo(v).MethodByName("Origins"); named {
			return true
		}
		for f := range v.Fields() {
			if slices.Contains([]string{"Origins", "OriginKey", "PublicationID", "SourceKey"}, f.Name) || in(f.Type) {
				return true
			}
		}
		return false
	}
	for out := range op.Outs() {
		if in(out) {
			return true
		}
	}
	return false
}
