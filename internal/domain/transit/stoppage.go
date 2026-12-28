package transit

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

// A stop's own page on the platform is one of the stops around a station
// page (/<lang>/station/<slug>/stop/<key>): the bus, tram and U-Bahn stop
// families within StationAroundM of the station's point, StationAroundPerMode
// of each mode, the station's own left out, picked as the stops around a
// position are (PickStops) and at most StationStopsMax of them.
const (
	StationAroundM       = 400
	StationAroundPerMode = 8
	StationStopsMax      = 8
	// StationDHIDRadiusM is how far a zHV stop may lie from a StaDa point of
	// the station's EVA numbers and still be the station's own.
	StationDHIDRadiusM = 300
)

// StationAroundModes are the modes of the stops around a station page, in
// its order.
var StationAroundModes = []string{"subway", "tram", "bus"}

// StationAround is a station page near a stop: its slug, its own DHIDs and
// the families its point's probe found, in the probe's order, with each
// family's stop ids by root.
type StationAround struct {
	Slug  string
	Own   []string
	Near  []StopNear
	Stops map[string][]string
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

// StationStops are the stop families listed around the station page st:
// its near families less the station's own (by its DHIDs, at the station
// level too), picked as the stops around a position are (PickStops), at
// most StationStopsMax: the stop pages under that station page.
func StationStops(st StationAround) []NearStop {
	own := map[string]bool{}
	for _, d := range st.Own {
		own[cmp.Or(StationDHID(d), d)] = true
	}
	isOwn := func(id string) bool { return own[id] || own[StationDHID(id)] }
	var rows []StopNear
	for _, r := range st.Near {
		if !isOwn(r.Root) && !slices.ContainsFunc(st.Stops[r.Root], isOwn) {
			rows = append(rows, r)
		}
	}
	return PickStops(rows, StationStopsMax)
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
	if m := stopPlace.FindStringSubmatch(root); m != nil {
		return StopKey(m[1]), true
	}
	return StopKey(root), false
}

// ListedStop is the page of stop (a stop id, without its source prefix) under the
// nearest of stations (nearest first) that lists it among the stops around
// it, keyed by the family that holds it; nil when none lists it.
func ListedStop(stations []StationAround, stop string) *StopLink {
	for _, st := range stations {
		for _, f := range StationStops(st) {
			for _, root := range f.Roots {
				if root == stop || slices.Contains(st.Stops[root], stop) {
					key, _ := StopPageKey(f.Root)
					return &StopLink{Slug: st.Slug, Key: key}
				}
			}
		}
	}
	return nil
}
