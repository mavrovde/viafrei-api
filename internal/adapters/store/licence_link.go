package store

import (
	"log/slog"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
)

// The licence link of a family is read as nullable: licenceURL is NULL for a
// label no licence_texts row names, no known licence's pattern matches, and
// no single terms link or register row links. Read as a non-null string, one
// such family failed the whole read it was in, and with it every answer that
// credits a source: production 2026-12-21, 10:00 to 12:12 Berlin, three new
// labels, 37 % of requests answered 503 (the provenance read). Such a family
// is answered with its licence named and no link, and every read of it says
// so at warn: the gap is the register's to close (viafrei-database's
// licence_texts), not hidden here.

// The family's domain and attribution text are read as nullable for the same
// reason: the domain is its topic, else that of the first
// contract_source_domains pattern its key matches (sourceDomain; none when the
// patterns leave the key out), and the
// attribution text is its register row's, else its source catalogue row's, both
// nullable. Such a family is answered with the field empty, and every read
// of it says so at warn, one line per missing field.

// warnGaps logs v at warn for each of its licence link, domain and
// attribution text that the register left empty, with the read that found
// it.
func (s *Store) warnGaps(read string, v access.Source) {
	if v.LicenceURL == "" {
		s.log.Warn("store: a family's licence has no link (no licence_texts row, no known licence, no single terms or register link); it is answered without one",
			slog.String("read", read), slog.String("family", v.Family), slog.String("licence", v.Licence))
	}
	s.warnNoDomain(read, v.Family, v.Domain)
	if v.AttributionText == "" {
		s.log.Warn("store: a family has no attribution text (none in its register row or its source catalogue row); it is answered without one",
			slog.String("read", read), slog.String("family", v.Family))
	}
}

// warnNoDomain logs family at warn when neither its topic nor a
// contract_source_domains pattern gave it a domain, with the read that found
// it.
func (s *Store) warnNoDomain(read, family, domain string) {
	if domain == "" {
		s.log.Warn("store: a family has no domain (its facts state no topic that is one and no contract_source_domains pattern matches its key); it is answered under none",
			slog.String("read", read), slog.String("family", family))
	}
}
