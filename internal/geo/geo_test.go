package geo

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHaversineMeters(t *testing.T) {
	require.InDelta(t, 0, HaversineMeters(35, 139, 35, 139), 0.001)
	// 0.01 deg latitude is about 1112 m
	require.InDelta(t, 1112, HaversineMeters(35, 139, 35.01, 139), 5)
	// Tokyo station to Shinjuku station is about 6.1 km
	require.InDelta(t, 6100, HaversineMeters(35.6812, 139.7671, 35.6896, 139.7006), 200)
	// symmetric
	require.InDelta(t, HaversineMeters(1, 2, 3, 4), HaversineMeters(3, 4, 1, 2), 0.001)
}
