package dispatch

import (
	"testing"

	"github.com/shoonya0/tomatolive/internal/riders"
	"github.com/stretchr/testify/require"
)

// New order B: pickup (12.000,77.0) -> drop (12.050,77.0).
var newOrder = trip{pLat: 12.000, pLng: 77.0, dLat: 12.050, dLng: 77.0}

func ids(c []riders.Candidate) []string {
	var out []string
	for _, x := range c {
		out = append(out, x.ID)
	}
	return out
}

func idle(id string, dist float64) cand {
	return cand{Candidate: riders.Candidate{ID: id, DistM: dist}, reserved: 0}
}

// holder carries an accepted order A with the given status and trip.
func holder(id string, dist float64, status string, a trip) cand {
	return cand{Candidate: riders.Candidate{ID: id, DistM: dist}, reserved: 1, held: &held{status: status, trip: a}}
}

var onTheWay = trip{pLat: 12.001, pLng: 77.0, dLat: 12.060, dLng: 77.0}    // same direction
var oppositeWay = trip{pLat: 12.001, pLng: 77.0, dLat: 11.900, dLng: 77.0} // other direction

func TestCalmRanksByDistanceButDemotesUnfitHolders(t *testing.T) {
	got := rank([]cand{
		holder("far-holder-bad", 100, "READY", oppositeWay),
		idle("idle", 2000),
		holder("good-holder", 900, "READY", onTheWay),
	}, newOrder, false)
	// good holder is nearer than idle and unpenalised; the bad one is pushed 3 km back.
	require.Equal(t, []string{"good-holder", "idle", "far-holder-bad"}, ids(got))
}

func TestSurgePrefersFitHolderOverSlightlyNearerIdle(t *testing.T) {
	cs := []cand{idle("idle", 600), holder("fit", 1200, "READY", onTheWay)}
	require.Equal(t, []string{"idle", "fit"}, ids(rank(cs, newOrder, false)))
	require.Equal(t, []string{"fit", "idle"}, ids(rank(cs, newOrder, true)))
}

func TestNeverFit(t *testing.T) {
	picked := holder("picked", 1200, "PICKED_UP", onTheWay) // food already in the bag
	full := holder("two", 1200, "READY", onTheWay)
	full.reserved = 2
	far := holder("faraway", 1200, "READY", trip{pLat: 12.2, pLng: 77.0, dLat: 12.3, dLng: 77.0})
	for _, c := range []cand{picked, full, far} {
		got := rank([]cand{idle("idle", 600), c}, newOrder, true)
		require.Equal(t, "idle", got[0].ID, c.ID)
		require.Len(t, got, 2, "unfit riders are demoted, never dropped")
	}
}

func TestSurgeDetection(t *testing.T) {
	require.False(t, isSurge(2, 0), "too little demand")
	require.True(t, isSurge(3, 0), "no supply at all")
	require.True(t, isSurge(6, 3))
	require.False(t, isSurge(5, 3))
}
