package geo

import "math"

// Cell is an axial-coordinate hexagon (pointy-top) of about 400 m radius.
// Pure Go, no cgo (H3 would break the Windows build); good enough for
// "are these two orders close" and for demand/supply per area.
type Cell struct{ Q, R int }

const (
	cellSizeM  = 400.0 // centre to corner
	refLatDeg  = 12.97 // fixed projection latitude (one city), so cells are stable
	mPerDegLat = 110574.0
	mPerDegLng = 111320.0
)

// CellOf maps a coordinate to its cell via a local equirectangular projection.
func CellOf(lat, lng float64) Cell {
	x := lng * mPerDegLng * math.Cos(refLatDeg*math.Pi/180)
	y := lat * mPerDegLat
	q := (math.Sqrt(3)/3*x - y/3) / cellSizeM
	r := (2.0 / 3 * y) / cellSizeM
	return round(q, r)
}

func round(q, r float64) Cell {
	s := -q - r
	rq, rr, rs := math.Round(q), math.Round(r), math.Round(s)
	dq, dr, ds := math.Abs(rq-q), math.Abs(rr-r), math.Abs(rs-s)
	switch {
	case dq > dr && dq > ds:
		rq = -rr - rs
	case dr > ds:
		rr = -rq - rs
	}
	return Cell{int(rq), int(rr)}
}

// CellDistance is the number of cell steps between a and b.
func CellDistance(a, b Cell) int {
	dq, dr := a.Q-b.Q, a.R-b.R
	return (abs(dq) + abs(dr) + abs(dq+dr)) / 2
}

// KRing returns c and every cell within k steps (1, 7, 19, 37...).
func KRing(c Cell, k int) []Cell {
	out := make([]Cell, 0, 3*k*(k+1)+1)
	for dq := -k; dq <= k; dq++ {
		for dr := max(-k, -dq-k); dr <= min(k, -dq+k); dr++ {
			out = append(out, Cell{c.Q + dq, c.R + dr})
		}
	}
	return out
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
