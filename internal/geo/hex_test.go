package geo_test

import (
	"testing"

	"github.com/shoonya0/tomatolive/internal/geo"
	"github.com/stretchr/testify/require"
)

const lat0, lng0 = 12.9716, 77.5946

func TestSamePointSameCell(t *testing.T) {
	require.Equal(t, geo.CellOf(lat0, lng0), geo.CellOf(lat0, lng0))
}

func TestNearbyPointsShareCellFarOnesDoNot(t *testing.T) {
	a := geo.CellOf(lat0, lng0)
	require.Equal(t, a, geo.CellOf(lat0+0.0001, lng0+0.0001)) // ~15 m
	far := geo.CellOf(lat0+0.05, lng0)                        // ~5.5 km
	require.Greater(t, geo.CellDistance(a, far), 5)
}

func TestKRingSizeAndMembership(t *testing.T) {
	c := geo.CellOf(lat0, lng0)
	for k, want := range map[int]int{0: 1, 1: 7, 2: 19, 3: 37} {
		ring := geo.KRing(c, k)
		require.Len(t, ring, want)
		seen := map[geo.Cell]bool{}
		for _, x := range ring {
			require.LessOrEqual(t, geo.CellDistance(c, x), k)
			require.False(t, seen[x], "duplicate cell")
			seen[x] = true
		}
	}
}

func TestCellDistanceSymmetricAndNeighbours(t *testing.T) {
	c := geo.CellOf(lat0, lng0)
	for _, n := range geo.KRing(c, 1) {
		if n == c {
			continue
		}
		require.Equal(t, 1, geo.CellDistance(c, n))
		require.Equal(t, 1, geo.CellDistance(n, c))
	}
	require.Equal(t, 0, geo.CellDistance(c, c))
}

// Cell size is ~400 m: a hop of one cell is roughly 0.7 km centre to centre.
func TestCellSizeIsAboutAKilometre(t *testing.T) {
	a := geo.CellOf(lat0, lng0)
	b := geo.CellOf(lat0, lng0+0.02) // ~2.2 km east
	d := geo.CellDistance(a, b)
	require.GreaterOrEqual(t, d, 2)
	require.LessOrEqual(t, d, 4)
}
