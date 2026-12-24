package tracking

import (
	"testing"

	"github.com/stretchr/testify/require"
)

var (
	rest = Point{35.00, 139.00}
	drop = Point{35.02, 139.00} // about 2.2 km north of the restaurant
)

func TestETANoRiderIsUnknown(t *testing.T) {
	_, ok := ETASeconds("READY", nil, rest, drop)
	require.False(t, ok)
}

func TestETAFinishedOrdersHaveNone(t *testing.T) {
	r := Point{35.0, 139.0}
	for _, s := range []string{"DELIVERED", "CANCELLED"} {
		_, ok := ETASeconds(s, &r, rest, drop)
		require.False(t, ok, s)
	}
}

func TestETABeforePickupCountsBothLegs(t *testing.T) {
	r := Point{35.01, 139.00} // halfway between restaurant... 1.1 km south-of-drop
	before, ok := ETASeconds("ACCEPTED", &r, rest, drop)
	require.True(t, ok)
	after, ok := ETASeconds("PICKED_UP", &r, rest, drop)
	require.True(t, ok)
	require.Greater(t, before, after, "before pickup the rider still has to reach the restaurant")
}

func TestETAShrinksAsRiderApproaches(t *testing.T) {
	far, _ := ETASeconds("PICKED_UP", &Point{35.0, 139.0}, rest, drop)
	near, _ := ETASeconds("PICKED_UP", &Point{35.019, 139.0}, rest, drop)
	require.Greater(t, far, near)
	require.GreaterOrEqual(t, near, 0)
}

func TestETAScale(t *testing.T) {
	// 2.2 km straight, x1.3 road factor, at 20 km/h is roughly 515 s.
	got, _ := ETASeconds("PICKED_UP", &Point{35.0, 139.0}, rest, drop)
	require.InDelta(t, 515, got, 40)
}
