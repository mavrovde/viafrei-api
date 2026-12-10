package httpapi

import "github.com/mavrovde/viafrei-api/internal/domain/translation"

// MessageTranslation is a publisher's message text in the language asked.
type MessageTranslation struct {
	State    string  `json:"state" enum:"done,pending,none" doc:"done: text is the translation; pending: it is being made, show the German original meanwhile; none: no translator serves this instance, show the German original."`
	Language string  `json:"language" doc:"The language of text (BCP 47), the language asked."`
	Text     *string `json:"text" nullable:"true" doc:"The translation, sentence by sentence; null unless done."`
	Machine  bool    `json:"machine" doc:"Whether text is a machine translation: always true for done. Show it marked as such, with the German original at hand."`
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
