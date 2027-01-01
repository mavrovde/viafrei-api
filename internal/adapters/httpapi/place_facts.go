package httpapi

import (
	"context"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/openinghours"
	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
)

// SharedFacts are the facts a place of any kind and source may state.
type SharedFacts struct {
	Website       *string        `json:"website" nullable:"true" doc:"The place's own web page, as its source states it; null when none is stated or it may not be given."`
	Phone         *string        `json:"phone" nullable:"true" doc:"The telephone number for the public, as its source states it, never a mobile number; null when none is stated or it may not be given (small practices, one-person firms)."`
	Wheelchair    *string        `json:"wheelchair" nullable:"true" enum:"yes,limited,no,designated" doc:"Whether a wheelchair user can use the place: limited = in part, or with help; designated = made for wheelchair users. Null when not stated, which is not no. Open enumeration; leave out an unknown value."`
	Payment       *PlacePayment  `json:"payment" doc:"The means of payment stated; null when none is."`
	MaxHeight     *PlaceHeight   `json:"maxHeight" doc:"The greatest height of a vehicle; null when it is not stated, which is not that there is no limit."`
	MoreFacts     map[string]any `json:"moreFacts" nullable:"true" doc:"What the place states of its kind and no other member holds, by name: a word of the source, most often yes, no, only or limited, or a number; several words of one fact are parted by semicolons. The names: parking (how a car park is built: surface, multi-storey, underground, rooftop, street_side, lane, carports, sheds, garage_boxes, half_on_kerb, on_kerb, shoulder), park_ride, supervised, attended, video, covered, lit, surface, elevator, capacity_women, capacity_parent, capacity_charging, capacity_motorcycle, hgv, bus, motorcar, motorcycle, motorhome, caravan, access_condition; kitchen_hours, outdoor_seating, indoor_seating, vegetarian, vegan, halal, kosher, gluten_free, lactose_free, takeaway, delivery, drive_through, breakfast, reservation, smoking; organic, self_service, second_hand; toilets, toilets_wheelchair, changing_table, dogs, internet_access, internet_access_fee, level; speciality, dispensing, emergency; cash_machine, social_facility, social_facility_for; sport, religion, denomination, stars, rooms, beds, shower; compressed_air, car_wash, shop, fuels, network; operator_withheld (yes: an operator is stated and not shown, for it may be a person), operator_private (yes: stated is only that the place is run privately). An open list: leave out a name or a word you do not know. A name that is missing is not stated, never no; null when none is stated."`
	FactsStatedOn *string        `json:"factsStatedOn" nullable:"true" format:"date" doc:"The day the place's facts were last confirmed on the spot, where the source says so; null when it does not. Not the day we read them."`
}

// PlacePayment are the means of payment a place states.
type PlacePayment struct {
	Accepted []string `json:"accepted" enum:"cash,coins,notes,cards,girocard,debit_cards,credit_cards,visa,mastercard,maestro,american_express,contactless,apple_pay,google_pay,app,electronic_purses,fuel_cards,account_cards,invoice,other" doc:"The means it takes; empty when none is stated. Open enumeration; treat an unknown value as other."`
	Refused  []string `json:"refused" enum:"cash,coins,notes,cards,girocard,debit_cards,credit_cards,visa,mastercard,maestro,american_express,contactless,apple_pay,google_pay,app,electronic_purses,fuel_cards,account_cards,invoice,other" doc:"The means it states it does not take. One in neither list is not stated."`
}

// PlaceHeight is the greatest height of a vehicle.
type PlaceHeight struct {
	Centimetres *int `json:"centimetres" nullable:"true" doc:"The height in centimetres; null when there is no limit."`
	Unlimited   bool `json:"unlimited" doc:"True when it is stated that there is no limit."`
}

// StatedFacts are what OpenStreetMap states of a place beside its name, kind
// and address, whatever its kind; its credit is that of the place.
type StatedFacts struct {
	StatedHours
	Fee              *ParkingFee     `json:"fee" doc:"What using the place costs, as stated; null when it is not stated, which is not that it is free."`
	MaxStay          *ParkingMaxStay `json:"maxStay" doc:"The longest stay allowed; null when it is not stated, which is not that it is unlimited."`
	CapacityTotal    *int            `json:"capacityTotal" nullable:"true" doc:"The place's spaces as mapped, not a live count; null when not stated."`
	CapacityDisabled *int            `json:"capacityDisabled" nullable:"true" doc:"The spaces for disabled drivers. 0 is stated as none; null is not stated, and there may be some."`
	Cuisine          []string        `json:"cuisine" nullable:"true" doc:"What is cooked, in OpenStreetMap's words (pizza, italian, regional); null when not stated. An open vocabulary."`
	SharedFacts
}

// StatedHours are the opening hours a place states.
type StatedHours struct {
	OpeningState string        `json:"openingState" enum:"open,closed,unknown" doc:"Whether the place is open now by its stated hours, the public holidays of its Land included: unknown when none are stated, when they do not say what holds today, or when they cannot be read."`
	OpenUntil    *time.Time    `json:"openUntil" nullable:"true" doc:"When an open place closes; null when it is not open, never closes, or the hours do not say."`
	OpensAt      *time.Time    `json:"opensAt" nullable:"true" doc:"When a closed place opens next; null when it is not closed or the hours do not say."`
	OpeningHours *OpeningHours `json:"openingHours" doc:"The stated opening hours; null when none are."`
}

// sharedFacts states the facts of a place of any kind.
func sharedFacts(f placefacts.Facts) SharedFacts {
	out := SharedFacts{Website: f.Website, Phone: f.Phone, Wheelchair: f.Wheelchair, MoreFacts: f.More, FactsStatedOn: day(f.StatedOn)}
	if p := f.Payment; p != nil {
		out.Payment = &PlacePayment{Accepted: nonNil(p.Accepted), Refused: nonNil(p.Refused)}
	}
	if h := f.MaxHeight; h != nil {
		out.MaxHeight = &PlaceHeight{Centimetres: h.Centimetres, Unlimited: h.Unlimited}
	}
	return out
}

// statedFacts states the facts of the place id at the instant of the answer.
func statedFacts(ctx context.Context, id string, f placefacts.Facts, at time.Time) StatedFacts {
	return StatedFacts{StatedHours: statedHours(ctx, id, f.Hours, at), Fee: parkingFee(f.Fee), MaxStay: parkingMaxStay(f.MaxStay),
		CapacityTotal: f.Spaces, CapacityDisabled: f.SpacesDisabled, Cuisine: f.Cuisine, SharedFacts: sharedFacts(f)}
}

// statedHours states the hours of the place id at the instant of the answer.
func statedHours(ctx context.Context, id string, h *openinghours.Hours, at time.Time) StatedHours {
	if h == nil {
		return StatedHours{OpeningState: openinghours.Unknown}
	}
	s := h.StatusAt(at)
	noteOpening(ctx, id, s)
	return StatedHours{OpeningState: s.State, OpenUntil: utc(s.Until), OpensAt: utc(s.OpensAt), OpeningHours: openingHours(*h, at)}
}

func parkingFee(f *placefacts.Fee) *ParkingFee {
	if f == nil {
		return nil
	}
	return &ParkingFee{Charged: f.Charged, Text: f.Text, Hours: f.Hours, Condition: f.Condition}
}

func parkingMaxStay(s *placefacts.MaxStay) *ParkingMaxStay {
	if s == nil {
		return nil
	}
	return &ParkingMaxStay{Minutes: s.Minutes, Unlimited: s.Unlimited, Text: s.Text}
}
