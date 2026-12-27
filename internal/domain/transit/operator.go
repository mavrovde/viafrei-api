package transit

import (
	"strings"
	"unicode/utf8"
)

// operatorLetters are the letters the operators' timetables put before the
// name of a station their S-Bahn or U-Bahn serves ("S Potsdam Hauptbahnhof",
// "S+U Alexanderplatz Bhf (Berlin)"). They say who stops there, not what the
// station is called.
var operatorLetters = []string{"S+U", "S", "U"}

// operatorNameMin is how many letters a name behind an operator's letter has
// at least: "U 6" is a line, no station "6".
const operatorNameMin = 3

// WithoutOperator is the text without the operator's letters it starts with;
// the text itself where it starts with none, or where a line's number or the
// word "Bahn" follows them ("S Bahn Hamburg").
func WithoutOperator(text string) string {
	text = strings.TrimSpace(text)
	for _, l := range operatorLetters {
		if len(text) <= len(l) || !strings.EqualFold(text[:len(l)], l) || text[len(l)] != ' ' {
			continue
		}
		name := strings.TrimSpace(text[len(l):])
		first, _, _ := strings.Cut(name, " ")
		if utf8.RuneCountInString(Fold(name)) < operatorNameMin || strings.EqualFold(first, "bahn") || strings.ContainsAny(name[:1], "0123456789") {
			return text
		}
		return name
	}
	return text
}

// OperatorForms are the forms the folded names have behind each operator's
// letters: the fold of the whole ("spotsdamhbf"), and beside it, at the same
// place, what the name as written then starts with ("S "), which tells it
// from a name that merely starts with that letter. An empty name has none.
func OperatorForms(folded []string) (forms, starts []string) {
	forms, starts = []string{}, []string{}
	for _, l := range operatorLetters {
		for _, f := range folded {
			if f != "" {
				forms, starts = append(forms, Fold(l)+f), append(starts, l+" ")
			}
		}
	}
	return forms, starts
}
