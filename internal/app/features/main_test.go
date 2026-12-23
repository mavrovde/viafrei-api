package features_test

import (
	"os"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// TestMain answers by the seeded sources, as a process that has read its
// register.
func TestMain(m *testing.M) {
	answerseed.Use()
	os.Exit(m.Run())
}
