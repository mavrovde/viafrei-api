package features

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/translate"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// TranslationCache reads the translation cache: the cached translations of
// keys in lang under model.
type TranslationCache interface {
	Translations(ctx context.Context, lang, model string, keys []string) (map[string]string, error)
	// StreetsNear reads the nearest street within maxM metres of each
	// point, by its key (the platform's road card's street read).
	StreetsNear(ctx context.Context, keys []string, at []geo.Point, maxM float64) (map[string]string, error)
	// NewMessages reads up to limit publishers' messages of the families in
	// force at now, as an answer lists each, that changed or came into
	// force after since, the newest first.
	NewMessages(ctx context.Context, families []string, now, since time.Time, limit int) ([]roads.Situation, error)
}

// TranslationFill is the background fill: the sentences an answer misses
// are handed to it, never awaited, and the rows it read are touched. Early
// hands over those no answer has shown yet, in the place of the ones before.
type TranslationFill interface {
	Early(langs []string, jobs []translation.Job)
	Enqueue(translation.Job) translate.Result
	// Renew hands over a sentence of a message shown in a translation held
	// from before: asked when no reader waits for one, the most shown first.
	Renew(translation.Job)
	Touch(lang, model string, keys []string)
}

// translate answers the messages in the message language the request asks
// (WithMessageLanguage) exactly as the platform's place render does
// (createCardTranslator): nil when no language the road text serves is
// asked, no cache is configured, the message has no note (its text through
// the entry rule, roads.NoteOf), or its authors may not be translated
// (translation.MayTranslate, and none of the families the settings leave
// untranslated). Each note is planned (the template table, every other
// sentence masked with its row's names and keyed) and the cache read once
// for all of them, only when a fill runs here; a note whose every sentence
// the table or the cache answers is done (machine-translated when it has a
// sentence of the cache), else none without a fill, else pending with its
// missing sentences handed to the fill. A cache that cannot be read is read
// as empty. The answer never waits for a translation. The safety
// glossary's words go to no machine: planned as term slots and filled
// term by term, and every answer names the message's terms in the
// language, with, unless done, whether words outside the glossary are
// left out (#105 B2). A message whose sentences are not all held but that is
// held as it was keyed before (translation.HeldPlansOf) is answered with that
// translation, and its missing sentences are handed over to be asked when no
// reader waits (Renew): a release that keys sentences anew never shows a
// translated message pending again (#105 E1). The price: a wrong word in
// that translation stays until the new ones are held or the message ends.
func (s *Service) translate(ctx context.Context, msgs []translation.Message) []*translation.Result {
	out := make([]*translation.Result, len(msgs))
	lang, model, ok := s.asked(ctx)
	if !ok {
		return out
	}
	plans := make([]*planned, len(msgs))
	var keys []string
	for i, m := range msgs {
		if plans[i] = s.plan(m, lang); plans[i] != nil {
			keys = plans[i].wanted(keys)
		}
	}
	fill := s.repos.TranslationFill
	cached := map[string]string{}
	// gone: the request's caller went away (its context cancelled, no
	// deadline): nobody sees its answer, so none of its sentences is
	// handed to the fill or counted as shown pending (#105 E1).
	gone := false
	if fill != nil && len(keys) > 0 {
		got, err := s.repos.Translations.Translations(ctx, lang, model, keys)
		gone = cancelled(ctx)
		switch {
		case err != nil && gone:
			s.log.WarnContext(ctx, "translation cache read cancelled: the caller went away, nothing handed to the fill", "kind", "translation_read_cancelled",
				"requestId", s.requestID(ctx), "err", err.Error())
		case err != nil:
			s.log.WarnContext(ctx, "translation cache unreadable: read as empty, its sentences pending", "kind", "translation_read_failed",
				"requestId", s.requestID(ctx), "err", err.Error())
		default:
			cached = got
		}
		if !gone {
			s.readers.asked(lang)
		}
		if len(cached) > 0 {
			read := slices.Sorted(maps.Keys(cached))
			fill.Touch(lang, model, read)
		}
	}
	for i, p := range plans {
		if p == nil {
			continue
		}
		text, missing, done := p.assemble(cached)
		terms, outside := translation.TermsOf(p.note, lang, p.names)
		switch {
		case done:
			if fill != nil && !gone && !slices.ContainsFunc(missing, overLimit) {
				for _, m := range missing {
					fill.Renew(jobOf(m, lang))
				}
			}
			out[i] = &translation.Result{State: translation.Done, Lang: lang, Text: text, Machine: len(p.lines.Keys()) > 0, Terms: terms}
		case fill == nil || slices.ContainsFunc(missing, overLimit):
			// no fill, or a sentence no translation could carry: German
			out[i] = &translation.Result{State: translation.None, Lang: lang, Terms: terms, LeftOut: outside}
		case gone:
			out[i] = &translation.Result{State: translation.Pending, Lang: lang, Terms: terms, LeftOut: outside}
		default:
			for _, m := range missing {
				fill.Enqueue(jobOf(m, lang))
			}
			out[i] = &translation.Result{State: translation.Pending, Lang: lang, Terms: terms, LeftOut: outside}
		}
	}
	return out
}

// planned is a message's note as it is planned in a language: line by line,
// and, when it has a sentence for the cache, as its held translations were
// asked before.
type planned struct {
	note  string
	names translation.NameSet
	lines translation.Plan
	held  []translation.Plan
}

// plan plans a message in lang; nil when it is not planned (plannable).
func (s *Service) plan(m translation.Message, lang string) *planned {
	note := s.plannable(m)
	if note == nil {
		return nil
	}
	names := translation.NamesOf(m.Row)
	texts, marks := []string{cmp.Or(m.Lines, m.Text)}, []string{*note}
	if over, under := strings.CutSuffix(m.Text, "\n"+m.Under); under && m.Under != "" {
		// two texts, each through the entry rule by itself: a marker that ends
		// the first is none of the second's words
		texts, marks = nil, nil
		for _, text := range []string{over, m.Under} {
			if n := roads.NoteOf(&text); n != nil {
				texts, marks = append(texts, text), append(marks, *n)
			}
		}
	}
	p := &planned{note: strings.Join(marks, " "), names: names, lines: translation.Plan{Lang: lang}}
	for i, n := range marks {
		p.lines = p.lines.Under(planMessage(roads.NoteLines(texts[i], n), lang, names))
	}
	if len(p.lines.Keys()) == 0 {
		return p
	}
	for i, n := range marks {
		for j, h := range planHeld(roads.NoteLines(texts[i], n), n, lang, names) {
			if i == 0 {
				p.held = append(p.held, translation.Plan{Lang: lang})
			}
			p.held[j] = p.held[j].Under(h)
		}
	}
	return p
}

// wanted is keys with those to read for the message: its lines' and those it
// may be held under from before.
func (p *planned) wanted(keys []string) []string {
	for _, plan := range append([]translation.Plan{p.lines}, p.held...) {
		for _, k := range plan.Keys() {
			if !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
	}
	return keys
}

// assemble is the message's text from the cached sentences, those its lines
// miss, and whether it is whole: by its lines or, while these miss any, as it
// is held from before.
func (p *planned) assemble(cached map[string]string) (string, []translation.Sentence, bool) {
	text, missing, done := p.lines.Assemble(cached)
	if done {
		return text, nil, true
	}
	for _, h := range p.held {
		if t, _, held := h.Assemble(cached); held {
			return t, missing, true
		}
	}
	return "", missing, false
}

// jobOf is a missing sentence as the fill takes it.
func jobOf(m translation.Sentence, lang string) translation.Job {
	return translation.Job{Key: m.Key, Lang: lang, Text: m.Masked.Text, Slots: len(m.Masked.Slots), Kinds: m.Masked.Kinds()}
}

// cancelled reports whether ctx was cancelled: its caller went away. A
// context whose deadline passed is not: that read ran out of time.
func cancelled(ctx context.Context) bool { return errors.Is(ctx.Err(), context.Canceled) }

// requestID is the id of the request ctx answers, empty without
// Settings.RequestID.
func (s *Service) requestID(ctx context.Context) string {
	if s.set.RequestID == nil {
		return ""
	}
	return s.set.RequestID(ctx)
}

// overLimit is a sentence with more placeholders than a translation can
// carry (translation.MaxSlots): never asked, its message stays German.
func overLimit(s translation.Sentence) bool { return len(s.Masked.Slots) > translation.MaxSlots }

// planMessage plans a message from its lines: its place by the template
// table and its phrases one by one (#105 E1), with the safety glossary's
// term slots (#105 B2).
var planMessage = translation.MessagePlanOf

// planHeld plans a message as its held translations were asked before.
var planHeld = translation.HeldPlansOf

// asked is the message language the request asks and its cache model,
// when the road text serves it and a cache is configured.
func (s *Service) asked(ctx context.Context) (lang, model string, ok bool) {
	lang, ok = MessageLanguageOf(ctx)
	model, served := translation.CacheModel(lang)
	return lang, model, ok && served && s.repos.Translations != nil
}

// plannable is a message's note when it is planned: it has one (its text
// through the entry rule), its authors may be translated and its family
// is not one the settings leave untranslated; nil else.
func (s *Service) plannable(m translation.Message) *string {
	note := roads.NoteOf(&m.Text)
	if note == nil || !translation.MayTranslate(m.Family, m.Credits) || slices.Contains(s.set.UntranslatedFamilies, m.Family) {
		return nil
	}
	return note
}

// streetsAt sets on the rows of the messages planned the street near each
// whose card row asks one (asks: no road, no publisher place words, a
// point; nil for none), as the platform's road card names it
// (unnamedRoadPoints, STREET_NEAR_EACH_SQL): within StreetNearM metres,
// the first StreetReads such messages in the answer's order, in one read,
// only when a translation is asked. A street read that fails names none.
func (s *Service) streetsAt(ctx context.Context, asks []*geo.Point, msgs []translation.Message) {
	if _, _, ok := s.asked(ctx); !ok {
		return
	}
	var keys []string
	var at []geo.Point
	var asked []int
	for i, p := range asks {
		if len(keys) == s.set.StreetReads {
			break
		}
		if p != nil && s.plannable(msgs[i]) != nil {
			keys, at, asked = append(keys, strconv.Itoa(i)), append(at, *p), append(asked, i)
		}
	}
	if len(keys) == 0 {
		return
	}
	streets, err := s.repos.Translations.StreetsNear(ctx, keys, at, s.set.StreetNearM)
	switch {
	case err != nil && cancelled(ctx):
		s.log.WarnContext(ctx, "street read cancelled: the caller went away, no street names a message", "kind", "translation_street_read_cancelled",
			"requestId", s.requestID(ctx), "err", err.Error())
		return
	case err != nil:
		s.log.WarnContext(ctx, "street read failed: no street names a message", "kind", "translation_street_read_failed",
			"requestId", s.requestID(ctx), "err", err.Error())
		return
	}
	for _, i := range asked {
		msgs[i].Row = roads.WithStreet(msgs[i].Row, streets[strconv.Itoa(i)])
	}
}

// translateSituations sets the translation of every situation's
// description, its names those of its card row on the page of place
// (roads.SituationNotes; empty for a page of none), with the street read
// near each that asks one. A description the platform's cards do not
// translate (roads.NoteTranslated: the road operator's, a city roadwork's)
// is never translated.
func (s *Service) translateSituations(ctx context.Context, items []roads.Situation, place string) {
	msgs, asks := s.messagesOf(ctx, items, place)
	s.streetsAt(ctx, asks, msgs)
	res := s.translate(ctx, msgs)
	for i := range items {
		items[i].Translation = res[i]
	}
}

// messagesOf are the messages of the situations as they are translated on
// the page of place, one a situation (empty for one that is not), with the
// point each asks the nearest street of; the situations' raw codes are
// taken out first.
func (s *Service) messagesOf(ctx context.Context, items []roads.Situation, place string) ([]translation.Message, []*geo.Point) {
	for i := range items {
		s.situationWithoutCodes(ctx, &items[i])
	}
	rows, asks := roads.SituationNotes(items, place)
	msgs := make([]translation.Message, len(items))
	for i, v := range items {
		if v.Description != nil && roads.NoteTranslated(v) {
			msgs[i] = translation.Message{Text: *v.Description, Family: v.Family, Row: rows[i]}
			if v.Note.WorksKind != nil {
				msgs[i].Under = *v.Note.WorksKind
			}
		}
	}
	return msgs, asks
}

// wordHeadlines words the headline of every traffic message of items in
// ViaFrei's own word for its kind (Situation.WordHeadline), in the message
// language asked too. That changes the data, so each such family is credited in
// fams as its licence asks (provenance.Family.Edited); one that cannot be, or
// is not credited, has no headline. A situation headed by its kind because its
// title was left out (Situation.HeadByKind) stays headed, under that credit
// when the family has one.
func wordHeadlines(ctx context.Context, fams []provenance.Family, items []roads.Situation) {
	lang, _ := MessageLanguageOf(ctx)
	for i := range items {
		v := &items[i]
		v.WordHeadline(lang)
		if v.HeadlineBy == "" {
			continue
		}
		if !creditEdited(fams, v.Family) && !v.HeadedByKind() {
			v.WithoutHeadline()
		}
	}
}

// creditEdited credits family in fams as its licence asks for data that was
// changed (provenance.Family.Edited), and reports whether it could.
func creditEdited(fams []provenance.Family, family string) bool {
	at := slices.IndexFunc(fams, func(f provenance.Family) bool { return f.Source.Family == family })
	if at < 0 {
		return false
	}
	f, ok := fams[at].Edited()
	if ok {
		fams[at] = f
	}
	return ok
}

// creditChanges credits in fams, a new read of the register, the changes the
// answered items already show: a headline of ViaFrei's own and a translation.
func creditChanges(fams []provenance.Family, items []roads.Situation) {
	for _, v := range items {
		if v.HeadlineBy == roads.HeadlineByViaFrei {
			creditEdited(fams, v.Family)
		}
	}
	creditTranslated(fams, items)
}

// creditTranslated states, in the credit of each family whose licence asks it
// (translation.StatesChange), that a text of it was translated, where items
// show one: the family's translated credit replaces its line in fams. A
// family that holds no such credit answers its text in German alone.
func creditTranslated(fams []provenance.Family, items []roads.Situation) {
	for i := range items {
		v := &items[i]
		if v.Translation == nil || !translation.StatesChange(v.Family) {
			continue
		}
		at := slices.IndexFunc(fams, func(f provenance.Family) bool { return f.Source.Family == v.Family })
		holds := false
		if at >= 0 {
			var f provenance.Family
			if f, holds = fams[at].Translated(); holds && v.Translation.State == translation.Done {
				fams[at] = f
			}
		}
		if !holds {
			v.Translation = nil
		}
	}
}

// withoutCodes is a publisher's answered text with its raw exchange-format
// codes written as their glossary terms or taken out (roads.WithoutRawCodes,
// #105 B3); a text with no code is returned byte for byte. The data terms
// are law: the words of a family whose terms forbid any change to them (the
// same authors whose words are never translated, plannable: their licence
// permits no change, or the settings leave them untranslated) are never
// edited. They stay word for word, and a text of theirs that carries a raw
// code is left out as a whole: empty (owner decision 2026-12-22).
func (s *Service) withoutCodes(family string, credits []string, text string) string {
	if s.unchangeable(family, credits) {
		if roads.HasRawCode(text) {
			return ""
		}
		return text
	}
	return roads.WithoutRawCodes(text)
}

// unchangeable reports whether the words of family, relayed from the
// publishers credits names, may not be changed.
func (s *Service) unchangeable(family string, credits []string) bool {
	return !translation.MayTranslate(family, credits) || slices.Contains(s.set.UntranslatedFamilies, family)
}

// withoutCodesIn is withoutCodes of an optional text: the same pointer when
// nothing changes, nil when nothing is left (never a pointer to "").
func (s *Service) withoutCodesIn(family string, credits []string, text *string) *string {
	if text == nil {
		return nil
	}
	t := s.withoutCodes(family, credits, *text)
	switch t {
	case *text:
		return text
	case "":
		return nil
	}
	return &t
}

// linesWithoutCodes is withoutCodes of each line, a line left empty
// dropped; the same lines when nothing changes. The lines are one text: when
// one of a family whose words may not be changed is left out, all are.
func (s *Service) linesWithoutCodes(family string, lines []string) []string {
	out := make([]string, 0, len(lines))
	changed := false
	for _, l := range lines {
		t := s.withoutCodes(family, nil, l)
		if t == "" && l != "" && s.unchangeable(family, nil) {
			return []string{}
		}
		changed = changed || t != l
		if t != "" {
			out = append(out, t)
		}
	}
	if !changed {
		return lines
	}
	return out
}

// roadStatusWithoutCodes takes the raw codes out of the publisher's words
// of a road status (#105 B3): each entry's title, subtitle, description,
// place, detail, site, section, cause, referents and detour, and each
// strategy's words. An entry with no title left is said by its status and
// term, as one published without a title is.
func (s *Service) roadStatusWithoutCodes(a *roads.RoadStatusAnswer) {
	for i := range a.Items {
		v := &a.Items[i]
		v.Description = s.linesWithoutCodes(v.Family, v.Description)
		s.eachWithoutCodes(v.Family, nil, &v.Title, &v.Subtitle, &v.PlaceText, &v.DetailText, &v.SiteName, &v.SectionName, &v.Cause, &v.RefFrom, &v.RefTo, &v.DetourVia)
	}
	s.strategiesWithoutCodes(a.Strategies)
}

// bridgesWithoutCodes takes the raw codes out of the bridge states'
// publisher words (#105 B3): each bridge's name and text; one with no name
// left has ViaFrei's own word, and says so.
func (s *Service) bridgesWithoutCodes(b *roads.Bridges) {
	if b == nil {
		return
	}
	for i := range b.Items {
		v := &b.Items[i]
		v.Text = s.withoutCodes(v.Family, nil, v.Text)
		if v.Name = s.withoutCodes(v.Family, nil, v.Name); v.Name == "" {
			v.Name, v.NameBy = roads.BridgeWord, roads.HeadlineByViaFrei
		}
	}
}

// plansWithoutCodes takes the raw codes out of a motorway's plans (#105
// B3): each plan's place words (roads.PlanWhereOf), title, measure and works
// type, and each strategy's, as the road status's.
func (s *Service) plansWithoutCodes(p *roads.MotorwayPlans) {
	for i := range p.Plans {
		v := &p.Plans[i]
		s.eachWithoutCodes(v.Family, nil, &v.Where, &v.Title, &v.What.Measure)
		if v.Facts != nil {
			s.eachWithoutCodes(v.Family, nil, &v.Facts.WorksType)
		}
	}
	s.strategiesWithoutCodes(p.Strategies)
}

// strategiesWithoutCodes takes the raw codes out of each strategy's words,
// title and route. Its English ones are the publisher's own English: the
// glossary's words are German, so one that carries a code is left out.
func (s *Service) strategiesWithoutCodes(sts []roads.Strategy) {
	for i := range sts {
		v := &sts[i]
		s.eachWithoutCodes(v.Family, nil, &v.Words, &v.Title, &v.Via)
		for _, t := range []**string{&v.WordsEn, &v.TitleEn} {
			if *t != nil && roads.HasRawCodeInEnglish(**t) {
				*t = nil
			}
		}
	}
}

// motorwayWithoutCodes takes the raw codes out of the road operator's
// words of a motorway's entries (#105 B3): title, subtitle, the
// description's lines shown and what a jam's detail quotes; and out of the
// plans' words. An entry with no title left is said by its kind.
func (s *Service) motorwayWithoutCodes(m *roads.MotorwayAnswer) {
	for i := range m.Entries {
		v := &m.Entries[i]
		s.eachWithoutCodes(roads.MotorwayFamily, nil, &v.Title, &v.Subtitle)
		v.DescriptionShown = s.linesWithoutCodes(roads.MotorwayFamily, v.DescriptionShown)
		if j := v.Jam; j != nil {
			j.End = s.jamEndWithoutCodes(roads.MotorwayFamily, j.End)
			j.Causes, j.Detours = s.linesWithoutCodes(roads.MotorwayFamily, j.Causes), s.linesWithoutCodes(roads.MotorwayFamily, j.Detours)
		}
	}
	m.Plans = slices.Clone(m.Plans) // the read's own may be kept
	for i := range m.Plans {
		v := &m.Plans[i]
		s.eachWithoutCodes(v.Family, nil, &v.Name, &v.Section, &v.Cause)
	}
}

// relayedFrom is the publisher a relay names as v's author; nil when its
// family is the author.
func relayedFrom(v roads.AlongMessage) []string {
	if v.Author == v.Family {
		return nil
	}
	return []string{v.Author}
}

// translateAlong sets the translation of every message's detail along a
// motorway; its authors are its family and the publisher a relay names,
// its names those of its card row (NoteRow).
func (s *Service) translateAlong(ctx context.Context, m *roads.Messages) {
	if m == nil {
		return
	}
	msgs := make([]translation.Message, len(m.Items))
	for i, v := range m.Items {
		credits := relayedFrom(v)
		m.Items[i].Title = s.withoutCodes(v.Family, credits, v.Title)
		m.Items[i].Place = s.withoutCodesIn(v.Family, credits, v.Place)
		m.Items[i].Detail = s.withoutCodesIn(v.Family, credits, v.Detail)
		if d := m.Items[i].Detail; d != nil {
			msgs[i] = translation.Message{Text: *d, Family: v.Family, Credits: credits, Row: v.NoteRow}
			if v.DetailLines != nil {
				msgs[i].Lines = *v.DetailLines
			}
		}
	}
	for i := range m.Detours {
		d := &m.Detours[i]
		d.Title = s.withoutCodes(d.Family, nil, d.Title)
		s.eachWithoutCodes(d.Family, nil, &d.Place, &d.Via)
	}
	asks := make([]*geo.Point, len(m.Items))
	for i, v := range m.Items {
		asks[i] = v.StreetAt
	}
	s.streetsAt(ctx, asks, msgs)
	res := s.translate(ctx, msgs)
	for i := range m.Items {
		m.Items[i].Translation = res[i]
	}
}
