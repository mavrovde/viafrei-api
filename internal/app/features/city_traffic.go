package features

import (
	"context"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/rules"
)

// CityTraffic is the port to the measured traffic of a city's streets.
type CityTraffic interface {
	// CityStates returns the measured state of each of the given families
	// that measures a street within q's radius and was measured lately,
	// with its counts and its nearest segments that are not flowing.
	CityStates(ctx context.Context, q roads.CityTrafficQuery, families []string) ([]roads.CityState, error)
	// CityCounts returns the sites of the nearest cross-sections with a
	// fresh count or a monthly profile, the profile's value that of the
	// hour and the kind of day (kindOf, of the Land the position lies in),
	// and their counts of the same interval on the earlier days
	// (roads.PastAsks).
	CityCounts(ctx context.Context, q roads.CityTrafficQuery, kindOf func(land string, at time.Time) string, families []string) (roads.CountsRead, error)
}

// CityTrafficAnswer is a city traffic answer with its provenance.
type CityTrafficAnswer struct {
	roads.CityTraffic
	Meta Answer[struct{}]
}

// CityTraffic answers how the traffic on the streets around a position is,
// where a city measures it: the published state of its segments, and the
// newest vehicle counts beside the usual ones. The families of the rows it
// states are credited; an answer that states none credits none.
func (s *Service) CityTraffic(ctx context.Context, key access.Record, q roads.CityTrafficQuery) (CityTrafficAnswer, error) {
	q.Now = s.now()
	v, meta, err := listedOwn(ctx, s, key, "roads", func(permitted []string) (roads.CityTraffic, []string, error) {
		var out roads.CityTraffic
		err := SideBySide(ctx, s.log, "city_traffic", s.set.ReadsAtOnce,
			SideRead{Name: "states", Read: func(ctx context.Context) (err error) {
				out.States, err = s.repos.CityTraffic.CityStates(ctx, q, permitted)
				return err
			}},
			SideRead{Name: "counts", Read: func(ctx context.Context) (err error) {
				out.Counts, out.SectionsTotal, err = s.cityCounts(ctx, q, permitted)
				return err
			}})
		var fams []string
		for _, st := range out.States {
			fams = append(fams, st.Family)
		}
		for _, c := range out.Counts {
			fams = append(fams, c.Families...)
		}
		slices.Sort(fams)
		out.ChangesAt = out.NextChange(q.Now, q.Set)
		return out, slices.Compact(fams), err
	})
	return CityTrafficAnswer{CityTraffic: v, Meta: meta}, err
}

// cityCounts answers the cross-sections around the position, each counted now
// beside the same interval's counts on the earlier days of the same kind.
func (s *Service) cityCounts(ctx context.Context, q roads.CityTrafficQuery, permitted []string) ([]roads.CountSection, int, error) {
	read, err := s.repos.CityTraffic.CityCounts(ctx, q, func(land string, at time.Time) string { return rules.DayKindOf(at, land) }, permitted)
	if err != nil {
		return nil, 0, err
	}
	past := map[int64]map[time.Time]roads.CountPast{}
	for _, r := range read.Past {
		if past[r.Site] == nil {
			past[r.Site] = map[time.Time]roads.CountPast{}
		}
		past[r.Site][r.Start] = r
	}
	kindOf := func(at time.Time) string { return rules.DayKindOf(at, read.Land) }
	sections := roads.Sections(read.Sites)
	out := make([]roads.CountSection, len(sections))
	for i, sites := range sections {
		out[i] = roads.SectionOf(sites, past, q.Now, q.Set, kindOf, rules.HolidaysHeld(read.Land))
	}
	return out, read.Sections, nil
}
