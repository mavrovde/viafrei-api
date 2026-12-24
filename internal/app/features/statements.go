package features

import (
	"context"
	"slices"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// withStatements is fams with what a source says of its own data
// (answers.Statement) as a note of each that is in using: in the message
// language asked, by the translation every other text goes through, else in
// its German words. A family merely consulted, whose rows the answer does not
// give, is not in using. fams is not changed.
func (s *Service) withStatements(ctx context.Context, fams []provenance.Family, using []string) []provenance.Family {
	var which []int
	var texts []freeText
	for i, f := range fams {
		if said := answers.Of(f.Source.Family).Statement.Text; said != "" && slices.Contains(using, f.Source.Family) {
			which = append(which, i)
			texts = append(texts, origin{family: f.Source.Family}.words(&said, new(*translation.Result)))
		}
	}
	if len(which) == 0 {
		return fams
	}
	out := slices.Clone(fams)
	s.translateTexts(ctx, out, texts)
	for n, i := range which {
		note := provenance.Note{Kind: provenance.Statement, Text: texts[n].Text, Lang: "de", Area: answers.Of(out[i].Source.Family).Statement.Area}
		if r := *texts[n].into; r != nil && r.State == translation.Done {
			note.Text, note.Lang = r.Text, r.Lang
		}
		out[i].Notes = append(slices.Clone(out[i].Notes), note)
	}
	return out
}

// statedAt are the families of permitted whose statement is of the area at
// lies in: an answer about that place gives it whether or not it lists a row
// of theirs. lands are the Länder the answer already knows to be near, which
// spare the read of the Gemeinde elsewhere; nil when it knows none.
func (s *Service) statedAt(ctx context.Context, reg []access.Terms, at *geo.Point, lands, permitted []string) ([]string, error) {
	if at == nil {
		return nil, nil
	}
	area := func(f string) string { return answers.Of(f).Statement.Area }
	out := slices.DeleteFunc(slices.Clone(permitted), func(f string) bool {
		a := area(f)
		return a == "" || len(lands) > 0 && !slices.Contains(lands, a[:2])
	})
	if len(out) == 0 {
		return nil, nil
	}
	key, err := s.repos.Locations.GemeindeKeyAt(ctx, *at, access.Answering(reg, "places"))
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(out, func(f string) bool { return !strings.HasPrefix(key, area(f)) }), nil
}
