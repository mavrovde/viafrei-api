package transit

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

// A stop's own page on the platform is one of the stops around a station
// page (/<lang>/station/<slug>/stop/<key>): the stops within StationAroundM
// of the station's point, picked as the stops around a position are
// (PickStops), one more than StationStopsMax, the station's own then left
// out and at most StationStopsMax kept: the steps of the page itself.
const (
	StationAroundM  = 400
	StationStopsMax = 8
	// StationDHIDRadiusM is how far a zHV stop may lie from a StaDa point of
	// the station's EVA numbers and still be the station's own.
	StationDHIDRadiusM = 300
)

// StationAround is a station page near a stop: its slug, its name, its own
// DHIDs and the families its point's probe found, in the probe's order.
type StationAround struct {
	Slug, Name string
	Own        []string
	Near       []StopNear
}

// StopLink is a stop's page under a station page: the station's slug and
// the stop's key.
type StopLink struct {
	Slug string
	Key  string
}

var stationLevel = regexp.MustCompile(`^(de:\d{5}:[^:_]+)`)

// StationDHID is the station level of a DHID (de:05315:11201:1:4 is
// de:05315:11201's); "" when id is no DHID.
func StationDHID(id string) string {
	if m := stationLevel.FindStringSubmatch(id); m != nil {
		return m[1]
	}
	return ""
}

// StopKey is a stop family's key in its page's address: its id with the
// colons folded.
func StopKey(id string) string {
	return strings.ReplaceAll(id, ":", "-")
}

// StationStops are the stops listed around the station page st, the stop
// pages under it: the stops around its point (PickStops) less the station's
// own, at most StationStopsMax. Its own is a stop of its DHIDs (at the
// station level too), and one whose name names the station
// (NamesSameStation): the page gives such a stop the station's own page.
func StationStops(st StationAround) []NearStop {
	own := map[string]bool{}
	for _, d := range st.Own {
		own[cmp.Or(StationDHID(d), d)] = true
	}
	isOwn := func(id string) bool { return own[id] || own[StationDHID(id)] }
	stops := slices.DeleteFunc(PickStops(st.Near, StationAroundM, StationStopsMax+1), func(s NearStop) bool {
		return slices.ContainsFunc(s.Roots, isOwn) || slices.ContainsFunc(s.StopIDs, isOwn) || NamesSameStation(s.Name, st.Name)
	})
	return stops[:min(StationStopsMax, len(stops))]
}

// timetablePrefix is the timetable's key before a stop's id ("1:de:05315:11201").
var timetablePrefix = regexp.MustCompile(`^\d+:`)

// cutTimetable is root's timetable prefix, "" when it has none, and its id.
func cutTimetable(root string) (timetable, id string) {
	n := len(timetablePrefix.FindString(root))
	return root[:n], root[n:]
}

// StopPlaceOf is the stop place of a stop family's root, with or without
// its timetable's prefix (de:05913:766 of 1:de:05913:766:3:03): what a stop
// is wherever stops are picked (PickStops); "" when it names none.
func StopPlaceOf(root string) string {
	_, id := cutTimetable(root)
	if m := stopPlace.FindStringSubmatch(id); m != nil {
		return m[1]
	}
	return ""
}

// stopPlace is the stop place of a stop family's root as the site reads it
// (de:05315:11211 of de:05315:11211:1:11): of at most 60 characters after
// the Kreis key, ended by a colon, a blank or the id's end.
var stopPlace = regexp.MustCompile(`^([a-z]{2}:\d{5}:[A-Za-z0-9_.-]{1,60})(?:$|[:\s])`)

// StopPageKey is the key of the stop family root in its page's address,
// and whether the site answers a page under it. The site keys a stop by its
// stop place alone (stopPlace), also where a timetable gives each platform
// as a family of its own: the platform's own id in an address is a page
// that is gone (viafrei-web#358). A root without a stop place is listed on
// the station page but never linked; its key is its id, folded.
func StopPageKey(root string) (string, bool) {
	if p := StopPlaceOf(root); p != "" {
		return StopKey(p), true
	}
	return StopKey(root), false
}

// ListedStop is the page of stop (a stop id, without its source prefix) under
// the nearest of stations (nearest first) that lists it among the stops
// around it, keyed by the stop that holds it; nil when none lists it, or the
// stop it is of has no page (StopPageKey).
func ListedStop(stations []StationAround, stop string) *StopLink {
	for _, st := range stations {
		for _, f := range StationStops(st) {
			if slices.Contains(f.Roots, stop) || slices.Contains(f.StopIDs, stop) {
				if key, ok := StopPageKey(f.Root); ok {
					return &StopLink{Slug: st.Slug, Key: key}
				}
				return nil
			}
		}
	}
	return nil
}
