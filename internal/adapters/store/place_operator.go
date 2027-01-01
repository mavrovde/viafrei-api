package store

import (
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// operatorUnsaid is whether the operator of OpenStreetMap's place p is not
// shown: its facts say that one is withheld or that the place is run privately
// (placefacts.Facts.OperatorMark). What its column holds beside such a mark is
// neither answered nor searched.
func operatorUnsaid(p string) string {
	said := func(mark string) string { return `coalesce(` + p + `.facts ->> 'operator_` + mark + `', '') = 'yes'` }
	return `(` + said(placefacts.OperatorWithheld) + ` or ` + said(placefacts.OperatorPrivate) + `)`
}

// operatorShown is the operator of OpenStreetMap's place p, null where it is not
// shown (operatorUnsaid).
func operatorShown(p string) string {
	return `case when not ` + operatorUnsaid(p) + ` then ` + p + `.operator end`
}

// nameFolded is places.NameFold of the text column in SQL: lower case, ß as ss,
// every letter without its mark, every run of other characters one space. No
// column keeps an operator's search form.
func nameFolded(column string) string {
	return `btrim(regexp_replace(translate(replace(lower(` + column + `), 'ß', 'ss'), '` + markedLetters + `', '` + plainLetters + `'), '[^[:alnum:]]+', ' ', 'g'))`
}

// markedLetters are the small letters of the Latin alphabets that NameFold
// writes without their mark, plainLetters what it writes, in the same order.
var markedLetters, plainLetters = func() (marked, plain string) {
	for r := 'à'; r <= 'ž'; r++ {
		if s := string(r); s == strings.ToLower(s) {
			if p := places.NameFold(s); p != s && len(p) == 1 {
				marked, plain = marked+s, plain+p
			}
		}
	}
	return marked, plain
}()

// likeText is the text as a pattern of like that matches itself alone.
func likeText(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
