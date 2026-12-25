package roads

import (
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// TimelineItemsMax is how many of an hour's jams the timeline names; the
// hour's count says how many there were.
const TimelineItemsMax = 10

// TimelineRow is one hour of the motorway's hourly jam ledger: the jams the
// road operator listed on the road in that hour, by headline and second
// line, as the platform rolls them up.
type TimelineRow struct {
	Start     time.Time
	Titles    []string
	Subtitles []string
}

// TimelineJam is a jam an hour of the timeline names.
type TimelineJam struct {
	Headline string
	// HeadlineBy is HeadlineByViaFrei for a headline of ViaFrei's own (the
	// publisher's was left out); empty for the publisher's.
	HeadlineBy string
	Subtitle   *string
	// The translations are of the publisher's own texts in the message language
	// asked; nil when there is none.
	HeadlineTranslation, SubtitleTranslation *translation.Result
}

// TimelineHour is one hour of today on a motorway: whether it has begun,
// whether the road operator's listing was observed in it, and the jams it
// listed then.
type TimelineHour struct {
	Start    time.Time
	Hour     int
	Reached  bool
	Observed bool
	Jams     int
	Items    []TimelineJam
}

// Timeline is today (Europe/Berlin) on a motorway, hour by hour.
type Timeline struct {
	Road  string
	Day   string
	Hours []TimelineHour
}

// TimelineBounds are the instants of today's Berlin midnight and the next
// one, at now.
func TimelineBounds(now time.Time) (start, end time.Time) {
	b := now.In(berlinZone)
	start = time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, berlinZone)
	return start, start.AddDate(0, 0, 1)
}

// TimelineOf is today on the road from its ledger rows at now, as the
// platform's motorway page draws its day: the day is walked by the hour
// from Berlin midnight to the next, so a day of a clock change has its 23
// or 25 hours, each named by its Berlin wall hour. An hour after now's is
// not reached; a reached hour with no row was not observed, never quiet.
func TimelineOf(road string, rows []TimelineRow, now time.Time) Timeline {
	start, end := TimelineBounds(now)
	by := make(map[int64]TimelineRow, len(rows))
	for _, r := range rows {
		by[r.Start.Unix()] = r
	}
	nowHour := now.Truncate(time.Hour)
	out := Timeline{Road: road, Day: start.Format(time.DateOnly), Hours: []TimelineHour{}}
	for t := start; t.Before(end); t = t.Add(time.Hour) {
		h := TimelineHour{Start: t.UTC(), Hour: t.In(berlinZone).Hour(), Reached: !t.After(nowHour), Items: []TimelineJam{}}
		if r, ok := by[t.Unix()]; ok && h.Reached {
			h.Observed, h.Jams = true, len(r.Titles)
			for i, title := range r.Titles {
				if i == TimelineItemsMax {
					break
				}
				j := TimelineJam{Headline: title}
				if i < len(r.Subtitles) && r.Subtitles[i] != "" {
					s := r.Subtitles[i]
					j.Subtitle = &s
				}
				h.Items = append(h.Items, j)
			}
		}
		out.Hours = append(out.Hours, h)
	}
	return out
}
