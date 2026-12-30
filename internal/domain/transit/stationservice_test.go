package transit_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestTheRegistersStaffAndTelephone: the tables of hours as the register
// stores them, days of the same hours as one entry, a second span of a day,
// the holidays of the station's Land; and no mobile number.
func TestTheRegistersStaffAndTelephone(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-001")
	berlin, _ := time.LoadLocation("Europe/Berlin")
	phone, note, land := "030/5550100", "Nur nach Voranmeldung unter 030 555 01 00 (Ortstarif)", "Bayern"
	r := transit.StationRecord{Land: &land}
	r.ReadService(&phone, &note,
		[]byte(`{"hours": {"monday1": ["06:00", "12:00"], "monday2": ["13:00", "19:00"], "wednesday1": ["06:00", "12:00"], "tuesday1": ["06:00", "12:00"], "friday1": [6], "sunday1": null}, "staffOnSite": true, "meetingPoint": "Bahnsteig 1"}`),
		[]byte(`{"monday": ["00:00", "23:59"], "wednesday": ["06:00", "22:00"], "holiday": ["10:00", "12:00"]}`),
		[]byte(`{"monday": "zu"}`))
	s := r.Service
	if *s.Phone != phone || *s.Mobility != note || !s.Stated() || len(s.Staff) != 3 {
		t.Fatalf("%+v", s)
	}
	desk, local, help := s.Staff[0], s.Staff[1], s.Staff[2]
	var entries []string
	for _, e := range slices.Concat(desk.Hours.Times, local.Hours.Times, help.Hours.Times) {
		entries = append(entries, e.Text+" "+e.Start+"-"+e.End)
	}
	want := []string{"Montag 00:00-23:59", "Mittwoch 06:00-22:00", "Feiertag 10:00-12:00", `monday: "zu" -`, "friday1: [6] -", "Montag, Dienstag, Mittwoch 06:00-12:00", "Montag 13:00-19:00"}
	if !slices.Equal(entries, want) || desk.Service != transit.ServiceInformation || desk.OnSite != nil || desk.MeetingPoint != nil ||
		help.Service != transit.ServiceMobility || !*help.OnSite || *help.MeetingPoint != "Bahnsteig 1" {
		t.Errorf("%q, want %q: %+v", entries, want, s)
	}
	// Wednesday, 6 January 2027, is a holiday in Bayern: the desk has hours
	// for it, the mobility service says nothing of holidays
	at := time.Date(2027, 1, 6, 11, 0, 0, 0, berlin)
	if got := desk.Hours.StateAt(at) + " " + desk.Hours.StateAt(at.Add(2*time.Hour)) + " " + help.Hours.StateAt(at); got != "open closed unknown" {
		t.Errorf("on a holiday: %s", got)
	}
	// a day that cannot be read is not one that is not stated: a holiday's
	// leaves the holiday unknown, another day's that day alone
	r.ReadService(nil, nil, nil, []byte(`{"sunday": ["06:00", "22:00"], "monday": ["06:00", "25:00"], "holiday": ["geschlossen"], "Aushang": ["06:00", "22:00"]}`), nil)
	sunday := time.Date(2027, 3, 28, 11, 0, 0, 0, berlin) // Easter: a holiday the day after
	if h := r.Service.Staff[0].Hours; h.StateAt(sunday) != "open" || h.StateAt(sunday.AddDate(0, 0, 1)) != "unknown" || h.StateAt(sunday.AddDate(0, 0, 8)) != "unknown" {
		t.Errorf("unreadable days: %+v", h)
	}
	r.ReadService(nil, nil, nil, []byte(`{"friday": ["06:00", "22:00"], "holiday": ["geschlossen"]}`), nil)
	if got := r.Service.Staff[0].Hours.StateAt(time.Date(2027, 1, 1, 11, 0, 0, 0, berlin)); got != "unknown" {
		t.Errorf("on a holiday whose hours cannot be read: %s", got)
	}
	mobile, wart := "0171/5550100", "Anruf bei 0171 555 01 00"
	r.ReadService(&mobile, &wart, []byte(`{"hours": {}, "staffOnSite": true}`), nil, []byte(`[]`))
	if r.Service.Stated() {
		t.Errorf("a mobile number is given: %+v", r.Service)
	}
	r.Land = nil
	r.ReadService(nil, nil, []byte(`{"hours": {"monday1": ["06:00", "12:00"]}, "staffOnSite": "ja", "meetingPoint": 7}`), nil, nil)
	if v := r.Service.Staff; len(v) != 1 || v[0].OnSite != nil || v[0].MeetingPoint != nil || v[0].Hours.Land != "" {
		t.Errorf("of no known Land: %+v", v)
	}
}
