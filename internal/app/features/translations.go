package features

import (
	"context"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/app/translate"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// TranslationCache reads the translation cache: the cached translations of
// keys in lang under model, and which of families may be translated (none
// of untranslated), in one read.
type TranslationCache interface {
	Translations(ctx context.Context, lang, model string, keys, families, untranslated []string) (map[string]string, []string, error)
}

// TranslationFill is the background fill: the sentences an answer misses
// are handed to it, never awaited, and the rows it read are touched.
type TranslationFill interface {
	Enqueue(translation.Job) translate.Result
	Touch(lang, model string, keys []string)
}

// translate answers the messages in the message language the request asks
// (WithMessageLanguage): for each, nil when no language other than German
// is asked, its text is empty, or a family that wrote it may not be
// translated (left exactly as it is, German); else done with the
// translation when the cache holds every sentence, pending with the missing
// sentences handed to the fill, or none when no fill runs here. The answer
// never waits for a translation; a cache that cannot be read leaves every
// message as it is.
func (s *Service) translate(ctx context.Context, msgs []translation.Message) []*translation.Result {
	out := make([]*translation.Result, len(msgs))
	lang, ok := MessageLanguageOf(ctx)
	model, served := translation.CacheModel(lang)
	if !ok || !served || s.repos.Translations == nil {
		return out
	}
	plans := make([]translation.Plan, len(msgs))
	var keys, families []string
	for i, m := range msgs {
		if len(m.Authors) == 0 {
			continue
		}
		plans[i] = translation.PlanOf(m.Text)
		for _, k := range plans[i].Keys() {
			if !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
		for _, a := range m.Authors {
			if !slices.Contains(families, a) {
				families = append(families, a)
			}
		}
	}
	if len(keys) == 0 {
		return out
	}
	cached, allowed, err := s.repos.Translations.Translations(ctx, lang, model, keys, families, s.set.UntranslatedFamilies)
	if err != nil {
		s.log.WarnContext(ctx, "translation cache unreadable: messages shown German-only", "kind", "translation_read_failed", "err", err.Error())
		return out
	}
	fill := s.repos.TranslationFill
	if len(cached) > 0 && fill != nil {
		read := make([]string, 0, len(cached))
		for k := range cached {
			read = append(read, k)
		}
		slices.Sort(read)
		fill.Touch(lang, model, read)
	}
	for i, m := range msgs {
		if len(plans[i]) == 0 || !everyIn(m.Authors, allowed) {
			continue
		}
		text, missing, done := plans[i].Assemble(cached)
		switch {
		case done:
			out[i] = &translation.Result{State: translation.Done, Lang: lang, Text: text, Machine: true}
		case fill == nil:
			out[i] = &translation.Result{State: translation.None, Lang: lang}
		default:
			for _, m := range missing {
				fill.Enqueue(translation.Job{Key: m.Key, Lang: lang, Text: m.Text})
			}
			out[i] = &translation.Result{State: translation.Pending, Lang: lang}
		}
	}
	return out
}

func everyIn(xs, set []string) bool {
	for _, x := range xs {
		if !slices.Contains(set, x) {
			return false
		}
	}
	return true
}

// translateSituations sets the translation of every situation's
// description.
func (s *Service) translateSituations(ctx context.Context, items []roads.Situation) {
	msgs := make([]translation.Message, len(items))
	for i, v := range items {
		if v.Description != nil {
			msgs[i] = translation.Message{Text: *v.Description, Authors: []string{v.Family}}
		}
	}
	res := s.translate(ctx, msgs)
	for i := range items {
		items[i].Translation = res[i]
	}
}

// translateAlong sets the translation of every message's detail along a
// motorway; its authors are its family and the publisher a relay names.
func (s *Service) translateAlong(ctx context.Context, m *roads.Messages) {
	if m == nil {
		return
	}
	msgs := make([]translation.Message, len(m.Items))
	for i, v := range m.Items {
		if v.Detail != nil {
			authors := []string{v.Family}
			if v.Author != "" && v.Author != v.Family {
				authors = append(authors, v.Author)
			}
			msgs[i] = translation.Message{Text: *v.Detail, Authors: authors}
		}
	}
	res := s.translate(ctx, msgs)
	for i := range m.Items {
		m.Items[i].Translation = res[i]
	}
}
