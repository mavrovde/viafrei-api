package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestParkingAroundIsServed: listParkingOptions carries meta.around and each
// site's nearby amenities, getNearby the OpenStreetMap car parks, each
// answer matching the contract.
func TestParkingAroundIsServed(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "FR-BRIEF-005")
	d := "2026-10-27"
	name := "Oper"
	a := &parking.Around{
		Nearby:   [][]parking.Nearby{{{Amenity: "cafe", Name: new("Eck"), Metres: 9, At: geo.Point{Lat: 1, Lon: 2}, ExtractDate: &d}}, {}},
		OSMAsked: true,
		OSMCarParks: []parking.OSMCarPark{{ID: "way/1", Name: &name, At: geo.Point{Lat: 3, Lon: 4}, DistanceM: 12.5, ExtractDate: &d,
			Rule: parking.Rule{Who: []string{parking.WhoCustomers}, StatedBy: []string{"access"}}}},
		OSMPage:     parking.OSMPage{Offset: 20, Limit: 1, HasMore: true, Mapped: 40},
		ContextRead: true,
		Context: []parking.ContextRow{{Kind: "coach_parking", Family: "src-alpha-parking", ID: "x", Facts: map[string]any{"coaches": 3.0},
			LastSeenAt: time.Date(2026, 11, 25, 8, 0, 0, 0, time.UTC), Total: 1, PartsIn: 1}},
	}
	// Both operations carry it, and each answer matches the contract.
	f := everyAnswer()
	f.parking.Around = a
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/parking-options?at=52.52,13.405&osm_cursor=20", bearer)
	if f.gotPark.CarParksFrom != 20 {
		t.Errorf("osm_cursor asked from %d", f.gotPark.CarParksFrom)
	}
	for _, want := range []string{`"whoMayPark":["customers"],"forVehicles":null,"ruleStatedBy":["access"]`, `"osmPage":{"limit":1,"hasMore":true,"nextCursor":"21","total":40}`, `"around":{"osmCarParks":[{"id":"way/1"`, `"osmDataAsOf":"2026-10-27"`, `"roadContext":[{"kind":"coach_parking"`, `"nearbyAmenities":[{"kind":"cafe"`} {
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), want) {
			t.Errorf("listParkingOptions lacks %s: %d %s", want, w.Code, w.Body)
		}
	}
	pk := f.parking
	f.nearby = features.NearbyAnswer{Parking: &pk, Meta: features.Answer[struct{}]{At: fixedNow}, Parts: []features.PartResult{{Part: "parking", Status: features.StatusOK}}}
	w = do(t, h, http.MethodGet, "/v1/nearby?at=50.94,6.96&categories=parking", bearer)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"osmParking":[{"id":"way/1"`) || !strings.Contains(w.Body.String(), `"osmParkingTotal":40`) {
		t.Errorf("getNearby: %d %s", w.Code, w.Body)
	}
	pk.Around = nil
	w = do(t, h, http.MethodGet, "/v1/nearby?at=50.94,6.96&categories=parking", bearer)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), `"osmParking"`) {
		t.Errorf("getNearby without: %d %s", w.Code, w.Body)
	}
}

// TestParkingShareAlikeApartIsServed: share_alike=apart asks for the
// share-alike blocks, each served under meta.around.shareAlike, and a
// folded site names its twins' families; the default asks none.
func TestParkingShareAlikeApartIsServed(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "LIC-010")
	f := everyAnswer()
	f.parking.Items[0].Also = []string{"src-delta-parking"}
	road, truck := "A 7", 40
	f.parking.Items[0].Road, f.parking.Items[0].CapacityTruck = &road, &truck
	f.parking.Around = &parking.Around{ShareAlike: []parking.ShareAlikeBlock{
		{Family: "src-alpha-parking", Sites: []parking.Site{f.parking.Items[0]}, HasMore: true},
		{Family: "src-beta-parking", Sites: []parking.Site{}}}}
	offer := "https://example.org/copy"
	f.parking.Families = append(f.parking.Families,
		provenance.Family{Source: access.Source{Family: "src-alpha-parking", Publisher: "Alpha", Licence: "ODbL 1.0", LicenceURL: "https://example.org/odbl", ShareAlike: true, ShareAlikeOffer: &offer}},
		provenance.Family{Source: access.Source{Family: "src-beta-parking", Publisher: "Beta", Licence: "CC BY-SA", LicenceURL: "https://example.org/by-sa", ShareAlike: true}})
	// The database is named as its facts name it; where they name none, none is
	// (a publisher's name is no database's).
	defer answers.Use(answers.Use(answerseed.Set(answers.Registered{Source: "src-alpha-parking", Answers: []byte(`{"database_name": "Alpha Park"}`)})))
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/parking-options?at=52.52,13.405&share_alike=apart", bearer)
	for _, want := range []string{
		`"shareAlike":[{"sourceFamily":"src-alpha-parking","database":"other","databaseName":"Alpha Park","offer":"These entries come from our database derived from “Alpha Park”`,
		`"hasMore":true}`, `"alsoSourceFamilies":["src-delta-parking"]`,
		`{"sourceFamily":"src-beta-parking","database":"other","databaseName":"","offer":null,"sites":[]`, `"alsoSourceFamilies":["src-delta-parking"],"road":"A 7","capacityTruck":40`} {
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), want) {
			t.Errorf("listParkingOptions lacks %s: %d %s", want, w.Code, w.Body)
		}
	}
	if !f.gotPark.ShareAlikeApart {
		t.Error("share_alike=apart did not ask apart")
	}
	if w = do(t, h, http.MethodGet, "/v1/parking-options?at=52.52,13.405&share_alike=listed", bearer); w.Code != http.StatusOK || f.gotPark.ShareAlikeApart {
		t.Errorf("listed: %d, apart %v", w.Code, f.gotPark.ShareAlikeApart)
	}
	if w = do(t, h, http.MethodGet, "/v1/parking-options?at=52.52,13.405&share_alike=both", bearer); w.Code != http.StatusBadRequest {
		t.Errorf("an unknown value: %d", w.Code)
	}
}

// TestParkingDisabledBaysAreServed: include=disabled_bays answers the
// disabled-badge bays within 1000 m, the three nearest, under
// meta.around.disabledBays, crediting the families of the bays it lists
// (each once) and no other; without it none is read; a failed bays read
// fails the answer.
func TestParkingDisabledBaysAreServed(t *testing.T) {
	req.Covers(t, "FR-PARK-001", "FR-PARK-002")
	f := everyAnswer()
	f.parking.Around = nil
	bays, unlisted := transitFamily, transitFamily
	bays.Source.Family, unlisted.Source.Family = "src-alpha-bays", "src-beta-bays"
	f.bays = features.BaysAnswer{Bays: parking.Bays{Items: []parking.Bay{{ID: "b1", Kind: "disabled", Location: geo.Point{Lat: 51.51, Lon: 7.46}, DistanceM: 40,
		Family: "src-alpha-bays"}}, Counts: parking.BayCounts{Total: 5, Sensors: 5}},
		Meta: features.Answer[struct{}]{Families: []provenance.Family{bays, unlisted, bays}, At: fixedNow}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/parking-options?at=51.51,7.46&include=disabled_bays", bearer)
	body := w.Body.String()
	for _, want := range []string{`"around":{"osmCarParks":null,"osmDataAsOf":null,"roadContext":null,"disabledBays":{"kind":"disabled","counts":{"total":5,`,
		`"bays":[{"id":"b1","kind":"disabled"`, `"family":"src-alpha-bays"`} {
		if w.Code != http.StatusOK || !strings.Contains(body, want) {
			t.Errorf("listParkingOptions lacks %s: %d %s", want, w.Code, body)
		}
	}
	if strings.Contains(body, `"family":"src-beta-bays"`) || strings.Count(body, `"family":"src-alpha-bays","domain"`) != 1 {
		t.Errorf("credits a family it lists no bay of, or one twice: %s", body)
	}
	if q := f.gotBays; q.Kind != "disabled" || q.RadiusM != 1000 || q.Limit != 3 || q.OnlyFree || q.At != (geo.Point{Lat: 51.51, Lon: 7.46}) {
		t.Errorf("bays asked %+v", q)
	}
	f.gotBays = parking.BayQuery{}
	if w = do(t, h, http.MethodGet, "/v1/parking-options?at=51.51,7.46", bearer); w.Code != http.StatusOK || f.gotBays.Kind != "" || strings.Contains(w.Body.String(), "disabledBays") {
		t.Errorf("without include: %d %+v", w.Code, f.gotBays)
	}
	assertProblem(t, do(t, h, http.MethodGet, "/v1/parking-options?at=51.51,7.46&include=everything", bearer), 400, "invalid-parameter")
	f.err = access.ErrNonePermitted
	assertProblem(t, do(t, h, http.MethodGet, "/v1/parking-options?at=51.51,7.46&include=disabled_bays", bearer), 403, "source-not-permitted")
}
