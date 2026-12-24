package provenance_test

import (
	"errors"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// A private person is recognised by what the source says of its publisher,
// and by the register's title only when the source says nothing.
func TestAPrivatePublisherIsRecognised(t *testing.T) {
	person, city := "Privatperson", "Stadt"
	for title, c := range map[string]struct {
		name *string
		want bool
	}{"Ladepunkte: Privatperson": {nil, true}, "Ladepunkte: Stadt": {nil, false}, "Titel": {&person, true}, "Alt: Privatperson": {&city, false}} {
		f := provenance.Family{Source: access.Source{Publisher: title}}
		if got := (provenance.Legal{PublisherName: c.name}).ByPrivatePerson(f); got != c.want {
			t.Errorf("%s: %v", title, got)
		}
	}
	for id, want := range map[string]bool{"afir_privat_laden_3_stat": true, "afir_privat_laden_12_dyn": true, "afir_privat_laden_x_dyn": false, "city": false} {
		if got := (provenance.Legal{PublisherName: &city}).ByPrivatePerson(provenance.Family{Source: access.Source{Family: id}}); got != want {
			t.Errorf("%s: %v", id, got)
		}
	}
}

func TestAPublicTitleHoldsNoFileSize(t *testing.T) {
	for in, want := range map[string]string{
		"Master data (static, 24 495 720 B)": "Master data", "Infrastructure (307 MB)": "Infrastructure",
		"Lane sites (LoS, 4-stufig)": "Lane sites (LoS, 4-stufig)", "TMC (LCL 22.0)": "TMC (LCL 22.0)",
	} {
		if got := provenance.PublicTitle(in); got != want {
			t.Errorf("%q gives %q", in, got)
		}
	}
}

func TestLegalNotesAreDatedInTheirLanguage(t *testing.T) {
	read := time.Date(2026, 12, 22, 23, 30, 0, 0, time.UTC) // the 23rd in Berlin
	l := provenance.Legal{Notes: []provenance.LegalNote{{Lang: "de", Body: "Stand {date}"}, {Lang: "en", Body: "read {date}"}, {Lang: "en", Body: "plain"}}}
	got, err := l.Dated(&read)
	if err != nil || got.Notes[0].Body != "Stand 23.12.2026" || got.Notes[1].Body != "read 2026-12-23" || got.Notes[2].Body != "plain" || l.Notes[0].Body != "Stand {date}" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := l.Dated(nil); !errors.Is(err, provenance.ErrUndated) {
		t.Fatalf("undated: %v", err)
	}
}
