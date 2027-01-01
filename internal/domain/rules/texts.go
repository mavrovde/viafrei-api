package rules

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// The curated rules in the languages the platform's answers speak beside
// German and English, which the database holds. A rule of law goes to no
// machine: a wrong number or a lost "not" in it is a wrong rule. So each
// German text stands here with its words in every one of TextLanguages, its
// numbers, signs and law references as the German has them.
//
// A text is found by its whole German, never by its key: a rule that is
// edited at its next review is no longer the one translated here, and is
// answered without a translation until its new words are.
//
//go:embed texts.json
var textsJSON []byte

// TextLanguages are the languages the curated rules are held in beside German
// and English.
var TextLanguages = []string{"ru", "bg", "uk", "ro", "tr"}

var theTexts = mustTexts(textsJSON)

// loadTexts reads the texts by their German: each German once, in every
// language of TextLanguages.
func loadTexts(raw []byte) (map[string]map[string]string, error) {
	var entries []map[string]string
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, err
	}
	out := make(map[string]map[string]string, len(entries))
	for _, e := range entries {
		de := e["de"]
		if _, twice := out[de]; twice || de == "" {
			return nil, fmt.Errorf("rules: the German text %q stands twice or is empty", de)
		}
		for _, l := range TextLanguages {
			if e[l] == "" {
				return nil, fmt.Errorf("rules: %q is not held in %s", de, l)
			}
		}
		out[de] = e
	}
	return out, nil
}

func mustTexts(raw []byte) map[string]map[string]string {
	t, err := loadTexts(raw)
	if err != nil {
		panic(err)
	}
	return t
}

// TextIn is a curated German text in lang: nil for no text and for a language
// the rules are not held in; none when the text is not held, so the reader is
// shown the original.
func TextIn(de, lang string) *translation.Result {
	if de == "" || !slices.Contains(TextLanguages, lang) {
		return nil
	}
	text, ok := theTexts[de][lang]
	if !ok {
		return &translation.Result{State: translation.None, Lang: lang}
	}
	return &translation.Result{State: translation.Done, Lang: lang, Text: text}
}

// Translate sets the title and every rule's texts in lang (TextIn).
func (t *Topic) Translate(lang string) {
	t.TitleTranslation = TextIn(t.German, lang)
	for i := range t.Rules {
		r := &t.Rules[i]
		r.TextTranslation, r.NoteTranslation, r.VerifyTranslation = TextIn(r.German.Text, lang), TextIn(r.German.Note, lang), TextIn(r.German.ToVerify, lang)
	}
}
