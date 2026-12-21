//go:build integration

package store_test

import (
	"bytes"
	"fmt"
	"log/slog"
	"regexp"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// A family no contract_source_domains pattern gives a domain, and one whose
// attribution text neither its register row nor its source catalogue row
// holds (both columns nullable), are answered with that field empty by the
// register read, the provenance read (the one statement and the register
// half alike) and the attribution read, instead of failing the read and
// with it every answer that credits a source (the licence link's 503 of
// production 2026-12-21, by another column); every other family answers
// as before, and each read that meets one logs it at warn.
func TestAFamilyWithNoDomainOrAttributionIsAnsweredWithTheFieldEmptyAndLogged(t *testing.T) {
	req.Covers(t, "ENV-003")
	_, cp := private(t)
	const published = `s.licence_code !~* '^pending' and s.publisher_name is not null
	                   and not coalesce((select k.excluded or k.terms_gate is not null from contract_source_rules k where s.source_ref ~ k.pattern order by k.priority limit 1), false)`
	// The family whose domain only the catch-all gives, and one with no
	// register row (its attribution text is its source catalogue row's alone).
	var noDomain, noAttribution string
	ownerOf(t, cp, `select s.source_ref from contract_sources s
	                 where `+published+` and s.source_ref ~ '^[a-z0-9_-]+$'
	                   and (select d.pattern from contract_source_domains d where s.source_ref ~ d.pattern order by d.priority limit 1) = '.'
	                 order by 1 limit 1`, &noDomain)
	ownerOf(t, cp, `select s.source_ref from contract_sources s
	                 where `+published+` and s.register_id is null and s.source_ref <> '`+noDomain+`'
	                 order by 1 limit 1`, &noAttribution)
	var domainsDef string
	ownerOf(t, cp, `select trim(trailing ';' from pg_get_viewdef('contract_source_domains'::regclass))`, &domainsDef)
	conn, err := cp.Owner(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(bounded(t)) }()
	for _, q := range []string{
		// Replaced in place, so every read of the view (the frozen view
		// statements the parity hook replays too) sees the catch-all
		// leave noDomain out.
		fmt.Sprintf(`create or replace view contract_source_domains as
		   select d.priority, case when d.pattern = '.' then '^(?!%s$)' else d.pattern end pattern, d.domain
		     from (%s) d`, regexp.QuoteMeta(noDomain), domainsDef),
		`update feed_catalog set attribution = null where feed_key = '` + noAttribution + `'`,
	} {
		if _, err := conn.Exec(bounded(t), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	warned := func(env, logs, what, read, fam string) {
		t.Helper()
		if want := regexp.MustCompile(`level=WARN msg="store: a family has no ` + what + `[^"]*" read=` + read + ` family=` + regexp.QuoteMeta(fam) + `\n`); !want.MatchString(logs) {
			t.Errorf("%s: no warn matching %s in the log:\n%s", env, want, logs)
		}
	}
	for _, env := range []string{oneStatement, splitRead} {
		var logs bytes.Buffer
		st := storeWith(t, cp.ReaderURL, env).WithLogger(slog.New(slog.NewTextHandler(&logs, nil)))
		reg, err := st.Register(bounded(t))
		if err != nil {
			t.Fatalf("%s: the register read failed: %v", env, err)
		}
		var all []string
		for _, r := range reg {
			all = append(all, r.Family)
			if (r.Domain == "") != (r.Family == noDomain) {
				t.Errorf("%s: register: %s answered domain %q", env, r.Family, r.Domain)
			}
		}
		prov, err := st.Provenance(bounded(t), all, "de")
		if err != nil {
			t.Fatalf("%s: the provenance read failed: %v", env, err)
		}
		seen := 0
		for _, f := range prov {
			v := f.Source
			seen += map[bool]int{true: 1}[v.Family == noDomain || v.Family == noAttribution]
			if (v.Domain == "") != (v.Family == noDomain) || (v.AttributionText == "") != (v.Family == noAttribution) {
				t.Errorf("%s: provenance: %s answered domain %q attribution %q", env, v.Family, v.Domain, v.AttributionText)
			}
		}
		if seen != 2 {
			t.Errorf("%s: provenance answered %d of %s and %s", env, seen, noDomain, noAttribution)
		}
		src, err := st.Sources(bounded(t), []string{noDomain, noAttribution})
		if err != nil || len(src) != 2 {
			t.Fatalf("%s: sources %+v, %v; want %s and %s", env, src, err, noDomain, noAttribution)
		}
		for _, v := range src {
			if (v.Domain == "") != (v.Family == noDomain) || (v.AttributionText == "") != (v.Family == noAttribution) || v.Licence == "" {
				t.Errorf("%s: sources: %s answered domain %q attribution %q licence %q", env, v.Family, v.Domain, v.AttributionText, v.Licence)
			}
		}
		provRead := map[string]string{oneStatement: `api_provenance(_all)?`, splitRead: `api_provenance_static`}[env]
		warned(env, logs.String(), "domain", `api_register`, noDomain)
		for _, read := range []string{`api_sources`, provRead} {
			warned(env, logs.String(), "domain", read, noDomain)
			warned(env, logs.String(), "attribution text", read, noAttribution)
		}
	}
}
