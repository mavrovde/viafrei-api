package features

import (
	"context"
	"errors"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// LandTownReachM is how far a situation may lie from a Gemeinde centre and
// be placed at it on a Land page: the platform's junction Gemeinde reach.
const LandTownReachM = 20_000

// ErrUnknownLand is a Land key that is none of the sixteen (01 to 16).
var ErrUnknownLand = errors.New("features: no Land has this key")

// TownSituations says whether a Land's towns carry their situations: read,
// not permitted (the key may not read the operator's family) or not fresh
// (the operator's sight is not fresh, so the page states none).
type TownSituations string

// The states of a Land's towns' situations.
const (
	TownSituationsRead         TownSituations = "read"
	TownSituationsNotPermitted TownSituations = "not_permitted"
	TownSituationsNotFresh     TownSituations = "not_fresh"
)

// StateFactsAnswer is a Land's facts card and largest towns card: the Land,
// its facts (AreaKm2 nil when the key may not read the areas' family), its
// capitals with their place ids and slugs, its largest towns (each with
// its situations, nil when not read), whether and why not those were read,
// and the answer's provenance.
type StateFactsAnswer struct {
	State      string
	AreaKm2    *float64
	Capitals   []places.LandCapital
	Neighbours []string
	Towns      []places.LandTown
	Extent     *places.LandExtent
	Situations TownSituations
	Meta       Answer[struct{}]
}

// StateFacts answers "what is this Land, and which are its towns" for key,
// as the platform's Land page states its facts and its largest towns: the
// area (the Destatis figure), the capitals and the neighbouring Länder of
// the platform's table, and the Land's ten most populous Gemeinden of the
// gazetteer, the largest first, each with the motorway operator's
// situations in force whose nearest Gemeinde centre (within
// LandTownReachM) is it, by kind, and the lamp they give; not read (nil)
// when the key may not read the operator's family or its sight is not
// fresh, as the page states none while it holds no fresh sweep. The towns
// are the gazetteer's, as is the box of the Land's Gemeinde centres its
// map is framed to: a key that may not read it reads none
// (access.ErrNonePermitted); a key of no Land is ErrUnknownLand. Credited
// are the gazetteer, the areas' family when the area is stated and the
// operator's family when the towns' situations are (the store reads the
// operator's confirmation only when it lists a town).
func (s *Service) StateFacts(ctx context.Context, key access.Record, state string) (StateFactsAnswer, error) {
	facts, ok := places.FactsOf(state)
	if !ok {
		return StateFactsAnswer{}, ErrUnknownLand
	}
	_, gate, err := s.gate(ctx, key)
	if err != nil {
		return StateFactsAnswer{}, err
	}
	if !gate.Permits(places.KreisFamily) {
		return StateFactsAnswer{}, access.ErrNonePermitted
	}
	var fams []string
	if gate.Permits(roads.MotorwayFamily) {
		fams = []string{roads.MotorwayFamily}
	}
	capitals := make([]string, len(facts.Capitals))
	for i, c := range facts.Capitals {
		capitals[i] = c.AGS
	}
	now := s.now()
	read, err := s.repos.States.LandTowns(ctx, state, capitals, fams, LandTownReachM, now)
	if err != nil {
		return StateFactsAnswer{}, err
	}
	out := StateFactsAnswer{State: state, Neighbours: slices.Clone(facts.Neighbours), Towns: read.Towns, Extent: read.Extent}
	credited := []string{places.KreisFamily}
	if gate.Permits(places.AreaFamily) {
		area := facts.AreaKm2
		out.AreaKm2 = &area
		credited = append(credited, places.AreaFamily)
	}
	for _, c := range facts.Capitals {
		k := read.Capitals[c.AGS]
		k.Capital = c
		out.Capitals = append(out.Capitals, k)
	}
	switch {
	case len(fams) == 0:
		out.Situations = TownSituationsNotPermitted
	case len(out.Towns) == 0:
		// no town listed and the key may read the situations: nothing
		// withheld, and no sight read
		out.Situations = TownSituationsRead
	case read.Operator == nil || ampel.ConfirmedSight(read.Operator, now) != ampel.SightFresh:
		out.Situations = TownSituationsNotFresh
	default:
		out.Situations = TownSituationsRead
		credited = append(credited, roads.MotorwayFamily)
	}
	if out.Situations != TownSituationsRead {
		for i := range out.Towns {
			out.Towns[i].Counts = nil
		}
	}
	slices.Sort(credited)
	attributed, err := s.attributed(ctx, credited)
	if err != nil {
		return StateFactsAnswer{}, err
	}
	// Withheld from the key: the area, or the towns' situations.
	out.Meta = Answer[struct{}]{Families: attributed, Partial: out.AreaKm2 == nil || len(fams) == 0, At: now}
	return out, nil
}
