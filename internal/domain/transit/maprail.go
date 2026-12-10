package transit

import (
	"regexp"
	"strings"
)

// MapDelayState is how a station of the live map's rail delay layer is
// doing now: late (yellow) or bad (red); a station doing well is not drawn.
type MapDelayState string

// The rail delay layer's states.
const (
	MapDelayLate MapDelayState = "late"
	MapDelayBad  MapDelayState = "bad"
)

// MapDelayFamily is the family of the stations the rail delay layer draws:
// DB's station register, as the rail station layer's (MapStationFamily).
const MapDelayFamily = MapStationFamily

// MapDelayCounts are a station's departures of its next hour as the
// platform's station disruption counts them: every departure, the
// cancelled ones and the late ones (more than five minutes).
type MapDelayCounts struct {
	Departures, Cancelled, Late int
}

// MapDelayStation is a station of the rail delay layer: its page slug, its
// name, what its next hour counts and the realtime families of its calls
// (none when it counts nothing cancelled or late).
type MapDelayStation struct {
	Slug, Name string
	Counts     MapDelayCounts
	Families   []string
}

// MapDelayBoard are the stations of the rail delay layer, in the live
// map's order.
type MapDelayBoard struct {
	Stations []MapDelayStation
}

// MapDelayStateOf is the state of a station with counts c, the platform's
// rule (saStateOf): its rail Ampel over as many departures as it counts
// (at least its cancelled and late ones), the cancelled ones cancelled,
// the late ones six minutes late and the others without a forecast, with
// no alert and a board read: red is bad, yellow late; nil else (green or
// too few departures to judge). A negative count is none.
func MapDelayStateOf(c MapDelayCounts) *MapDelayState {
	cancelled, late := max(c.Cancelled, 0), max(c.Late, 0)
	all := max(c.Departures, cancelled+late)
	delay := railLateOverMin + 1
	ts := make([]railTrip, 0, all)
	for range cancelled {
		ts = append(ts, railTrip{cancelled: true})
	}
	for range late {
		ts = append(ts, railTrip{delay: &delay})
	}
	for range all - cancelled - late {
		ts = append(ts, railTrip{})
	}
	var s MapDelayState
	switch lamp, _ := judgeRail(ts, 0, nil); lamp {
	case "red":
		s = MapDelayBad
	case "yellow":
		s = MapDelayLate
	default:
		return nil
	}
	return &s
}

// MapDelayItem is a station the rail delay layer draws: its page slug, its
// state and its name.
type MapDelayItem struct {
	Slug  string
	State MapDelayState
	Label string
}

// MapDelayLicence is the licence the rail delay layer is released under:
// its delays are share-alike data.
const MapDelayLicence = "CC BY-SA 4.0"

// mapDelayDataset is what the notice names when no credited text quotes a
// dataset: the publisher of the estimated timetables. The platform falls
// back to the dataset's own name, which carries a protocol word this API
// keeps off its public texts; a credited text quotes it in production.
const mapDelayDataset = "DELFI e.V."

// mapDelayNotices are the platform's share-alike notice of the layer
// (saLicence), in the languages the answer speaks; {db} the dataset,
// {licence} MapDelayLicence.
var mapDelayNotices = map[string]string{
	"de": "Die Bahn-Ebene mit Verspätungsfarben und markierten Linien beruht auf Daten aus {db}, die unter CC BY-SA (Share-alike) stehen: wer sie weitergibt oder daraus etwas Neues ableitet, muss das Ergebnis unter derselben Lizenz und mit diesen Quellenangaben weitergeben. Diese Ebene geben wir weiter unter {licence}.",
	"en": "The rail layer with delay colours and highlighted lines is based on data from {db} licensed CC BY-SA (share-alike): anyone who passes it on, or builds something on it, must release the result under the same licence and with these attributions. We release this layer under {licence}.",
}

var quotedDataset = regexp.MustCompile(`„([^“]+)“`)

// MapDelayNotice is the layer's share-alike notice in lang (de or en; any
// other is English), as plain text: the dataset it names is the first one
// a credited attribution text quotes („…“), as the platform names the
// estimated timetables' dataset, else its publisher, DELFI e.V.
func MapDelayNotice(lang string, texts []string) string {
	db := mapDelayDataset
	for _, t := range texts {
		if m := quotedDataset.FindStringSubmatch(t); m != nil {
			db = m[1]
			break
		}
	}
	n, ok := mapDelayNotices[lang]
	if !ok {
		n = mapDelayNotices["en"]
	}
	return strings.NewReplacer("{db}", db, "{licence}", MapDelayLicence).Replace(n)
}
