package transit

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/contact"
	"github.com/mavrovde/viafrei-api/internal/domain/germany"
	"github.com/mavrovde/viafrei-api/internal/domain/openinghours"
)

// The staffed services of a station.
const (
	ServiceInformation = "information_desk"
	ServiceLocal       = "local_service"
	ServiceMobility    = "mobility_service"
)

// StationService is what the register states of a station's staff and its
// telephone.
type StationService struct {
	Phone *string
	// Mobility says how help with getting on and off is ordered, in the
	// register's words.
	Mobility *string
	Staff    []StaffedService
}

// StaffedService is a service with its hours; OnSite and MeetingPoint are the
// mobility service's.
type StaffedService struct {
	Service      string
	Hours        openinghours.Hours
	OnSite       *bool
	MeetingPoint *string
}

// Stated is whether the register states anything of them.
func (s StationService) Stated() bool {
	return s.Phone != nil || s.Mobility != nil || len(s.Staff) > 0
}

// registerDay is a day of the register's tables and its word.
type registerDay struct{ day, word string }

// registerDays are the days of the register's tables of hours and how the
// reader of hours names them; a day may have a second span ("monday2").
var registerDays = []registerDay{
	{"monday", "Montag"}, {"tuesday", "Dienstag"}, {"wednesday", "Mittwoch"}, {"thursday", "Donnerstag"},
	{"friday", "Freitag"}, {"saturday", "Samstag"}, {"sunday", "Sonntag"}, {"holiday", "Feiertag"},
}

var spanNumber = regexp.MustCompile(`\d+$`)

// ReadService reads the stored telephone, words and staff tables of the
// record; its Land must be read before. No mobile number and no e-mail address
// is kept (package contact).
func (r *StationRecord) ReadService(phone, mobility *string, mobilityStaff, information, local []byte) {
	r.Service = StationService{Phone: contact.Phone(phone), Mobility: contact.Text(mobility)}
	add := func(service string, table map[string]any) *StaffedService {
		h := r.staffHours(table)
		if len(h.Times) == 0 {
			return nil
		}
		r.Service.Staff = append(r.Service.Staff, StaffedService{Service: service, Hours: h})
		return &r.Service.Staff[len(r.Service.Staff)-1]
	}
	add(ServiceInformation, objectOf(information))
	add(ServiceLocal, objectOf(local))
	help := objectOf(mobilityStaff)
	table, _ := help["hours"].(map[string]any)
	if v := add(ServiceMobility, table); v != nil {
		if on, ok := help["staffOnSite"].(bool); ok {
			v.OnSite = &on
		}
		if point, ok := help["meetingPoint"].(string); ok {
			v.MeetingPoint = contact.Text(&point)
		}
	}
}

func objectOf(raw []byte) map[string]any {
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

// spanOf is a pair of clock times; ok is false for anything else.
func spanOf(v any) (from, to string, ok bool) {
	span, _ := v.([]any)
	if len(span) != 2 {
		return "", "", false
	}
	from, okFrom := span[0].(string)
	to, okTo := span[1].(string)
	_, readFrom := openinghours.ParseClock(from)
	_, readTo := openinghours.ParseClock(to)
	return from, to, okFrom && okTo && readFrom && readTo
}

// staffHours are the hours of a table of days, each a pair of clock times;
// days of the same hours are one entry. What cannot be read is passed on as an
// entry that cannot, so that nobody takes its day for one that is not stated;
// null states nothing.
func (r *StationRecord) staffHours(table map[string]any) openinghours.Hours {
	land, _ := germany.LandOf(func(l germany.Land) bool { return r.Land != nil && l.Name == *r.Land })
	h := openinghours.Hours{Land: land.Key, AsOf: &r.SeenAt}
	keys := make([]string, 0, len(table))
	for k := range table {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if table[k] == nil {
			continue
		}
		if _, _, ok := spanOf(table[k]); !ok || !slices.ContainsFunc(registerDays, func(d registerDay) bool { return d.day == spanNumber.ReplaceAllString(k, "") }) {
			raw, _ := json.Marshal(table[k])
			h.Times = append(h.Times, openinghours.OpeningTime{Text: k + ": " + string(raw)})
		}
	}
	for _, d := range registerDays {
		for _, k := range keys {
			from, to, ok := spanOf(table[k])
			if spanNumber.ReplaceAllString(k, "") != d.day || !ok {
				continue
			}
			i := slices.IndexFunc(h.Times, func(t openinghours.OpeningTime) bool { return t.Start == from && t.End == to })
			if i < 0 {
				h.Times = append(h.Times, openinghours.OpeningTime{Text: d.word, Start: from, End: to})
			} else if !strings.HasSuffix(h.Times[i].Text, d.word) {
				h.Times[i].Text += ", " + d.word
			}
		}
	}
	return h
}
