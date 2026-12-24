package roads

import (
	"regexp"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// The platform's lorry reach (analysis/lorry-routes): a restriction within
// LorryRadiusM of a place is "here", a long-lorry network road within
// LongLorryRadiusM is "near".
const (
	LorryRadiusM     = 5000
	LongLorryRadiusM = 25000
)

// LorryQuery asks where a lorry (lorry) or a long lorry (long_lorry) may go:
// on a road (the long-lorry network rows of that road), or around a
// position (the network roads, or the restrictions and priority routes).
type LorryQuery struct {
	Vehicle string
	Road    string
	At      *geo.Point
	RadiusM int
	Limit   int
}

// LorryRule is one published lorry row.
type LorryRule struct {
	ID, Layer                                     string
	Kind, Sign, Unit, PublishedText, Road, Street *string
	Municipality, Direction, Times, Days          *string
	Category, NetworkState                        *string
	Value                                         *float64
	Exceptions                                    []string
	VersionDate                                   *time.Time
	DistanceM                                     *int
	Family                                        string
	LorryTexts
}

// LorryTexts are the texts of a lorry rule in the message language asked: its
// publisher's words, its days, and its additional signs that are words, not a
// sign's number. Each nil, or none, where there is nothing to translate or its
// source may not be translated.
type LorryTexts struct {
	PublishedTextTranslation, DaysTranslation *translation.Result
	Signs                                     []LorrySign
}

// LorrySign is an additional sign in words: As among the exceptions, its Text
// and that in the message language asked.
type LorrySign struct {
	As, Text    string
	Translation *translation.Result
}

// signWords are the words of an additional sign that has no number.
var signWords = regexp.MustCompile(`^zz:\s*["„“”»«](.+)["“”«»]$`)

// SignWords are the additional signs of exceptions that are words.
func SignWords(exceptions []string) []LorrySign {
	var out []LorrySign
	for _, e := range exceptions {
		if m := signWords.FindStringSubmatch(e); m != nil {
			out = append(out, LorrySign{As: e, Text: m[1]})
		}
	}
	return out
}
