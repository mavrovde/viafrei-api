package httpapi

import "github.com/mavrovde/viafrei-api/internal/domain/translation"

// MessageTranslation is a publisher's message text in the language asked.
type MessageTranslation struct {
	State    string   `json:"state" enum:"done,pending,none" doc:"done: text is the translation; pending: it is being made, show the German original meanwhile; none: no translator serves this instance, or the message holds a sentence no translation could carry (more names and values than its placeholders can number), show the German original."`
	Language string   `json:"language" doc:"The language of text (BCP 47), the language asked."`
	Text     *string  `json:"text" nullable:"true" doc:"The translation, sentence by sentence, names and places as published, dates and numbers in the language's style; null unless done."`
	Terms    []string `json:"terms" doc:"The safety glossary's words of the message (a closure, a jam, an accident, a danger, ice, fog, a wrong-way driver) in the language asked, each once, in the order they occur: pinned terms, never machine-translated, so a page shows them at once in every state."`
	LeftOut  bool     `json:"leftOut" doc:"Whether the message holds words outside the safety glossary that the language's page leaves out until the translation is done: they stay the publisher's German, which the page names once. false when done."`
	Machine  bool     `json:"machine" doc:"Whether text holds a machine translation: true for done when a sentence of it came from the machine translator, false when the curated phrase table translated every sentence; false unless done. Names, roads and places stay as published in either; show a machine translation marked as such, with the German original at hand."`
}

// messageTranslation maps a translation; nil for none.
func messageTranslation(r *translation.Result) *MessageTranslation {
	if r == nil {
		return nil
	}
	out := &MessageTranslation{State: string(r.State), Language: r.Lang, Machine: r.Machine, Terms: append([]string{}, r.Terms...), LeftOut: r.LeftOut}
	if r.State == translation.Done {
		out.Text = &r.Text
	}
	return out
}
