package features

import (
	"context"
	"errors"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/rules"
)

// Locations is the reverse-description port.
type Locations interface {
	// Location returns what of the families lies at q.At.
	Location(ctx context.Context, q places.LocationQuery, families []string) (places.Location, error)
	// GemeindeKeyAt returns the official key of the Gemeinde at lies in, as
	// Location names it, of the given families; empty when none is near.
	GemeindeKeyAt(ctx context.Context, at geo.Point, families []string) (string, error)
}

// LocationAnswer is the answer to "where is this position".
type LocationAnswer struct {
	places.Location
	// Zone is the low-emission-zone verdict at the position, as the
	// platform's description of a position gives it; nil when the key may
	// read no zone source.
	Zone *rules.Verdict
	// ZoneAnswer is what the platform's zone answer states beside the
	// verdict: the zone's printed name, its plaque, the day it was lifted,
	// the data's date and the boundary's last read; nil with Zone.
	ZoneAnswer *rules.ZoneAnswer
	Meta       Answer[struct{}]
}

// Location answers "where is this position" for key as the platform's
// description of a position does: independent facts, each nil when none is
// within its reach, and the low-emission zone the position lies in. The
// register and gate are read once for both.
func (s *Service) Location(ctx context.Context, key access.Record, q places.LocationQuery) (LocationAnswer, error) {
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return LocationAnswer{}, err
	}
	l, err := s.locate(ctx, reg, gate, q)
	if err != nil {
		return LocationAnswer{}, err
	}
	// Without a fact the attribution names the places families consulted
	// (ENV-003); a zone verdict's families stand beside them.
	fams := l.facts
	if len(fams) == 0 {
		fams = l.permitted
	}
	fams = append(fams, l.zone...)
	a := l.answer
	slices.Sort(fams)
	prov, err := s.attributed(ctx, slices.Compact(fams))
	if err != nil {
		return LocationAnswer{}, err
	}
	a.Meta = Answer[struct{}]{Families: prov, Partial: a.Meta.Partial, At: s.now()}
	return a, nil
}

// PageLocation is the description of a page's point at, as Location
// answers it, for a page that names where it lies (a station's page, a
// charging site's): nil, and fams as they were, for a key without the
// scope places, as describeLocation needs it, or one that may read no
// places family. fams, the page's families, gain those the description
// names; with no fact it names none, the page's own families standing. The
// page's answer is partial when the description is.
func (s *Service) PageLocation(ctx context.Context, key access.Record, at geo.Point, fams []provenance.Family) (*LocationAnswer, []provenance.Family, error) {
	a, named, err := s.pageLocated(ctx, key, at)
	if err != nil {
		return nil, nil, err
	}
	if a == nil {
		return nil, fams, nil
	}
	if fams, err = s.withCredits(ctx, fams, named); err != nil {
		return nil, nil, err
	}
	return a, fams, nil
}

// pageLocated is PageLocation's description of at and the families it
// names, sorted, each once, before they are credited: a page that reads its
// own rows beside the description credits them once it has its families.
func (s *Service) pageLocated(ctx context.Context, key access.Record, at geo.Point) (*LocationAnswer, []string, error) {
	if !key.Plan.Has(placesScope) {
		return nil, nil, nil
	}
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return nil, nil, err
	}
	l, err := s.locate(ctx, reg, gate, places.LocationQuery{At: at, Page: true})
	if errors.Is(err, access.ErrNonePermitted) || errors.Is(err, access.ErrTermsNotAccepted) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	named := append(l.facts, l.zone...)
	slices.Sort(named)
	a := l.answer
	a.Meta.At = s.now()
	return &a, slices.Compact(named), nil
}

// placesScope is the scope describeLocation needs.
const placesScope access.Scope = "places"

// located is Location's description of a position without its
// attribution: the answer (Meta.Partial set when a places family was
// withheld, or could not be asked), the families its facts name (facts) and its zone verdict
// names (zone), and the places families the key may read (permitted, which
// Location names when no fact is found).
type located struct {
	answer                 LocationAnswer
	facts, zone, permitted []string
}

// locate is Location's description of q.At under the key's register and
// gate (located).
func (s *Service) locate(ctx context.Context, reg []access.Terms, gate access.Gate, q places.LocationQuery) (located, error) {
	permitted, partial, err := gate.Answer(access.Answering(reg, "places"))
	if err != nil {
		return located{}, err
	}
	// The nearest junction's road is the LCL's, a roads family.
	read := permitted
	if roads, _, err := gate.Answer(access.Answering(reg, "roads")); err == nil {
		if q.Page {
			// It is the one roads family read without a border question; the
			// others move all the time, and would end a held read.
			roads = slices.DeleteFunc(roads, func(f string) bool { return f != CorridorFamily })
		}
		read = append(slices.Clone(permitted), roads...)
	}
	v, err := s.repos.Locations.Location(ctx, q, read)
	if err != nil {
		return located{}, err
	}
	var contributed []string
	if v.Address != nil {
		contributed = append(contributed, v.Address.Family)
	}
	for _, p := range []*places.Place{v.Municipality, v.District, v.State} {
		if p != nil {
			contributed = append(contributed, p.Family)
		}
	}
	// A Land chosen by its area is read from the area as well.
	if v.StateArea != "" {
		contributed = append(contributed, v.StateArea)
	}
	// The judgement that the position may lie abroad is read from the
	// addresses: their family is credited, as the platform credits it.
	if v.MayLieAbroad && v.AbroadFamily != "" {
		contributed = append(contributed, v.AbroadFamily)
	}
	if v.Gemeinde != nil {
		contributed = append(contributed, v.Gemeinde.Family)
	}
	// Abroad, the nearest German Gemeinde and the border crossings are
	// read from their families: the gazetteer's, the location code list's
	// and the boundary's.
	if g := v.BorderGemeinde; g != nil {
		contributed = append(contributed, g.Family)
	}
	contributed = append(contributed, v.CrossingFamilies...)
	if j := v.Junction; j != nil {
		contributed = append(contributed, j.Family)
		if j.RoadBy != "" {
			contributed = append(contributed, j.RoadBy)
		}
	}
	if err := gate.Check(contributed); err != nil {
		return located{}, err
	}
	zone, zoneAnswer, zoneFams, err := s.zoneAt(ctx, reg, gate, q, v.Municipality)
	if err != nil {
		return located{}, err
	}
	return located{answer: LocationAnswer{Location: v, Zone: zone, ZoneAnswer: zoneAnswer, Meta: Answer[struct{}]{Partial: partial || v.Withheld}},
		facts: contributed, zone: zoneFams, permitted: slices.Clone(permitted)}, nil
}

// zoneAt is the zone verdict at q.At from the zone sources (domain roads)
// the key may read, with what the answer states beside it (the list entry
// found by the deciding source's Gemeinde or by gemeinde, the position's) and
// the families of the rows the verdict names: an unknown verdict names
// none, so it adds no attribution. A key that may read no zone source gets
// no verdict, not an error: the zone is one fact of the description, not
// its subject.
func (s *Service) zoneAt(ctx context.Context, reg []access.Terms, gate access.Gate, q places.LocationQuery, gemeinde *places.Place) (*rules.Verdict, *rules.ZoneAnswer, []string, error) {
	permitted, _, err := gate.Answer(access.Answering(reg, "roads"))
	if err != nil {
		// ErrNonePermitted or ErrTermsNotAccepted, the only refusals.
		return nil, nil, nil, nil
	}
	at := q.At
	zs, err := s.repos.Rules.Zones(ctx, rules.ZoneQuery{At: &at}, permitted, s.now())
	if err != nil {
		return nil, nil, nil, err
	}
	vd := rules.VerdictOf(zs)
	var contributed []string
	for _, z := range vd.Rows() {
		contributed = append(contributed, z.Family)
	}
	if err := gate.Check(contributed); err != nil {
		return nil, nil, nil, err
	}
	a, _, err := s.zoneAnswer(ctx, reg, gate, vd, nil, gemeinde)
	if err != nil {
		return nil, nil, nil, err
	}
	return &vd, &a, contributed, nil
}
