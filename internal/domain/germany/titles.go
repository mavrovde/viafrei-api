package germany

// Title is a word, or several, for what an area is, said beside its name:
// "Landkreis Harz", "Rostock, Hansestadt". It is written as names are folded.
type Title struct {
	Words string
	// Kind is the kind of area it says: city (a municipality or a part of
	// one), district (a Kreis) or admin (a Land, a Regierungsbezirk); empty for
	// a union of municipalities, which is held as none of them.
	Kind string
	// Land is the key of the one Land whose places bear the title; empty for one
	// borne in several.
	Land string
	// Front is set for a title no name begins with, so it is dropped in front of
	// one always: "Markt", "Stadt" and "Land" begin real names and stay
	// ("Markt Schwaben").
	Front bool
	// Behind is set for one the registers write after a comma.
	Behind bool
}

// Titles are what a Land, a Kreis, a municipality and its parts are called.
var Titles = []Title{
	{Words: "bundesland", Kind: "admin", Front: true, Behind: true},
	{Words: "freistaat", Kind: "admin", Front: true, Behind: true},
	{Words: "land", Kind: "admin", Behind: true},
	{Words: "regierungsbezirk", Kind: "admin", Front: true, Behind: true},
	{Words: "landkreis", Kind: "district", Front: true, Behind: true},
	{Words: "kreis", Kind: "district", Front: true, Behind: true},
	{Words: "lkr", Kind: "district"},
	{Words: "lk", Kind: "district"},
	{Words: "stadtkreis", Kind: "district", Front: true, Behind: true},
	{Words: "verbandsgemeinde", Front: true, Behind: true},
	{Words: "samtgemeinde", Front: true, Behind: true},
	{Words: "kreisfreie stadt", Kind: "city", Behind: true},
	{Words: "stadt", Kind: "city", Behind: true},
	{Words: "gemeinde", Kind: "city", Behind: true},
	{Words: "bezirk", Kind: "city", Behind: true},
	{Words: "markt", Kind: "city", Land: "09", Behind: true},
	{Words: "marktgemeinde", Kind: "city", Land: "09"},
	{Words: "flecken", Kind: "city"},
	{Words: "city of", Kind: "city"},
	{Words: "town of", Kind: "city"},
	{Words: "stadtteil", Kind: "city"},
	{Words: "stadtbezirk", Kind: "city"},
	{Words: "ortsteil", Kind: "city"},
	{Words: "ortschaft", Kind: "city"},
	{Words: "freie hansestadt", Kind: "city", Land: "04"},
	{Words: "freie und hansestadt", Kind: "city", Land: "02"},
	{Words: "hansestadt", Kind: "city"},
	{Words: "universitats und hansestadt", Kind: "city"},
	{Words: "hanse und universitatsstadt", Kind: "city"},
	{Words: "universitatsstadt", Kind: "city"},
	{Words: "universitaetsstadt", Kind: "city"},
	{Words: "wissenschaftsstadt", Kind: "city"},
	{Words: "bundesstadt", Kind: "city"},
	{Words: "bundeshauptstadt", Kind: "city"},
	{Words: "hauptstadt", Kind: "city"},
	{Words: "landeshauptstadt", Kind: "city"},
	{Words: "grosse kreisstadt", Kind: "city"},
	{Words: "kreisstadt", Kind: "city"},
	{Words: "residenzstadt", Kind: "city"},
	{Words: "bergstadt", Kind: "city"},
	{Words: "kurstadt", Kind: "city"},
	{Words: "lutherstadt", Kind: "city"},
	{Words: "reuterstadt", Kind: "city"},
	{Words: "barlachstadt", Kind: "city"},
	{Words: "fontanestadt", Kind: "city"},
	{Words: "klingenstadt", Kind: "city"},
}
