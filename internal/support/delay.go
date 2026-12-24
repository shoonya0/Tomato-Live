package support

import "time"

// Delay reasons, as shown to customers and ops.
const (
	ReasonPayment   = "payment_delay"
	ReasonPrep      = "restaurant_prep_delay"
	ReasonNoRider   = "no_rider_available"
	ReasonTimeouts  = "offer_timeouts"
	ReasonRiderSlow = "rider_slow"
)

// Facts are the timestamps and counters the classifier needs. A nil time means
// "unknown": that stage is skipped, never counted as zero. Now is the database
// clock, read in the same statement as the timestamps.
type Facts struct {
	Status                                     string
	Now, Created                               time.Time
	Paid, Ready, Assigned, PickedUp, Delivered *time.Time
	Cancelled                                  *time.Time
	ExpiredOffers                              int
	ExpiredOfferSecs                           float64 // sum of (expires_at - created_at) of expired offers
	NoRider                                    bool    // a no_rider_available event exists
}

// Thresholds are the time budgets per stage. The system stores no promised
// delivery time, so these are our own targets.
type Thresholds struct {
	Payment, Prep, RiderSearch, Pickup, Delivery time.Duration
}

func DefaultThresholds() Thresholds {
	return Thresholds{
		Payment:     2 * time.Minute,
		Prep:        20 * time.Minute,
		RiderSearch: 30 * time.Second, // one offer TTL
		Pickup:      15 * time.Minute,
		Delivery:    30 * time.Minute,
	}
}

// Delay is the classifier's verdict. Reason is empty when the order is on time
// or the cause cannot be told from the data.
type Delay struct {
	Late           bool   `json:"late"`
	Reason         string `json:"reason,omitempty"`
	Stage          string `json:"stage,omitempty"`
	ElapsedSeconds int    `json:"elapsed_seconds"`
	BudgetSeconds  int    `json:"budget_seconds"`
	OverrunSeconds int    `json:"-"`
}

var stageNames = [5]string{"payment", "preparation", "rider search", "pickup", "delivery"}

// Classify finds the stage that overran its budget the most (ties go to the
// earlier stage). If nothing overran it reports the stage the order is in now.
func Classify(f Facts, th Thresholds) Delay {
	budgets := [5]time.Duration{th.Payment, th.Prep, th.RiderSearch, th.Pickup, th.Delivery}
	ts := [6]*time.Time{&f.Created, f.Paid, f.Ready, f.Assigned, f.PickedUp, f.Delivered}

	var best, cur *Delay
	for i := 0; i < 5; i++ {
		if ts[i] == nil {
			continue
		}
		end := ts[i+1]
		open := end == nil && !laterKnown(ts[:], i)
		if end == nil {
			if !open {
				continue // unknown end: skip rather than guess
			}
			e := f.Now
			if f.Cancelled != nil {
				e = *f.Cancelled
			}
			end = &e
		}
		elapsed := end.Sub(*ts[i])
		if elapsed < 0 {
			elapsed = 0
		}
		d := Delay{
			Stage: stageNames[i], ElapsedSeconds: int(elapsed.Seconds()), BudgetSeconds: int(budgets[i].Seconds()),
			OverrunSeconds: int((elapsed - budgets[i]).Seconds()),
		}
		if open {
			c := d
			cur = &c
		}
		if d.OverrunSeconds > 0 && (best == nil || d.OverrunSeconds > best.OverrunSeconds) {
			b := d
			best = &b
		}
	}
	switch {
	case best != nil:
		i := stageIndex(best.Stage)
		best.Late = true
		best.Reason = reasonFor(i, f, best.ElapsedSeconds)
		return *best
	case cur != nil:
		return *cur
	}
	return Delay{}
}

func laterKnown(ts []*time.Time, i int) bool {
	for _, t := range ts[i+2:] {
		if t != nil {
			return true
		}
	}
	return false
}

func stageIndex(name string) int {
	for i, n := range stageNames {
		if n == name {
			return i
		}
	}
	return -1
}

func reasonFor(stage int, f Facts, elapsed int) string {
	switch stage {
	case 0:
		return ReasonPayment
	case 1:
		return ReasonPrep
	case 2:
		switch {
		case f.ExpiredOffers > 0 && f.ExpiredOfferSecs*2 >= float64(elapsed):
			return ReasonTimeouts
		case f.NoRider:
			return ReasonNoRider
		case f.ExpiredOffers > 0:
			return ReasonTimeouts
		}
		return "" // e.g. stopped worker or poisoned job: do not claim "no rider"
	default:
		return ReasonRiderSlow
	}
}
