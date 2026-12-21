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

// warnUnlinked logs v when its licence has no link, with the read that
// found it.
func (s *Store) warnUnlinked(read string, v access.Source) {
	if v.LicenceURL != "" {
		return
	}
	s.log.Warn("store: a family's licence has no link (no licence_texts row, no known licence, no single terms or register link); it is answered without one",
		slog.String("read", read), slog.String("family", v.Family), slog.String("licence", v.Licence))
}
