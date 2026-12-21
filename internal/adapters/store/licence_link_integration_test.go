//go:build integration

package store_test

import (
	"bytes"
	"log/slog"
	"regexp"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// A family whose licence label no licence_texts row names, no known
// licence's pattern matches and no single terms or register link links
// (licenceURL NULL; production 2026-12-21: three such labels, 37 % of
// requests 503) is answered with its licence named and no link, by the
// provenance read (the one statement and the register half alike) and the
// attribution read; every other family answers as before, and each read that
// meets it logs it at warn.
func TestAFamilyWhoseLicenceHasNoLinkIsAnsweredWithoutOneAndLogged(t *testing.T) {
	req.Covers(t, "ENV-003")
	const label = "Nirgends verlinkte Lizenz (Test)"
	_, cp := private(t)
	var fam string
	ownerOf(t, cp, `select s.source_ref from contract_sources s join feed_catalog c on c.feed_key = s.source_ref
	                 where s.licence_code !~* '^pending' and s.publisher_name is not null
	                   and not coalesce((select k.excluded or k.terms_gate is not null from contract_source_rules k where s.source_ref ~ k.pattern order by k.priority limit 1), false)
	                 order by 1 limit 1`, &fam)
	conn, err := cp.Owner(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(bounded(t)) }()
	if _, err := conn.Exec(bounded(t), `update feed_catalog set licence_label = $2, offer_url = null where feed_key = $1`, fam, label); err != nil {
		t.Fatal(err)
	}
	for _, env := range []string{oneStatement, splitRead} {
		var logs bytes.Buffer
		st := storeWith(t, cp.ReaderURL, env).WithLogger(slog.New(slog.NewTextHandler(&logs, nil)))
		all := registerFamilies(t, st)
		prov, err := st.Provenance(bounded(t), all, "de")
		if err != nil {
			t.Fatalf("%s: the provenance read failed: %v", env, err)
		}
		linked, seen := 0, false
		for _, f := range prov {
			switch {
			case f.Source.Family == fam:
				seen = true
				if f.Source.Licence != label || f.Source.LicenceURL != "" {
					t.Errorf("%s: %s answered licence %q link %q, want %q and no link", env, fam, f.Source.Licence, f.Source.LicenceURL, label)
				}
			case f.Source.LicenceURL != "":
				linked++
			}
		}
		if !seen || linked != len(prov)-1 {
			t.Errorf("%s: %s seen %v, %d of the %d other families linked", env, fam, seen, linked, len(prov)-1)
		}
		src, err := st.Sources(bounded(t), []string{fam})
		if err != nil || len(src) != 1 || src[0].Licence != label || src[0].LicenceURL != "" {
			t.Errorf("%s: sources %+v, %v; want %s with %q and no link", env, src, err, fam, label)
		}
		provRead := map[string]string{oneStatement: `api_provenance(_all)?`, splitRead: `api_provenance_static`}[env]
		for _, read := range []string{`api_sources`, provRead} {
			if want := regexp.MustCompile(`level=WARN .* read=` + read + ` family=` + regexp.QuoteMeta(fam) + ` `); !want.MatchString(logs.String()) {
				t.Errorf("%s: no warn matching %s in the log:\n%s", env, want, logs.String())
			}
		}
	}
}
