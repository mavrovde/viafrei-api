package httpapi

import (
	"context"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/parking"
)

// ParkingForecastBand is a span of hours with its forecast class.
type ParkingForecastBand struct {
	Class string `json:"class" enum:"green,yellow,red" doc:"How full the publisher forecasts the site to be: green (spaces likely), yellow (few), red (likely full). Open enumeration."`
	From  string `json:"fromTime" example:"09:00" doc:"Its start, local time."`
	To    string `json:"toTime" example:"10:00" doc:"Its end, local time; earlier than fromTime when it runs over midnight."`
}

// ParkingForecast is how full a site's publisher forecasts it to be.
type ParkingForecast struct {
	Class        string                `json:"class" enum:"green,yellow,red" doc:"The class of the hour asked: green (spaces likely), yellow (few), red (likely full). A forecast, never a count of now: occupancy is the live report. Open enumeration."`
	DayType      string                `json:"dayType" enum:"weekday,saturday,sunday" doc:"The type of day it is the forecast for. A forecast day runs from 06:00 to 06:00 of the next morning; a public holiday is no type of its own."`
	Bands        []ParkingForecastBand `json:"bands" doc:"The bands from now on, never empty: the first always holds the Berlin clock hour of meta.generatedAt, the later ones follow in the same forecast day. A site with no band for that hour has no forecast (null). An answer with a forecast is fresh until the next full hour at most (max-age)."`
	ValidFrom    string                `json:"validFrom" format:"date" doc:"The day the publisher's edition is valid from."`
	SourceFamily string                `json:"sourceFamily" doc:"The source family of the forecast; its attribution is in meta.attribution."`
}

func clockHour(h int) string { return time.Date(2000, 1, 1, h, 0, 0, 0, time.UTC).Format("15:04") }

// siteForecast is the forecast of the i-th listed site; nil when not read or
// none is published.
func siteForecast(a *parking.Around, i int) *ParkingForecast {
	if a == nil || a.Forecasts == nil || a.Forecasts[i] == nil {
		return nil
	}
	f := a.Forecasts[i]
	out := &ParkingForecast{Class: f.Bands[0].Class, DayType: f.DayType, ValidFrom: f.ValidFrom, SourceFamily: f.Family, Bands: make([]ParkingForecastBand, len(f.Bands))}
	for j, b := range f.Bands {
		out.Bands[j] = ParkingForecastBand{Class: b.Class, From: clockHour(b.FromHour), To: clockHour(b.ToHour)}
	}
	return out
}

// forecastUnread is the warning of a list whose forecast could not be read.
const forecastUnread = "The publishers' forecast could not be read: a null forecast here is not known, not absent."

// noteForecast tells the cache that an answer with a forecast holds until
// the next full hour: the bands begin and end on one. One whose forecast
// could not be read says so and is read again after
// cache.cards_failed_max_age.
func (s *server) noteForecast(ctx context.Context, a *parking.Around, at time.Time, m *DataMeta) {
	if a == nil {
		return
	}
	if a.ForecastUnread {
		m.Warnings = append(m.Warnings, DataWarning{Code: "partial", Detail: forecastUnread})
		noteChangesAt(ctx, at.Add(s.cfg.Cache.CardsFailedMaxAge))
		noteShown(ctx, "parking forecast unread")
	}
	if a.Forecasts == nil {
		return
	}
	hour := at.In(berlin).Truncate(time.Hour)
	noteBound(ctx, hour.Add(time.Hour))
	noteShown(ctx, "parking forecast at "+hour.Format(time.RFC3339))
}
