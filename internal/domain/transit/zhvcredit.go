package transit

// A station record of the timetable register is keyed by its stop's DHID
// from the central stop register (zHV): the station page and the station
// catalogue credit the zHV for it, as the site does, while departures and
// timetable answers keep the timetable's credit.

// TimetableFamily is the family of the DELFI timetable; ZHVFamily is the
// family of the central stop register, whose line credits the stations the
// timetable's register lists.
const (
	TimetableFamily = "delfi_static"
	ZHVFamily       = "delfi_zhv"
)

// StationRecordCredit is the family a station record read from family is
// credited to: the zHV for the timetable's register, family itself
// otherwise.
func StationRecordCredit(family string) string {
	if family == TimetableFamily {
		return ZHVFamily
	}
	return family
}

// StationRecordCredits are the families credited for station records read
// from families, in their order, each once.
func StationRecordCredits(families []string) []string {
	out := make([]string, 0, len(families))
	seen := map[string]bool{}
	for _, f := range families {
		c := StationRecordCredit(f)
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}
