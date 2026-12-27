// Package provenance holds what every data answer carries about where its
// data comes from: the attribution of each contributing source family, its
// licence notes and how fresh it is.
package provenance

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
)

// Dataset names what one kind of answer reads: the families that hold its
// rows are the families such an answer consulted, which an empty answer
// credits (its notes included), as the platform's tools credit their own
// sources. A domain is wider: an empty fuel answer credits no charging
// family, a road lamp no road-weather family.
type Dataset string

// The datasets an answer's credit is narrowed to.
const (
	DatasetFuel         Dataset = "fuel"
	DatasetZones        Dataset = "zones"
	DatasetLorry        Dataset = "lorry"
	DatasetSpeedCameras Dataset = "speed_cameras"
	DatasetWarnings     Dataset = "warnings"
	DatasetAlerts       Dataset = "alerts"
	DatasetSharing      Dataset = "sharing"
	DatasetRoadEvents   Dataset = "events"
)

// NoteKind is the kind of a licence note.
type NoteKind string

// The kinds of licence note: a condition the data may only be used under,
// the purpose it may only be used for, and the credit line that replaces the
// family's own where an answer shows a translated text of it (Translated),
// which is never shown as a note. A statement is no term of the licence but
// what the source says of its own data (answers.Statement); answers show it
// with the conditions.
const (
	Condition        NoteKind = "condition"
	Purpose          NoteKind = "purpose"
	TranslatedCredit NoteKind = "translated_credit"
	Statement        NoteKind = "statement"
)

// MapNoteKind maps a stored note kind. A kind the service does not know is
// treated as a condition: an unknown note is shown, never dropped.
func MapNoteKind(raw string) NoteKind {
	switch k := NoteKind(raw); k {
	case Purpose, TranslatedCredit:
		return k
	}
	return Condition
}

// Note is one licence note, verbatim, with the language Text is in: the
// answer's, or the one the source states it in. A Statement also says the
// official key of the area it speaks of, empty when it is of none.
type Note struct {
	Kind NoteKind
	Text string
	Lang string
	Area string
}

// Family is one source family as an answer carries it.
type Family struct {
	Source access.Source
	// StaleAfter is the family's design threshold: older data is stale.
	StaleAfter time.Duration
	// NeverStale marks a family with no fixed interval (the read contract
	// gives it no threshold): it is never stale, and an answer shows the age
	// of its data only. StaleAfter is then unused.
	NeverStale bool
	// DataAsOf is the instant the family's data last changed, as the platform
	// status states it; nil when the family has published none. It does not
	// advance when the data is confirmed unchanged: ReadAt does, and
	// KnownCurrent is the later of the two.
	DataAsOf *time.Time
	// Version changes whenever the family's data changes; empty when the
	// family has published none. An answer's ETag is built from it.
	Version string
	Notes   []Note
	// ReadAt is when the family's data was last read and found current (a
	// new or a confirmed file); nil when it never was. A dated note states
	// its day (Filled).
	ReadAt *time.Time
	// FilledUntil is when a text Filled gave the family stops being true:
	// the next Europe/Berlin new year for a filled year; zero when nothing
	// was filled.
	FilledUntil time.Time
	// AnsweredLive marks a family whose live figures the answer carries
	// (a departure's realtime source, a recorded train board), whatever its
	// register threshold: meta.asOf is taken over such families (#305).
	AnsweredLive bool
	// Labels marks a family that only names, places or labels the rows
	// another family of the answer lists (a district's gazetteer, the
	// station register's name of a timetable station): it keeps its own
	// instant in meta.freshness and does not lower meta.asOf (#305).
	Labels bool
}

// Freshness is one entry of meta.freshness (ENV-003).
type Freshness struct {
	Family   string
	DataAsOf *time.Time
	AgeS     *int64
	// StaleAfterS is the threshold in seconds; nil for a family that is
	// never stale.
	StaleAfterS *int64
	Stale       bool
	// AnsweredLive is the family's Family.AnsweredLive.
	AnsweredLive bool
	// Labels is the family's Family.Labels.
	Labels bool
}

// KnownCurrent is the instant up to which the family's data is known
// current: its newest confirmation (ReadAt) when that is later than the
// instant of its last change (DataAsOf), as a confirmed unchanged copy is as
// current as a new one; nil when the family's data has never been known
// current. The platform judges a family's freshness by the same instant.
func (f Family) KnownCurrent() *time.Time {
	if f.ReadAt != nil && (f.DataAsOf == nil || f.ReadAt.After(*f.DataAsOf)) {
		return f.ReadAt
	}
	return f.DataAsOf
}

// Assess says how fresh the family is at now, by the instant its data is
// known current (KnownCurrent): data confirmed unchanged is not stale. A
// family with no instant is stale and has no age, unless it is never stale.
// Data dated after now has the age zero: the age is never negative.
func (f Family) Assess(now time.Time) Freshness {
	out := Freshness{Family: f.Source.Family, Stale: !f.NeverStale, AnsweredLive: f.AnsweredLive, Labels: f.Labels}
	if !f.NeverStale {
		s := int64(f.StaleAfter / time.Second)
		out.StaleAfterS = &s
	}
	known := f.KnownCurrent()
	if known == nil {
		return out
	}
	asOf := known.UTC()
	age := max(int64(now.Sub(asOf)/time.Second), 0)
	out.DataAsOf, out.AgeS = &asOf, &age
	out.Stale = out.StaleAfterS != nil && age > *out.StaleAfterS
	return out
}

// TurnsStale is the instant the family's data turns stale: once the age of
// its known-current instant passes the threshold's whole seconds. False for
// a family that is never stale or has no instant.
func (f Family) TurnsStale() (time.Time, bool) {
	known := f.KnownCurrent()
	if f.NeverStale || known == nil {
		return time.Time{}, false
	}
	return known.Add((f.StaleAfter/time.Second + 1) * time.Second), true
}

// LiveWithinS is the longest design threshold of a live family, in seconds,
// as the contract states it (ENV-004): three hours, a source read at least
// hourly (the platform's threshold is three of its cadences). A family with
// a longer threshold, or none, is a register: a load read daily or less
// often (a charger or station register, the timetable, OpenStreetMap),
// whose data is as current as its last load.
const LiveWithinS = 10800

// Live says whether the entry is of a live family (LiveWithinS), or of one
// whose live figures the answer carries (AnsweredLive): a source with no
// register threshold that the answer read live, such as DB's train boards,
// is no reference load (#305).
func (f Freshness) Live() bool {
	return f.AnsweredLive || (f.StaleAfterS != nil && *f.StaleAfterS <= LiveWithinS)
}

// MarkLabels sets Labels on the families named in labels that are not also
// named in listed (a family that lists rows of its own is no label); fams
// is changed in place and returned.
func MarkLabels(fams []Family, labels, listed []string) []Family {
	for i := range fams {
		if f := fams[i].Source.Family; slices.Contains(labels, f) && !slices.Contains(listed, f) {
			fams[i].Labels = true
		}
	}
	return fams
}

// MarkLive sets AnsweredLive on the families named in live; fams is changed
// in place and returned.
func MarkLive(fams []Family, live []string) []Family {
	for i := range fams {
		if slices.Contains(live, fams[i].Source.Family) {
			fams[i].AnsweredLive = true
		}
	}
	return fams
}

// AsOf is meta.asOf (ENV-004): the oldest instant among the entries of the
// live families, or, when none is live, among the entries of the families
// whose rows the answer lists (not Labels; all when every one labels), so
// a register's load date never stands for an answer that carries live
// data (#297), nor a label's for the rows it labels (#305); nil
// when there is no entry or one of those has no instant, since nothing is
// then known about the oldest. Each family's own instant stays in its
// entry. A source that publishes only changes counts by its last good
// read, not its last change (Family.KnownCurrent).
func AsOf(fs []Freshness) *time.Time {
	live := slices.DeleteFunc(slices.Clone(fs), func(f Freshness) bool { return !f.Live() })
	if len(live) == 0 {
		live = slices.DeleteFunc(slices.Clone(fs), func(f Freshness) bool { return f.Labels })
	}
	if len(live) == 0 {
		live = fs
	}
	var oldest *time.Time
	for _, f := range live {
		if f.DataAsOf == nil {
			return nil
		}
		if oldest == nil || f.DataAsOf.Before(*oldest) {
			oldest = f.DataAsOf
		}
	}
	return oldest
}

// Notes returns the distinct texts of one kind across the families, in the
// order the families and their notes are given.
func Notes(fams []Family, kind NoteKind) []string {
	out := []string{}
	for _, f := range fams {
		for _, n := range f.Notes {
			if n.Kind == kind && !slices.Contains(out, n.Text) {
				out = append(out, n.Text)
			}
		}
	}
	return out
}

// Translated returns the family as an answer that shows a translated text of
// it credits it: under its translated credit, and whether it holds one.
func (f Family) Translated() (Family, bool) {
	for _, n := range f.Notes {
		if n.Kind == TranslatedCredit {
			f.Source.AttributionText = n.Text
			return f, true
		}
	}
	return f, false
}

// editMark is a credit's word that the data was changed, as the register's
// lines state it in either language.
var editMark = regexp.MustCompile(`(?i)\b(?:bearbeitet|edited|Daten (?:ver|ge)ändert|data changed)\b`)

// waivesCredit reports whether the family's licence waives every condition,
// the statement of a change among them.
func (f Family) waivesCredit() bool {
	l := strings.ToLower(f.Source.Licence)
	return strings.HasPrefix(l, "cc0") || strings.HasPrefix(l, "dl-de/zero")
}

// Edited returns the family as an answer that changed its data credits it, and
// whether it may: as it is when its licence waives the statement or its line
// makes it, else under its translated credit when that makes it.
func (f Family) Edited() (Family, bool) {
	if f.waivesCredit() || editMark.MatchString(f.Source.AttributionText) {
		return f, true
	}
	t, _ := f.Translated()
	return t, editMark.MatchString(t.Source.AttributionText)
}

// Without returns the family without its notes of kind. A family whose gated
// data an answer withholds keeps its credit but states no condition of that
// data: the condition goes with the data it conditions.
func (f Family) Without(kind NoteKind) Family {
	f.Notes = slices.DeleteFunc(slices.Clone(f.Notes), func(n Note) bool { return n.Kind == kind })
	return f
}

// AnyStale reports whether any entry is stale.
func AnyStale(fs []Freshness) bool {
	return slices.ContainsFunc(fs, func(f Freshness) bool { return f.Stale })
}

// versionsKey is the context key of the versions an answer is tagged with.
type versionsKey struct{}

// WithVersions is ctx carrying vs, the versions read before the operation
// it runs, which its answer is tagged with: no read made for it may answer
// data older than vs (the answer cache's order, read the versions first).
func WithVersions(ctx context.Context, vs Versions) context.Context {
	return context.WithValue(ctx, versionsKey{}, vs)
}

// VersionsIn is the versions ctx carries (WithVersions), and whether it
// carries any.
func VersionsIn(ctx context.Context) (Versions, bool) {
	vs, ok := ctx.Value(versionsKey{}).(Versions)
	return vs, ok
}

// Versions is one read of what an answer's validity rests on: the version of
// every source family's data and a fingerprint of the licence register (each
// family's terms, attribution, licence, publisher and notes). An answer read
// under one Versions is current while a later read finds the same family
// versions and the same fingerprint.
type Versions struct {
	Families map[string]string
	Register string
	// Confirmations is, by family with a freshness row, the version of its
	// newest confirmation (the instant, the interval and whether its updates
	// are paused). Only an answer that judges a family by its confirmation
	// (the road lamp's sight) rests on it.
	Confirmations map[string]string
	// Statuses is, by family with a freshness row, how many status rows it
	// has and the interval of its own (count@seconds; the seconds are empty
	// for a family read from another's row). With Families and
	// Confirmations it is the family's whole data status as of this read,
	// so a read made for an answer tagged with these versions takes its
	// data status from them and is never older or newer than its tag. It is
	// no part of an answer's validity and is never compared.
	Statuses map[string]string
	// LampReference is a fingerprint of the reference rows the road lamp
	// judges its sight by: which families cover each state's traffic
	// messages, and the state of each junction.
	LampReference string
	// RulesReference is a fingerprint of the curated rule rows (every topic
	// and every rule): a rules answer rests on them, and they carry no
	// freshness version of their own.
	RulesReference string
}

// Unconditioned is fams without their condition notes: an answer that states
// no row names the families it consulted, but carries none of their
// conditions, as the platform's answers carry a register's condition only
// beside the rows it governs. The input is not changed.
func Unconditioned(fams []Family) []Family {
	out := make([]Family, len(fams))
	for i, f := range fams {
		f.Notes = slices.DeleteFunc(slices.Clone(f.Notes), func(n Note) bool { return n.Kind == Condition })
		out[i] = f
	}
	return out
}
