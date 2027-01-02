package energy

import (
	"crypto/sha256"
	"regexp"
	"slices"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
)

// pageKeyLen is the letters of the key a keyed slug ends with.
const pageKeyLen = 10

// digitRun is a run of five or more digits, which a slug never carries.
var digitRun = regexp.MustCompile(`[0-9]{5,}`)

// PageKeyOf is the ten-letter key of an identity: one letter a to z per
// byte of its sha-256, as the platform's pageKeyOf makes it.
func PageKeyOf(identity string) string {
	h := sha256.Sum256([]byte(identity))
	var b strings.Builder
	for _, x := range h[:pageKeyLen] {
		b.WriteByte('a' + x%26)
	}
	return b.String()
}

// pageDescription is the parts as one slug part: each part slugged without
// its digit runs, empties and repeats dropped, cut at a word so a key still
// fits in SlugMax.
func pageDescription(parts []*string) string {
	var seen []string
	for _, p := range parts {
		if p == nil {
			continue
		}
		s := catalogue.Slugify(digitRun.ReplaceAllString(*p, " "))
		if s == "" || slices.Contains(seen, s) {
			continue
		}
		seen = append(seen, s)
	}
	return catalogue.SlugifyMax(strings.Join(seen, "-"), SlugMax-pageKeyLen-1)
}

// keyedPageSlug is the description and the key, or the key alone when
// nothing of the description survives or the two are no slug.
func keyedPageSlug(parts []*string, identity string) string {
	key := PageKeyOf(identity)
	d := pageDescription(parts)
	if d == "" {
		return key
	}
	if s := d + "-" + key; IsPageSlug(s) {
		return s
	}
	return key
}

// leader is who names a page: the brand or operator, else the name.
func leader(who, name *string) *string {
	if who != nil && strings.TrimSpace(*who) != "" {
		return who
	}
	return name
}

// FuelKeyedSlug is a fuel station's keyed slug (brand, else name; town;
// street; and the key of "fuel:<id>"): the slug of a station the slug
// table holds none for yet, which always resolves.
func FuelKeyedSlug(id string, brand, name, city, street *string) string {
	return keyedPageSlug([]*string{leader(brand, name), city, street}, "fuel:"+id)
}

// ChargingKeyedSlug is a charging site's keyed slug (operator, else name;
// town; street; and the key of "charging:<family>:<site>", SiteRef).
func ChargingKeyedSlug(family, site string, operator, name, city, street *string) string {
	return keyedPageSlug([]*string{leader(operator, name), city, street}, "charging:"+SiteRef(family, site))
}

// PageSlugOr is the stored slug when it is a usable page slug, else the
// keyed one.
func PageSlugOr(stored *string, keyed func() string) string {
	if stored != nil && IsPageSlug(*stored) {
		return *stored
	}
	return keyed()
}
