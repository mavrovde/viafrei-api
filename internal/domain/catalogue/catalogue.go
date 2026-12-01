// Package catalogue is the domain of the reference records a client lists,
// links or counts: the pages of one kind (stations, places, charging sites,
// roads, Länder), each by its slug with the instant its data last changed.
package catalogue

import (
	"errors"
	"strings"
	"time"
)

// Kind is a kind of reference record.
type Kind string

// The kinds the catalogue lists.
const (
	Stations Kind = "stations"
	Places   Kind = "places"
	Charging Kind = "charging"
	Roads    Kind = "roads"
	States   Kind = "states"
)

// Kinds are the kinds the catalogue lists, in their documented order.
var Kinds = []Kind{Stations, Places, Charging, Roads, States}

// ErrUnknownKind is the error of a kind the catalogue does not list.
var ErrUnknownKind = errors.New("catalogue: unknown kind")

// Entry is one record: its page slug and when its data last changed (nil
// when unknown).
type Entry struct {
	Slug         string
	LastModified *time.Time
}

// Page is one page of a kind's records, in slug order, with how many there
// are in all and the families whose rows it lists.
type Page struct {
	Total    int
	Items    []Entry
	HasMore  bool
	Families []string
}

// Query asks one page of a kind: at most Limit records past Offset.
type Query struct {
	Kind   Kind
	Limit  int
	Offset int
}

// LandSlugs are the sixteen Länder's page slugs, by their two-digit key
// (01 Schleswig-Holstein to 16 Thüringen), as the site's Land pages name
// them.
var LandSlugs = []string{
	"schleswig-holstein", "hamburg", "niedersachsen", "bremen", "nordrhein-westfalen", "hessen",
	"rheinland-pfalz", "baden-wuerttemberg", "bayern", "saarland", "berlin", "brandenburg",
	"mecklenburg-vorpommern", "sachsen", "sachsen-anhalt", "thueringen",
}

// landISO are the Länder's ISO 3166-2 codes by their two-digit key, the
// Land segment of a Land's road page (nw/l249).
var landISO = map[string]string{
	"01": "sh", "02": "hh", "03": "ni", "04": "hb", "05": "nw", "06": "he", "07": "rp", "08": "bw",
	"09": "by", "10": "sl", "11": "be", "12": "bb", "13": "mv", "14": "sn", "15": "st", "16": "th",
}

// RoadPageFamilies are the families whose situations the site's road pages
// read, each with the Land it covers: a Land's road (L, S) is that Land's
// page, a federal road (B) one page for every Land.
var RoadPageFamilies = map[string]string{
	"roadworks_ald_ni": "03", "roadworks_ald_sn": "14", "roadworks_ald_th": "16", "roadworks_nlstbv": "03",
	"traffic_bw": "08", "traffic_sh": "01", "bemas_bw": "08", "roadworks_bayern": "09", "roadworks_mv": "13",
	"traffic_lms_berlin": "11", "sperrinfosys_sn": "14", "roadworks_nrw_lvz": "05", "roadworks_mv_planned": "13",
	"roadworks_he": "06", "roadworks_he_gesammelt": "06",
}

// RoadPageID is the page slug of a road key (B51, L249, S177, B96N; the
// database's road_ref_key) read from a family of land: b51 for a federal
// road, nw/l249 for a Land's road; false for a key that is no road page's.
func RoadPageID(key, land string) (string, bool) {
	if !roadPageKey(key) {
		return "", false
	}
	road := strings.ToLower(key)
	if key[0] == 'B' {
		return road, true
	}
	iso, ok := landISO[land]
	if !ok {
		return "", false
	}
	return iso + "/" + road, true
}

// roadPageKey reports whether key is ^(B|L|S)[1-9][0-9]{0,3}[A-Z]?$.
func roadPageKey(key string) bool {
	if len(key) < 2 || (key[0] != 'B' && key[0] != 'L' && key[0] != 'S') || key[1] < '1' || key[1] > '9' {
		return false
	}
	digits, i := 1, 2
	for ; i < len(key) && key[i] >= '0' && key[i] <= '9'; i++ {
		digits++
	}
	if digits > 4 {
		return false
	}
	rest := key[i:]
	return rest == "" || (len(rest) == 1 && rest[0] >= 'A' && rest[0] <= 'Z')
}

// RoadIndexable is the road page rule: a page is listed when one of its
// situations is active, or one ended at or after floor.
func RoadIndexable(active bool, ended *time.Time, floor time.Time) bool {
	return active || (ended != nil && !ended.Before(floor))
}

// RoadRecentDays is how far back an ended situation keeps a road page
// listed, in days.
const RoadRecentDays = 7
