package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// JunctionPages reads the lamp page of each junction of junctions (the
// location code list's motorway junctions, by road and location code) of
// the families fams at now, as a crossing's or a town's junction is read:
// the Land of each (junctionLandsByCode), then crossingPages. None is read
// when junctions is empty.
func (s *Store) JunctionPages(ctx context.Context, junctions []roads.JunctionRef, fams roads.Families, now time.Time) (map[roads.JunctionRef]roads.Page, error) {
	pages := map[roads.JunctionRef]roads.Page{}
	if len(junctions) == 0 {
		return pages, nil
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[roads.JunctionRef]roads.Page, error) {
		codes := make([]int, len(junctions))
		for i, j := range junctions {
			codes[i] = j.Code
		}
		res, _ := run(ctx, tx, junctionLandsByCode, codes)
		lands := map[int]string{}
		var (
			code int
			land string
		)
		if _, err := pgx.ForEachRow(res, []any{&code, &land}, func() error {
			lands[code] = land
			return nil
		}); err != nil {
			return nil, err
		}
		var (
			refs   []string
			at     []int
			states []string
		)
		for _, j := range junctions {
			if _, read := pages[j]; read {
				continue
			}
			p := roads.Page{States: []string{}, Coverage: map[string]ampel.Coverage{}}
			if l := lands[j.Code]; l != "" {
				p.States = []string{l}
				states = append(states, l)
			}
			pages[j] = p
			refs, at = append(refs, j.Road), append(at, j.Code)
		}
		return pages, crossingPages(ctx, tx, pages, refs, at, states, fams, now)
	})
}
