package transit

import (
	"encoding/json"
	"os"
	"testing"
)

// testdata/map_delay_state.json is what the platform's own rule (saStateOf,
// run by Node over the digest's source) states for each count of
// departures, cancelled and late departures: every whole count to 12, 6 and
// 8, the thresholds at 40 and 100 departures, and a negative count.
func TestTheDelayStateIsThePlatformsOverEveryCount(t *testing.T) {
	b, err := os.ReadFile("testdata/map_delay_state.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows [][4]any
	if err := json.Unmarshal(b, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) < 800 {
		t.Fatalf("%d rows", len(rows))
	}
	for _, r := range rows {
		c := MapDelayCounts{Departures: int(r[0].(float64)), Cancelled: int(r[1].(float64)), Late: int(r[2].(float64))}
		got := MapDelayStateOf(c)
		want, _ := r[3].(string)
		if (got == nil) != (want == "") || got != nil && string(*got) != want {
			t.Errorf("%+v: %v, the platform %q", c, got, want)
		}
	}
}

// The notice names the dataset the first credited text quotes, else the
// platform's own name of it, in German or English, English for any other
// language.
func TestTheDelayNoticeNamesTheQuotedDataset(t *testing.T) {
	texts := []string{"DB InfraGO AG", "DELFI e.V., Datensätze „DELFI-Realtime SIRI ET (Bahn)“, CC BY-SA", "„Other“"}
	if got := MapDelayNotice("de", texts); got != "Die Bahn-Ebene mit Verspätungsfarben und markierten Linien beruht auf Daten aus DELFI-Realtime SIRI ET (Bahn), die unter CC BY-SA (Share-alike) stehen: wer sie weitergibt oder daraus etwas Neues ableitet, muss das Ergebnis unter derselben Lizenz und mit diesen Quellenangaben weitergeben. Diese Ebene geben wir weiter unter CC BY-SA 4.0." {
		t.Errorf("de: %q", got)
	}
	want := "The rail layer with delay colours and highlighted lines is based on data from DELFI-Realtime SIRI ET licensed CC BY-SA (share-alike): anyone who passes it on, or builds something on it, must release the result under the same licence and with these attributions. We release this layer under CC BY-SA 4.0."
	if got := MapDelayNotice("en", nil); got != want {
		t.Errorf("en: %q", got)
	}
	if got := MapDelayNotice("fr", texts[:1]); got != want {
		t.Errorf("fr: %q", got)
	}
}
