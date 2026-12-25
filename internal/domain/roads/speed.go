package roads

import (
	"math"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// SpeedCamera is a published speed-check location: a town's official
// list (a fixed camera, a section control, an announced mobile check, a
// measuring site) or a fixed camera OpenStreetMap maps.
type SpeedCamera struct {
	ID            string
	Kind          string
	Enforces      *string
	Street        *string
	LocationText  *string
	Municipality  *string
	Direction     *string
	MaxSpeedKmh   *int
	MaxSpeedHGVKm *int
	ValidFrom     *time.Time
	ValidTo       *time.Time
	DataAsOf      *time.Time
	// StaleYear is the year of the publication when it is over twelve
	// months old on the day asked; nil otherwise.
	StaleYear *int
	Location  *geo.Point
	Family    string
	SpeedFacts
}

// SpeedFacts are what a source states about a location beside where it is,
// each under one name for every source: the source's configuration writes the
// publisher's words under these names, and a name it does not write is not
// published.
type SpeedFacts struct {
	Reason *string // reason: why the town checks there
	Link   *string // link: the publisher's page
	// The responsible office's own contact, officePhone and officeEmail; a
	// person's is never written there.
	OfficePhone, OfficeEmail *string
	Counts                   *SpeedCounts
}

// SpeedCounts are what a town counted at a location between From and To
// (YYYY-MM-DD); a count is nil when it is not published.
type SpeedCounts struct {
	Cases, Checks, Vehicles, Violations *int
	From, To                            string
}

// SpeedFactsOf reads the facts a source wrote with a location valid from
// validFrom to validTo. A count is never told without its period: the days of
// the first and the last check (firstChecked, lastChecked), else the days the
// location is valid; without one, or in a form that is no count, it is left
// out.
func SpeedFactsOf(facts map[string]any, validFrom, validTo *time.Time) SpeedFacts {
	text := func(k string) *string {
		s, _ := facts[k].(string)
		if s = strings.TrimSpace(s); s == "" {
			return nil
		}
		return &s
	}
	count := func(k string) *int {
		n, ok := facts[k].(float64)
		if !ok || n < 0 || n > math.MaxInt32 || n != math.Trunc(n) {
			return nil
		}
		i := int(n)
		return &i
	}
	bound := func(k string, valid *time.Time) string {
		s, _ := facts[k].(string)
		if _, err := time.Parse(time.DateOnly, s); err == nil {
			return s
		}
		if valid == nil {
			return ""
		}
		return valid.Format(time.DateOnly)
	}
	out := SpeedFacts{Reason: text("reason"), Link: text("link"), OfficePhone: text("officePhone"), OfficeEmail: text("officeEmail")}
	if out.Link != nil && !strings.HasPrefix(*out.Link, "https://") && !strings.HasPrefix(*out.Link, "http://") {
		out.Link = nil
	}
	c := SpeedCounts{Cases: count("cases"), Checks: count("checks"), Vehicles: count("vehicles"), Violations: count("violations"),
		From: bound("firstChecked", validFrom), To: bound("lastChecked", validTo)}
	if (c.Cases != nil || c.Checks != nil || c.Vehicles != nil || c.Violations != nil) && c.From != "" && c.To != "" {
		out.Counts = &c
	}
	return out
}

// SpeedQuery asks for the published locations within RadiusM of At on the
// Europe/Berlin day Today, at most Limit of each block.
type SpeedQuery struct {
	At      geo.Point
	RadiusM int
	Today   time.Time
	Limit   int
	// AGS is a Gemeinde's eight-digit key, or empty: with one, the official
	// rows of that Gemeinde that have no point (a street of a town's list)
	// are read too, as the platform's place page reads its Gemeinde's.
	AGS string
	// Offset is how many official locations the pages before listed; the
	// totals and OpenStreetMap's block are the same on every page.
	Offset int
}

// SpeedAlongQuery asks for the published locations along the motorway Road
// (within SpeedCorridorM of one of its segments, SegmentsOf) on the
// Europe/Berlin day Today, at most Limit of each block.
type SpeedAlongQuery struct {
	Road  string
	Today time.Time
	Limit int
}

// The speed-camera list of a motorway page, as the platform's reads it:
// the locations within SpeedCorridorM of the motorway's line, at most
// SpeedAlongMax of each block.
const (
	SpeedCorridorM = 500
	SpeedAlongMax  = 200
)

// SpeedAlong are the blocks along a motorway with its junctions in number
// order (Motorway.Exits' order), which the answer places each location at.
type SpeedAlong struct {
	SpeedCameras
	Exits []Junction
}

// PlacedCamera is a location along a motorway with the junction it is
// placed at (NearestJunction), nil when none is within JunctionReachM or
// it has no point.
type PlacedCamera struct {
	SpeedCamera
	Junction *Junction
}

// PlaceCameras places each location on the road, in the given order.
func PlaceCameras(cs []SpeedCamera, exits []Junction) []PlacedCamera {
	out := make([]PlacedCamera, len(cs))
	for i, c := range cs {
		out[i].SpeedCamera = c
		if c.Location == nil {
			continue
		}
		if k := NearestJunction(exits, *c.Location); k >= 0 {
			j := exits[k]
			out[i].Junction = &j
		}
	}
	return out
}

// SpeedCameras are the two blocks of the answer, each with the number of
// locations before its limit.
type SpeedCameras struct {
	Official      []SpeedCamera
	OfficialTotal int
	// OfficialWithoutPoint are those of OfficialTotal that have no point: a
	// street of a town's list, which no map shows.
	OfficialWithoutPoint int
	OSM                  []SpeedCamera
	OSMTotal             int
}

// The notice every speed-camera answer carries as a condition, as the
// platform's speed-camera search carries it (§ 23 Abs. 1c StVO): its seven
// elements, one string per language. German is the master.
const (
	speedNoticeDE = "Hinweis zur Nutzung (§ 23 Abs. 1c StVO): Wer ein Fahrzeug führt, darf während der Fahrt kein technisches Gerät und keine App-Funktion betreiben oder nutzen, die Verkehrsüberwachungsmaßnahmen anzeigt oder stört. " +
		"Das gilt auch für das Smartphone eines Beifahrers, wenn der Fahrer davon profitiert (OLG Karlsruhe). " +
		"Verstöße kosten 75 € und einen Punkt in Flensburg. " +
		"Diese Angaben sind nur zur Planung vor Fahrtantritt oder während eines Halts bestimmt. " +
		"Die Standorte stammen aus amtlichen und offenen Quellen und können unvollständig oder veraltet sein; mobile Kontrollen sind jederzeit und überall möglich. " +
		"Halten Sie sich immer an die geltende Höchstgeschwindigkeit. " +
		"Keine Rechtsberatung."
	speedNoticeEN = "Note on use (§ 23 Abs. 1c StVO): a person driving a vehicle may not, while driving, operate or use any technical device or app function that shows or disrupts traffic enforcement. " +
		"This also applies to a passenger's smartphone if the driver benefits from it (OLG Karlsruhe). " +
		"A violation costs €75 and one point in Flensburg. " +
		"This information is meant only for planning before setting off or during a stop. " +
		"The locations come from official and open sources and may be incomplete or out of date; mobile checks are possible at any time and anywhere. " +
		"Always keep to the speed limit in force. " +
		"Not legal advice."
)

// SpeedNotice is the § 23 Abs. 1c StVO notice in language: English for
// "en", the German original otherwise.
func SpeedNotice(language string) string {
	if language == "en" {
		return speedNoticeEN
	}
	return speedNoticeDE
}
