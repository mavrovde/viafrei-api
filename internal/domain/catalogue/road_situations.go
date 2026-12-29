package catalogue

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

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
		if land, ok := RoadPageLand(f); ok && (p.Land == "" || land == p.Land) {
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
	// ByCode is true when Lat and Lon are the point of a location
	// code (TMC).
	ByCode                 bool
	InForce, Fresh, Closes bool
	PlaceText, DetailText  *string
	DetourVia              *string
	// WordsPhase is the phase of the works DetailText is of.
	WordsPhase *roads.WordsPhase
	// The Gemeinde nearest its point within roads.situations_place_max_m,
	// its stored page slug; nil without one.
	GemAGS, GemName, GemSlug *string
	// WorkKind is the kind of a city's or a Land's own roadwork
	// (WithRoadWorks), which has no record type; empty for a message.
	WorkKind string
	// Twin is the message that tells the same roadwork; nil without one.
	Twin *RoadTwin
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
