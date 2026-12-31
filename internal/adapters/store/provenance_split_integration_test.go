//go:build integration

package store_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// The provenance read under db.provenance_snapshot_ttl: the register's half
// kept per language, the data status read on every read.

const (
	oneStatement = "VFAPI_DB_PROVENANCE_SNAPSHOT_TTL=0s"
	splitRead    = "VFAPI_DB_PROVENANCE_SNAPSHOT_TTL=10s"
)

// storeWith opens a store over the database the reader url names, under
// the settings env adds.
// gatherNone has a store follow each change of the register at once: a test
// makes several in a row.
const gatherNone = "VFAPI_DB_REGISTER_GATHER=0s"

func storeWith(t *testing.T, url string, env ...string) *store.Store {
	t.Helper()
	cfg, err := config.Load(config.Options{Environ: append([]string{"VFAPI_DB_URL=" + url, gatherNone}, env...), RequireSecrets: true})
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(bounded(t), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	return st
}

// registerFamilies is every family the register of st publishes.
func registerFamilies(t *testing.T, st *store.Store) []string {
	t.Helper()
	reg, err := st.Register(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, r := range reg {
		all = append(all, r.Family)
	}
	if len(all) < 3 {
		t.Fatalf("seed holds %d families", len(all))
	}
	return all
}

// The split read answers every family set, in every language, with the
// rows of the one statement: the same attribution, notes, stale bound,
// data instant, confirmation and version, for a read of its own and for a
// request's shared read.
func TestTheSplitProvenanceReadAnswersAsTheOneStatement(t *testing.T) {
	req.Covers(t, "ENV-003", "FR-PLACE-009")
	one, split := storeWith(t, db.ReaderURL, oneStatement), storeWith(t, db.ReaderURL, splitRead)
	all := registerFamilies(t, one)
	// Each language is a test of its own: the three together read 72
	// times, near the bound one test may take (TST-012).
	compared := 0
	for _, lang := range []string{"de", "en", "xx"} {
		t.Run(lang, func(t *testing.T) {
			for _, fams := range [][]string{all, all[:1], {all[2], all[0]}, {all[0], all[0]}, {"nope"}, nil} {
				// Each case has a request's bound of its own: one bound over
				// all of them timed the run, not a read.
				ctx := bounded(t)
				want, err := one.Provenance(ctx, fams, lang)
				if err != nil {
					t.Fatal(err)
				}
				for _, c := range []context.Context{ctx, provenance.WithShared(ctx)} {
					got, err := split.Provenance(c, fams, lang)
					if err != nil || !reflect.DeepEqual(got, want) {
						t.Errorf("%s %v: split %+v %v\none %+v", lang, fams, got, err, want)
					}
				}
				// The one statement's shared read, every family unfiltered, is
				// its own read too.
				if got, err := one.Provenance(provenance.WithShared(ctx), fams, lang); err != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("%s %v: one shared %+v %v\none %+v", lang, fams, got, err, want)
				}
				compared += len(want)
			}
		})
	}
	if compared < 2*len(all) {
		t.Fatalf("compared %d rows: the seed answers too few", compared)
	}
	ended, cancel := context.WithCancel(bounded(t))
	cancel()
	if _, err := split.Provenance(ended, all, "de"); err == nil {
		t.Fatal("an ended request read")
	}
}

// Within the snapshot's lifetime a provenance read runs the data status
// statement alone: the register's statement runs once per language, the one
// statement never. The one statement's store runs it on every read.
func TestTheSplitProvenanceReadRunsTheRegisterOncePerSnapshot(t *testing.T) {
	req.Covers(t, "ENV-003")
	all := registerFamilies(t, seeded(t))
	fams := all[:3]
	const reads = 10
	type count struct{ provenance, static, fresh, statements int }
	measure := func(env string) count {
		st, f := faultyOn(t, db.ReaderURL, env)
		var c count
		for _, name := range []string{"api_provenance_static", "api_provenance", "api_provenance_fresh", ""} {
			if name == "" {
				f.arm(-1)
			} else {
				f.armNamedAt(name, 0)
			}
			for range reads {
				if _, err := st.Provenance(bounded(t), fams, "de"); err != nil {
					t.Fatal(err)
				}
			}
			switch name {
			case "api_provenance":
				c.provenance = f.runsOf()
			case "api_provenance_static":
				c.static = f.runsOf()
			case "api_provenance_fresh":
				c.fresh = f.runsOf()
			default:
				c.statements = f.counted()
			}
			f.arm(0)
		}
		return c
	}
	before, after := measure(oneStatement), measure(splitRead)
	t.Logf("%d provenance reads: one statement %+v; split %+v", reads, before, after)
	if before.provenance != reads || before.static != 0 || before.fresh != 0 {
		t.Errorf("the one statement's store ran %+v", before)
	}
	// The first of the four rounds read the register; the rest answer from
	// that read.
	if after.provenance != 0 || after.static != 1 || after.fresh != reads {
		t.Errorf("the split store ran %+v", after)
	}
	// The parity set reads one setting beside each statement it compares
	// with a view statement (EnableParity), which only the one statement
	// has: there the totals differ by that read.
	if !store.ParityOn() && after.statements != before.statements {
		t.Errorf("a read sends %d statements split, %d as one", after.statements, before.statements)
	}
}

// privateWith is a store on a private copy of the package's database
// under the settings env adds, its owner connection and the copy.
func privateWith(t *testing.T, env ...string) (*store.Store, *pgtest.DB) {
	t.Helper()
	_, cp := private(t)
	return storeWith(t, cp.ReaderURL, env...), cp
}

// provenanceBeside is a private copy of the database with a family that has
// notes in English and a data status row of its own, a store that reads the
// split and one that reads the statement whole.
type provenanceBeside struct {
	cp         *pgtest.DB
	split, one *store.Store
	fam        string
}

func besideProvenance(t *testing.T) provenanceBeside {
	t.Helper()
	split, cp := privateWith(t, splitRead)
	p := provenanceBeside{cp: cp, split: split, one: storeWith(t, cp.ReaderURL, oneStatement)}
	ownerOf(t, cp, `select s.source_ref from public.contract_sources s
  join public.source_register_notes n on n.source_id = s.register_id and n.lang = 'en'
  join control.data_status x on x.key = s.source_ref and x.last_changed_at is not null
 where exists (select from control.feed_state f where f.key = s.source_ref and f.last_changed_at is not null)
 order by s.source_ref limit 1`, &p.fam)
	return p
}

// halves is the split read of the family.
func (p provenanceBeside) halves(t *testing.T, ctx context.Context) provenance.Family {
	t.Helper()
	got, err := p.split.Provenance(ctx, []string{p.fam}, "en")
	if err != nil || len(got) != 1 {
		t.Fatalf("%s: %+v %v", p.fam, got, err)
	}
	return got[0]
}

// both are the two reads of one state of the rows, side by side: nothing is
// written between them, and the statement is the longest wait of the tests.
func (p provenanceBeside) both(t *testing.T, ctx context.Context) (halves, whole provenance.Family) {
	t.Helper()
	done := make(chan struct{})
	var got []provenance.Family
	var err error
	go func() { defer close(done); got, err = p.one.Provenance(ctx, []string{p.fam}, "en") }()
	split, splitErr := p.split.Provenance(ctx, []string{p.fam}, "en")
	<-done
	if err != nil || splitErr != nil || len(got) != 1 || len(split) != 1 {
		t.Fatalf("%s: split %+v %v, one %+v %v", p.fam, split, splitErr, got, err)
	}
	return split[0], got[0]
}

// note adds words to the family's register notes.
func (p provenanceBeside) note(t *testing.T, words string) {
	t.Helper()
	ownerExec(t, p.cp, `update public.source_register_notes n set body = n.body || ' (`+words+`)' from public.contract_sources s
 where n.source_id = s.register_id and s.source_ref = '`+p.fam+`'`)
}

// The data status is read on every read, so a change of a family's data,
// confirmation or interval reaches the next answer.
func TestTheSplitProvenanceReadsTheDataStatusLive(t *testing.T) {
	req.Covers(t, "ENV-003")
	p, ctx := besideProvenance(t), bounded(t)
	first, want := p.both(t, ctx)
	if !reflect.DeepEqual(first, want) {
		t.Fatalf("before any change: split %+v, one %+v", first, want)
	}
	// The family's data state (the status view's ledger) changed and
	// confirmed again.
	ownerExec(t, p.cp, `update control.feed_state set last_changed_at = last_changed_at - interval '1 hour',
  last_success_at = coalesce(last_success_at, now()) - interval '1 minute' where key = '`+p.fam+`'`)
	live, want := p.both(t, ctx)
	if !reflect.DeepEqual(live, want) || reflect.DeepEqual(live.DataAsOf, first.DataAsOf) || live.Version == first.Version {
		t.Fatalf("the data status changed: split %+v, one %+v, before %+v", live, want, first)
	}
}

// A change of a family's register rows reaches answers once the snapshot is
// db.provenance_snapshot_ttl old: the keeper renews it off the request path,
// and past db.provenance_stale_for without a renewal a request reads it. Each
// way is a subtest over the same copy, each read with a bound of its own.
func TestTheSplitProvenanceReadsTheRegisterPerSnapshot(t *testing.T) {
	req.Covers(t, "ENV-003")
	p := besideProvenance(t)
	var changed provenance.Family
	t.Run("the keeper renews it", func(t *testing.T) {
		first := p.halves(t, bounded(t))
		p.note(t, "changed")
		var kept provenance.Family
		if kept, changed = p.both(t, bounded(t)); !reflect.DeepEqual(kept, first) {
			t.Errorf("within the snapshot's lifetime: %+v, want the kept notes %+v", kept, first)
		}
		if reflect.DeepEqual(changed.Notes, first.Notes) {
			t.Fatal("the note did not change")
		}
		// The keeper's first step is at once.
		keep, stop := context.WithCancel(lapped(t))
		defer stop()
		ended := make(chan struct{})
		go func() { p.split.KeepProvenance(keep); close(ended) }()
		for end := time.Now().Add(5 * time.Second); !reflect.DeepEqual(p.halves(t, bounded(t)), changed); {
			if time.Now().After(end) {
				t.Fatalf("the keeper did not renew: %+v, want %+v", p.halves(t, bounded(t)), changed)
			}
			time.Sleep(10 * time.Millisecond)
		}
		stop()
		<-ended
	})
	t.Run("a stale one is read by the request", func(t *testing.T) {
		p.note(t, "again")
		_, staleFor := p.split.ProvenanceSnapshot()
		store.AgeProvenanceSnapshots(p.split, staleFor)
		if renewed, want := p.both(t, bounded(t)); !reflect.DeepEqual(renewed, want) || reflect.DeepEqual(renewed.Notes, changed.Notes) {
			t.Errorf("once the snapshot is stale: %+v, want %+v", renewed, want)
		}
	})
}

// A language is its own snapshot, read on its first ask: with English held,
// German answers its own notes, those the one statement answers.
func TestEveryLanguageIsAProvenanceSnapshotOfItsOwn(t *testing.T) {
	req.Covers(t, "ENV-003")
	fams := registerFamilies(t, seeded(t))
	split, one := storeWith(t, db.ReaderURL, splitRead), storeWith(t, db.ReaderURL, oneStatement)
	ctx := bounded(t)
	en, err := split.Provenance(ctx, fams, "en")
	if err != nil {
		t.Fatal(err)
	}
	de, err := split.Provenance(ctx, fams, "de")
	if want, wantErr := one.Provenance(ctx, fams, "de"); err != nil || wantErr != nil || !reflect.DeepEqual(de, want) || reflect.DeepEqual(de, en) {
		t.Errorf("German: %+v %v, want %+v %v, English %+v", de, err, want, wantErr, en)
	}
}

// A failed statement of either half fails the read; a failed register read
// is not kept, so the next read reads it again.
func TestAFailedHalfFailsTheSplitProvenanceRead(t *testing.T) {
	req.Covers(t, "ENV-003")
	fams := registerFamilies(t, seeded(t))[:2]
	st, f := faultyOn(t, db.ReaderURL, splitRead)
	for _, name := range []string{"api_provenance_static", "api_provenance_fresh"} {
		f.armNamed(name)
		_, err := st.Provenance(bounded(t), fams, "en")
		fired := f.hasFired()
		f.arm(0)
		if !fired || err == nil {
			t.Errorf("%s failed (%v) and the read answered %v", name, fired, err)
		}
		if got, err := st.Provenance(bounded(t), fams, "en"); err != nil || len(got) != 2 {
			t.Errorf("after %s failed: %+v %v", name, got, err)
		}
	}
	// A request tagged with versions that do not hold its families' status
	// reads it, and fails with that read.
	f.armNamed("api_provenance_fresh")
	_, err := st.Provenance(provenance.WithVersions(bounded(t), provenance.Versions{}), fams, "en")
	fired := f.hasFired()
	f.arm(0)
	if !fired || err == nil {
		t.Errorf("a tagged request's status read failed (%v) and the read answered %v", fired, err)
	}
	// A failed renewal fails the keeper's step; the kept snapshot answers.
	// The register half is read again only once its probe moves or the
	// last read is db.reference_versions_ttl old: here it is due at once.
	st.WithReferenceVersions(time.Nanosecond)
	for _, name := range []string{"api_provenance_static_probe", "api_provenance_static"} {
		f.armNamed(name)
		err := store.RenewProvenance(bounded(t), st)
		fired := f.hasFired()
		f.arm(0)
		if !fired || err == nil {
			t.Errorf("the renewal's %s failed (%v) and it answered %v", name, fired, err)
		}
		if got, err := st.Provenance(bounded(t), fams, "en"); err != nil || len(got) != 2 {
			t.Errorf("after a failed %s: %+v %v", name, got, err)
		}
	}
}

// With db.provenance_status_ttl on, a request tagged with versions that do
// not hold its families' status reads the status through the held reads,
// and fails with that read; nothing failed is held, so the next read answers.
func TestATaggedStatusReadFailsWithItsHeldRead(t *testing.T) {
	req.Covers(t, "ENV-003")
	fams := registerFamilies(t, seeded(t))[:2]
	st, f := faultyOn(t, db.ReaderURL, splitRead, "VFAPI_DB_PROVENANCE_STATUS_TTL=10s")
	tagged := func() context.Context { return provenance.WithVersions(bounded(t), provenance.Versions{}) }
	f.armNamed("api_provenance_fresh")
	_, err := st.Provenance(tagged(), fams, "en")
	fired := f.hasFired()
	f.arm(0)
	if !fired || err == nil {
		t.Errorf("a tagged request's held status read failed (%v) and the read answered %v", fired, err)
	}
	if got, err := st.Provenance(tagged(), fams, "en"); err != nil || len(got) != 2 {
		t.Errorf("after the held status read failed: %+v %v", got, err)
	}
}

// The register half of a language is read again only when the probe of the
// rows it is read from moves, or once db.reference_versions_ttl is over
// (readRegister's rule): a note, a licence text and a register row changed
// are each read at the next renewal, and the split read answers the one
// statement's rows; with the probe unchanged the last read answers, even
// while the register's view could not be read; past the TTL that read is
// due and fails; a probe that cannot be read fails the renewal.
func TestTheRegisterHalfIsReadAgainOnlyWhenItsRowsMove(t *testing.T) {
	req.Covers(t, "ENV-003")
	split, cp := privateWith(t, splitRead)
	split.WithReferenceVersions(5 * time.Minute)
	one := storeWith(t, cp.ReaderURL, oneStatement)
	var fam, reg, licence string
	ownerOf(t, cp, `select s.source_ref, s.register_id, s.licence_code from public.contract_sources s
  join public.source_register_notes n on n.source_id = s.register_id and n.lang = 'en'
  join public.source_register g on g.source_id = s.register_id
 where s.publisher_name is not null and s.licence_code !~* '^pending'
   and not coalesce((select k.excluded from public.contract_source_rules k where s.source_ref ~ k.pattern order by k.priority limit 1), false)
 order by s.source_ref limit 1`, &fam, &reg, &licence)
	read := func(st *store.Store) provenance.Family {
		t.Helper()
		got, err := st.Provenance(bounded(t), []string{fam}, "en")
		if err != nil || len(got) != 1 {
			t.Fatalf("%s: %+v %v", fam, got, err)
		}
		return got[0]
	}
	renew := func() error {
		t.Helper()
		return store.RenewProvenance(bounded(t), split)
	}
	last := read(split)
	for _, change := range []string{
		`update public.source_register_notes set body = body || ' (changed)' where source_id = '` + reg + `'`,
		`insert into public.licence_texts (licence_label, url, url_kind) values ('` + licence + `', 'https://licence.example/changed', 'licence_text')
		 on conflict (licence_label) do update set url = excluded.url || '/again'`,
		`update public.source_register set attribution_text = coalesce(attribution_text, '') || ' (changed)' where source_id = '` + reg + `'`,
	} {
		ownerExec(t, cp, change)
		if err := renew(); err != nil {
			t.Fatalf("%s: renewal %v", change, err)
		}
		got, want := read(split), read(one)
		if !reflect.DeepEqual(got, want) || reflect.DeepEqual(got, last) {
			t.Fatalf("%s: split %+v, one %+v, before %+v", change, got, want, last)
		}
		last = got
	}
	revoke(t, cp, "contract_sources")
	if err := renew(); err != nil {
		t.Fatalf("with the probe unchanged the renewal read: %v", err)
	}
	if kept := read(split); !reflect.DeepEqual(kept, last) {
		t.Fatalf("with the probe unchanged: %+v, want the kept %+v", kept, last)
	}
	split.WithReferenceVersions(time.Nanosecond)
	if err := renew(); err == nil {
		t.Fatal("a due renewal that cannot read the register succeeded")
	}
	ownerExec(t, cp, `grant select on public.contract_sources to api_reader`)
	split.WithReferenceVersions(5 * time.Minute)
	revoke(t, cp, "source_register_notes")
	if err := renew(); err == nil {
		t.Fatal("a renewal whose probe cannot be read succeeded")
	}
}

// TestTheDataStatusIsTheOneOfTheVersionsItIsTaggedWith (#339): a provenance
// read for an answer tagged with a versions read answers the data status of
// that read, however old, and reads none (the answer cache reads the
// versions first, so no answer is tagged with versions newer or older than
// its data); once the family's status changed, an answer tagged with the
// versions read since answers the new status at once. A read no answer is
// tagged for answers the newest versions read within
// db.provenance_status_ttl, and reads the status once it is older.
func TestTheDataStatusIsTheOneOfTheVersionsItIsTaggedWith(t *testing.T) {
	req.Covers(t, "ENV-003")
	kept, cp := privateWith(t, "VFAPI_DB_PROVENANCE_STATUS_TTL=10s")
	live := storeWith(t, cp.ReaderURL, "VFAPI_DB_PROVENANCE_STATUS_TTL=0s")
	var fam string
	ownerOf(t, cp, `select s.source_ref from public.contract_sources s
  join control.data_status x on x.key = s.source_ref and x.last_changed_at is not null
 where exists (select from control.feed_state f where f.key = s.source_ref and f.last_changed_at is not null)
 order by s.source_ref limit 1`, &fam)
	tagged := func() context.Context {
		t.Helper()
		vs, err := kept.FreshnessVersions(bounded(t))
		if err != nil {
			t.Fatal(err)
		}
		return provenance.WithVersions(bounded(t), vs)
	}
	read := func(ctx context.Context, st *store.Store) provenance.Family {
		t.Helper()
		got, err := st.Provenance(ctx, []string{fam}, "en")
		if err != nil || len(got) != 1 {
			t.Fatalf("%s: %+v %v", fam, got, err)
		}
		return got[0]
	}
	before := tagged()
	first := read(before, kept)
	ownerExec(t, cp, `update control.feed_state set last_changed_at = last_changed_at - interval '1 hour',
  last_success_at = coalesce(last_success_at, now()) - interval '1 minute' where key = '`+fam+`'`)
	now := read(bounded(t), live)
	if reflect.DeepEqual(now, first) {
		t.Fatalf("the data status did not change: %+v", now)
	}
	if got := read(before, kept); !reflect.DeepEqual(got, first) {
		t.Errorf("under the versions it was read at: %+v, want the kept %+v", got, first)
	}
	if got := read(tagged(), kept); !reflect.DeepEqual(got, now) {
		t.Errorf("under the versions read since: %+v, want %+v", got, now)
	}
	if got := read(bounded(t), kept); !reflect.DeepEqual(got, now) {
		t.Errorf("for no answer: %+v, want %+v", got, now)
	}
	store.AgeStatusMemos(kept, 10*time.Second)
	if got := read(before, kept); !reflect.DeepEqual(got, first) {
		t.Errorf("under the versions it was read at, the ttl old: %+v, want %+v", got, first)
	}
	ownerExec(t, cp, `update control.feed_state set last_changed_at = last_changed_at - interval '1 hour' where key = '`+fam+`'`)
	later := read(bounded(t), live)
	if got := read(bounded(t), kept); !reflect.DeepEqual(got, later) || reflect.DeepEqual(later, now) {
		t.Errorf("for no answer, the newest versions read the ttl old: %+v, want the status read now %+v (before it %+v)", got, later, now)
	}
}

// The data status answered from the versions an answer is tagged with is,
// for every family of the register, in every family set, the status the
// one statement reads.
func TestTheDataStatusFromTheVersionsIsTheStatusRead(t *testing.T) {
	req.Covers(t, "ENV-003")
	one, split := storeWith(t, db.ReaderURL, oneStatement), storeWith(t, db.ReaderURL, splitRead)
	all := registerFamilies(t, one)
	vs, err := split.FreshnessVersions(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(vs.Statuses) == 0 {
		t.Fatal("the versions read carries no status shapes")
	}
	for _, fams := range [][]string{all, all[:1], {all[2], all[0]}, {"nope"}} {
		ctx := bounded(t)
		want, err := one.Provenance(ctx, fams, "en")
		if err != nil {
			t.Fatal(err)
		}
		// Tagged with the read, for no answer (the newest read), and tagged
		// with versions that carry no status shapes (each family read).
		for _, c := range []context.Context{provenance.WithVersions(ctx, vs), ctx, provenance.WithVersions(ctx, provenance.Versions{})} {
			if got, err := split.Provenance(c, fams, "en"); err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%v: from the versions %+v %v\nread %+v", fams, got, err, want)
			}
		}
	}
}
