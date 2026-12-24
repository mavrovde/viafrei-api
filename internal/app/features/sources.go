package features

import (
	"context"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// ListedSource is one source of the list of sources.
type ListedSource struct {
	provenance.Family
	Legal provenance.Legal
	// Shown is whether its data is answered to the key, once its terms are
	// accepted where it asks that.
	Shown bool
	// Terms are the texts of the terms a person must accept before its data is
	// answered, every language; none for a source that asks none.
	Terms []access.TermsText
	// DatabaseName is the name of the database its licence asks to be named.
	DatabaseName string
	// CreditParts are the further sources a row of it may have to be credited
	// to, beside its own line.
	CreditParts []CreditPart
}

// CreditPart is a further credit of a source's rows.
type CreditPart struct {
	Family string
	// AttributionText is its line; empty when the list does not hold it.
	AttributionText string
}

// Sources answers which sources the key may read, of one domain or of every
// domain: each with its attribution, licence, terms and freshness (the
// platform's attribution, coverage and source-status resources). A source
// whose terms a person must accept is listed with them, without data. One
// that is held is not listed to anybody, nor is one of a private person,
// whose key may carry the name.
func (s *Service) Sources(ctx context.Context, key access.Record, domain string) ([]ListedSource, Answer[struct{}], error) {
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return nil, Answer[struct{}]{}, err
	}
	var domains []string
	for _, t := range reg {
		if (domain == "" || t.Domain == domain) && !slices.Contains(domains, t.Domain) {
			domains = append(domains, t.Domain)
		}
	}
	var permitted, unread []string
	partial := false
	for _, d := range domains {
		answering := access.Answering(reg, d)
		unread = append(unread, gate.Catalogued(answering)...)
		permitted = append(permitted, gate.Pending(answering)...)
		p, part, err := gate.Answer(answering)
		if err != nil {
			partial = true
			continue
		}
		partial = partial || part
		permitted = append(permitted, p...)
	}
	permitted = append(permitted, unread...)
	slices.Sort(permitted)
	if len(permitted) == 0 {
		return nil, Answer[struct{}]{At: s.now(), Partial: partial}, nil
	}
	fams, err := s.provenanceOf(ctx, permitted, permitted)
	if err != nil {
		return nil, Answer[struct{}]{}, err
	}
	legal, terms, err := s.legalOf(ctx, reg, permitted)
	if err != nil {
		return nil, Answer[struct{}]{}, err
	}
	out := make([]ListedSource, 0, len(fams))
	fams = slices.DeleteFunc(fams, func(f provenance.Family) bool { return legal[f.Source.Family].ByPrivatePerson(f) })
	for i := range fams {
		fams[i].Source.Publisher = provenance.PublicTitle(fams[i].Source.Publisher)
	}
	for _, f := range fams {
		name := f.Source.Family
		held, err := legal[name].Dated(f.ReadAt)
		if err != nil {
			return nil, Answer[struct{}]{}, err
		}
		how := answers.Of(name)
		v := ListedSource{Family: f, Legal: held, Shown: !slices.Contains(unread, name), Terms: terms[name], DatabaseName: how.DatabaseName}
		for _, c := range how.CreditedWith() {
			part := CreditPart{Family: c}
			if i := slices.IndexFunc(fams, func(o provenance.Family) bool { return o.Source.Family == c }); i >= 0 {
				part.AttributionText = fams[i].Source.AttributionText
			}
			v.CreditParts = append(v.CreditParts, part)
		}
		out = append(out, v)
	}
	return out, Answer[struct{}]{Families: fams, Partial: partial, At: s.now()}, nil
}

// legalOf reads what is held of the terms of families beside their credit,
// and the texts of the terms a person must accept, both by family.
func (s *Service) legalOf(ctx context.Context, reg []access.Terms, families []string) (map[string]provenance.Legal, map[string][]access.TermsText, error) {
	read, err := s.repos.Register.SourceLegal(ctx, families)
	if err != nil {
		return nil, nil, err
	}
	legal := make(map[string]provenance.Legal, len(read))
	for _, l := range read {
		legal[l.Family] = l
	}
	gates := map[string]string{}
	var asked []string
	for _, t := range reg {
		if t.AcceptanceRequired && slices.Contains(families, t.Family) {
			gates[t.Family] = t.Version
			asked = appendNew(asked, t.Version)
		}
	}
	terms := map[string][]access.TermsText{}
	if len(asked) == 0 {
		return legal, terms, nil
	}
	texts, err := s.repos.Register.TermsTexts(ctx, asked)
	if err != nil {
		return nil, nil, err
	}
	for family, gate := range gates {
		for _, t := range texts {
			if t.Gate == gate {
				terms[family] = append(terms[family], t)
			}
		}
	}
	return legal, terms, nil
}
