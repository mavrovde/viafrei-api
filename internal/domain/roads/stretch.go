package roads

import (
	"errors"
	"strconv"
	"strings"
)

// ErrUnknownExit means an asked exit is no named junction of the road.
var ErrUnknownExit = errors.New("roads: no junction of the road with this id")

// StretchQuery asks for the stretch of a motorway between two of its exits,
// by the ids listMotorways gives them ("<country>:<table>:<location code>");
// either may be empty: the stretch then runs from the road's first junction,
// or to its last.
type StretchQuery struct {
	From, To string
}

// Stretch is a stretch read on the road's register, as the platform's
// motorway page reads a stretch from its address: every named junction of
// the road in its order (Lats, Lons), the stretch's bounds in that order
// from 1 (Lo to Hi, both included), and the location codes of the
// junctions inside it. A situation is in the stretch when the junction
// nearest its point, within JunctionReachM (the later one on a tie), lies
// inside; one placed at no junction is in no stretch.
type Stretch struct {
	Lats, Lons []float64
	Lo, Hi     int
	Codes      []int32
}

// exitPrefix is the country and table of every exit id: the German
// location-code list.
const exitPrefix = "58:1:"

// StretchOf reads q on the register r: nil when q names neither exit or
// names the whole road (the platform's page then shows the road), else the
// stretch between the two exits in road order, whichever is named first.
// An id that is no junction of r is ErrUnknownExit, never guessed.
func StretchOf(r Register, q StretchQuery) (*Stretch, error) {
	if q.From == "" && q.To == "" {
		return nil, nil
	}
	at := func(id string, missing int) (int, error) {
		if id == "" {
			return missing, nil
		}
		code, ok := strings.CutPrefix(id, exitPrefix)
		if n, err := strconv.Atoi(code); ok && err == nil {
			for i, j := range r.Junctions {
				if j.Code == n {
					return i, nil
				}
			}
		}
		return 0, ErrUnknownExit
	}
	last := len(r.Junctions) - 1
	a, err := at(q.From, 0)
	if err != nil {
		return nil, err
	}
	b, err := at(q.To, last)
	if err != nil {
		return nil, err
	}
	lo, hi := min(a, b), max(a, b)
	if lo == 0 && hi == last {
		return nil, nil
	}
	out := &Stretch{Lats: make([]float64, len(r.Junctions)), Lons: make([]float64, len(r.Junctions)), Lo: lo + 1, Hi: hi + 1}
	for i, j := range r.Junctions {
		out.Lats[i], out.Lons[i] = j.Lat, j.Lon
		if i >= lo && i <= hi {
			out.Codes = append(out.Codes, int32(j.Code)) //nolint:gosec // a location code has at most five digits
		}
	}
	return out, nil
}
