package features

import (
	"context"
	"maps"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/app/translate"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// TranslationCache reads the translation cache: the cached translations of
// keys in lang under model.
type TranslationCache interface {
	Translations(ctx context.Context, lang, model string, keys []string) (map[string]string, error)
}

// TranslationFill is the background fill: the sentences an answer misses
// are handed to it, never awaited, and the rows it read are touched.
type TranslationFill interface {
	Enqueue(translation.Job) translate.Result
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
// as empty. The answer never waits for a translation.
func (s *Service) translate(ctx context.Context, msgs []translation.Message) []*translation.Result {
	out := make([]*translation.Result, len(msgs))
	lang, ok := MessageLanguageOf(ctx)
	model, served := translation.CacheModel(lang)
	if !ok || !served || s.repos.Translations == nil {
		return out
	}
	plans := make([]*translation.Plan, len(msgs))
	var keys []string
	for i, m := range msgs {
		note := roads.NoteOf(&m.Text)
		if note == nil || !translation.MayTranslate(m.Family, m.Credits) || slices.Contains(s.set.UntranslatedFamilies, m.Family) {
			continue
		}
		p := translation.PlanOf(*note, lang, translation.NamesOf(m.Row))
		plans[i] = &p
		for _, k := range p.Keys() {
			if !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
	}
	fill := s.repos.TranslationFill
	cached := map[string]string{}
	if fill != nil && len(keys) > 0 {
		got, err := s.repos.Translations.Translations(ctx, lang, model, keys)
		if err != nil {
			s.log.WarnContext(ctx, "translation cache unreadable: messages shown German-only", "kind", "translation_read_failed", "err", err.Error())
		} else {
			cached = got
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
		text, missing, done := p.Assemble(cached)
		switch {
		case done:
			out[i] = &translation.Result{State: translation.Done, Lang: lang, Text: text, Machine: len(p.Keys()) > 0}
		case fill == nil:
			out[i] = &translation.Result{State: translation.None, Lang: lang}
		default:
			for _, m := range missing {
				fill.Enqueue(translation.Job{Key: m.Key, Lang: lang, Text: m.Masked.Text, Slots: len(m.Masked.Slots)})
			}
			out[i] = &translation.Result{State: translation.Pending, Lang: lang}
		}
	}
	return out
}

// situationRow is the row of the platform's road card a situation's note
// is shown on, from what a situation holds of its event: its road, its
// title (the headline) and its subtitle (roads.NoteRowOf). A situation
// holds neither the publisher's place words nor the ends of its located
// stretch, is listed once per direction, and is asked about by a position,
// not a page's place: those names are not masked here.
func situationRow(v roads.Situation) translation.Row {
	return roads.NoteRowOf(now.Event{Road: v.Road, What: v.Headline, Subtitle: v.Subtitle}, nil, "", "", false)
}

// translateSituations sets the translation of every situation's
// description. The road operator's items carry no note on the platform's
// cards (their description lines are shown as published), so theirs is
// never translated.
func (s *Service) translateSituations(ctx context.Context, items []roads.Situation) {
	msgs := make([]translation.Message, len(items))
	for i, v := range items {
		if v.Description != nil && v.Family != roads.MotorwayFamily {
			msgs[i] = translation.Message{Text: *v.Description, Family: v.Family, Row: situationRow(v)}
		}
	}
	res := s.translate(ctx, msgs)
	for i := range items {
		items[i].Translation = res[i]
	}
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
		if v.Detail != nil {
			var credits []string
			if v.Author != v.Family {
				credits = []string{v.Author}
			}
			msgs[i] = translation.Message{Text: *v.Detail, Family: v.Family, Credits: credits, Row: v.NoteRow}
		}
	}
	res := s.translate(ctx, msgs)
	for i := range m.Items {
		m.Items[i].Translation = res[i]
	}
}
