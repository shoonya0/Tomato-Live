package dispatch

import (
	"sort"

	"github.com/shoonya0/tomatolive/internal/geo"
	"github.com/shoonya0/tomatolive/internal/riders"
)

// Ranking only reorders candidates. Capacity, double assignment and reservations
// are still decided by internal/offers in Postgres, so a stale rank is harmless.
const (
	poolRings      = 1      // A's and B's pickups must be this many hex cells apart at most
	maxDelayM      = 1500.0 // largest acceptable detour to carry both
	surgeBonusM    = 1000.0 // a fit holder looks this much nearer during surge
	unfitPenaltyM  = 3000.0 // a rider carrying an unrelated order looks this much farther
	surgeMinDemand = 3
	surgeRings     = 3      // demand is counted this many hex cells around the pickup
	surgeSupplyM   = 2000.0 // and supply within this many metres
	surgeRatio     = 2.0
)

type trip struct{ pLat, pLng, dLat, dLng float64 }

// held is the accepted order a rider is already carrying.
type held struct {
	status string
	trip
}

type cand struct {
	riders.Candidate
	reserved int
	held     *held // nil: idle, or only holding a PENDING offer
}

// fit reports whether b can ride along with the holder's order (1+1 pooling).
func (c cand) fit(b trip) bool {
	if c.held == nil || c.reserved != 1 || c.held.status != "READY" {
		return false // after PICKED_UP a second pickup would delay food already in the bag
	}
	a := c.held.trip
	if geo.CellDistance(geo.CellOf(a.pLat, a.pLng), geo.CellOf(b.pLat, b.pLng)) > poolRings {
		return false
	}
	return geo.BatchDelay(a.pLat, a.pLng, a.dLat, a.dLng, b.pLat, b.pLng, b.dLat, b.dLng) <= maxDelayM
}

// rank sorts by distance, with a bonus for riders that can pool b when demand
// outruns supply, and a penalty for riders carrying an unrelated order. Unfit
// riders are demoted, never dropped, so an order never waits while capacity exists.
func rank(cs []cand, b trip, surge bool) []riders.Candidate {
	score := func(c cand) float64 {
		s := c.DistM
		switch {
		case c.held == nil:
		case c.fit(b):
			if surge {
				s -= surgeBonusM
			}
		default:
			s += unfitPenaltyM
		}
		return s
	}
	sort.SliceStable(cs, func(i, j int) bool { return score(cs[i]) < score(cs[j]) })
	out := make([]riders.Candidate, len(cs))
	for i, c := range cs {
		out[i] = c.Candidate
	}
	return out
}

// isSurge: enough waiting orders and at least surgeRatio of them per free slot.
func isSurge(demand, supply int) bool {
	return demand >= surgeMinDemand && float64(demand) >= surgeRatio*float64(max(supply, 1))
}
