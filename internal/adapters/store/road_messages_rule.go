package store

// messagesGiven is the one rule a statement asks of the traffic messages it
// reads from their own table (aliased e): the message is of one of
// the families (an expression, text[]) whose source rule gives their rows to
// the key (ruledFamilies, decided once a family), and its own publisher does
// not restrict it. A source kept to some uses (its rule's class not open) is
// none of the families of a key for another use: the licence gate, which reads
// the same rule, leaves it out before a statement runs.
//
// Every statement that reads the table asks it, or reads the traffic events
// with their restriction in the columns (eventPermitted), or a message by the
// id of a row it has read so: TestEveryReadOfTheMessagesAsksTheirRule.
func messagesGiven(e, families string) string {
	return keptMessages(e, `(`+ruledFamilies(families)+`)::text[]`)
}

// keptMessages is messagesGiven for keys that were decided before (text[]).
func keptMessages(e, keys string) string {
	return e + `.feed_key = any(` + keys + `) and ` + notOperators(e) + ` and ` + messageFree(e)
}

// messageFree is whether the publisher of the message e restricts it not.
func messageFree(e string) string {
	return `coalesce(` + e + `.confidentiality, 'noRestriction') = 'noRestriction'`
}
