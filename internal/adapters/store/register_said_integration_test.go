//go:build integration

package store_test

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
)

// What only the log is told never costs an answer: when the read of the
// sources whose facts and register row differ fails, the register was read all
// the same, for the keeper and for a request that reads it itself.
func TestTheRegisterAnswersWhenItsDifferencesAreNotRead(t *testing.T) {
	const statement = "api_register_differences"
	for name, read := range map[string]func(*testing.T, *store.Store) error{
		"the keeper": func(t *testing.T, st *store.Store) error { return store.RefreshRegister(bounded(t), st) },
		"a request": func(t *testing.T, st *store.Store) error {
			rows, err := st.WithRegisterSnapshot(0, 0).Register(bounded(t))
			if err == nil && len(rows) == 0 {
				t.Error("no source")
			}
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			st, f := faulty(t)
			var log bytes.Buffer
			st.WithLogger(slog.New(slog.NewTextHandler(&log, nil)))
			f.armNamed(statement)
			if err := read(t, st); err != nil {
				t.Fatal(err)
			}
			if !f.hasFired() || !strings.Contains(log.String(), "state the same terms was not read") {
				t.Errorf("the failed read is not said (asked: %v): %s", f.hasFired(), log.String())
			}
		})
	}
}
