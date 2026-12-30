package contact_test

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/contact"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestNoMobileNumber: a number is classed by its own prefix, in every way it
// is written; one that does not say what it is is not given.
func TestNoMobileNumber(t *testing.T) {
	req.Covers(t, "SEC-030")
	for number, given := range map[string]bool{
		"030/5550100": true, "0361/5550100": true, "040-5550-1 00": true, "+49 30 5550100": true, "0049 (0)30 5550100": true, "+49 (0) 30 5550100": true,
		"0180 5550100": true, "0800/5550100": true, "0160 5550100": false, "0171/5550100": false, "0152-5550100": false,
		"+49 171 5550100": false, "+49 (0)171 5550100": false, "0049151 5550100": false,
		// of no area code, or of another country
		"0171\u00a05550100": false, "030\u202f555\u201101\u201100": true, "0241\u00a05550100\u2013/\u20130171\u00a05550100": false,
		"49 171 5550100": false, "49 30 5550100": false,
		// a mobile number behind another one, or any second number
		"0241 5550100 / 0171 5550100": false, "0241 5550100 0171 5550100": false, "0241 5550100, 0171 5550100": false,
		"0241 5550100 / +49 171 5550100": false, "0241 5550100 (0171) 5550100": false, "0241 5550100 / 0241 5550200": false, "+49 241 5550100 +49 241 5550200": false,
		"0241 5550100 5550200": false, "0241 5550100 (Frau Beispiel)": false, "0241 5550 0100": true, "(0241) 5550100": true,
		"5550100": false, "+43 660 5550100": false, "0043 1 5550100": false, "": false, "auf Anfrage": false,
	} {
		if got := contact.Phone(&number); (got != nil) != given || given && *got != number {
			t.Errorf("%q given %v, want %v", number, got != nil, given)
		}
	}
	if contact.Phone(nil) != nil || contact.Text(nil) != nil {
		t.Error("a detail of none")
	}
}

// TestNoPersonsDetailInAText: a text with a mobile number or an e-mail address
// is left out whole; one with a place's number, a date or a price stays.
func TestNoPersonsDetailInAText(t *testing.T) {
	req.Covers(t, "SEC-030")
	for text, given := range map[string]bool{
		"Nur nach Voranmeldung unter 030 555 01 00 (Ortstarif)": true, "bis voraussichtlich 01.6.2026": true, "10 € ab 16 Uhr, 8 € Rückerstattung": true,
		"0241 5550100 / 0171 5550100": false, "0241 5550100 0171 5550100": false, "0241 5550100, 0171 5550100": false, "0241 5550100 oder +49 171 5550100": false,
		"0241 5550100 (0171) 5550100": false, "Tel. 49 171 5550100": false,
		// every space and dash of Unicode, seen or not
		"Tel. 0171\u00a05550100": false, "Tel. 0171\u202f555\u202f01\u202f00": false, "Tel. 0171\u20135550100": false, "Tel. 0171\u20115550100": false,
		"Tel. 0171\u22125550100": false, "Tel. 01\u200b71\u00ad5550100": false, "Tel. +49\u2009171\u20145550100": false, "wart\u00a0(at)\u202fexample.org": false,
		"Tel. 030\u00a0555\u201101\u201100": true, "\u00a0\u202f": false, "Tel. 0049 (0) 171-5550100": false, "0 171 / 555 01 00": false,
		"0241 5550100 / 0241 5550200": true, "01587 Beispielstadt, Hof 17": true, "gesperrt 01.7.2026-31.12.2026": true,
		"Anmeldung: 0171 555 01 00": false, "Tel. +49 (0)151/55501000": false, "platzwart@example.org": false, "wart (at) example.org": false, "  ": false,
	} {
		if got := contact.Text(&text); (got != nil) != given || given && *got != text {
			t.Errorf("%q given %v, want %v", text, got != nil, given)
		}
	}
}
