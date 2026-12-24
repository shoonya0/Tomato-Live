package support

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

var t0 = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

func at(sec int) *time.Time { t := t0.Add(time.Duration(sec) * time.Second); return &t }

func facts(now int, f Facts) Facts {
	f.Created = t0
	f.Now = t0.Add(time.Duration(now) * time.Second)
	return f
}

func TestClassify(t *testing.T) {
	th := DefaultThresholds()
	cases := []struct {
		name   string
		f      Facts
		late   bool
		reason string
		stage  string
	}{
		{"unpaid too long", facts(300, Facts{Status: "PLACED"}), true, "payment_delay", "payment"},
		{"unpaid but fresh", facts(30, Facts{Status: "PLACED"}), false, "", "payment"},
		{"kitchen slow", facts(2000, Facts{Status: "ACCEPTED", Paid: at(10)}), true, "restaurant_prep_delay", "preparation"},
		{"kitchen ok", facts(300, Facts{Status: "ACCEPTED", Paid: at(10)}), false, "", "preparation"},
		{"expired offers dominate wait", facts(400, Facts{Status: "READY", Paid: at(10), Ready: at(100),
			ExpiredOffers: 2, ExpiredOfferSecs: 240}), true, "offer_timeouts", "rider search"},
		{"no rider event", facts(400, Facts{Status: "READY", Paid: at(10), Ready: at(100), NoRider: true}),
			true, "no_rider_available", "rider search"},
		{"timeouts plus no rider, timeouts cover less than half", facts(500, Facts{Status: "READY", Paid: at(10), Ready: at(100),
			ExpiredOffers: 1, ExpiredOfferSecs: 30, NoRider: true}), true, "no_rider_available", "rider search"},
		{"expired offer only, short", facts(160, Facts{Status: "READY", Paid: at(10), Ready: at(100),
			ExpiredOffers: 1, ExpiredOfferSecs: 5}), true, "offer_timeouts", "rider search"},
		{"waiting with no evidence is unclassified", facts(400, Facts{Status: "READY", Paid: at(10), Ready: at(100)}),
			true, "", "rider search"},
		{"rider search fresh", facts(112, Facts{Status: "READY", Paid: at(10), Ready: at(100), NoRider: true}),
			false, "", "rider search"},
		{"rider slow to pick up", facts(2000, Facts{Status: "READY", Paid: at(10), Ready: at(100), Assigned: at(130)}),
			true, "rider_slow", "pickup"},
		{"rider slow delivering", facts(4000, Facts{Status: "PICKED_UP", Paid: at(10), Ready: at(100), Assigned: at(130), PickedUp: at(600)}),
			true, "rider_slow", "delivery"},
		{"delivered on time stops the clock", facts(99999, Facts{Status: "DELIVERED", Paid: at(10), Ready: at(600),
			Assigned: at(620), PickedUp: at(900), Delivered: at(1500)}), false, "", ""},
		{"delivered late: biggest overrun wins", facts(99999, Facts{Status: "DELIVERED", Paid: at(10), Ready: at(3000),
			Assigned: at(3010), PickedUp: at(3300), Delivered: at(3600)}), true, "restaurant_prep_delay", "preparation"},
		{"cancelled while unpaid stops the clock", facts(99999, Facts{Status: "CANCELLED", Cancelled: at(60)}),
			false, "", "payment"},
		{"missing timestamps are skipped not zero", facts(99999, Facts{Status: "DELIVERED", Delivered: at(100)}),
			false, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := Classify(c.f, th)
			assert.Equal(t, c.late, d.Late, "late")
			assert.Equal(t, c.reason, d.Reason, "reason")
			assert.Equal(t, c.stage, d.Stage, "stage")
		})
	}
}

func TestClassifyReportsElapsedAndBudget(t *testing.T) {
	d := Classify(facts(112, Facts{Status: "READY", Paid: at(10), Ready: at(100)}), DefaultThresholds())
	assert.Equal(t, 12, d.ElapsedSeconds)
	assert.Equal(t, 30, d.BudgetSeconds)
}

func TestLateTextWording(t *testing.T) {
	prep := Delay{Late: true, Reason: ReasonPrep, Stage: "preparation", ElapsedSeconds: 1500, BudgetSeconds: 1200}
	assert.Contains(t, lateText("PLACED", prep), "has not accepted it yet")
	assert.Contains(t, lateText("ACCEPTED", prep), "prepare it")
	slow := Delay{Late: true, Reason: ReasonRiderSlow, Stage: "delivery", ElapsedSeconds: 2400, BudgetSeconds: 1800}
	assert.Contains(t, lateText("DELIVERED", slow), "It was late")
	assert.Contains(t, lateText("PICKED_UP", slow), "running late")
}
