package parking

import "strings"

// The share-alike parking databases, each one table of its own (the table
// is the licence boundary): ENMO's Trucklounge Ecopark lorry parks (ODbL
// 1.0, with their own occupancy) and NRW.Mobidrom's P+R NRW (CC BY-SA). A
// site's id names its table by its prefix.
const (
	DatabaseTrucklounge = "trucklounge"
	DatabaseNRWPR       = "nrw_pr"
)

// shareAlikeDatabases are each database's table prefix and its own name,
// as the platform prints it on every page.
var shareAlikeDatabases = []struct{ prefix, key, name string }{
	{"odbl:", DatabaseTrucklounge, "Trucklounge Ecopark"},
	{"bysa:", DatabaseNRWPR, "P+R NRW"},
}

// ShareAlikeDatabaseOf is the share-alike database a site id names, and
// its own name; "" for a site of none.
func ShareAlikeDatabaseOf(id string) (key, name string) {
	for _, d := range shareAlikeDatabases {
		if strings.HasPrefix(id, d.prefix) {
			return d.key, d.name
		}
	}
	return "", ""
}

// ShareAlikeOffer is the sentence the platform prints beside a share-alike
// database's sites, in language ("en", or German otherwise): the ODbL 1.0
// offer of the database it uses publicly for Trucklounge Ecopark, its link
// word naming the page meta.attribution's shareAlikeOffer leads to; "" for
// a database that owes none (CC BY-SA states no such offer).
func ShareAlikeOffer(key, language string) string {
	if key != DatabaseTrucklounge {
		return ""
	}
	if language == "en" {
		return "These entries come from our database derived from “Trucklounge Ecopark”. We send the database we use publicly – without the entries the publisher marks confidential – as a machine-readable copy (CSV) under the ODbL 1.0, free of charge on request – contact details in the imprint."
	}
	return "Diese Einträge stammen aus unserer aus „Trucklounge Ecopark“ abgeleiteten Datenbank. Die Datenbank, die wir öffentlich nutzen – ohne die Einträge, die der Herausgeber als vertraulich kennzeichnet –, senden wir als maschinenlesbare Kopie (CSV) unter der ODbL 1.0 auf Anfrage kostenlos – Kontakt im Impressum."
}

// registerLands are the Länder the regional registers speak for, by
// family: P+R NRW lists the car parks of North Rhine-Westphalia. A
// national register has none. Kept from the platform's source registry (each
// regional register's Land), where the rule is that a regional register
// speaks for its own Land only.
var registerLands = map[string]string{"park_nrw_pr": "05"}

// RegisterLandOf is the Land the register of family speaks for; false for
// a national register.
func RegisterLandOf(family string) (string, bool) {
	land, ok := registerLands[family]
	return land, ok
}

// OutsideRegisterLand reports a site of a regional register whose own point
// lies in another Land (land, "" when unknown): the publisher's coordinate
// error, which the platform's parking search does not list. A site of a
// national register, or one whose Land is unknown, is never outside.
func OutsideRegisterLand(family, land string) bool {
	own, ok := registerLands[family]
	return ok && land != "" && land != own
}
