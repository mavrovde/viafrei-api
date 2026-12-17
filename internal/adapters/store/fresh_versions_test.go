package store

import (
	"reflect"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// statusVersions is one versions read of the families a (own interval 60),
// b (read from another's row: no interval of its own), c (no status row)
// and d (two status rows).
func statusVersions() provenance.Versions {
	return provenance.Versions{
		Families:      map[string]string{"a": "1797507466@1797507465.93", "b": "0@", "d": "5@5"},
		Confirmations: map[string]string{"a": "1797507465.930000@60@false", "b": "@@false", "d": "5@60@false"},
		Statuses:      map[string]string{"a": "1@60", "b": "1@", "d": "2@60"},
	}
}

// #339: the data status of a family the versions hold whole is answered
// from them, as api_provenance_fresh reads it in the same snapshot (the
// instants as pgx scans them, the interval of the family's own row); a
// family with no status row is the statement's row of nulls; a family with
// two rows, and every family of a read with no status shapes, is read.
func TestTheDataStatusIsAnsweredFromTheVersionsItIsTaggedWith(t *testing.T) {
	out := map[string][]freshRow{}
	miss := fromVersions([]string{"a", "b", "c", "d", "a", "d"}, statusVersions(), out)
	if !reflect.DeepEqual(miss, []string{"d"}) {
		t.Fatalf("missed %v, want [d]", miss)
	}
	asOf, readAt := time.Unix(1797507465, 930_000_000), time.Unix(1797507465, 930_000_000)
	sixty := int64(60)
	want := map[string][]freshRow{
		"a": {{cadence: &sixty, asOf: &asOf, readAt: &readAt, version: "1797507466@1797507465.93", confirmation: "1797507465.930000@60@false"}},
		"b": {{version: "0@", confirmation: "@@false"}},
		"c": {{}},
	}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("answered %+v\nwant %+v", out, want)
	}
	if got := fromVersions([]string{"a", "c"}, provenance.Versions{Families: map[string]string{}}, map[string][]freshRow{}); !reflect.DeepEqual(got, []string{"a", "c"}) {
		t.Fatalf("a read with no status shapes answered %v missed", got)
	}
}

// A family whose versions are not whole, or do not parse, is read.
func TestAFamilyTheVersionsDoNotHoldWholeIsRead(t *testing.T) {
	for name, edit := range map[string]func(*provenance.Versions){
		"no data version":         func(vs *provenance.Versions) { delete(vs.Families, "a") },
		"no confirmation":         func(vs *provenance.Versions) { delete(vs.Confirmations, "a") },
		"a version with no shape": func(vs *provenance.Versions) { delete(vs.Statuses, "a"); delete(vs.Confirmations, "a") },
		"a bad data instant":      func(vs *provenance.Versions) { vs.Families["a"] = "1@-5" },
		"a bad confirmation":      func(vs *provenance.Versions) { vs.Confirmations["a"] = "Infinity@60@false" },
		"a bad interval":          func(vs *provenance.Versions) { vs.Statuses["a"] = "1@x" },
	} {
		vs := statusVersions()
		edit(&vs)
		if _, ok := statusFrom(vs, "a"); ok {
			t.Errorf("%s: answered from the versions", name)
		}
	}
}

// epochTime reads PostgreSQL's epoch text to the microsecond, as pgx scans
// the timestamptz, and refuses any other text.
func TestEpochTimeReadsTheEpochText(t *testing.T) {
	for in, want := range map[string]time.Time{
		"1797507465":        time.Unix(1797507465, 0),
		"1797507465.000000": time.Unix(1797507465, 0),
		"1797507465.5":      time.Unix(1797507465, 500_000_000),
		"1797507465.000001": time.Unix(1797507465, 1_000),
		"0.123456789":       time.Unix(0, 123_456_789),
	} {
		got, ok := epochTime(in)
		if !ok || got == nil || !got.Equal(want) || got.Location() != want.Location() {
			t.Errorf("%q: %v %v, want %v", in, got, ok, want)
		}
	}
	if got, ok := epochTime(""); !ok || got != nil {
		t.Errorf("empty: %v %v, want nil", got, ok)
	}
	for _, in := range []string{".5", "-1.5", "1e9", "1.1234567890", "Infinity", "99999999999999999999"} {
		if _, ok := epochTime(in); ok {
			t.Errorf("%q read", in)
		}
	}
}

// The newest versions read answers a read no answer is tagged for while it
// is younger than db.provenance_status_ttl; an older read noted later does
// not replace it; with ttl 0 none answers.
func TestTheNewestVersionsReadAnswersForTheInterval(t *testing.T) {
	at := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	h := newFreshHeld(2 * time.Second)
	if _, ok := h.latest(at); ok {
		t.Fatal("answered before any read")
	}
	first, older := statusVersions(), provenance.Versions{Register: "older"}
	h.noteVersions(first, at)
	h.noteVersions(older, at.Add(-time.Second))
	if vs, ok := h.latest(at.Add(1999 * time.Millisecond)); !ok || !reflect.DeepEqual(vs, first) {
		t.Fatalf("within the interval: %+v %v", vs, ok)
	}
	if _, ok := h.latest(at.Add(2 * time.Second)); ok {
		t.Fatal("answered at the interval")
	}
	off := newFreshHeld(0)
	off.noteVersions(first, at)
	if _, ok := off.latest(at); ok {
		t.Fatal("answered with ttl 0")
	}
}
