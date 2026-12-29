package features

import (
	"cmp"
	"context"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// RoadSituation is one reading on a road page with the platform's kind of
// its type, whether it closes the road (its own words or its kind), and the
// group the road page shows it in (empty: not shown).
type RoadSituation struct {
	catalogue.RoadSituationRow
	Kind, Group string
	// The place and the detail in the message language asked; nil when none
	// is asked, or the source may not be translated.
	PlaceTranslation, DetailTranslation *translation.Result
}

// RoadSituationsAnswer is one road's readings, newest first, whether the
// read held more than were asked, and their provenance.
type RoadSituationsAnswer struct {
	Road  catalogue.RoadPage
	Items []RoadSituation
	More  bool
	Meta  Answer[struct{}]
}

// RoadSituations answers "which closures and roadworks are on this federal
// road (or this Land's road) now, announced, or ended in the last days" for
// key, as the platform's road page reads them: every reading of the road
// page families of the roads domain the key may read (all for a federal
// road, the Land's own for a Land's road) and the open city roadworks that
// give the road's number (catalogue.WithRoadWorks), limit at most, with the
// Gemeinde nearest each point when the key may read the gazetteer. Credited
// are the families of the readings listed and the gazetteer when a Gemeinde
// is named.
func (s *Service) RoadSituations(ctx context.Context, key access.Record, p catalogue.RoadPage, limit int) (RoadSituationsAnswer, error) {
	at := s.now()
	var works, messages []string
	answering := func(reg []access.Terms) []string {
		works, messages = cityWorkFamilies(reg), catalogue.RoadPage{}.Families(access.Answering(reg, "roads"))
		return slices.Concat(p.Families(messages), works, []string{gazetteerFamily})
	}
	var authors []string
	credit := func(contributed []string) []string {
		out := slices.Concat(contributed, authors)
		slices.Sort(out)
		return slices.Compact(out)
	}
	a, meta, err := listedCredited(ctx, s, key, answering, "", true, credit, func(permitted []string) (RoadSituationsAnswer, []string, error) {
		named := slices.Contains(permitted, gazetteerFamily)
		fams := p.Families(permitted)
		out := RoadSituationsAnswer{Road: p, Items: []RoadSituation{}}
		var (
			rows        []catalogue.RoadSituationRow
			contributed []string
			err         error
		)
		if len(fams) > 0 {
			if rows, err = s.repos.Pages.RoadSituations(ctx, p, fams, at, limit); err != nil {
				return out, nil, err
			}
		}
		if given := permittedOf(works, permitted); len(given) > 0 {
			on, err := s.repos.Pages.RoadWorks(ctx, p, given, messages, at)
			if err != nil {
				return out, nil, err
			}
			rows, contributed = catalogue.WithRoadWorks(rows, on, at)
		}
		if len(rows) > limit {
			rows, out.More = rows[:limit], true
		}
		for _, r := range rows {
			if !named {
				r.GemAGS, r.GemName, r.GemSlug = nil, nil, nil
			}
			if r.GemAGS != nil {
				contributed = append(contributed, gazetteerFamily)
			}
			s.eachWithoutCodes(r.Family, roads.RelayedFrom(r.Family, r.PublicationID), &r.PlaceText, &r.DetailText)
			kind := cmp.Or(r.WorkKind, now.MessageKind(r.Family, r.EventType))
			r.Closes = r.Closes || kind == "closure"
			out.Items = append(out.Items, RoadSituation{RoadSituationRow: r, Kind: kind, Group: r.Group(at)})
			contributed = append(contributed, r.Family)
			authors = append(authors, publishers(roads.RelayedFrom(r.Family, r.PublicationID))...)
		}
		slices.Sort(contributed)
		return out, slices.Compact(contributed), nil
	})
	if err == nil && len(a.Items) == 0 {
		err = s.roadExists(ctx, key, p)
	}
	if err != nil {
		return RoadSituationsAnswer{}, err
	}
	texts := make([]freeText, 0, 2*len(a.Items))
	for i := range a.Items {
		v := &a.Items[i]
		o := origin{family: v.Family, credits: roads.RelayedFrom(v.Family, v.PublicationID), row: roads.NoteRowOf(now.Event{Road: &p.Key}, v.PlaceText, "", "", false), at: pointAt(v.Lat, v.Lon)}
		texts = append(texts, o.message(v.DetailText, &v.DetailTranslation), o.place(v.PlaceText, &v.PlaceTranslation))
	}
	s.translateTexts(ctx, meta.Families, texts)
	meta.At = at
	a.Meta = meta
	return a, nil
}

// roadExists tells, for a road nothing is on now or no fact is held of,
// whether there is such a road at all, by the location-code list, the stored
// messages and the city roadworks: roads.ErrUnknownRoad when none of them names
// it, ErrUnsure while the list is not loaded. A key that may not read the list is not told.
func (s *Service) roadExists(ctx context.Context, key access.Record, p catalogue.RoadPage) error {
	reg, gate, err := s.gate(ctx, key)
	if err != nil || !gate.Permits(catalogue.ExitRegisterFamily) {
		return err
	}
	held, loaded, err := s.repos.Pages.RoadHeld(ctx, p, access.Answering(reg, "roads"), cityWorkFamilies(reg))
	switch {
	case err != nil || held:
		return err
	case !loaded:
		return ErrUnsure
	}
	return roads.ErrUnknownRoad
}

// cityWorkFamilies are the sources of the register whose rows are the cities'
// and Länder's own roadworks.
func cityWorkFamilies(reg []access.Terms) []string {
	return access.WithRows(nil, reg, access.RowsCityWorks)
}

// permittedOf are the families of fams among permitted.
func permittedOf(fams, permitted []string) []string {
	return slices.DeleteFunc(slices.Clone(fams), func(f string) bool { return !slices.Contains(permitted, f) })
}
