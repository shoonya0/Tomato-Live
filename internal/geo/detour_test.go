package geo_test

import (
	"testing"

	"github.com/shoonya0/tomatolive/internal/geo"
	"github.com/stretchr/testify/require"
)

type pt struct{ lat, lng float64 }

// ~1.1 km per 0.01 deg of latitude.
func TestBatchDelay(t *testing.T) {
	pa, da := pt{12.00, 77.0}, pt{12.10, 77.0}

	// B sits on the way from A's pickup to A's drop: almost no detour.
	on := geo.BatchDelay(pa.lat, pa.lng, da.lat, da.lng, 12.03, 77.0, 12.07, 77.0)
	require.Less(t, on, 500.0)

	// B is in the opposite direction: a large detour.
	off := geo.BatchDelay(pa.lat, pa.lng, da.lat, da.lng, 11.90, 77.0, 11.85, 77.0)
	require.Greater(t, off, 5000.0)
	require.Greater(t, off, on)

	// Identical trips: no delay.
	require.InDelta(t, 0, geo.BatchDelay(pa.lat, pa.lng, da.lat, da.lng, pa.lat, pa.lng, da.lat, da.lng), 1)
}
