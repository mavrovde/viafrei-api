package parking

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
)

// ShareAlikeKeys are the keys share-alike databases were published under
// before each was named by its source's facts, and "other", which every
// further one goes by: the list never grows with the sources.
var ShareAlikeKeys = []string{"trucklounge", "nrw_pr", "other"}

// ShareAlikeDatabaseOf is the database a share-alike source's sites come
// from: the key it goes by (ShareAlikeKeys: its family without what every
// parking family and half of one are called by, where that was published),
// and its own name, which its registered facts state (database_name); "" where
// they state none: a publisher's name is no database's.
func ShareAlikeDatabaseOf(src access.Source) (key, name string) {
	key = strings.TrimPrefix(src.Family, "park_")
	for _, half := range []string{"_static", "_dyn"} {
		key = strings.TrimSuffix(key, half)
	}
	if !slices.Contains(ShareAlikeKeys, key) {
		key = "other"
	}
	return key, answers.Of(src.Family).DatabaseName
}

// databaseLicence is a licence that has the derived database itself offered,
// as the register's reading of a licence (store) tells one.
var databaseLicence = regexp.MustCompile(`(?i)ODbL|Open Database License`)

// ShareAlikeOffer is the sentence the platform prints beside the sites of a
// share-alike source, in language ("en", or German otherwise): the offer of
// the database it uses publicly, under the source's own licence, its link
// word naming the page meta.attribution's shareAlikeOffer leads to; "" for a
// source whose licence owes none (CC BY-SA states no such offer).
func ShareAlikeOffer(src access.Source, language string) string {
	if !databaseLicence.MatchString(src.Licence) {
		return ""
	}
	en := language == "en"
	how := answers.Of(src.Family)
	from, without := "einer abgeleiteten", ""
	if en {
		from = "a derived database of ours"
	}
	if how.DatabaseName != "" {
		from = fmt.Sprintf("unserer aus „%s“ abgeleiteten", how.DatabaseName)
		if en {
			from = fmt.Sprintf("our database derived from “%s”", how.DatabaseName)
		}
	}
	if how.WithholdsConfidential {
		without = " – ohne die Einträge, die der Herausgeber als vertraulich kennzeichnet –,"
		if en {
			without = " – without the entries the publisher marks confidential –"
		}
	} else if !en {
		without = ","
	}
	if en {
		return fmt.Sprintf("These entries come from %s. We send the database we use publicly%s as a machine-readable copy (CSV) under the %s, free of charge on request – contact details in the imprint.", from, without, src.Licence)
	}
	return fmt.Sprintf("Diese Einträge stammen aus %s Datenbank. Die Datenbank, die wir öffentlich nutzen%s senden wir als maschinenlesbare Kopie (CSV) unter der %s auf Anfrage kostenlos – Kontakt im Impressum.", from, without, src.Licence)
}

// RegisterLandOf is the Land the register of family speaks for, a fact of it
// (a regional register speaks for its own Land only); false for a national
// register.
func RegisterLandOf(family string) (string, bool) {
	land := answers.Of(family).Land
	return land, land != ""
}

// OutsideRegisterLand reports a site of a regional register whose own point
// lies in another Land (land, "" when unknown): the publisher's coordinate
// error, which the platform's parking search does not list. A site of a
// national register, or one whose Land is unknown, is never outside.
func OutsideRegisterLand(family, land string) bool {
	own, ok := RegisterLandOf(family)
	return ok && land != "" && land != own
}
