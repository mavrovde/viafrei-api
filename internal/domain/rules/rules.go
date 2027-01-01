// Package rules is the driving-rules context: curated German driving rules
// by topic, informational and dated by their last review.
package rules

import (
	"errors"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// Disclaimer is carried by every rule topic (FR-RULES-001).
const Disclaimer = "Informational, not legal advice."

// ErrUnknownTopic means no rule topic with the asked code is held.
var ErrUnknownTopic = errors.New("rules: no such topic")

// Rule is one statement of a topic.
type Rule struct {
	// ID is the statement's key (truck_ban.sunday).
	ID   string
	Text string
	// LegalBasis names the provision the rule rests on; empty when none is
	// recorded.
	LegalBasis *string
	// LegalBasisURL is where the provision is published; nil when none is
	// recorded.
	LegalBasisURL *string
	// LegalBasisNote is the note on the provision, in the asked language
	// (German when no English one is recorded); nil when none is.
	LegalBasisNote *string
	// ReviewedOn is when the statement was last read against its source.
	ReviewedOn time.Time
	// ToVerify names what of the statement is not confirmed; nil when all
	// is.
	ToVerify *string
	// German is the rule as it is curated, whatever language was asked.
	German RuleWords
	// The rule's texts in the language its reader asks (Topic.Translate); nil
	// for none.
	TextTranslation, NoteTranslation, VerifyTranslation *translation.Result
}

// RuleWords are a rule's own texts in one language, empty for none.
type RuleWords struct{ Text, Note, ToVerify string }

// Topic is a rule topic with its rules in their order.
type Topic struct {
	Code  string
	Title string
	// ReviewedOn is the oldest review of its statements: the topic is as
	// current as its least recently read rule, as the platform states it.
	ReviewedOn time.Time
	Rules      []Rule
	// German is the title as it is curated, and TitleTranslation it in the
	// language its reader asks (Translate); nil for none.
	German           string
	TitleTranslation *translation.Result
}
