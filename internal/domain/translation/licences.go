package translation

import "github.com/mavrovde/viafrei-api/internal/domain/answers"

// MayTranslate reports whether a message of family, relayed from the
// publishers credits names (the sources they are credited as), may be
// translated: the licence of each of them must permit an adaptation, as the
// database states it. One it does not state permits nothing.
func MayTranslate(family string, credits []string) bool {
	set := answers.Current()
	for _, c := range credits {
		if !set.MayTranslate(c) {
			return false
		}
	}
	return set.MayTranslate(family)
}

// StatesChange reports whether a translated text of family is answered only
// with a credit that says the text was changed.
func StatesChange(family string) bool { return answers.Of(family).StatesChange }
