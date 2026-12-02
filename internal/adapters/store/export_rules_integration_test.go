//go:build integration

package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// NameAffected names the stations of ids as the affected stations' read
// does (affectedRecords), from the register's rows of the families.
func NameAffected(ctx context.Context, s *Store, families, ids []string) ([]transit.Affected, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]transit.Affected, error) {
		out := make([]transit.Affected, len(ids))
		for i, id := range ids {
			out[i].Station.ID = id
		}
		return out, nameAffected(ctx, tx, families, out)
	})
}
