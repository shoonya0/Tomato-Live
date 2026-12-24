package support

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/orders"
	"github.com/shoonya0/tomatolive/internal/orders/fsm"
	"github.com/shoonya0/tomatolive/internal/riders"
	"github.com/shoonya0/tomatolive/internal/tracking"
)

// Tools are the read-only lookups behind the tree. Answers are built only from
// what they return, so a status or time cannot be invented.
type Tools struct {
	pool   *pgxpool.Pool
	orders *orders.Service
	loc    *riders.Locations
	TH     Thresholds
}

func NewTools(pool *pgxpool.Pool, o *orders.Service, loc *riders.Locations) *Tools {
	return &Tools{pool: pool, orders: o, loc: loc, TH: DefaultThresholds()}
}

// OrderView is an order the caller is allowed to see. Its fields are unexported
// so the other tools can only be reached through GetOrder's access check.
type OrderView struct {
	o        *orders.Order
	rest, dr tracking.Point
}

func (v *OrderView) ID() string     { return v.o.ID }
func (v *OrderView) Status() string { return v.o.Status }

// GetOrder is the only authorization gate: a missing order and someone else's
// order give the identical 404.
func (t *Tools) GetOrder(ctx context.Context, id string, a orders.Actor) (*OrderView, error) {
	o, err := t.orders.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if !orders.CanView(o, a) {
		return nil, httpx.NotFound("order not found")
	}
	v := &OrderView{o: o, dr: tracking.Point{Lat: o.DropLat, Lng: o.DropLng}}
	err = t.pool.QueryRow(ctx, `SELECT lat, lng FROM restaurants WHERE id=$1`, o.RestaurantID).Scan(&v.rest.Lat, &v.rest.Lng)
	if err != nil {
		return nil, err // a missing restaurant would make the ETA a guess from (0,0)
	}
	return v, nil
}

// GetRiderETA estimates the remaining time. ok=false when there is no rider
// position (or Redis is down): the answer then gives the status only.
func (t *Tools) GetRiderETA(ctx context.Context, v *OrderView) (int, bool) {
	var rider *tracking.Point
	if v.o.RiderID != nil {
		if p, ok, err := t.loc.Last(ctx, *v.o.RiderID); err == nil && ok {
			rider = &tracking.Point{Lat: p.Lat, Lng: p.Lng}
		}
	}
	return tracking.ETASeconds(v.o.Status, rider, v.rest, v.dr)
}

// GetOrderEvents reads status, timestamps, offer outcomes and the database
// clock in one statement, so a why_late answer never mixes two snapshots.
// It returns counts, never raw event data (which holds rider ids).
func (t *Tools) GetOrderEvents(ctx context.Context, v *OrderView) (Facts, error) {
	_, f, err := scanFacts(t.pool.QueryRow(ctx, factsSQL+` WHERE o.id=$1`, v.o.ID))
	return f, err
}

// factsSQL is shared by the single-order tool and the ops summary.
const factsSQL = `
SELECT o.id, now(), o.status, o.created_at,
  (SELECT min(received_at) FROM payment_events WHERE order_id=o.id),
  (SELECT min(at) FROM order_events WHERE order_id=o.id AND type='status' AND data->>'to'='READY'),
  (SELECT min(at) FROM order_events WHERE order_id=o.id AND type='assigned'),
  (SELECT min(at) FROM order_events WHERE order_id=o.id AND type='status' AND data->>'to'='PICKED_UP'),
  (SELECT min(at) FROM order_events WHERE order_id=o.id AND type='status' AND data->>'to'='DELIVERED'),
  (SELECT min(at) FROM order_events WHERE order_id=o.id AND type='status' AND data->>'to'='CANCELLED'),
  EXISTS (SELECT 1 FROM order_events WHERE order_id=o.id AND type='no_rider_available'),
  (SELECT count(*) FROM offers WHERE order_id=o.id AND status='EXPIRED'),
  (SELECT COALESCE(sum(GREATEST(extract(epoch FROM expires_at - created_at),0)),0) FROM offers WHERE order_id=o.id AND status='EXPIRED')
FROM orders o`

func scanFacts(row pgx.Row) (string, Facts, error) {
	var id string
	var f Facts
	err := row.Scan(&id, &f.Now, &f.Status, &f.Created,
		&f.Paid, &f.Ready, &f.Assigned, &f.PickedUp, &f.Delivered, &f.Cancelled,
		&f.NoRider, &f.ExpiredOffers, &f.ExpiredOfferSecs)
	return id, f, err
}

// Answer is a rendered reply. ToolsUsed lists the lookups that produced it.
type Answer struct {
	Text      string
	ToolsUsed []string
	Delay     *Delay
}

// Answer renders a Tool node for an order the caller may see.
func (t *Tools) Answer(ctx context.Context, node string, v *OrderView) (Answer, error) {
	switch node {
	case "where":
		a := Answer{ToolsUsed: []string{"get_order"}}
		a.Text = fmt.Sprintf("The order is %s.", statusPhrase(v.o.Status))
		if eta, ok := t.GetRiderETA(ctx, v); ok {
			a.ToolsUsed = append(a.ToolsUsed, "get_rider_eta")
			a.Text += fmt.Sprintf(" Estimated time remaining: about %d min.", (eta+59)/60)
		}
		return a, nil
	case "why_late":
		f, err := t.GetOrderEvents(ctx, v)
		if err != nil {
			return Answer{}, err
		}
		d := Classify(f, t.TH)
		return Answer{Text: lateText(v.o.Status, d), ToolsUsed: []string{"get_order", "get_order_events"}, Delay: &d}, nil
	case "payment":
		if v.o.Paid {
			return Answer{Text: "Payment for this order has been received.", ToolsUsed: []string{"get_order"}}, nil
		}
		return Answer{Text: "Payment for this order has not been received yet.", ToolsUsed: []string{"get_order"}}, nil
	case "cancel":
		a := Answer{ToolsUsed: []string{"get_order"}}
		if fsm.Allowed(v.o.Status, fsm.Cancelled, "customer") {
			a.Text = "The customer can still cancel this order, because the restaurant has not accepted it yet. This chat does not cancel orders; use the order's status action."
		} else {
			a.Text = fmt.Sprintf("The customer can no longer cancel this order: it is %s.", statusPhrase(v.o.Status))
		}
		return a, nil
	}
	return Answer{}, fmt.Errorf("support: no tool for node %q", node)
}

func statusPhrase(s string) string {
	switch s {
	case fsm.Placed:
		return "placed and waiting for the restaurant to accept it"
	case fsm.Accepted:
		return "accepted and being prepared"
	case fsm.Ready:
		return "ready, waiting for a rider to pick it up"
	case fsm.PickedUp:
		return "picked up and on its way"
	case fsm.Delivered:
		return "delivered"
	case fsm.Cancelled:
		return "cancelled"
	}
	return strings.ToLower(s)
}

var reasonText = map[string]string{
	ReasonPayment:   "payment took longer than expected",
	ReasonPrep:      "the restaurant is taking longer than usual to prepare it",
	ReasonNoRider:   "no free rider has been found nearby",
	ReasonTimeouts:  "riders who were offered the order did not respond in time",
	ReasonRiderSlow: "the rider is taking longer than usual",
}

func lateText(status string, d Delay) string {
	head := fmt.Sprintf("The order is %s.", statusPhrase(status))
	if d.Stage == "" {
		return head + " No stage of this order is running longer than its target."
	}
	span := fmt.Sprintf("The %s step has taken %s (target %s).", d.Stage, dur(d.ElapsedSeconds), dur(d.BudgetSeconds))
	if !d.Late {
		return head + " It is not late yet. " + span
	}
	lead := " It is running late: "
	if status == fsm.Delivered || status == fsm.Cancelled {
		lead = " It was late: "
	}
	r, ok := reasonText[d.Reason]
	if d.Reason == ReasonPrep && status == fsm.Placed {
		r = "the restaurant has not accepted it yet"
	}
	if ok {
		return head + lead + r + ". " + span
	}
	return head + strings.TrimSuffix(lead, ": ") + ", but the data does not show why. " + span
}

func dur(sec int) string {
	d := time.Duration(sec) * time.Second
	if d >= time.Minute {
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
	return fmt.Sprintf("%d s", sec)
}
