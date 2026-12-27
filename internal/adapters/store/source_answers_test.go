package store

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// Only a column the database does not have means that the answers are
// missing there; every other error stays what it is.
func TestOnlyAMissingColumnIsAMissingAnswer(t *testing.T) {
	for _, err := range []error{errors.New("connection lost"), &pgconn.PgError{Code: "57014"}} {
		if got := answersMissing(err); !errors.Is(got, err) || errors.Is(got, ErrAnswersMissing) {
			t.Errorf("%v became %v", err, got)
		}
	}
	if missing := error(&pgconn.PgError{Code: "42703"}); !errors.Is(answersMissing(missing), ErrAnswersMissing) || !errors.Is(answersMissing(missing), missing) {
		t.Error("a missing column is not told as one")
	}
}
