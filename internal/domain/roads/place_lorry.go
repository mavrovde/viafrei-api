package roads

import (
	"slices"
	"time"
)

// The lorry facts around a place, as the platform's road card reads them:
// each lorry network's restrictions and priority network around the point,
// one statement a network (an ODbL database is never joined to another),
// and the long-lorry network's roads near it. LorryPlaceRadiusM is the
// radius the restrictions are counted in, LorryPlaceNamed how many named
// ones each group lists, LorryPlaceCoverageM how near a network's row must
// be for the network to cover the point at all; LorryLongNearM and
// LorryLongNearMax bound the long-lorry roads named.
const (
	LorryPlaceRadiusM   = 5000
	LorryPlaceNamed     = 3
	LorryPlaceCoverageM = 10000
	LorryLongNearM      = 25000
	LorryLongNearMax    = 6
)

// LorryPlaceNetworks are the lorry networks a place's answer reads, in the
// card's order: SEVAS (NRW), ivm (Frankfurt RheinMain), Bremen's heights
// and the cities' networks, with the families each publishes.
var LorryPlaceNetworks = []LorryPlaceNetwork{
	{Key: "sevas", Families: []string{"lorry_sevas_nrw"}},
	{Key: "ivm", Families: []string{"lorry_ivm_vorrangnetz", "lorry_ivm_beschilderung"}},
	{Key: "hb", Families: []string{"lorry_hb_durchfahrtshoehen", "lorry_hb_fuehrungshoehen"}},
	{Key: "city", Families: []string{"lorry_koeln_verbindungen", "lorry_koeln_beschraenkungen", "lorry_dresden_verbotszonen", "lorry_dresden_vorrangrouten", "lorry_hh_gst_netz"}},
}

// LorryPlaceNetwork is a lorry network a place's answer reads.
type LorryPlaceNetwork struct {
	Key      string
	Families []string
}

// PlaceLorryKind is how many restrictions of a kind are within the radius
// and the nearest one's distance.
type PlaceLorryKind struct {
	Kind     string  `json:"kind"`
	N        int     `json:"n"`
	NearestM float64 `json:"nearest_m"`
}

// PlaceLorryGroup is a group of kinds (height, weight, ...): how many
// restrictions, how many of them name no street, and the families that
// carried them.
type PlaceLorryGroup struct {
	Group    string   `json:"group"`
	N        int      `json:"n"`
	Unnamed  int      `json:"unnamed"`
	Families []string `json:"source_feeds"`
}

// PlaceLorryRestriction is one named restriction, once (its feature's
// nearest row naming a street), as published, with its point nearest the
// place.
type PlaceLorryRestriction struct {
	ID            int64    `json:"id"`
	Family        string   `json:"source_feed"`
	Families      []string `json:"source_feeds"`
	Kind          string   `json:"kind"`
	Group         string   `json:"group"`
	Sign          *string  `json:"sign"`
	Value         *float64 `json:"value"`
	Unit          *string  `json:"unit"`
	PublishedText *string  `json:"published_text"`
	Exceptions    []string `json:"exceptions"`
	Times         *string  `json:"times"`
	Days          *string  `json:"days"`
	Street        *string  `json:"street"`
	Municipality  *string  `json:"municipality"`
	Direction     *string  `json:"direction"`
	Lat           float64  `json:"lat"`
	Lon           float64  `json:"lon"`
	DistanceM     float64  `json:"distance_m"`
}

// PlaceLorryPriority is a family's priority sections of one category
// within the radius: how many, the routes they belong to, the nearest
// one's distance, and, where the network names them, the nearest
// sections' streets and its release date.
type PlaceLorryPriority struct {
	Family      string   `json:"source_feed"`
	Category    *string  `json:"category"`
	Segments    int      `json:"segments"`
	Routes      int      `json:"route_count"`
	NearestM    float64  `json:"nearest_m"`
	Streets     []string `json:"streets"`
	VersionDate *string  `json:"version_date"`
}

// PlaceLorryRead is when a lorry family's file was last read.
type PlaceLorryRead struct {
	Family string    `json:"source_feed"`
	ReadAt time.Time `json:"read_at"`
}

// PlaceLorry is one network's facts around a place: whether it covers the
// point at all (it holds a row within LorryPlaceCoverageM), and, for the
// city network, the families that do.
type PlaceLorry struct {
	Network         string
	Covered         bool
	CoveredFamilies []string
	Kinds           []PlaceLorryKind
	Groups          []PlaceLorryGroup
	Restrictions    []PlaceLorryRestriction
	Priority        []PlaceLorryPriority
	Reads           []PlaceLorryRead
}

// LorryLongRoad is a road of the long-lorry network near a place: its
// sections within the reach and the nearest one's distance.
type LorryLongRoad struct {
	Road     string
	Family   string
	Segments int
	NearestM float64
}

// PlaceLorryFacts are the lorry facts around a place: one entry a network,
// in LorryPlaceNetworks' order, and the long-lorry roads near it.
type PlaceLorryFacts struct {
	Networks []PlaceLorry
	Long     []LorryLongRoad
}

// Credited are the families a network's facts state: those of its counted
// groups, its listed restrictions and its priority sections, and, when it
// covers the point and states nothing, the families that cover it (the
// city's) or its own among permitted, whose "none listed" is said under
// their credit. Each once, sorted.
func (p PlaceLorry) Credited(permitted []string) []string {
	out := []string{}
	add := func(fs ...string) {
		for _, f := range fs {
			if f != "" && !slices.Contains(out, f) {
				out = append(out, f)
			}
		}
	}
	for _, g := range p.Groups {
		add(g.Families...)
	}
	for _, r := range p.Restrictions {
		add(r.Family)
		add(r.Families...)
	}
	for _, x := range p.Priority {
		add(x.Family)
	}
	if len(out) == 0 && p.Covered {
		if p.Network == "city" {
			add(p.CoveredFamilies...)
		} else if i := slices.IndexFunc(LorryPlaceNetworks, func(n LorryPlaceNetwork) bool { return n.Key == p.Network }); i >= 0 {
			for _, f := range LorryPlaceNetworks[i].Families {
				if slices.Contains(permitted, f) {
					add(f)
				}
			}
		}
	}
	slices.Sort(out)
	return out
}
