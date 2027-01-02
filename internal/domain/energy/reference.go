package energy

import "strings"

// A charging site is referred to by its source and the provider's id, joined by
// a colon, in answers, in the address of its page and in what a caller asks. The
// name of the source in it is a public one and stays when the source is read
// under another name: operatorSites is the road operator's source of its
// charging sites, publicOperator the name its references have always had.
const (
	operatorSites  = "autobahn_charging"
	publicOperator = "autobahn"
)

// PublicSource is the name of source in the references of its sites.
func PublicSource(source string) string {
	if source == operatorSites {
		return publicOperator
	}
	return source
}

// SiteRef is the public reference of the charging site id of source.
func SiteRef(source, id string) string { return PublicSource(source) + ":" + id }

// PublicRef is the reference ref in its public form: a site asked by the name
// its source is read under is the same site.
func PublicRef(ref string) string {
	source, id, ok := strings.Cut(ref, ":")
	if !ok {
		return ref
	}
	return SiteRef(source, id)
}

// SiteRefSQL is SiteRef of the expressions source and id.
func SiteRefSQL(source, id string) string {
	return `(case ` + source + ` when '` + operatorSites + `' then '` + publicOperator + `' else ` + source + ` end || ':' || ` + id + `)`
}

// SourcesOfRefSQL are the sources the sites of the public reference ref, an
// expression, may be read under, as an array.
func SourcesOfRefSQL(ref string) string {
	source := `split_part(` + ref + `, ':', 1)`
	return `array[` + source + `, case ` + source + ` when '` + publicOperator + `' then '` + operatorSites + `' end]`
}

// SiteOfKeySQL is whether the site of source and id, expressions, is the one of
// the page key key. Every site is found by the key of its source's own name; a
// source with another public name has that key too, asked of its sites alone.
func SiteOfKeySQL(source, id, key string) string {
	return `(vf_page_key('charging:' || ` + source + ` || ':' || ` + id + `) = ` + key + `
       or ` + source + ` = '` + operatorSites + `' and vf_page_key('charging:` + publicOperator + `:' || ` + id + `) = ` + key + `)`
}
