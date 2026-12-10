package catalogue

import (
	"errors"
	"slices"
	"strings"
	"time"
)

// RoadSituationsDefault is how many readings one road's situations list
// holds when none is asked: the platform's road page bound
// (ROAD_PAGE_ITEMS_MAX), a rule of the page the API reproduces.
const RoadSituationsDefault = 40

// RoadSituationsMax is the most readings one road's situations list holds
// when asked: a platform constant of the API, the bound of its schema.
const RoadSituationsMax = 200

// RoadPlaceMaxM is how far from a situation's point its nearest Gemeinde is
// looked for, in metres: the platform's ROAD_PAGE_PLACE_MAX_M.
const RoadPlaceMaxM = 15_000

// ErrRoadLand is a road asked with the wrong Land: a Land's road (L, S)
// without one, or a federal road (B) with one.
var ErrRoadLand = errors.New("a Land's road (L, S) is asked with its Land, a federal road (B) without one")

// RoadPage is one road a road page is about: its key (B51, L249, B96N; the
// database's road_ref_key) and, for a Land's road, its Land's two-digit key.
type RoadPage struct {
	Key, Land string
}

// RoadPageOf is the road page of road (B51, l249, b96n) in land (01..16,
// empty for a federal road), as the platform's road route takes it: a road
// key that is no road page's is ErrUnknownRoadPage, a Land's road without
// its Land or a federal road with one ErrRoadLand.
func RoadPageOf(road, land string) (RoadPage, error) {
	key := strings.ToUpper(road)
	if !roadPageKey(key) {
		return RoadPage{}, ErrUnknownRoadPage
	}
	if (key[0] == 'B') != (land == "") {
		return RoadPage{}, ErrRoadLand
	}
	if land != "" {
		if _, ok := landISO[land]; !ok {
			return RoadPage{}, ErrRoadLand
		}
	}
	return RoadPage{Key: key, Land: land}, nil
}

// ErrUnknownRoadPage is a road key no road page has.
var ErrUnknownRoadPage = errors.New("no road page has this road")

// Families are the families of permitted the page reads, sorted: every road
// page family for a federal road, the Land's own for a Land's road (the
// platform's rule of the families a road's page reads).
func (p RoadPage) Families(permitted []string) []string {
	var out []string
	for _, f := range permitted {
		if land, ok := RoadPageFamilies[f]; ok && (p.Land == "" || land == p.Land) {
			out = append(out, f)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// RoadSituationRow is one reading of a situation on a road: one source's
// publication, as the platform's road page reads it (ROAD_PAGE_SQL).
type RoadSituationRow struct {
	Family, SourceID, PublicationID string
	EventType                       *string
	Start, End, ClosedAt, EndedAt   *time.Time
	FirstSeen, LastSeen             time.Time
	Lat, Lon                        *float64
	InForce, Fresh, Closes          bool
	PlaceText, DetailText           *string
	DetourVia                       *string
	// The Gemeinde nearest its point within RoadPlaceMaxM, its stored
	// page slug; nil without one.
	GemAGS, GemName, GemSlug *string
}

// The groups a road page shows a reading in (the platform's groupOf).
const (
	RoadGroupNow   = "now"
	RoadGroupSoon  = "soon"
	RoadGroupEnded = "ended"
)

// Group is the group the platform's road page shows the reading in at at:
// now when in force and its source fresh, ended when it ended within
// RoadRecentDays of 24 hours, soon when still published by a fresh source; empty when the
// page does not show it (a stale source's open reading).
func (r RoadSituationRow) Group(at time.Time) string {
	switch {
	case r.InForce && r.Fresh:
		return RoadGroupNow
	case r.EndedAt != nil:
		if !r.EndedAt.Before(at.Add(-RoadRecentDays * 24 * time.Hour)) {
			return RoadGroupEnded
		}
		return ""
	case r.ClosedAt == nil && r.Fresh:
		return RoadGroupSoon
	}
	return ""
}
