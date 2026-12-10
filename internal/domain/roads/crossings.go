package roads

// The crossings card of a motorway page, as the platform's page builds it:
// every interchange (Autobahnkreuz) and triangle (Autobahndreieck) of the
// road in its order, with the motorways that meet it there, each at its own
// point of the interchange with its lamp at that point.

// Interchange points of two motorways are one interchange when they carry
// the same name within InterchangeNameM of each other, or lie within
// InterchangeSameM whatever their names: the platform's interchange read,
// the location code list alone.
const (
	InterchangeNameM = 3_000
	InterchangeSameM = 200
)

// JunctionRef is one junction point of a motorway: the road and the point's
// location code.
type JunctionRef struct {
	Road string
	Code int
}

// CrossingRow is one pair of the interchange read: an interchange or
// triangle point of the road (Code, Junction) and the first point (by
// location code) of another motorway (Meets) that is the same interchange,
// its own junction (MeetsAt; Name empty when the list names it not).
type CrossingRow struct {
	Code     int
	Junction Junction
	Meets    JunctionRef
	MeetsAt  Junction
}

// CrossingRoad is one motorway an interchange meets: the motorway, its own
// point of the interchange, and its lamp there (nil when not judged).
type CrossingRoad struct {
	Road string
	Code int
	At   Junction
	Lamp *Lamp
	// Stale is whether the road operator's reading of that motorway, read
	// for its lamp, is not fresh: the platform's crossing lamp then shows
	// grey, its reading no longer current (lampShown).
	Stale bool
}

// Judged reports whether the motorway's lamp can be judged at its point:
// the point is one of its junctions (it has a name), as the platform's
// card judges the lamp of the other motorway's page at that junction only.
func (c CrossingRoad) Judged() bool { return c.At.Name != "" }

// Crossing is one interchange of the road with its kilometre (nil when it
// lies on no chain of the road's line) and the motorways it meets, in the
// read's order.
type Crossing struct {
	Junction Junction
	Km       *float64
	Roads    []CrossingRoad
}

// CrossingsOf are the rows in the register's road order, each interchange
// once with every motorway it meets and its kilometre (junctionKm); a row
// whose point is no named junction of the register is left out, as the
// platform's card lists the page's junctions only.
func CrossingsOf(r Register, rows []CrossingRow) []Crossing {
	byCode := map[int][]CrossingRow{}
	for _, x := range rows {
		byCode[x.Code] = append(byCode[x.Code], x)
	}
	var out []Crossing
	for _, j := range r.Junctions {
		xs := byCode[j.Code]
		if len(xs) == 0 {
			continue
		}
		c := Crossing{Junction: xs[0].Junction, Km: j.Km}
		for _, x := range xs {
			c.Roads = append(c.Roads, CrossingRoad{Road: x.Meets.Road, Code: x.Meets.Code, At: x.MeetsAt})
		}
		out = append(out, c)
		// A junction listed twice in the register is one crossing.
		delete(byCode, j.Code)
	}
	return out
}

// CrossingsRead is the interchange read of one motorway: its crossings in
// road order, and, for each other motorway's point the lamp is judged at,
// that point's lamp page: the situations placed at that junction (nearest
// it within JunctionReachM), the weather warnings whose area holds a point
// of that road placed there, the sources read, and its Land's coverage.
type CrossingsRead struct {
	Crossings []Crossing
	// Related are the road's related motorways (RelatedOf), each judged
	// at the other's junction there as a crossing is.
	Related []Related
	Pages   map[JunctionRef]Page
}
