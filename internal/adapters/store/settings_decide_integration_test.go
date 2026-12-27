//go:build integration

package store_test

import (
	"bytes"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// settings are a private database with one source that has a register row and
// facts of its own, and stores that read its terms and its provenance both
// ways: every test changes the facts alone.
type settings struct {
	source string
	cp     *pgtest.DB
	exec   func(*testing.T, ...string)
	st     *store.Store
	kept   *store.Store
	one    *store.Store
	logs   *bytes.Buffer
}

func settingsOf(t *testing.T, source string, rows ...string) settings {
	t.Helper()
	store.UnknownToThePlatform(t)
	req.Covers(t, "SEC-030")
	st, cp := private(t, rows...)
	v := settings{source: source, cp: cp, exec: owned(t, cp), st: st, logs: &bytes.Buffer{},
		kept: storeWith(t, cp.ReaderURL, splitRead), one: storeWith(t, cp.ReaderURL, oneStatement)}
	st.WithRegisterSnapshot(0, 0).WithReferenceVersions(0).WithLogger(slog.New(slog.NewTextHandler(v.logs, nil)))
	v.exec(t, `insert into public.source_register (source_id, attribution_text, source_url, licence_label, share_alike, share_alike_database, changes_statement, use_classes,
   consumer_answers_only, no_redistribution, register_version)
 values ('`+source+`', 'As registered', 'https://example.test/', 'CC BY 4.0', false, false, 'as the register says', '{consumer}', false, false, current_date)`,
		`insert into public.source_register_notes (source_id, note_kind, lang, body) values ('`+source+`', 'condition', 'de', 'Bedingung des Registers'), ('`+source+`', 'condition', 'en', 'Condition of the register')`)
	v.state(t, "{display,shown}", "true")
	return v
}

// state gives the source its open facts with the one at path set to value, of
// a licence that is not share-alike, as its register row says.
func (v settings) state(t *testing.T, path, value string) {
	t.Helper()
	v.exec(t, factsOf(v.source, path, value)...)
	v.exec(t, `update public.source_facts set facts = jsonb_set(jsonb_set(facts, '{licence,share_alike}', 'false'), '{licence,share_alike_database}', 'false') where source_id = '`+v.source+`'`)
}

// terms are the source's terms in the register as read now, and the register.
func (v settings) terms(t *testing.T) (access.Terms, []access.Terms) {
	t.Helper()
	reg, err := v.st.Register(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(reg, func(r access.Terms) bool { return r.Family == v.source })
	if i < 0 {
		t.Fatalf("%s is not in the register", v.source)
	}
	return reg[i], reg
}

// notes are the notes of the source in lang as both forms of the provenance
// read them, and in every language as the list of sources does.
func (v settings) notes(t *testing.T, lang string) (told, listed []string) {
	t.Helper()
	if err := store.RenewProvenance(bounded(t), v.kept); err != nil {
		t.Fatal(err)
	}
	var forms [][]string
	for _, s := range []*store.Store{v.kept, v.one} {
		p, err := s.Provenance(bounded(t), []string{v.source}, lang)
		if err != nil || len(p) != 1 {
			t.Fatalf("%d sources, %v", len(p), err)
		}
		var got []string
		for _, n := range p[0].Notes {
			got = append(got, fmt.Sprintf("%s: %s", n.Kind, n.Text))
		}
		forms = append(forms, got)
	}
	if !slices.Equal(forms[0], forms[1]) {
		t.Errorf("the kept read tells %q, the one statement %q", forms[0], forms[1])
	}
	l, err := v.st.SourceLegal(bounded(t), []string{v.source})
	if err != nil || len(l) != 1 {
		t.Fatalf("%d sources, %v", len(l), err)
	}
	for _, n := range l[0].Notes {
		listed = append(listed, fmt.Sprintf("%s/%s: %s", n.Kind, n.Lang, n.Body))
	}
	return forms[0], listed
}

// TestTheSettingsOfASourceDecideItsTerms (#584): of a source with a register
// row a change of its facts alone changes its uses, the statement that its
// data was changed and its notes; the register row stands where they say
// nothing; a source its rule holds stays held; one whose facts cannot be read
// is shown to nobody.
func TestTheSettingsOfASourceDecideItsTerms(t *testing.T) {
	v := settingsOf(t, "invented_town_list")
	open := []access.UseClass{"consumer", "non_commercial", "commercial"}
	v.notes(t, "de") // the first read of both forms, with their connections, is no part of a check
	t.Run("uses", func(t *testing.T) {
		for facts, want := range map[string][]access.UseClass{`["consumer", "non_commercial", "commercial"]`: open, `["non_commercial"]`: {"non_commercial"}, `[]`: nil} {
			v.state(t, "{licence,use_classes}", facts)
			v.logs.Reset()
			if got, _ := v.terms(t); !slices.Equal(got.UseClasses, want) || got.HoldReason != "" {
				t.Errorf("facts %s: uses %v, held %q", facts, got.UseClasses, got.HoldReason)
			}
			if !strings.Contains(v.logs.String(), "use_classes") {
				t.Errorf("facts %s: the difference is not logged: %s", facts, v.logs)
			}
		}
	})
	t.Run("no facts", func(t *testing.T) {
		v.exec(t, `delete from public.source_facts where source_id = '`+v.source+`'`)
		if got, _ := v.terms(t); !slices.Equal(got.UseClasses, []access.UseClass{"consumer"}) {
			t.Errorf("uses %v, want the register's", got.UseClasses)
		}
	})
	t.Run("facts that are not of their form", func(t *testing.T) {
		for _, notes := range []string{`["x"]`, `[["x"]]`, `[{"kind": "advice", "lang": "de", "body": "x"}]`, `[{"kind": "condition", "body": "x"}]`,
			`[{"kind": "condition", "lang": "de", "body": " "}]`, `[{"kind": "condition", "lang": "de", "body": 1}]`} {
			t.Run(notes, func(t *testing.T) {
				v.state(t, "{notes}", notes)
				if got, _ := v.terms(t); got.HoldReason != "facts_unclear" {
					t.Errorf("held %q", got.HoldReason)
				}
			})
		}
		// Held, and read all the same: no other source's answer fails by it.
		t.Run("read all the same", func(t *testing.T) { v.notes(t, "de") })
	})
	t.Run("the changes statement", func(t *testing.T) {
		for _, c := range [][2]string{{`"zusammengefasst"`, "zusammengefasst"}, {"null", "as the register says"}, {`" "`, "as the register says"}} {
			v.state(t, "{licence,changes}", c[0])
			l, err := v.st.SourceLegal(bounded(t), []string{v.source})
			if err != nil || len(l) != 1 || l[0].ChangesNote == nil || *l[0].ChangesNote != c[1] {
				t.Errorf("facts %s: %+v, %v", c[0], l, err)
			}
		}
	})
	t.Run("notes", func(t *testing.T) {
		for _, c := range []struct {
			facts, lang  string
			told, listed []string
		}{
			{`[]`, "en", []string{"condition: Condition of the register"},
				[]string{"condition/de: Bedingung des Registers", "condition/en: Condition of the register"}},
			{`[{"kind": "condition", "lang": "de", "body": "Bedingung"}, {"kind": "condition", "lang": "en", "body": "Condition"}, {"kind": "purpose", "lang": "de", "body": "Zweck"}]`, "en",
				[]string{"condition: Condition", "purpose: Zweck"}, []string{"condition/de: Bedingung", "condition/en: Condition", "purpose/de: Zweck"}},
			// What the facts leave out stands as the register has it, once.
			{`[{"kind": "condition", "lang": "de", "body": "Bedingung"}]`, "en", []string{"condition: Condition of the register"},
				[]string{"condition/de: Bedingung", "condition/en: Condition of the register"}},
			{`[{"kind": "condition", "lang": "de", "body": "Bedingung"}]`, "de", []string{"condition: Bedingung"},
				[]string{"condition/de: Bedingung", "condition/en: Condition of the register"}},
		} {
			t.Run(c.lang+" "+c.facts, func(t *testing.T) {
				v.state(t, "{notes}", c.facts)
				if told, listed := v.notes(t, c.lang); !slices.Equal(told, c.told) || !slices.Equal(listed, c.listed) {
					t.Errorf("told %q, listed %q", told, listed)
				}
				if got, _ := v.terms(t); got.HoldReason != "" {
					t.Errorf("held %q", got.HoldReason)
				}
			})
		}
	})
	t.Run("without a register row", func(t *testing.T) {
		v.exec(t, `delete from public.source_register_notes where source_id = '`+v.source+`'`, `delete from public.source_register where source_id = '`+v.source+`'`)
		v.state(t, "{notes}", `[{"kind": "condition", "lang": "de", "body": "Bedingung"}]`)
		if got, _ := v.terms(t); got.HoldReason != "" || !slices.Equal(got.UseClasses, open) {
			t.Errorf("held %q, uses %v", got.HoldReason, got.UseClasses)
		}
		const de, en, bg, cs = `{"kind": "condition", "lang": "de", "body": "Bedingung"}`, `{"kind": "condition", "lang": "en", "body": "Condition"}`,
			`{"kind": "condition", "lang": "bg", "body": "Uslovie"}`, `{"kind": "condition", "lang": "cs", "body": "Podminka"}`
		for _, c := range []struct {
			name, facts string
			told        map[string]string
		}{
			{"German alone", de, map[string]string{"en": "Bedingung", "ru": "Bedingung", "de": "Bedingung"}},
			{"German and English", de + "," + en, map[string]string{"tr": "Bedingung", "en": "Condition", "de": "Bedingung"}},
			{"no German", bg + "," + en, map[string]string{"de": "Condition", "bg": "Uslovie", "tr": "Condition"}},
			{"neither", cs + "," + bg, map[string]string{"de": "Uslovie", "en": "Uslovie", "cs": "Podminka"}},
		} {
			t.Run(c.name, func(t *testing.T) {
				v.state(t, "{notes}", "["+c.facts+"]")
				for lang, want := range c.told {
					if told, _ := v.notes(t, lang); !slices.Equal(told, []string{"condition: " + want}) {
						t.Errorf("in %s told %q, want %q once", lang, told, want)
					}
				}
			})
		}
		t.Run("a purpose without a German text", func(t *testing.T) {
			v.state(t, "{notes}", `[{"kind": "purpose", "lang": "en", "body": "Purpose"}, {"kind": "purpose", "lang": "bg", "body": "Cel"}]`)
			for _, lang := range []string{"de", "bg"} {
				if told, _ := v.notes(t, lang); !slices.Equal(told, []string{"purpose: Purpose"}) {
					t.Errorf("in %s told %q", lang, told)
				}
			}
		})
	})
	t.Run("held by its rule", func(t *testing.T) {
		v.exec(t, `insert into public.contract_source_rules (priority, pattern, excluded, audience, display_class) values (0, '^`+v.source+`$', false, 'public', 'consumer_only')`)
		v.state(t, "{licence,use_classes}", `["consumer", "non_commercial", "commercial"]`)
		if got, _ := v.terms(t); !slices.Equal(got.UseClasses, []access.UseClass{"consumer"}) {
			t.Errorf("its rule gives it to consumers alone, its facts opened it for %v", got.UseClasses)
		}
		v.exec(t, `update public.contract_source_rules set hold_reason = 'some_reason' where pattern = '^`+v.source+`$'`)
		if got, _ := v.terms(t); got.HoldReason != "some_reason" {
			t.Errorf("held by its rule, open by its facts: %q", got.HoldReason)
		}
	})
}

// TestTheTopicOfASourceDecidesItsDomain (#584): a source whose key says
// nothing (only the last pattern matches it) is answered for the domain its
// topic names, any domain there is, by a change of its facts alone: a
// station's escalators are told once it says accessibility, each once. A
// topic of transit takes no source out of accessibility that its key puts
// there. Those with neither topic nor pattern are counted in the log, once for
// each version of the register, and named when they are new among them.
func TestTheTopicOfASourceDecidesItsDomain(t *testing.T) {
	const list, says = "invented_moving_stairs", "invented_aufzug_list"
	unit := func(id, kind, source string) []string {
		return []string{`insert into public.station_equipment (equipment_id, kind, equipment_no, stop_place_id, first_seen_at, last_seen_at, source_feed, source_publisher)
 values ('` + id + `', '` + kind + `', '` + id + `', 'de:09998:970', now(), now(), '` + source + `', 'Town')`,
			`insert into public.station_equipment_state (equipment_id, status, state, status_since, last_seen_at, known_equipment, source_feed, source_publisher)
 values ('` + id + `', 'available', 'active', now(), now(), true, '` + source + `', 'Town')`}
	}
	rows := []string{`alter table public.station_equipment disable trigger user`, `alter table public.station_equipment_state disable trigger user`,
		`insert into public.stops (gtfs_feed_key, id, name, geom, location_type) values (1, 'de:09998:970', 'Lindenhof Sued', vf_test.point(null), 1) on conflict do nothing`}
	rows = append(append(rows, unit("stairs:1", "escalator", list)...), unit("lift:1", "elevator", says)...)
	v := settingsOf(t, list, rows...)
	v.exec(t, factsOf(says, "{topic}", `"transit"`)...)
	told := func(t *testing.T) []string {
		t.Helper()
		_, reg := v.terms(t)
		fs, err := v.st.Facilities(bounded(t), "1:de:09998:970", access.Answering(reg, "accessibility"), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, f := range fs {
			ids = append(ids, f.ID+" "+f.Family)
		}
		return ids
	}
	// The line of the log that names the list as without a domain of its own,
	// and the one that says its topic is not the domain it is answered for.
	named := func(line string) bool {
		return strings.Contains(line, "last pattern") && strings.Contains(line, list)
	}
	differs := func(line string) bool {
		return strings.Contains(line, "family="+list) && strings.Contains(line, "topic]")
	}
	lift, stairs := "equipment:lift:1 "+says, "equipment:stairs:1 "+list
	t.Run("transit", func(t *testing.T) {
		v.state(t, "{topic}", `"transit"`)
		if got, _ := v.terms(t); got.Domain != "transit" {
			t.Errorf("domain %q", got.Domain)
		}
		if got := told(t); !slices.Equal(got, []string{lift}) {
			t.Errorf("told %q, want the lift alone", got)
		}
	})
	t.Run("accessibility", func(t *testing.T) {
		v.state(t, "{topic}", `"accessibility"`)
		v.exec(t, factsOf(says, "{topic}", `"accessibility"`)...)
		v.logs.Reset()
		if got := told(t); !slices.Equal(got, []string{lift, stairs}) {
			t.Errorf("told %q", got)
		}
		if got := strings.Split(v.logs.String(), "\n"); slices.ContainsFunc(got, named) || slices.ContainsFunc(got, differs) || !strings.Contains(v.logs.String(), "count=") {
			t.Errorf("a stated domain is logged: %s", v.logs)
		}
	})
	t.Run("neither", func(t *testing.T) {
		v.state(t, "{topic}", `"no such domain"`)
		v.logs.Reset()
		if got, _ := v.terms(t); got.Domain != "roads" || got.HoldReason != "" {
			t.Errorf("domain %q, held %q: want the last pattern's", got.Domain, got.HoldReason)
		}
		if got := strings.Split(v.logs.String(), "\n"); !slices.ContainsFunc(got, named) || !slices.ContainsFunc(got, differs) {
			t.Errorf("not named: %s", v.logs)
		}
		v.logs.Reset()
		v.terms(t)
		if slices.ContainsFunc(strings.Split(v.logs.String(), "\n"), named) {
			t.Errorf("named again for the same register: %s", v.logs)
		}
		v.state(t, "{licence,credit}", `"Other"`)
		v.logs.Reset()
		v.terms(t)
		if got := strings.Split(v.logs.String(), "\n"); slices.ContainsFunc(got, named) || !strings.Contains(v.logs.String(), "last pattern") {
			t.Errorf("no longer new, it is counted alone: %s", v.logs)
		}
	})
}
