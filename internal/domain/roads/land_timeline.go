package roads

import "time"

// LandJam is a jam the hourly ledger lists in an hour, with the Land its
// point lies in ("" when it could not be placed).
type LandJam struct {
	Start                 time.Time
	Road, Title, Subtitle string
	Land                  string
}

// LandJamHours are today's hours of the hourly jam ledger: every hour any
// road was swept, and every jam listed in one, placed in its Land.
type LandJamHours struct {
	Swept []time.Time
	Jams  []LandJam
}

// LandTimelineOf is today in the Land state from the ledger's hours at now,
// as the platform's Land page draws its day: an hour any road was swept is
// observed, with the jams placed in the Land listed in it, in the ledger's
// order; then as TimelineOf.
func LandTimelineOf(state string, read LandJamHours, now time.Time) Timeline {
	rows := make([]TimelineRow, 0, len(read.Swept))
	at := make(map[int64]int, len(read.Swept))
	for _, t := range read.Swept {
		if _, ok := at[t.Unix()]; !ok {
			at[t.Unix()] = len(rows)
			rows = append(rows, TimelineRow{Start: t})
		}
	}
	for _, j := range read.Jams {
		i, ok := at[j.Start.Unix()]
		if j.Land != state || !ok {
			continue
		}
		rows[i].Titles = append(rows[i].Titles, j.Title)
		rows[i].Subtitles = append(rows[i].Subtitles, j.Subtitle)
	}
	return TimelineOf(state, rows, now)
}
