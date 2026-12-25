package features

import (
	"context"

	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// The rule itself is withoutCodes (#105 B3); these apply it to the texts of
// each answer that gives road messages.

// eachWithoutCodes is withoutCodesIn of each of texts, in place.
func (s *Service) eachWithoutCodes(family string, credits []string, texts ...**string) {
	for _, t := range texts {
		*t = s.withoutCodesIn(family, credits, *t)
	}
}

// situationWithoutCodes takes the raw codes out of a situation's texts. A
// title with nothing left is headed by ViaFrei's own word for its kind, and
// said to be (Situation.HeadlineBy).
func (s *Service) situationWithoutCodes(ctx context.Context, v *roads.Situation) {
	title := v.Headline
	if v.Headline = s.withoutCodes(v.Family, v.Origins(), title); v.Headline == "" && title != "" {
		lang, _ := MessageLanguageOf(ctx)
		v.HeadByKind(lang)
	}
	s.eachWithoutCodes(v.Family, v.Origins(), &v.Description, &v.Subtitle, &v.Towards, &v.PlaceText)
	for i := range v.Sections {
		s.eachWithoutCodes(v.Family, v.Origins(), &v.Sections[i].PlaceText)
	}
	v.JamEnd = s.jamEndWithoutCodes(v.Family, v.JamEnd)
}

// jamEndWithoutCodes is a jam's end, nil when its quoted words carry a code.
func (s *Service) jamEndWithoutCodes(family string, e *roads.JamEnd) *roads.JamEnd {
	if e != nil && s.withoutCodes(family, nil, e.Text) != e.Text {
		return nil
	}
	return e
}

// timelineWithoutCodes takes the raw codes out of the road operator's words
// for each jam of a day; one with no headline left has ViaFrei's own.
func (s *Service) timelineWithoutCodes(t *roads.Timeline) {
	for _, h := range t.Hours {
		for i := range h.Items {
			v := &h.Items[i]
			title := v.Headline
			if v.Headline = s.withoutCodes(roads.MotorwayFamily, nil, title); v.Headline == "" && title != "" {
				v.Headline, v.HeadlineBy = roads.KindHeadline(roads.KindJam), roads.HeadlineByViaFrei
			}
			s.eachWithoutCodes(roads.MotorwayFamily, nil, &v.Subtitle)
		}
	}
}

// exitWithoutCodes takes the raw codes out of the titles of the events on
// both carriageways; one with no title left is said by its kind.
func (s *Service) exitWithoutCodes(w *roads.ExitWays) {
	for _, side := range [][]roads.ExitWayEvent{w.Pos.Events, w.Neg.Events} {
		for i := range side {
			s.eachWithoutCodes(roads.MotorwayFamily, nil, &side[i].Title)
		}
	}
}

// reportsWithoutCodes takes the raw codes out of the publishers' words of the
// ranked reports; one with no title left is as one published without a title,
// said by its kind.
func (s *Service) reportsWithoutCodes(top []now.Event) {
	for i := range top {
		e := &top[i]
		by := carriers(e.Source, e.SourceKey, e.Also)
		if !e.Untitled {
			if e.What = s.withoutCodes(e.Source, by, e.What); e.What == "" {
				e.What, e.Untitled = e.Kind, true
			}
		}
		s.eachWithoutCodes(e.Source, by, &e.Subtitle, &e.Extent, &e.ReferentFrom, &e.ReferentTo)
	}
}

// aroundMessageRows are the rows of the messages and bridges around a
// position: judged by the publishers' own words, named without raw codes.
func (s *Service) aroundMessageRows(m roads.Messages, b roads.Bridges) []roads.AroundRow {
	rows := roads.AroundMessageRows(m, b)
	for i := range m.Items {
		v := &m.Items[i]
		v.Title = s.withoutCodes(v.Family, v.Origins, v.Title)
	}
	s.bridgesWithoutCodes(&b)
	for i, r := range roads.AroundMessageRows(m, b) {
		rows[i].Name, rows[i].NameBy = r.Name, r.NameBy
	}
	return rows
}

// jamsWithoutCodes takes the raw codes out of the publishers' words of the
// longest jams; one with no words left says so as one published without does.
func (s *Service) jamsWithoutCodes(longest []now.JamShown) {
	for i := range longest {
		l := &longest[i].Line
		by := jamAuthors(l)
		if l.Where = s.withoutCodes(l.Family, by, l.Where); l.Where == "" {
			l.Where = "—"
		}
		s.eachWithoutCodes(l.Family, by, &l.Text, &l.Direction)
	}
}
