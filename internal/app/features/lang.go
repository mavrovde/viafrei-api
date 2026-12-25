package features

import (
	"context"

	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// Languages are the languages an answer's texts can be asked in: German,
// the platform's own, and English.
var Languages = []string{"de", "en"}

// DefaultLanguage is the language of an answer that asks none: the
// instance's own (Settings.Language) and the envelope's meta.language.
const DefaultLanguage = "en"

type langKey struct{}

// WithLanguage asks the answers read under ctx in lang, one of Languages,
// as the platform's tools take their language argument per call.
func WithLanguage(ctx context.Context, lang string) context.Context {
	return context.WithValue(ctx, langKey{}, lang)
}

// LanguageOf is the language asked under ctx with WithLanguage, if any.
func LanguageOf(ctx context.Context) (string, bool) {
	l, ok := ctx.Value(langKey{}).(string)
	return l, ok && l != ""
}

// lang is the language the answer read under ctx speaks: the one asked
// with WithLanguage, else the instance's own.
func (s *Service) lang(ctx context.Context) string {
	if l, ok := LanguageOf(ctx); ok {
		return l
	}
	return s.set.Language
}

// attributed is the provenance of families as the answer made now in its
// language states it: the register's texts with their placeholders filled
// (provenance.Filled), the year of retrieval and the day a dated condition's
// data was read; each with what it says of its data (withStatements).
func (s *Service) attributed(ctx context.Context, families []string) ([]provenance.Family, error) {
	return s.attributedUsing(ctx, families, families)
}

// attributedUsing is attributed for an answer that gives the rows of using
// alone; the other families it only consulted.
func (s *Service) attributedUsing(ctx context.Context, families, using []string) ([]provenance.Family, error) {
	fams, err := s.repos.Register.Provenance(ctx, families, s.lang(ctx))
	if err != nil {
		return nil, err
	}
	if fams, err = provenance.Filled(fams, s.now(), s.lang(ctx)); err != nil {
		return nil, err
	}
	return s.withStatements(ctx, fams, using), nil
}

// SiteLanguages are the site's page languages, in the site's order: a
// provider's message text is answered in any of them, translated from the
// German it is published in (de is the original).
var SiteLanguages = []string{"de", "en", "ru", "bg", "uk", "ro", "tr", "fr", "es", "nl", "pl", "it", "lt", "cs", "hu", "sk", "da", "pt", "hr", "sr", "el", "lv"}

// AnswerLanguageOf is the language of an answer's own texts for a site
// language: German for de, English for every other, as the site asks.
func AnswerLanguageOf(site string) string {
	if site == "de" {
		return "de"
	}
	return "en"
}

type messageLangKey struct{}

// WithMessageLanguage asks the provider message texts read under ctx in
// lang, one of SiteLanguages. What is read under it is one answer: all its
// texts share one allowance of time to wait for the translation service.
func WithMessageLanguage(ctx context.Context, lang string) context.Context {
	return context.WithValue(context.WithValue(ctx, messageLangKey{}, lang), serviceTimeKey{}, &serviceTime{})
}

// MessageLanguageOf is the message language asked under ctx, if any.
func MessageLanguageOf(ctx context.Context) (string, bool) {
	l, ok := ctx.Value(messageLangKey{}).(string)
	return l, ok && l != ""
}
