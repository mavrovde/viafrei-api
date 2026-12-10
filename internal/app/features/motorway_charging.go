package features

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

const (
	// ChargingCorridorM is how far from a point of a motorway's line a
	// charging site is listed along it, as the platform's
	// CORRIDOR_CHARGING_M: a charger at a service area or an Autohof at the
	// junction, not the town centre behind it.
	ChargingCorridorM = 1000
	// ChargingCorridorMax is how many sites a motorway's list keeps,
	// nearest the line first, as the platform's CORRIDOR_CHARGING_MAX.
	ChargingCorridorMax = 250
)

// MotorwayChargingSite is a charging site along a motorway: its record
// judged, the other families it credits and the junction it is placed at.
type MotorwayChargingSite struct {
	energy.Judged
	// AlsoFamilies are the master sources whose copy of one of its points
	// was hidden behind its own, and the status sources whose rows decided
	// a state, its own family not among them.
	AlsoFamilies []string
	// Junction is the junction it is placed at; nil when none is within
	// roads.JunctionReachM, or the key may not read the junctions' register.
	Junction *roads.Junction
	// at is the index of its junction among the road's; -1 at none.
	at int
	// LastBodyAt is when its ended source last published, when it ended.
	LastBodyAt *time.Time
}

// MotorwayChargingAnswer is the charging list of a motorway.
type MotorwayChargingAnswer struct {
	Road  string
	Sites []MotorwayChargingSite
	Meta  Answer[struct{}]
}

// MotorwayCharging answers "where can I charge along this motorway" for key
// as the platform's motorway page lists its chargers: the charging search's
// site read with its circle replaced by the motorway's corridor (the four
// nearest sites of each point of its line within ChargingCorridorM, at most
// ChargingCorridorMax nearest the line), each site its own line with its
// points' status judged, placed at its nearest junction within
// roads.JunctionReachM, by junction then name (else operator). The
// junctions' register is credited only when a site is placed at one. A road
// the register does not hold is roads.ErrUnknownRoad.
//
// The filter is the motorway page's, over the sites read (no other read):
// first narrowed to the values the corridor holds (energy.HeldFilter.Within),
// then each site under it with only its matching points
// (energy.HeldFilter.Site), and with FreeNow only the sites whose kept points
// hold a free one (energy.FreeNowOf), unless no site of the corridor carries
// a live status, when every site is listed as the platform's page lists them.
func (s *Service) MotorwayCharging(ctx context.Context, key access.Record, road string, f energy.HeldFilter) (MotorwayChargingAnswer, error) {
	// A kept read of the motorway's page answers as of its read, and the
	// answer is never newer than its oldest kept read (WithKept).
	ctx = provenance.WithKept(ctx)
	r, err := s.repos.Roads.Road(ctx, road)
	if err != nil {
		return MotorwayChargingAnswer{}, err
	}
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return MotorwayChargingAnswer{}, err
	}
	permitted, partial, err := gate.Answer(access.Answering(reg, "energy"))
	if err != nil {
		return MotorwayChargingAnswer{}, err
	}
	repo, now := s.repos.ChargingPlaces, s.now()
	fr, err := repo.ChargingRegister(ctx, permitted)
	if err != nil {
		return MotorwayChargingAnswer{}, err
	}
	recs, exits, err := repo.ChargingCorridor(ctx, r.Ref, ChargingCorridorM, ChargingCorridorMax, fr, now)
	if err != nil {
		return MotorwayChargingAnswer{}, err
	}
	out := MotorwayChargingAnswer{Road: r.Ref, Sites: []MotorwayChargingSite{}}
	var contributed, live []string
	if len(recs) > 0 {
		if contributed, live, err = s.motorwayChargingSites(ctx, &out, recs, f, exits, fr, gate.Permits(CorridorFamily), now); err != nil {
			return MotorwayChargingAnswer{}, err
		}
	}
	if err := gate.Check(contributed); err != nil {
		return MotorwayChargingAnswer{}, err
	}
	fams, err := s.creditsOf(ctx, contributed)
	if err != nil {
		return MotorwayChargingAnswer{}, err
	}
	out.Meta = Answer[struct{}]{Families: provenance.MarkLive(fams, live), Partial: partial, At: oldestRead(now, provenance.KeptReadAt(ctx))}
	return out, nil
}

// motorwayChargingSites judges the records read along a motorway under f
// into out's sites, and returns the families they credit and the status
// sources that answered live.
func (s *Service) motorwayChargingSites(ctx context.Context, out *MotorwayChargingAnswer, recs []energy.PlaceRecord, f energy.HeldFilter, exits []roads.Junction,
	fr energy.SourceRegister, junctions bool, now time.Time) ([]string, []string, error) {
	repo := s.repos.ChargingPlaces
	liveness, err := repo.ChargingLiveness(ctx, fr, now)
	if err != nil {
		return nil, nil, err
	}
	ended := fr.Ended(now)
	var last map[string]time.Time
	if len(ended) > 0 {
		if last, err = repo.ChargingLastBodies(ctx, slices.Sorted(maps.Keys(ended))); err != nil {
			return nil, nil, err
		}
	}
	if !junctions {
		exits = nil
	}
	var contributed, live []string
	add := func(f string) {
		if !slices.Contains(contributed, f) {
			contributed = append(contributed, f)
		}
	}
	for _, j := range heldUnder(recs, f, fr, liveness, now, s.lang(ctx)) {
		site := MotorwayChargingSite{Judged: j}
		add(j.Record.Source)
		for _, f := range append(slices.Clone(j.Record.AlsoFeeds), j.StatusSources...) {
			if f != j.Record.Source && !slices.Contains(site.AlsoFamilies, f) {
				site.AlsoFamilies = append(site.AlsoFamilies, f)
			}
			add(f)
		}
		live = append(live, j.LiveSources...)
		if j.Ended {
			if t, ok := last[j.Record.Source]; ok {
				site.LastBodyAt = &t
			}
		}
		site.at = roads.NearestJunction(exits, j.Record.Location)
		if site.at >= 0 {
			site.Junction = &exits[site.at]
			add(CorridorFamily)
		}
		out.Sites = append(out.Sites, site)
	}
	// by junction, then name, else operator (the platform's byJunction)
	roads.SortByJunction(out.Sites, func(v MotorwayChargingSite) int { return v.at }, func(v MotorwayChargingSite) string {
		for _, p := range []*string{v.Record.Name, v.Record.Operator} {
			if p != nil {
				return *p
			}
		}
		return ""
	})
	return contributed, live, nil
}

// heldUnder judges the records under f (MotorwayCharging).
func heldUnder(recs []energy.PlaceRecord, f energy.HeldFilter, fr energy.SourceRegister, liveness []energy.SourceLiveness, now time.Time, lang string) []energy.Judged {
	if !f.Asked() {
		return energy.Judge(recs, fr, liveness, now, lang)
	}
	f = f.Within(recs)
	var kept []energy.PlaceRecord
	for _, r := range recs {
		if k, ok := f.Site(r); ok {
			kept = append(kept, k)
		}
	}
	judged := energy.Judge(kept, fr, liveness, now, lang)
	if !f.FreeNow || !slices.ContainsFunc(energy.Judge(recs, fr, liveness, now, lang), liveHeld) {
		return judged
	}
	return slices.DeleteFunc(judged, func(j energy.Judged) bool { return j.Ended || energy.FreeNowOf(j.States) != energy.Free })
}

// liveHeld reports whether a judged site carries a live status, the
// platform's rule of a corridor where "free now" can be judged.
func liveHeld(j energy.Judged) bool { return !j.Ended && j.StatusAsOf != nil }
