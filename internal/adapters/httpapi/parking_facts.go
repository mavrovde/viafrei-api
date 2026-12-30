package httpapi

import (
	"context"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/openinghours"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
)

// ParkingFacts are what a parking site's own publisher states of it beside
// its occupancy (sourceFamily, never another source).
type ParkingFacts struct {
	OpeningState     string          `json:"openingState" enum:"open,closed,unknown" doc:"Whether the site is open now by its published hours: unknown when it publishes none, when they do not say what holds today, or when they cannot be read. It is not the occupancy's state."`
	OpenUntil        *time.Time      `json:"openUntil" nullable:"true" doc:"When an open site closes; null when it is not open, never closes, or the hours do not say."`
	OpensAt          *time.Time      `json:"opensAt" nullable:"true" doc:"When a closed site opens next; null when it is not closed or the hours do not say."`
	OpeningHours     *OpeningHours   `json:"openingHours" doc:"The site's published opening hours; null when it publishes none."`
	Fee              *ParkingFee     `json:"fee" doc:"What parking costs, as published; null when it is not stated, which is not that it is free."`
	MaxStay          *ParkingMaxStay `json:"maxStay" doc:"The longest stay allowed, as published; null when it is not stated, which is not that it is unlimited."`
	Note             *string         `json:"note" nullable:"true" doc:"The publisher's note on the site in its own words, mostly German; null when there is none."`
	Address          *PostalAddress  `json:"address" doc:"The site's published address in its parts; null when none is published in parts."`
	AddressText      *string         `json:"addressText" nullable:"true" doc:"The site's address or a description of where it lies, as one text, where the publisher writes it so; else null."`
	CapacityTotal    *int            `json:"capacityTotal" nullable:"true" doc:"All spaces of the site by its publisher's static data, not a live count; null when it is not stated."`
	CapacityDisabled *int            `json:"capacityDisabled" nullable:"true" doc:"The bays for disabled drivers. 0 is stated as none; null is not stated, and there may be some."`
	FactsUpdatedAt   *time.Time      `json:"factsUpdatedAt" nullable:"true" doc:"When the publisher last changed its record of the site (its name, hours, fee, address and spaces); null when it does not say."`
	FactsReadAt      *time.Time      `json:"factsReadAt" nullable:"true" doc:"When that record was last read from the publisher."`
	SharedFacts
}

// ParkingFee is what parking costs.
type ParkingFee struct {
	Charged *bool   `json:"charged" nullable:"true" doc:"True when parking costs money, false when it is free, null when the published words do not say, or say both."`
	Text    *string `json:"text" nullable:"true" doc:"The fee in the publisher's own words, mostly German; null when only its hours are published."`
	Hours   *string `json:"hours" nullable:"true" doc:"The hours a fee is due in, as published; null when they are not stated."`
	// Condition is additive.
	Condition *string `json:"condition" nullable:"true" doc:"The fee's condition as stated, in the notation of OpenStreetMap, where it is more than hours: no @ (stay < 2 hours). charged is then null unless every part of the statement says the same. Null when there is none."`
}

// ParkingMaxStay is the longest stay allowed.
type ParkingMaxStay struct {
	Minutes   *int   `json:"minutes" nullable:"true" doc:"The longest stay in minutes; null when it is unlimited or could not be read."`
	Unlimited bool   `json:"unlimited" doc:"True when the publisher states that there is no limit."`
	Text      string `json:"text" doc:"The longest stay in the publisher's own words; a source that states a number of minutes alone is given as 120 min, one that states no limit as unlimited."`
}

// parkingFacts states the facts of the site id at the instant of the answer.
func parkingFacts(ctx context.Context, id string, f parking.Facts, at time.Time) ParkingFacts {
	out := ParkingFacts{OpeningState: openinghours.Unknown, Note: f.Note, CapacityTotal: f.CapacityTotal, CapacityDisabled: f.CapacityDisabled,
		FactsUpdatedAt: utc(f.UpdatedAt), FactsReadAt: utc(f.ReadAt), Fee: parkingFee(f.Fee), MaxStay: parkingMaxStay(f.MaxStay), SharedFacts: sharedFacts(f.Facts)}
	if f.Hours != nil {
		s := f.Hours.StatusAt(at)
		noteOpening(ctx, id, s)
		out.OpeningState, out.OpenUntil, out.OpensAt, out.OpeningHours = s.State, utc(s.Until), utc(s.OpensAt), openingHours(*f.Hours, at)
	}
	if a := f.Address; a != nil {
		out.AddressText = a.Text
		if v := (PostalAddress{Street: a.Street, Number: a.Number, Postcode: a.Postcode, Place: a.Place}); v != (PostalAddress{}) {
			out.Address = &v
		}
	}
	return out
}
