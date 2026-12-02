package roads

// MotorwayCount is one motorway's Autobahn GmbH situations in force in a
// Land, by the four kinds the motorway summary counts: closures, jams,
// warnings (the warnings that are not jams) and roadworks.
type MotorwayCount struct {
	Road   string
	Counts SituationCounts
}
