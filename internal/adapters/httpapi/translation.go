package httpapi

import "github.com/mavrovde/viafrei-api/internal/domain/translation"

// MessageTranslation is a publisher's message text in the language asked.
type MessageTranslation struct {
	State    string  `json:"state" enum:"done,pending,none" doc:"done: text is the translation; pending: it is being made, show the German original meanwhile; none: no translator serves this instance, show the German original."`
	Language string  `json:"language" doc:"The language of text (BCP 47), the language asked."`
	Text     *string `json:"text" nullable:"true" doc:"The translation, sentence by sentence, names and places as published, dates and numbers in the language's style; null unless done."`
	Machine  bool    `json:"machine" doc:"Whether text holds a machine translation: true for done when a sentence of it came from the machine translator, false when the curated phrase table translated every sentence; false unless done. Names, roads and places stay as published in either; show a machine translation marked as such, with the German original at hand."`
}

// messageTranslation maps a translation; nil for none.
func messageTranslation(r *translation.Result) *MessageTranslation {
	if r == nil {
		return nil
	}
	out := &MessageTranslation{State: string(r.State), Language: r.Lang, Machine: r.Machine}
	if r.State == translation.Done {
		out.Text = &r.Text
	}
	return out
}
