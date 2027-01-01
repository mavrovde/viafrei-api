package features

import (
	"context"
	"slices"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
)

// freeText is one text of an answer in its publisher's words, and where its
// translation goes; street is the point the nearest street of names it, nil
// for none.
type freeText struct {
	translation.Message
	street *geo.Point
	into   **translation.Result
	// further: translated only while Settings.FurtherTextsOff is not set.
	further bool
}

// further are texts marked as those one setting switches off as a whole.
func further(texts ...freeText) []freeText {
	for i := range texts {
		texts[i].further = true
	}
	return texts
}

// asks is the text as it is asked: empty, so never planned, when it is a
// further one and these are off.
func (s *Service) asks(t freeText) translation.Message {
	if t.further && s.set.FurtherTextsOff {
		return translation.Message{}
	}
	return t.Message
}

// origin is what the texts of one row of an answer share: the family that
// wrote them, its other authors, the fields that name places, and its point
// (nil: none).
type origin struct {
	family  string
	credits []string
	row     translation.Row
	at      *geo.Point
}

// pointAt is the point of two coordinates; nil when one is missing.
func pointAt(lat, lon *float64) *geo.Point {
	if lat == nil || lon == nil {
		return nil
	}
	return &geo.Point{Lat: *lat, Lon: *lon}
}

// message is a message's own text (nil: none).
func (o origin) message(text *string, into **translation.Result) freeText {
	return freeText{Message: translation.Message{Text: deref(text), Family: o.family, Credits: o.credits, Row: o.row, At: (*translation.Point)(o.at)}, into: into}
}

// beside is a text beside the messages: a title, a cause, a measure.
func (o origin) beside(text *string, into **translation.Result) freeText {
	t := o.message(text, into)
	t.Beside = true
	return t
}

// words is a text beside the messages that is no road message and tells no
// journey: works in a city, a lift's place, a sign.
func (o origin) words(text *string, into **translation.Result) freeText {
	t := o.beside(text, into)
	t.Streets = true
	return t
}

// place is a text that says only where: its names stay as published.
func (o origin) place(text *string, into **translation.Result) freeText {
	t := o.beside(text, into)
	t.Place = true
	return t
}

// hours is a text of days and hours alone.
func (o origin) hours(text *string, into **translation.Result) freeText {
	t := o.beside(text, into)
	t.Hours = true
	return t
}

// sign is a sign's words; none when they are names and figures alone.
func (o origin) sign(text *string, into **translation.Result) freeText {
	if text != nil && translation.NamesAlone(*text) {
		text = nil
	}
	return o.words(text, into)
}

// lorry are the free texts of one lorry rule, by the family that wrote it and
// every other that carries it; its street is a name.
func lorryTexts(family string, carriedBy []string, street, published, days *string, exceptions []string, at *geo.Point, t *roads.LorryTexts) []freeText {
	o := origin{family: family, credits: carriedBy, row: translation.Row{Section: deref(street)}, at: at}
	t.Signs = roads.SignWords(exceptions)
	out := []freeText{o.sign(published, &t.PublishedTextTranslation), o.hours(days, &t.DaysTranslation)}
	for i := range t.Signs {
		out = append(out, o.sign(&t.Signs[i].Text, &t.Signs[i].Translation))
	}
	return out
}

// authors are every family that wrote or carries the text.
func (t freeText) authors() []string { return append([]string{t.Family}, t.Credits...) }

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// translateTexts sets the translation of every free text of an answer, all
// from one read of the cache (translate): nil for a text whose source may not
// be translated, whatever answer shows it. fams are the credits the answer
// gives: a source whose licence asks that a change is stated is credited so
// where a translation of it is shown, and has none where it cannot be.
func (s *Service) translateTexts(ctx context.Context, fams []provenance.Family, texts []freeText) {
	msgs, streets := make([]translation.Message, len(texts)), make([]*geo.Point, len(texts))
	for i, t := range texts {
		msgs[i], streets[i] = s.asks(t), t.street
	}
	s.streetsAt(ctx, streets, msgs)
	res := s.translate(ctx, msgs)
	for i, t := range texts {
		*t.into = res[i]
		if r := res[i]; r != nil && !creditText(fams, t.authors(), r.State) {
			*t.into = nil
		}
	}
}

// feeTexts are texts and the German sentences of a point's fees, by the family
// that wrote them, but none where the operator writes the language asked.
func feeTexts(ctx context.Context, texts []freeText, family string, prices *energy.Prices) []freeText {
	if prices == nil {
		return texts
	}
	lang, _ := MessageLanguageOf(ctx)
	for i := range prices.Fees {
		if f := &prices.Fees[i]; f.In(lang) == nil && f.German() != nil {
			texts = append(texts, further(origin{family: family}.words(f.German(), &f.Translation))...)
		}
	}
	return texts
}

// strategyTexts are the free texts of the switched strategies: their words
// and title, but in English where the publisher gives its own.
func strategyTexts(ctx context.Context, sts []roads.Strategy) []freeText {
	var out []freeText
	lang, _ := MessageLanguageOf(ctx)
	for i := range sts {
		v := &sts[i]
		o := origin{family: v.Family, credits: v.Origins, row: translation.Row{Road: v.Road, Section: deref(v.From) + " – " + deref(v.To)}}
		if lang != "en" || v.WordsEn == nil {
			out = append(out, o.message(v.Words, &v.WordsTranslation))
		}
		if lang != "en" || v.TitleEn == nil {
			out = append(out, o.beside(v.Title, &v.TitleTranslation))
		}
	}
	return out
}

// planTexts are the free texts of a motorway's plans and strategies.
func planTexts(ctx context.Context, p *roads.MotorwayPlans) []freeText {
	out := strategyTexts(ctx, p.Strategies)
	for i := range p.Plans {
		v := &p.Plans[i]
		o := origin{family: v.Family, credits: v.Origins, row: translation.Row{Road: v.Road, Section: deref(v.Where)}}
		if v.At != nil {
			o.at = &geo.Point{Lat: v.At.Lat, Lon: v.At.Lon}
		}
		out = append(out, o.beside(v.Title, &v.TitleTranslation), o.beside(v.What.Measure, &v.What.MeasureTranslation), o.place(v.Where, &v.WhereTranslation))
		if v.Facts != nil {
			out = append(out, o.beside(v.Facts.WorksType, &v.Facts.WorksTypeTranslation))
		}
	}
	return out
}

// roadStatusTexts are the free texts of a road's status: its entries' and
// its strategies'.
func roadStatusTexts(ctx context.Context, a *roads.RoadStatusAnswer) []freeText {
	out := strategyTexts(ctx, a.Strategies)
	for i := range a.Items {
		v := &a.Items[i]
		o := origin{family: v.Family, credits: v.Origins, row: roads.NoteRowOf(now.Event{Road: &v.Road, What: deref(v.Title), Subtitle: v.Subtitle, ReferentFrom: v.RefFrom, ReferentTo: v.RefTo}, v.PlaceText, "", "", false), at: pointAt(v.Lat, v.Lon)}
		out = append(out, o.message(v.DetailText, &v.DetailTranslation), o.beside(v.Title, &v.TitleTranslation), o.beside(v.Cause, &v.CauseTranslation),
			o.place(v.PlaceText, &v.PlaceTranslation), o.place(v.SiteName, &v.SiteTranslation), o.place(v.SectionName, &v.SectionTranslation))
	}
	return out
}

// bridgeTexts are the bridges' states in their publishers' words.
func bridgeTexts(b *roads.Bridges) []freeText {
	if b == nil {
		return nil
	}
	out := make([]freeText, len(b.Items))
	for i := range b.Items {
		v := &b.Items[i]
		out[i] = origin{family: v.Family, credits: v.Origins, row: translation.Row{Place: v.Name}, at: v.At}.message(&v.Text, &v.Translation)
	}
	return out
}

// nowTexts are the free texts of Germany now's tiles: what each ranked report
// says and where, and the police messages of the longest jams.
func nowTexts(tiles []NowTile) []freeText {
	var out []freeText
	for i := range tiles {
		if r := tiles[i].Reports; r != nil {
			for j := range r.Items {
				v := &r.Items[j]
				o := origin{family: v.Family, credits: carriers(v.Family, v.SourceKey, v.Also),
					row: roads.NoteRowOf(now.Event{Road: v.Road}, v.WhereRaw, "", "", false), at: pointAt(v.Lat, v.Lon)}
				out = append(out, o.message(v.What, &v.WhatTranslation), o.place(v.WhereRaw, &v.WhereTranslation))
				if v.Place.Kind == now.PlaceSection {
					out = append(out, o.place(v.Place.Text, &v.Place.TextTranslation))
				} else {
					out = append(out, o.message(v.Place.Text, &v.Place.TextTranslation))
				}
			}
		}
		if f := tiles[i].Jams; f != nil {
			for j := range f.Longest {
				l := &f.Longest[j].Line
				var road *string
				if len(l.Roads) > 0 {
					road = &l.Roads[0]
				}
				o := origin{family: l.Family, credits: jamAuthors(l), row: roads.NoteRowOf(now.Event{Road: road}, l.Direction, "", "", false), at: &geo.Point{Lat: l.Lat, Lon: l.Lon}}
				out = append(out, o.message(l.Text, &l.TextTranslation))
			}
		}
	}
	return out
}

// jamAuthors are the authors of a jam's message beside its family (carriers).
func jamAuthors(l *now.JamLine) []string {
	return carriers(l.Family, strings.TrimPrefix(l.ID, l.Family+":"), l.Also)
}

// carriers are the authors of a message beside its family: the publisher a
// relay names by its id, and every other source that carries it (also).
func carriers(family, id string, also []string) []string {
	return append(roads.RelayedFrom(family, id), also...)
}

// publishers are the authors of a message to credit beside its family: those a
// relay names (roads.RelayedFrom), never the unknown one, which is no source.
// They wrote the text and answered nothing: the key's gate is asked of the
// family that did.
func publishers(authors []string) []string {
	return slices.DeleteFunc(slices.Clone(authors), func(a string) bool { return a == roads.UnknownAuthor })
}

// alertText is a service alert's headline: its authors are every family that
// carries it, so one that may not be translated keeps it German; place is the
// stop it is told at, empty for none, and at its point.
func alertText(header *string, carriedBy []string, place string, at *geo.Point, into **translation.Result) freeText {
	var o origin
	if len(carriedBy) > 0 {
		o = origin{family: carriedBy[0], credits: carriedBy[1:], row: translation.Row{Place: place}, at: at}
	}
	t := o.beside(header, into)
	t.Plain = true
	return t
}

// liftTexts are where the lifts and escalators of a station at at are and what
// is the matter with them, in their operators' words; the first, which it also
// states as Place, is none of a source that asks that it is not shown.
func liftTexts(fs []transit.Facility, at *geo.Point) []freeText {
	var out []freeText
	for i := range fs {
		if f := &fs[i]; answers.Of(f.Family).Units != answers.UnitsByNumber {
			o := origin{family: f.ListedBy(), at: at}
			out = append(out, o.words(f.Position, &f.PositionTranslation))
			if f.Place = transit.UnitPlace(f.Position); f.Place != nil && *f.Place != *f.Position {
				out = append(out, o.words(f.Place, &f.PlaceTranslation))
			}
		}
		out = append(out, further(origin{family: fs[i].Family, at: at}.words(fs[i].StateExplanation, &fs[i].StateExplanationTranslation))...)
	}
	return out
}

// warningTexts are the German texts of a weather warning, but those its issuer
// gives in the language asked itself.
func warningTexts(ctx context.Context, w *weather.Warning) []freeText {
	if !strings.HasPrefix(strings.ToLower(w.TextLanguage), "de") {
		return nil
	}
	o := origin{family: w.Family, row: translation.Row{Place: w.AreaName}}
	out := []freeText{o.beside(w.Event, &w.EventTranslation)}
	var en weather.Text
	if lang, _ := MessageLanguageOf(ctx); lang == "en" && w.English != nil {
		en = *w.English
	}
	if en.Headline == nil {
		out = append(out, o.beside(&w.Headline, &w.HeadlineTranslation))
	}
	if en.Description == nil {
		out = append(out, o.beside(w.Description, &w.DescriptionTranslation))
	}
	if en.Instruction == nil {
		out = append(out, o.beside(w.Instruction, &w.InstructionTranslation))
	}
	return further(out...)
}

// districtTexts are the events of the Kreise's warnings, by every family whose
// warnings each holds.
func districtTexts(ctx context.Context, ds []weather.District) []freeText {
	if lang, ok := MessageLanguageOf(ctx); !ok || lang == "de" {
		return nil
	}
	var out []freeText
	for i := range ds {
		d := &ds[i]
		if len(d.Families) == 0 {
			continue
		}
		d.EventTranslations = make([]*translation.Result, len(d.Events))
		o := origin{family: d.Families[0], credits: d.Families[1:]}
		for k := range d.Events {
			out = append(out, o.beside(&d.Events[k], &d.EventTranslations[k]))
		}
	}
	return further(out...)
}

// timelineTexts are the road operator's own texts of a timeline's jams.
func timelineTexts(t *roads.Timeline) []freeText {
	var out []freeText
	for i := range t.Hours {
		for k := range t.Hours[i].Items {
			j := &t.Hours[i].Items[k]
			o := origin{family: roads.MotorwayFamily, row: translation.Row{Road: t.Road}}
			if j.HeadlineBy == "" {
				out = append(out, o.beside(&j.Headline, &j.HeadlineTranslation))
			}
			out = append(out, o.place(j.Subtitle, &j.SubtitleTranslation))
		}
	}
	return further(out...)
}

// creditTexts credits in fams the texts already shown translated.
func creditTexts(fams []provenance.Family, texts []freeText) {
	for _, t := range texts {
		if r := *t.into; r != nil && !creditText(fams, t.authors(), r.State) {
			*t.into = nil
		}
	}
}

// contextText is what a source says of an entry of the road context; none for
// a name: a kind's whose words name a place, or a word alone ("Rastatt"). A
// name before the first semicolon is the entry's town.
func contextText(kind string, by []string, detail *string, at *geo.Point, into **translation.Result) freeText {
	var o origin
	if len(by) > 0 {
		o = origin{family: by[0], credits: by[1:], at: at}
	}
	text := deref(detail)
	if roads.ContextNamed(kind) || translation.NamesAlone(text) && !strings.ContainsAny(text, "0123456789") {
		return o.words(nil, into)
	}
	if town, _, more := strings.Cut(text, ";"); more && translation.NamesAlone(town) {
		o.row.Section = town
	}
	return o.words(detail, into)
}

// CardText is a text a card gives in German: a service alert's headline, told
// at Stop, where a lift is (Lift), or what is said of an entry of the road
// context of a kind (Kind); the families it is by, and its point (nil: none).
type CardText struct {
	Text string
	By   []string
	Stop string
	Lift bool
	Kind string
	At   *geo.Point
}

// CardTexts are the texts in the message language asked, in their order: nil
// for one that may not be translated. Equal texts are one text of all their
// authors: each has to permit it, each is credited, and a name of one is a name
// of all, for a reader is told the text and not its author. With them the
// credits that say a text was
// translated, of the families whose licence asks it. Beside these it reads
// the translation cache alone, so an answer kept once for every language has
// its texts in each.
func (s *Service) CardTexts(ctx context.Context, asks []CardText) ([]*translation.Result, []provenance.Family, error) {
	var stated []string
	for _, a := range asks {
		for _, f := range a.By {
			if translation.StatesChange(f) && !slices.Contains(stated, f) {
				stated = append(stated, f)
			}
		}
	}
	fams, err := s.creditsOf(ctx, stated)
	if err != nil {
		return nil, nil, err
	}
	own := slices.Clone(fams)
	out, texts := make([]*translation.Result, len(asks)), make([]freeText, len(asks))
	by, named := map[string][]string{}, map[string]bool{}
	for _, a := range asks {
		by[a.Text] = append(by[a.Text], a.By...)
	}
	for i, a := range asks {
		a.By = by[a.Text]
		switch {
		case a.Kind != "":
			texts[i] = contextText(a.Kind, a.By, &a.Text, a.At, &out[i])
		case a.Lift:
			texts[i] = alertText(&a.Text, a.By, "", a.At, &out[i])
			texts[i].Plain, texts[i].Streets = false, true
		default:
			texts[i] = alertText(&a.Text, a.By, a.Stop, a.At, &out[i])
		}
	}
	for i, a := range asks {
		if texts[i].Text == "" {
			named[a.Text] = true
		}
	}
	for i, a := range asks {
		if named[a.Text] {
			texts[i].Text = ""
		}
	}
	s.translateTexts(ctx, fams, texts)
	var changed []provenance.Family
	for i, f := range fams {
		if f.Source.AttributionText != own[i].Source.AttributionText {
			changed = append(changed, f)
		}
	}
	return out, changed, nil
}
