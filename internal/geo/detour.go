package geo

import "math"

// BatchDelay is the extra metres the rider travels to also carry order B while
// carrying A (pickups pa, pb; drops da, db). It takes the better of two drop
// orders, A first or B first, and counts the worse-off customer's added distance
// for A-first and the total added distance for B-first. Straight lines, so a
// rough guide for ranking, not an ETA.
func BatchDelay(paLat, paLng, daLat, daLng, pbLat, pbLng, dbLat, dbLng float64) float64 {
	h := HaversineMeters
	paDa := h(paLat, paLng, daLat, daLng)
	pbDb := h(pbLat, pbLng, dbLat, dbLng)
	// A dropped first: A's wait grows by the PB leg, B's by the A-drop leg.
	aFirst := math.Max(
		h(paLat, paLng, pbLat, pbLng)+h(pbLat, pbLng, daLat, daLng)-paDa,
		h(pbLat, pbLng, daLat, daLng)+h(daLat, daLng, dbLat, dbLng)-pbDb)
	// B dropped first: A's drop is delayed by the whole B leg.
	bFirst := h(paLat, paLng, pbLat, pbLng) + pbDb + h(dbLat, dbLng, daLat, daLng) - paDa
	return math.Min(aFirst, bFirst)
}
