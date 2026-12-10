package roads

// FuelServiceAreaM is how far around a Tank- und Rastanlage the platform's
// motorway fuel card looks for filling stations, in metres
// (FUEL_SERVICE_AREA_M): the station of the service area itself.
const FuelServiceAreaM = 400

// FuelJunctionM is how far around a junction the motorway fuel card looks,
// in metres (FUEL_JUNCTION_M): a station just off the exit.
const FuelJunctionM = 1500

// FuelAnchors are the points the platform's motorway fuel card asks around
// (fuelAnchorsOf), in road order, each with its radius in metres, whether
// it is a service area, its place on the line (from 1, every point of the
// line counted) and its location code; ServiceNames are the service areas'
// names by location code.
type FuelAnchors struct {
	Lons, Lats, Radius []float64
	Service            []bool
	Ord, Codes         []int
	ServiceNames       map[int]string
}

// FuelAnchorsOf are the fuel card's anchors on the register r for the
// stretch st (nil: the whole motorway): every service area and every named
// junction of the line, in its order. A service area is inside the stretch
// by its nearest junction (within JunctionReachM), and one near none is in
// no stretch.
func FuelAnchorsOf(r Register, st *Stretch) FuelAnchors {
	out := FuelAnchors{ServiceNames: map[int]string{}}
	names := make(map[int]string, len(r.Services))
	for _, s := range r.Services {
		names[s.Code] = s.Name
	}
	ord := 0
	for _, chain := range r.Line {
		for _, p := range chain {
			ord++
			if p.Junction < 0 && !p.Service {
				continue
			}
			j := p.Junction
			if j < 0 {
				j = junctionOf(r.Junctions, LatLon{p.Lat, p.Lon})
			}
			// Stretch bounds count from 1.
			if st != nil && (j < 0 || j+1 < st.Lo || j+1 > st.Hi) {
				continue
			}
			radius := float64(FuelJunctionM)
			if p.Service {
				radius = FuelServiceAreaM
				if n, ok := names[p.Code]; ok {
					out.ServiceNames[p.Code] = n
				}
			}
			out.Lons, out.Lats = append(out.Lons, p.Lon), append(out.Lats, p.Lat)
			out.Radius, out.Service = append(out.Radius, radius), append(out.Service, p.Service)
			out.Ord, out.Codes = append(out.Ord, ord), append(out.Codes, p.Code)
		}
	}
	return out
}

// FuelAlong is what a read of the fuel along a motorway places its stations
// by: the road's named junctions in its order, and the service areas'
// names by location code.
type FuelAlong struct {
	Junctions    []RegisterJunction
	ServiceNames map[int]string
}

// JunctionAt is the index of the named junction with the location code
// code, -1 when the code is none (a service area).
func (a FuelAlong) JunctionAt(code int) int {
	for i, j := range a.Junctions {
		if j.Code == code {
			return i
		}
	}
	return -1
}
