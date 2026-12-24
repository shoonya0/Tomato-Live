// Package tracking streams order status, rider location and ETA to customers over SSE.
package tracking

import (
	"math"

	"github.com/shoonya0/tomatolive/internal/geo"
)

type Point struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

const (
	riderSpeedMS = 20.0 / 3.6 // assumed average city speed, 20 km/h
	roadFactor   = 1.3        // straight line to road distance
)

func legSeconds(a, b Point) float64 {
	return geo.HaversineMeters(a.Lat, a.Lng, b.Lat, b.Lng) * roadFactor / riderSpeedMS
}

// ETASeconds estimates the time until delivery: rider to restaurant (until pickup) plus
// restaurant to customer. It reports false when no honest estimate exists (no rider yet,
// or the order is finished).
func ETASeconds(status string, rider *Point, restaurant, drop Point) (int, bool) {
	if rider == nil {
		return 0, false
	}
	var s float64
	switch status {
	case "PLACED", "ACCEPTED", "READY":
		s = legSeconds(*rider, restaurant) + legSeconds(restaurant, drop)
	case "PICKED_UP":
		s = legSeconds(*rider, drop)
	default:
		return 0, false
	}
	return int(math.Round(s)), true
}
