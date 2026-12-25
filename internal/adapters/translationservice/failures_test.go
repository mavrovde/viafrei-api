package translationservice

import (
	"context"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// A point that is no number cannot be written down, and an answer that breaks
// off is none: both are failures with their reason.
func TestACallThatCannotBeSentOrReadToItsEnd(t *testing.T) {
	s, st, _, _ := service(t, testSettings)
	nowhere := asked("done")
	nowhere[0].At = &translation.Point{Lat: math.NaN(), Lon: 9.9}
	if _, err := s.Translate(context.Background(), "en", nowhere, 0); err == nil || !strings.Contains(err.Error(), "malformed") || st.calls() != 0 {
		t.Errorf("a point that is no number: %v, %d calls", err, st.calls())
	}
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "1000")
		_, _ = io.WriteString(w, `{"texts":[`)
	}))
	t.Cleanup(broken.Close)
	s = New(broken.URL, testSettings, nil, time.Now, slog.New(slog.DiscardHandler))
	if _, err := s.Translate(context.Background(), "en", asked("done"), 0); err == nil || !strings.Contains(err.Error(), "unreachable") {
		t.Errorf("an answer that breaks off: %v", err)
	}
}

// The API's own shutdown ends an asking for landings: that is no failure of
// the service, so nothing is logged and nothing lands.
func TestAnAskingForLandingsEndedByTheShutdown(t *testing.T) {
	s, _, _, log := service(t, testSettings)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	mark := s.Mark()
	if s.Poll(ctx); log.Len() != 0 || s.Mark() != mark {
		t.Errorf("%s", log)
	}
}
