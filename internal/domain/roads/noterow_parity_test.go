package roads_test

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// cardsGolden is what this test reads of test/parity/translation/golden.json:
// the platform's road card (roadListing) run on a place read's events, the
// street and junction reads asked as its read asks them, and the names its
// translation step masks on the row (itemNames).
type cardsGolden struct {
	CityWorks struct {
		ControlTranslated, CityWorksTranslated, HhRoadworksTranslated bool
	} `json:"cityWorks"`
	Cards []struct {
		Name           string            `json:"name"`
		Place          *string           `json:"place"`
		Events         []cardEvent       `json:"events"`
		First          string            `json:"first"`
		StreetAsks     []string          `json:"streetAsks"`
		Streets        map[string]string `json:"streets"`
		BothDirections bool              `json:"bothDirections"`
		Item           struct {
			Road, Section, Direction, NearStreet, Junction, Note *string
		} `json:"item"`
		Names []string `json:"names"`
	} `json:"cards"`
}

// cardEvent is one event of a card row as the platform's road read reads
// it; a queue record carries the core's two tests its kind is read by.
type cardEvent struct {
	Key, Source, Kind, What              string
	EventType, Road, Subtitle, PlaceText *string
	ReferentFrom, ReferentTo, Detail     *string
	Lat, Lon                             *float64
	JamRecord, WorksText                 *bool
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// TestTheNoteRowsAreThePlatforms: for every row of the golden, the note is
// the platform's (the entry rule on the description), and the row's road,
// stretch, direction and street, and so the names masked on it, are the
// platform's card row's. A junction is read only for the road operator's
// rows, which carry no note.
func TestTheNoteRowsAreThePlatforms(t *testing.T) {
	raw, err := os.ReadFile("../../../test/parity/translation/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g cardsGolden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.Cards) < 20 {
		t.Fatalf("%d rows", len(g.Cards))
	}
	for _, c := range g.Cards {
		i := slices.IndexFunc(c.Events, func(e cardEvent) bool {
			return e.Key == c.First
		})
		e := c.Events[i]
		if got := roads.NoteOf(e.Detail); str(got) != str(c.Item.Note) {
			t.Errorf("%s: note %q, the platform %q", c.Name, str(got), str(c.Item.Note))
		}
		ev := now.Event{Key: e.Key, Source: e.Source, Kind: e.Kind, What: e.What, EventType: e.EventType, Road: e.Road, Subtitle: e.Subtitle,
			ReferentFrom: e.ReferentFrom, ReferentTo: e.ReferentTo, Lat: e.Lat, Lon: e.Lon}
		if asks := roads.StreetAsk(ev, e.PlaceText) != nil; asks != slices.Contains(c.StreetAsks, e.Key) {
			t.Errorf("%s: street asked %v, the platform %v", c.Name, asks, !asks)
		}
		row := roads.NoteRowOf(ev, e.PlaceText, str(c.Place), c.Streets[e.Key], c.BothDirections)
		if late := roads.WithStreet(roads.NoteRowOf(ev, e.PlaceText, str(c.Place), "", c.BothDirections), c.Streets[e.Key]); e.Road == nil && late != row {
			t.Errorf("%s: the street set later %+v, at once %+v", c.Name, late, row)
		}
		want := translation.Row{Road: str(c.Item.Road), Section: str(c.Item.Section), Direction: str(c.Item.Direction), NearStreet: str(c.Item.NearStreet), Place: str(c.Place)}
		if row != want {
			t.Errorf("%s: row %+v, the platform %+v", c.Name, row, want)
		}
		if c.Item.Junction != nil {
			if c.Item.Note != nil {
				t.Errorf("%s: a junction on a row with a note", c.Name)
			}
			row.Junction = *c.Item.Junction
		}
		if names := slices.Sorted(maps.Keys(translation.NamesOf(row))); !slices.Equal(names, c.Names) {
			t.Errorf("%s: names %q, the platform %q", c.Name, names, c.Names)
		}
	}
}

// A road event without a point asks no street: the platform's card lists
// no row without one.
func TestAnEventWithoutAPointAsksNoStreet(t *testing.T) {
	lat := 50.1
	if roads.StreetAsk(now.Event{Lat: &lat}, nil) != nil {
		t.Error("asked without a longitude")
	}
}

// TestASituationListNamesAsThePlatformsCard: a card's events read as the
// situations of a list (a traffic message with its type, road, point,
// place words and stretch ends) give the platform's card row of its first
// event, the fold across both directions included, and ask the street
// the platform's card asks.
func TestASituationListNamesAsThePlatformsCard(t *testing.T) {
	raw, err := os.ReadFile("../../../test/parity/translation/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g cardsGolden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	checked, folded, queues := 0, 0, 0
	for _, c := range g.Cards {
		items := make([]roads.Situation, len(c.Events))
		first := -1
		for i, e := range c.Events {
			items[i] = roads.Situation{ID: e.Key, Family: e.Source, Headline: e.What, Subtitle: e.Subtitle, Description: e.Detail,
				Note: roads.SituationNote{EventType: e.EventType, Road: e.Road, PlaceWords: e.PlaceText, ReferentFrom: e.ReferentFrom, ReferentTo: e.ReferentTo,
					JamRecord: e.JamRecord, WorksText: e.WorksText}}
			if e.Lat != nil && e.Lon != nil {
				items[i].Note.At = &geo.Point{Lat: *e.Lat, Lon: *e.Lon}
			}
			// The road operator's read carries the messages without a
			// stated type, its kind their type.
			if e.EventType == nil {
				items[i].ID, items[i].Note.EventType = "autobahn:"+e.Key, &e.Kind
			}
			if e.Key == c.First {
				first = i
			}
		}
		if items[first].Note.At == nil || items[first].Family == roads.MotorwayFamily {
			continue
		}
		rows, asks := roads.SituationNotes(items, str(c.Place))
		if (asks[first] != nil) != slices.Contains(c.StreetAsks, c.First) {
			t.Errorf("%s: street asked %v", c.Name, asks[first] != nil)
		}
		row := roads.WithStreet(rows[first], c.Streets[c.First])
		want := translation.Row{Road: str(c.Item.Road), Section: str(c.Item.Section), Direction: str(c.Item.Direction), NearStreet: str(c.Item.NearStreet), Place: str(c.Place)}
		if row != want {
			t.Errorf("%s: row %+v, the platform %+v", c.Name, row, want)
		}
		checked++
		if c.Events[first].JamRecord != nil {
			queues++
		}
		if c.BothDirections {
			folded++
		}
	}
	if checked < 10 || folded < 2 || queues < 2 {
		t.Fatalf("%d rows checked, %d folded across both directions, %d queue records", checked, folded, queues)
	}
}

// A situation that is no traffic message (no point of its event) is named
// from its road, headline and subtitle on the page's place, and asks no
// street.
func TestASituationOfNoMessageNamesItsRoad(t *testing.T) {
	road := "B 9"
	rows, asks := roads.SituationNotes([]roads.Situation{{Road: &road, Headline: "Baustelle"}}, "Bonn")
	if rows[0] != (translation.Row{Road: "B 9", Place: "Bonn"}) || asks[0] != nil {
		t.Errorf("row %+v, ask %v", rows[0], asks[0])
	}
}

// TestTheCityRoadworksAreTranslatedBeyondThePlatform: the platform's road card
// lists the city and Land roadworks and Hamburg's own in their own blocks,
// which its translation step leaves German; they are translated here
// (docs/parity.md), as a row of the same words is on both sides, and the road
// operator's are on neither.
func TestTheCityRoadworksAreTranslatedBeyondThePlatform(t *testing.T) {
	raw, err := os.ReadFile("../../../test/parity/translation/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g cardsGolden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	w := g.CityWorks
	city := roads.Situation{ID: "roadworks:roadworks_kassel:1", Family: "roadworks_kassel"}
	hamburg := roads.Situation{ID: "roadworks:hh_bauweiser:7", Family: "hh_bauweiser"}
	row := roads.Situation{ID: "message:traffic_kassel:p1", Family: "traffic_kassel"}
	// A work of the newer store carries the point its note is read at.
	if work := (roads.Situation{ID: "roadworks:bochum-baustellen:1", Family: "bochum-baustellen", Note: roads.SituationNote{At: &geo.Point{Lat: 51.48, Lon: 7.22}}}); !roads.NoteTranslated(work) {
		t.Error("a work of the newer store is not translated")
	}
	operator := roads.Situation{ID: "autobahn:x", Family: roads.MotorwayFamily}
	if !w.ControlTranslated || w.CityWorksTranslated || w.HhRoadworksTranslated || !roads.NoteTranslated(city) || !roads.NoteTranslated(hamburg) ||
		!roads.NoteTranslated(row) || roads.NoteTranslated(operator) {
		t.Errorf("the platform %+v; city %v, Hamburg %v, a row %v, the operator %v", w,
			roads.NoteTranslated(city), roads.NoteTranslated(hamburg), roads.NoteTranslated(row), roads.NoteTranslated(operator))
	}
}
