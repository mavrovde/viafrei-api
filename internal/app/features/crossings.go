package features

import (
	"context"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// CrossingsAnswer is the crossings card of a motorway with its provenance.
type CrossingsAnswer struct {
	Road      string
	Crossings []roads.Crossing
	// Related are the motorways related to the road that it does not
	// cross (roads.RelatedOf), each with the other's lamp at its junction
	// there, judged as a crossing's.
	Related []roads.Related
	Meta    Answer[struct{}]
}

// MotorwayCrossings answers "where does this motorway meet other
// motorways" for key, as the platform's motorway page lists its crossings:
// every interchange and triangle of the road in road order with its
// kilometre, each with the motorways that meet it there, each at its own
// point of the interchange with that motorway's lamp at that point (its
// page's one-junction view): the lamp rule (roads.LampOf) over the
// situations placed at that junction, the weather warnings whose area holds
// a point of that road placed there, and the sight of the families read in
// that junction's Land. A point the location code list names not is no
// junction of its road, and has no lamp. The card is the location code
// list's alone: a key that may not read it reads none
// (access.ErrNonePermitted). Credited are the list when a crossing is
// listed, and, when a lamp is judged, the roads and weather families the
// lamps consulted. A road the register does not hold is
// roads.ErrUnknownRoad.
func (s *Service) MotorwayCrossings(ctx context.Context, key access.Record, road string) (CrossingsAnswer, error) {
	// A kept read of the motorway's page answers as of its read, and the
	// answer is never newer than its oldest kept read (WithKept).
	ctx = provenance.WithKept(ctx)
	r, err := s.repos.Roads.Road(ctx, road)
	if err != nil {
		return CrossingsAnswer{}, err
	}
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return CrossingsAnswer{}, err
	}
	if !gate.Permits(CorridorFamily) {
		return CrossingsAnswer{}, access.ErrNonePermitted
	}
	fams, partial, weatherRead, err := roadFamilies(reg, gate, false, nil)
	if err != nil {
		return CrossingsAnswer{}, err
	}
	now := s.now()
	read, err := s.repos.Motorways.MotorwayCrossings(ctx, r.Ref, fams, now)
	if err != nil {
		return CrossingsAnswer{}, err
	}
	judged := false
	lampAt := func(k roads.JunctionRef) (*roads.Lamp, bool) {
		p := read.Pages[k]
		lamp, _ := roads.LampOf(p.Messages, warningLevels(p), sights(p, fams, partial, weatherRead, false, now))
		judged = true
		return &lamp, operatorStale(p, fams, now)
	}
	for i := range read.Crossings {
		for k := range read.Crossings[i].Roads {
			o := &read.Crossings[i].Roads[k]
			if o.Judged() {
				o.Lamp, o.Stale = lampAt(roads.JunctionRef{Road: o.Road, Code: o.Code})
			}
		}
	}
	for i := range read.Related {
		if e := &read.Related[i]; e.Judged() {
			e.Lamp, e.Stale = lampAt(roads.JunctionRef{Road: e.Road, Code: e.There.Code})
		}
	}
	var credited []string
	if len(read.Crossings) > 0 || len(read.Related) > 0 {
		credited = append(credited, CorridorFamily)
	}
	using := slices.Clone(credited)
	if judged {
		consulted, err := s.consultedIn(ctx, provenance.DatasetRoadEvents, fams.Roads)
		if err != nil {
			return CrossingsAnswer{}, err
		}
		warned, err := s.consultedIn(ctx, provenance.DatasetWarnings, fams.Weather)
		if err != nil {
			return CrossingsAnswer{}, err
		}
		credited = append(append(credited, consulted...), warned...)
	}
	// Every family credited is one the key may read: the list it was
	// asked for, and the roads and weather families it was read with.
	slices.Sort(credited)
	credited = slices.Compact(credited)
	attributed, err := s.attributedUsing(ctx, credited, using)
	if err != nil {
		return CrossingsAnswer{}, err
	}
	return CrossingsAnswer{Road: r.Ref, Crossings: read.Crossings, Related: read.Related, Meta: Answer[struct{}]{Families: attributed, Partial: partial, At: oldestRead(now, provenance.KeptReadAt(ctx))}}, nil
}

// operatorStale is whether the road operator's family, read for a lamp,
// has no fresh reading on the page.
func operatorStale(p roads.Page, fams roads.Families, now time.Time) bool {
	if !slices.Contains(fams.Roads, roads.MotorwayFamily) {
		return false
	}
	for _, f := range p.Sources {
		if f.Source.Family == roads.MotorwayFamily {
			return roads.SourceSight(f.Assess(now)) != ampel.SightFresh
		}
	}
	return true
}
