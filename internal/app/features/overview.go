package features

import (
	"context"
	"errors"
	"regexp"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// Part is one part of a composed answer.
type Part string

// The parts of the place overview, in the order they run.
const (
	PartCharging Part = "charging"
	PartParking  Part = "parking"
)

// Parts lists every part in its running order.
var Parts = []Part{PartCharging, PartParking}

// scopeOf is the scope each part needs.
var scopeOf = map[Part]access.Scope{PartCharging: "energy", PartParking: "parking"}

// Status is the outcome of one part (meta.parts).
type Status string

// The part outcomes.
const (
	StatusOK           Status = "ok"
	StatusTimeout      Status = "timeout"
	StatusNotPermitted Status = "not_permitted"
	StatusUnavailable  Status = "unavailable"
	StatusNotRequested Status = "not_requested"
)

// PartResult is the outcome of one part, and the error that caused it when
// it is not ok.
type PartResult struct {
	Part   Part
	Status Status
	Err    error
}

// Overview is the composed answer about a place.
type Overview struct {
	Place    places.Place
	Charging *Answer[energy.Site]
	Parking  *Answer[parking.Site]
	Parts    []PartResult
	// Families are the families of the place and of every part that is ok,
	// without the conditions of a family a part withheld the data of.
	Families []provenance.Family
	Partial  bool
}

// ErrNoPart means no part of a composed answer is ok; Overview.Parts says
// why each one is not.
var ErrNoPart = errors.New("features: no part of the answer is available")

// ErrScopeDenied is the reason of a part the key's plan has no scope for.
var ErrScopeDenied = errors.New("features: the key's plan does not include the part's scope")

// OverviewQuery asks what is around a place.
type OverviewQuery struct {
	PlaceID string
	// Needs are the parts asked for; empty asks for every part.
	Needs []Part
	// PlaceOnly asks for no part: the place alone, which needs none to be ok.
	PlaceOnly    bool
	RadiusM      int
	PerPartLimit int
}

// placeID is a gazetteer id, which is no place page's slug.
var placeID = regexp.MustCompile(`^[0-9]+$`)

// Overview answers "what is around this place" for key (FR-BRIEF-008): the
// place is read from the places store, then each asked part from its own
// store, one after the other in the order of Parts, each under the licence
// gate on its own and within its own sub-deadline. The answer stands when at
// least one part is ok (FR-BRIEF-005), or when none is asked (PlaceOnly).
func (s *Service) Overview(ctx context.Context, key access.Record, q OverviewQuery) (Overview, error) {
	reg, gate, err := s.gate(ctx, key)
	if err == nil {
		err = s.acceptance(ctx, reg)
	}
	if err != nil {
		return Overview{}, err
	}
	permitted, _, err := gate.Answer(access.Answering(reg, "places"))
	if err != nil {
		return Overview{}, err
	}
	// A station the place search lists is a row of the station register, a
	// transit family: its id opens here as the search's description says,
	// and no other row of a transit family does.
	stops, _, serr := gate.Answer(access.Answering(reg, "transit"))
	if serr != nil {
		stops = nil
	}
	place, err := s.repos.Places.Place(ctx, q.PlaceID, permitted, stops)
	if errors.Is(err, places.ErrNotFound) && !placeID.MatchString(q.PlaceID) && gate.Permits(places.KreisFamily) {
		place, err = s.closedPlace(ctx, q.PlaceID, s.now())
	}
	if err != nil {
		return Overview{}, err
	}
	if err := gate.Check([]string{place.Family}); err != nil {
		return Overview{}, err
	}
	out := Overview{Place: place}
	families := []string{place.Family}
	var hidden []string
	ok := q.PlaceOnly
	for _, part := range Parts {
		res := PartResult{Part: part, Status: StatusNotRequested}
		if !q.PlaceOnly && (len(q.Needs) == 0 || slices.Contains(q.Needs, part)) {
			fams, withheld, partial, err := s.runPart(ctx, key, reg, gate, part, place, q, &out)
			res.Status, res.Err = s.status(err), err
			if errors.Is(err, ErrGateViolation) {
				return Overview{}, err
			}
			if err == nil {
				ok = true
				out.Partial = out.Partial || partial
				for _, f := range fams {
					families = append(families, f.Source.Family)
				}
				hidden = append(hidden, withheld...)
			}
		}
		out.Parts = append(out.Parts, res)
	}
	if !ok {
		return out, ErrNoPart
	}
	slices.Sort(families)
	fams, err := s.attributed(ctx, slices.Compact(families))
	// The place's family passed the gate check above, so it is never one a
	// part withheld: only the parts' withheld families lose their conditions.
	out.Families = withholdConditions(fams, hidden)
	return out, err
}

// runPart runs one part within its sub-deadline and stores its answer in out.
// The register and gate are the overview's own, read once for every part.
func (s *Service) runPart(ctx context.Context, key access.Record, reg []access.Terms, gate access.Gate, part Part, place places.Place, q OverviewQuery, out *Overview) ([]provenance.Family, []string, bool, error) {
	if !key.Plan.Has(scopeOf[part]) {
		return nil, nil, false, ErrScopeDenied
	}
	pctx, cancel := context.WithTimeout(ctx, s.set.PartDeadline)
	defer cancel()
	if part == PartCharging {
		a, err := s.charging(pctx, reg, gate, energy.Query{At: place.Location, RadiusM: q.RadiusM, Access: energy.FilterPublic, Limit: q.PerPartLimit, PageSlugs: key.Plan.Has(access.ScopeSite)})
		if err != nil {
			return nil, nil, false, err
		}
		out.Charging = &a
		return a.Families, a.Withheld, a.Partial, nil
	}
	a, err := s.parking(pctx, reg, gate, parking.Query{At: place.Location, RadiusM: q.RadiusM, Limit: q.PerPartLimit})
	if err != nil {
		return nil, nil, false, err
	}
	out.Parking = &a
	return a.Families, a.Withheld, a.Partial, nil
}

// status is the outcome a part's error stands for.
func (s *Service) status(err error) Status {
	switch {
	case err == nil:
		return StatusOK
	case errors.Is(err, ErrScopeDenied), errors.Is(err, access.ErrNonePermitted), errors.Is(err, access.ErrTermsNotAccepted):
		return StatusNotPermitted
	case errors.Is(err, context.DeadlineExceeded), s.set.IsTimeout != nil && s.set.IsTimeout(err):
		return StatusTimeout
	default:
		return StatusUnavailable
	}
}

// Places answers "which place is meant by this name" for key (FR-PLACE). A
// junction is asked by its name without the junction word in front of it,
// and that word asks for a junction even with no kind (G5), as the
// platform's place search reads it.
func (s *Service) Places(ctx context.Context, key access.Record, q places.Query) (Answer[places.Place], error) {
	if q.Kind == places.KindPostcode {
		return s.postcodes(ctx, key, q)
	}
	if core, prefixed := places.JunctionCore(q.Text); q.Kind == places.KindJunction || (q.Kind == "" && prefixed) {
		q.Kind, q.Text = places.KindJunction, core
	}
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return Answer[places.Place]{}, err
	}
	permitted, partial, err := gate.Answer(access.Answering(reg, "places"))
	if err != nil {
		return Answer[places.Place]{}, err
	}
	// The timetable's stops answer a name too, as the platform's place
	// search lists them: the stop families the key may read, whether or not
	// its plan holds the transit scope; a key that may read none lists no stop.
	stops, _, serr := gate.Answer(access.Answering(reg, "transit"))
	if serr != nil {
		stops = nil
	}
	// The motorway junctions and, for a road number, the motorway itself
	// answer too, from the roads families the key may read (G5), as the
	// platform's place search lists them; a key that may read none lists
	// neither.
	roads, _, rerr := gate.Answer(access.Answering(reg, "roads"))
	if rerr != nil {
		roads = nil
	}
	ps, more, err := s.repos.Places.Places(ctx, q, permitted, stops, roads)
	if err != nil {
		return Answer[places.Place]{}, err
	}
	var contributed, listed, labels []string
	for _, p := range ps {
		contributed = append(contributed, p.Family)
		listed = append(listed, p.Family)
		if p.KreisFamily != "" && !slices.Contains(contributed, p.KreisFamily) {
			contributed = append(contributed, p.KreisFamily)
		}
		if p.KreisFamily != "" {
			labels = append(labels, p.KreisFamily)
		}
	}
	if err := gate.Check(contributed); err != nil {
		return Answer[places.Place]{}, err
	}
	// The platform's place search credits the registers whose rows it
	// states: an empty answer credits none.
	fams, err := s.creditsOf(ctx, contributed)
	if err != nil {
		return Answer[places.Place]{}, err
	}
	// The gazetteer that names a place's district labels it: its load
	// does not stand for the places' own (#305).
	fams = provenance.MarkLabels(fams, labels, listed)
	return Answer[places.Place]{Items: ps, HasMore: more, Families: fams, Partial: partial, At: s.now()}, nil
}
