// Package orders implements order creation (idempotent), reads and state transitions.
package orders

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/money"
	"github.com/shoonya0/tomatolive/internal/notify"
	"github.com/shoonya0/tomatolive/internal/offers"
	"github.com/shoonya0/tomatolive/internal/orders/fsm"
	"github.com/shoonya0/tomatolive/internal/store/pg"
)

type Order struct {
	ID           string       `json:"id"`
	Status       string       `json:"status"`
	Total        money.Amount `json:"total"`
	Paid         bool         `json:"paid"`
	CustomerID   string       `json:"customer_id"`
	RestaurantID string       `json:"restaurant_id"`
	RiderID      *string      `json:"rider_id"`
	DropLat      float64      `json:"drop_lat"`
	DropLng      float64      `json:"drop_lng"`
	CreatedAt    time.Time    `json:"created_at"`
}

type CreateInput struct {
	RestaurantID string
	Total        money.Amount
	DropLat      *float64 // nil: deliver to the restaurant's coordinates
	DropLng      *float64
}

type Actor struct{ ID, Role string }

type Service struct {
	pool   *pgxpool.Pool
	Notify notify.Notifier // announces changes after commit
}

func NewService(pool *pgxpool.Pool) *Service { return &Service{pool: pool, Notify: notify.Nop{}} }

const orderCols = `id, status, total, paid, customer_id, restaurant_id, rider_id, drop_lat, drop_lng, created_at`

func scan(row pgx.Row) (*Order, error) {
	var o Order
	var total int64
	err := row.Scan(&o.ID, &o.Status, &total, &o.Paid, &o.CustomerID, &o.RestaurantID, &o.RiderID, &o.DropLat, &o.DropLng, &o.CreatedAt)
	o.Total = money.Amount(total)
	return &o, err
}

var errReplay = errors.New("idempotency key already used")

// Create inserts an order once per (customer, key). It returns the HTTP status to
// answer with, so a replay gets the same status as the original request.
func (s *Service) Create(ctx context.Context, customerID, key, hash string, in CreateInput) (*Order, int, error) {
	// Fast path: a replay reads the stored key and writes nothing.
	if o, status, found, err := s.replay(ctx, customerID, key, hash); found || err != nil {
		return o, status, err
	}
	var created *Order
	err := pg.WithTx(ctx, s.pool, func(tx pg.Tx) error {
		var lat, lng float64
		err := tx.QueryRow(ctx, `SELECT lat, lng FROM restaurants WHERE id=$1`, in.RestaurantID).Scan(&lat, &lng)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.BadRequest("UNKNOWN_RESTAURANT", "restaurant does not exist")
		} else if err != nil {
			return err
		}
		if in.DropLat != nil && in.DropLng != nil {
			lat, lng = *in.DropLat, *in.DropLng
		}
		o, err := scan(tx.QueryRow(ctx, `INSERT INTO orders(id, customer_id, restaurant_id, status, total, drop_lat, drop_lng)
			VALUES ($1,$2,$3,'PLACED',$4,$5,$6) RETURNING `+orderCols,
			uuid.NewString(), customerID, in.RestaurantID, int64(in.Total), lat, lng))
		if pg.IsForeignKeyViolation(err) { // restaurant was checked above, so the token's user is gone
			return httpx.Unauthorized("user no longer exists")
		}
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO idempotency_keys(customer_id, key, request_hash, order_id) VALUES ($1,$2,$3,$4)
			ON CONFLICT DO NOTHING`, customerID, key, hash, o.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errReplay // roll back our order; the winner's order is returned below
		}
		if _, err := tx.Exec(ctx, `INSERT INTO order_events(order_id, type) VALUES ($1,'created')`, o.ID); err != nil {
			return err
		}
		created = o
		return nil
	})
	if err == nil {
		return created, 201, nil
	}
	if !errors.Is(err, errReplay) {
		return nil, 0, err
	}
	o, status, _, err := s.replay(ctx, customerID, key, hash)
	return o, status, err
}

// replay returns the order stored under the key. found is false when the key is unused.
// It is also the slow path when two parallel requests race and one loses the insert.
func (s *Service) replay(ctx context.Context, customerID, key, hash string) (o *Order, status int, found bool, err error) {
	var storedHash, orderID string
	err = s.pool.QueryRow(ctx, `SELECT request_hash, order_id, response_status FROM idempotency_keys WHERE customer_id=$1 AND key=$2`,
		customerID, key).Scan(&storedHash, &orderID, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, false, nil
	}
	if err != nil {
		return nil, 0, true, err
	}
	if storedHash != hash {
		return nil, 0, true, httpx.Unprocessable("IDEMPOTENCY_MISMATCH", "Idempotency-Key was already used with a different request body")
	}
	o, err = s.Get(ctx, orderID)
	return o, status, true, err
}

func (s *Service) Get(ctx context.Context, id string) (*Order, error) {
	o, err := scan(s.pool.QueryRow(ctx, `SELECT `+orderCols+` FROM orders WHERE id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NotFound("order not found")
	}
	return o, err
}

// CanView reports whether the actor may read the order.
func CanView(o *Order, a Actor) bool {
	switch a.Role {
	case "admin":
		return true
	case "customer":
		return o.CustomerID == a.ID
	case "restaurant":
		return o.RestaurantID == a.ID
	case "rider":
		return o.RiderID != nil && *o.RiderID == a.ID
	}
	return false
}

// Transition moves an order to a new status under a row lock, so concurrent
// callers are serialized and exactly one wins a given from->to move.
func (s *Service) Transition(ctx context.Context, id, to string, a Actor) (*Order, error) {
	if !fsm.Valid(to) {
		return nil, httpx.BadRequest("VALIDATION_ERROR", "unknown status")
	}
	var out *Order
	err := pg.WithTx(ctx, s.pool, func(tx pg.Tx) error {
		cur, err := scan(tx.QueryRow(ctx, `SELECT `+orderCols+` FROM orders WHERE id=$1 FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound("order not found")
		} else if err != nil {
			return err
		}
		if !owns(cur, a, to) {
			return httpx.NotFound("order not found") // do not reveal other parties' orders
		}
		if !fsm.Allowed(cur.Status, to, a.Role) {
			return httpx.Conflict("ILLEGAL_TRANSITION", cur.Status+" -> "+to+" is not allowed")
		}
		if to == fsm.PickedUp && cur.RiderID == nil {
			return httpx.Conflict("NO_RIDER_ASSIGNED", "no rider has accepted this order yet")
		}
		if to == fsm.Accepted && !cur.Paid {
			return httpx.Conflict("PAYMENT_REQUIRED", "order is not paid yet")
		}
		o, err := scan(tx.QueryRow(ctx, `UPDATE orders SET status=$2, updated_at=now() WHERE id=$1 AND status=$3 RETURNING `+orderCols,
			id, to, cur.Status))
		if err != nil {
			return err
		}
		data, _ := json.Marshal(map[string]string{"from": cur.Status, "to": to, "actor": a.Role})
		if _, err := tx.Exec(ctx, `INSERT INTO order_events(order_id, type, data) VALUES ($1,$2,$3)`, id, "status", data); err != nil {
			return err
		}
		if to == fsm.Ready {
			if _, err := tx.Exec(ctx, `INSERT INTO dispatch_jobs(order_id) VALUES ($1)
				ON CONFLICT (order_id) WHERE state='QUEUED' DO NOTHING`, id); err != nil {
				return err
			}
		}
		switch to {
		case fsm.Cancelled:
			// Cancel from READY must stop dispatch: drop the queued job and free any offer.
			if _, err := tx.Exec(ctx, `UPDATE dispatch_jobs SET state='DONE' WHERE order_id=$1 AND state='QUEUED'`, id); err != nil {
				return err
			}
			if err := offers.CancelForOrder(ctx, tx, id); err != nil {
				return err
			}
		case fsm.Delivered:
			if err := offers.Complete(ctx, tx, id); err != nil {
				return err
			}
		}
		out = o
		return nil
	})
	if err == nil {
		s.Notify.OrderChanged(ctx, id)
	}
	return out, err
}

// owns checks the actor is the right party for this order (admin/system always pass).
func owns(o *Order, a Actor, to string) bool {
	switch a.Role {
	case "customer":
		return o.CustomerID == a.ID
	case "restaurant":
		return o.RestaurantID == a.ID
	case "rider":
		return o.RiderID != nil && *o.RiderID == a.ID
	}
	return true
}
