//go:build integration

package store_test

import (
	"context"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// A connection that never had the own-key setting gives what a public key
// is given: each shared spelling of the row rule keeps a family for
// ViaFrei's own keys back, as with the setting off, and only on gives it.
func TestAConnectionWithoutTheOwnKeySettingGivesNoOwnRow(t *testing.T) {
	req.Covers(t, "LIC-010", "SEC-032")
	_, cp := private(t)
	plantHeldRule(t, cp, -10, "^ownchk_a$", "own", "open", "")
	fams := []string{"ownchk_a", "ownchk_free"}
	for name, sql := range map[string]string{
		"families ruled": store.RuledFamilies("$1::text[]"),
		"families held":  store.ShownFamilies("$1::text[]"),
		"rows": `select coalesce(array_agg(v.f order by v.f), '{}') from (
		   select x.f, 'open' display_class, case x.f when 'ownchk_a' then 'own' else 'public' end audience from unnest($1::text[]) x(f)) v where ` + store.RowRule("v"),
	} {
		for _, c := range []struct {
			setting string
			want    []string
		}{{"", fams[1:]}, {"off", fams[1:]}, {"on", fams}} {
			ctx := bounded(t)
			conn, err := pgx.Connect(ctx, cp.ReaderURL) // fresh: the setting was never set on it
			if err != nil {
				t.Fatal(err)
			}
			if c.setting != "" {
				if _, err := conn.Exec(ctx, "select set_config('viafrei_api.own_key', $1, false)", c.setting); err != nil {
					t.Fatal(err)
				}
			}
			var got []string
			err = conn.QueryRow(ctx, sql, fams).Scan(&got)
			_ = conn.Close(ctx)
			slices.Sort(got)
			if err != nil || !slices.Equal(got, c.want) {
				t.Errorf("%s, setting %q: %v, %v; want %v", name, c.setting, got, err, c.want)
			}
		}
	}
}

// Every path a read takes to the database states whose key it reads for: a
// request's, a keeper's, a status read's and a rare read's own pool, under a
// savepoint too; and nothing of an own key's read stays on the connection.
func TestEveryPathOfAReadStatesTheKey(t *testing.T) {
	req.Covers(t, "LIC-010", "SEC-032")
	// one connection a pool, so an own key's read and the next one share it;
	// a key then holds one permit and nothing is reserved
	st := openStore(t, bounded(t), "VFAPI_TIERS_CRITICAL_RESERVED=0", "VFAPI_TIERS_PER_KEY_INFLIGHT=1", "VFAPI_DB_POOL_MAX=2", "VFAPI_DB_KEEPER_POOL_MAX=1", "VFAPI_DB_STATUS_POOL_MAX=1", "VFAPI_DB_RARE_POOL_MAX=1")
	for name, path := range map[string]func(context.Context) context.Context{
		"request": func(ctx context.Context) context.Context { return ctx },
		"keeper":  store.OnKeeper, "status": store.OnStatus, "rare": store.OnRare,
	} {
		for _, c := range []struct {
			aud  access.Audience
			want string
		}{{access.AudienceOwn, "on"}, {access.AudiencePublic, "off"}, {access.AudienceOwn, "on"}, {"", "off"}} {
			ctx := path(bounded(t))
			if c.aud != "" {
				ctx = access.WithAudience(ctx, c.aud)
			}
			got, err := store.ReadValue(ctx, st, func(ctx context.Context, tx pgx.Tx) ([]string, error) {
				out := make([]string, 2)
				if err := tx.QueryRow(ctx, "select current_setting('viafrei_api.own_key')").Scan(&out[0]); err != nil {
					return nil, err
				}
				sp, err := tx.Begin(ctx)
				if err != nil {
					return nil, err
				}
				if err := sp.QueryRow(ctx, "select current_setting('viafrei_api.own_key')").Scan(&out[1]); err != nil {
					return nil, err
				}
				return out, sp.Rollback(ctx)
			})
			if err != nil || !slices.Equal(got, []string{c.want, c.want}) {
				t.Errorf("%s, audience %q: %v, %v; want %s", name, c.aud, got, err, c.want)
			}
		}
	}
}
