package features

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// idOf is a request id the transport would carry: the test's own.
func idOf(context.Context) string { return "req-105" }

// cancelling is translating with a logger into logs and the request id.
func cancelling(c *cacheFake, f TranslationFill, logs *bytes.Buffer) *Service {
	s := translating(c, f).WithLogger(slog.New(slog.NewJSONHandler(logs, nil)))
	s.set.RequestID = idOf
	return s
}

// #105 E1: a request whose caller went away (its context cancelled) hands
// none of its sentences to the fill, so none is counted shown pending, and
// its failed cache read is logged at WARN as what it is, with the request
// id; a read that ran out of time keeps today's line and fill; a read that
// answered fills what is missing.
func TestATranslationReadIsClassifiedByItsCause(t *testing.T) {
	fr := WithMessageLanguage(context.Background(), "fr")
	situation := func() []roads.Situation {
		return []roads.Situation{{Family: "traffic_kassel", Description: text("Achtung, Tiere am Rastplatz.")}}
	}

	// cancelled: no job, a pending answer, the line translation_read_cancelled
	var logs bytes.Buffer
	f := &fillFake{}
	gone, leave := context.WithCancel(fr)
	leave()
	items := situation()
	cancelling(&cacheFake{err: context.Canceled}, f, &logs).translateSituations(gone, items, "")
	line := logs.String()
	if r := items[0].Translation; r == nil || r.State != translation.Pending || len(f.jobs) != 0 ||
		!strings.Contains(line, `"level":"WARN"`) || !strings.Contains(line, `"kind":"translation_read_cancelled"`) ||
		!strings.Contains(line, `"requestId":"req-105"`) || strings.Contains(line, "translation_read_failed") {
		t.Errorf("cancelled: %+v jobs %+v log %s", items[0].Translation, f.jobs, line)
	}

	// cancelled, though the read answered: still nothing handed to the fill
	logs.Reset()
	f = &fillFake{}
	items = situation()
	cancelling(&cacheFake{}, f, &logs).translateSituations(gone, items, "")
	if r := items[0].Translation; r == nil || r.State != translation.Pending || len(f.jobs) != 0 || logs.Len() != 0 {
		t.Errorf("cancelled, read answered: %+v jobs %+v log %s", items[0].Translation, f.jobs, logs.String())
	}

	// deadline: today's line, with the request id, and the fill asked
	logs.Reset()
	f = &fillFake{}
	past, stop := context.WithDeadline(fr, time.Unix(0, 0))
	defer stop()
	items = situation()
	cancelling(&cacheFake{err: context.DeadlineExceeded}, f, &logs).translateSituations(past, items, "")
	line = logs.String()
	if r := items[0].Translation; r == nil || r.State != translation.Pending || len(f.jobs) == 0 ||
		!strings.Contains(line, `"level":"WARN"`) || !strings.Contains(line, `"kind":"translation_read_failed"`) ||
		!strings.Contains(line, `"requestId":"req-105"`) || strings.Contains(line, "cancelled") {
		t.Errorf("deadline: %+v jobs %+v log %s", items[0].Translation, f.jobs, line)
	}

	// ok: no line, the missing sentence handed to the fill
	logs.Reset()
	f = &fillFake{}
	items = situation()
	cancelling(&cacheFake{}, f, &logs).translateSituations(fr, items, "")
	if r := items[0].Translation; r == nil || r.State != translation.Pending || len(f.jobs) == 0 || logs.Len() != 0 {
		t.Errorf("ok: %+v jobs %+v log %s", items[0].Translation, f.jobs, logs.String())
	}
}

// #105: a street read whose caller went away is logged as cancelled with the
// request id, one that failed otherwise keeps its line, now with the id.
func TestAStreetReadIsClassifiedByItsCause(t *testing.T) {
	at := &geo.Point{Lon: 9.1, Lat: 48.7}
	msgs := func() *roads.Messages {
		return &roads.Messages{Items: []roads.AlongMessage{{Family: "traffic_kassel", Author: "traffic_kassel", StreetAt: at, Detail: text("Gesperrt am Rosenhang.")}}}
	}
	en := WithMessageLanguage(context.Background(), "en")
	gone, leave := context.WithCancel(en)
	leave()
	var logs bytes.Buffer
	cancelling(&cacheFake{streetErr: context.Canceled}, &fillFake{}, &logs).translateAlong(gone, msgs(), nil)
	line := logs.String()
	if !strings.Contains(line, `"kind":"translation_street_read_cancelled"`) || !strings.Contains(line, `"requestId":"req-105"`) ||
		!strings.Contains(line, `"level":"WARN"`) || strings.Contains(line, "translation_street_read_failed") {
		t.Errorf("cancelled street read: %s", line)
	}
	logs.Reset()
	cancelling(&cacheFake{streetErr: errors.New("down")}, &fillFake{}, &logs).translateAlong(en, msgs(), nil)
	line = logs.String()
	if !strings.Contains(line, `"kind":"translation_street_read_failed"`) || !strings.Contains(line, `"requestId":"req-105"`) ||
		strings.Contains(line, "cancelled") {
		t.Errorf("failed street read: %s", line)
	}
}

// Without Settings.RequestID the line carries an empty id, never a panic.
func TestRequestIDWithoutTheTransportIsEmpty(t *testing.T) {
	if id := translating(nil, nil).requestID(context.Background()); id != "" {
		t.Fatalf("id %q", id)
	}
}
