package roads_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// A count is told with its period or not at all, a name the source does not
// write is null, and what is no count, no day and no page is left out.
func TestSpeedFactsOf(t *testing.T) {
	req.Covers(t, "ENV-040")
	from, to := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2024, 12, 31, 0, 0, 0, 0, time.UTC)
	const none = `{"Reason":null,"Link":null,"OfficePhone":null,"OfficeEmail":null,"Counts":null}`
	for name, c := range map[string]struct {
		facts    string
		from, to *time.Time
		want     string
	}{
		"nothing published": {`null`, &from, &to, none},
		"a year's cases": {`{"cases": 13071}`, &from, &to,
			`{"Reason":null,"Link":null,"OfficePhone":null,"OfficeEmail":null,"Counts":{"Cases":13071,"Checks":null,"Vehicles":null,"Violations":null,"From":"2024-01-01","To":"2024-12-31"}}`},
		"cases without their period": {`{"cases": 13071}`, &from, nil, none},
		"no first day":               {`{"checks": 3}`, nil, &to, none},
		"a log of checks": {`{"checks": 4, "vehicles": 2147, "violations": 0, "firstChecked": "2026-01-09", "lastChecked": "2026-09-14"}`, nil, nil,
			`{"Reason":null,"Link":null,"OfficePhone":null,"OfficeEmail":null,"Counts":{"Cases":null,"Checks":4,"Vehicles":2147,"Violations":0,"From":"2026-01-09","To":"2026-09-14"}}`},
		"a day that is none": {`{"checks": 4, "firstChecked": "Januar", "lastChecked": "2026-09-14"}`, nil, nil, none},
		"no counts":          {`{"cases": -1, "checks": 1.5, "vehicles": "many", "violations": 1e12}`, &from, &to, none},
		"the words of a town": {`{"reason": " Schulweg ", "link": "https://example.org/messen", "officePhone": "0123/4567", "officeEmail": "amt@example.org"}`, nil, nil,
			`{"Reason":"Schulweg","Link":"https://example.org/messen","OfficePhone":"0123/4567","OfficeEmail":"amt@example.org","Counts":null}`},
		"an http page":   {`{"link": "http://example.org"}`, nil, nil, `{"Reason":null,"Link":"http://example.org","OfficePhone":null,"OfficeEmail":null,"Counts":null}`},
		"no page":        {`{"link": "javascript:x", "reason": " "}`, nil, nil, none},
		"another's name": {`{"grund": "Lärmschutz"}`, nil, nil, none},
	} {
		var facts map[string]any
		if err := json.Unmarshal([]byte(c.facts), &facts); err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(roads.SpeedFactsOf(facts, c.from, c.to))
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %s %v, want %s", name, got, err, c.want)
		}
	}
}
