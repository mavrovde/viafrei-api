package httpapi

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// storedRecordTypes are every record type the production store held on
// 2026-12-22, and one it does not hold.
var storedRecordTypes = strings.Fields(`abnormalTraffic maintenanceWorks roadOrCarriagewayOrLaneManagement conditions accident
	generalObstruction vehicleObstruction constructionWorks operatorAction reroutingManagement animalPresenceObstruction
	authorityOperation publicEvent equipmentOrSystemFault generalNetworkManagement nonWeatherRelatedRoadConditions
	weatherRelatedRoadConditions poorEnvironmentConditions carParks disturbanceActivity transitInformation
	generalInstructionOrMessageToRoadUsers infrastructureDamageObstruction speedManagement environmentalObstruction
	roadsideServiceDisruption someTypeOfTomorrow`)

// codeFields are the members that state a code by their contract, in lower case.
var codeFields = []string{"eventtype", "code", "kind", "id"}

var codeShape = regexp.MustCompile(`^[a-z]+(?:[A-Z][a-z0-9]*)+$`)

// codesIn are the texts of an answer outside codeFields that hold a record
// type or a word in a code's shape.
func codesIn(t *testing.T, answer any) []string {
	t.Helper()
	b, err := json.Marshal(answer)
	if err != nil {
		t.Fatal(err)
	}
	var tree any
	if err := json.Unmarshal(b, &tree); err != nil {
		t.Fatal(err)
	}
	var out []string
	var walk func(name string, v any)
	walk = func(name string, v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, m := range v {
				walk(k, m)
			}
		case []any:
			for _, m := range v {
				walk(name, m)
			}
		case string:
			if slices.Contains(codeFields, strings.ToLower(name)) {
				return
			}
			for _, w := range strings.Fields(v) {
				if codeShape.MatchString(w) || slices.Contains(storedRecordTypes, w) {
					out = append(out, name+"="+v)
				}
			}
		}
	}
	walk("", tree)
	return out
}

// TestNoRecordTypeIsShownInAnyRoadAnswer (#105 B3): a message of every
// record type the store holds, stored with no title, reads as ViaFrei's own
// word or as none in a situation, a ranked report, a motorway's message, detour
// and bridge, and the road status; no text of them holds the type.
func TestNoRecordTypeIsShownInAnyRoadAnswer(t *testing.T) {
	req.Covers(t, "FR-ROAD-003")
	at := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	a7, lat, lon := "A7", 54.0, 10.0
	for _, typ := range storedRecordTypes {
		for _, family := range []string{"nms_events", "traffic_sh", "traffic_bw", "no_such_family"} {
			v := roads.Situation{ID: "message:x:1", Family: family, TextLanguage: "de", From: at, UpdatedAt: at, Note: roads.SituationNote{EventType: &typ}}
			v.Headline = roads.PublishedHeadline(v.ID, typ, &typ)
			if c := codesIn(t, roadSituation(v)); c != nil {
				t.Errorf("a stored situation of %s: %v", typ, c)
			}
			for _, lang := range []string{"de", "tr", "fr"} {
				v.WordHeadline(lang)
				got := roadSituation(v)
				if c := codesIn(t, got); c != nil {
					t.Errorf("a situation of %s in %s: %v", typ, lang, c)
				}
				if silent := family == "traffic_bw" || family == "no_such_family"; silent != (got.Headline == "") || silent != (got.HeadlineBy == nil) {
					t.Errorf("%s of %s: headline %q by %v", typ, family, got.Headline, got.HeadlineBy)
				}
				if (got.HeadlineTranslation != nil) != (lang == "tr" && got.Headline != "") {
					t.Errorf("%s of %s in %s: %+v", typ, family, lang, got.HeadlineTranslation)
				}
			}
			row := now.ReportRow{Source: family, SourceID: "1", SourceKey: "1", EventType: &typ, Road: &a7, Lat: &lat, Lon: &lon, LastSeen: at}
			f, _ := now.BuildReports(now.TopReports([]now.ReportRow{row}), now.PlacesNear{Read: true}, nil, time.Hour)
			if c := codesIn(t, nowReports(f, at)); c != nil || len(f.Items) != 1 {
				t.Errorf("a report of %s: %v", typ, c)
			}
			gesperrt := "gesperrt"
			for _, source := range []string{family, roads.BridgeFamily, roads.NRWDetourFamily} {
				row.Source = source
				m, b := roads.MessagesAlong(roads.MessagesRead{Rows: []roads.MessageRow{{ReportRow: row, DetailText: &gesperrt}}}, a7, at)
				if c := append(codesIn(t, m), codesIn(t, b)...); c != nil || len(m.Items)+len(m.Detours)+len(b.Items) != 1 {
					t.Errorf("a message of %s from %s: %v (%d %d %d)", typ, source, c, len(m.Items), len(m.Detours), len(b.Items))
				}
			}
			q, _ := roads.RoadStatusQueryOf(a7, roads.ClassMotorway, 2, at, time.Time{}, []string{family})
			s := roads.RoadStatusAnswerOf(q, roads.RoadStatusRead{Tick: at, Planned: []roads.RoadStatusPlannedRow{{Family: family, Road: &a7, EventType: &typ, LastSeenAt: at, Total: 1}}})
			if c := codesIn(t, roadStatusBlock(&s)); c != nil {
				t.Errorf("a road status entry of %s: %v", typ, c)
			}
		}
	}
}

// TestAPublishersHeadlineIsSaidToBeItsOwn (#105 B3): a title is answered byte
// for byte and named the publisher's; a list's name stored for want of a
// title is none.
func TestAPublishersHeadlineIsSaidToBeItsOwn(t *testing.T) {
	list, works := "closure_entry_exit", "roadworks:x:1"
	for stored, want := range map[string]string{"A7 | Nord  - Süd": "A7 | Nord  - Süd", list: ""} {
		v := roads.Situation{ID: "autobahn:1", Family: roads.MotorwayFamily, Headline: roads.PublishedHeadline("autobahn:1", stored, &list)}
		v.WordHeadline("en")
		got := roadSituation(v)
		if got.Headline != want || got.HeadlineTranslation != nil || (got.HeadlineBy != nil) != (want != "") || want != "" && *got.HeadlineBy != roads.HeadlineByPublisher {
			t.Errorf("%q: %q by %v", stored, got.Headline, got.HeadlineBy)
		}
	}
	v := roads.Situation{ID: works, Family: "x", Headline: roads.PublishedHeadline(works, "Kanalbau", nil)}
	if v.WordHeadline("en"); v.Headline != "Kanalbau" || v.HeadlineBy != "" {
		t.Errorf("a city's title: %+v", v)
	}
}
