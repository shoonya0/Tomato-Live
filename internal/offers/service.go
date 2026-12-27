// Package offers owns the offers table and riders.reserved: the only code that writes them.
//
// A rider's reservation is taken when an offer is created and given back exactly once,
// by whichever UPDATE ... RETURNING actually moves the offer out of PENDING/ACCEPTED.
// Lock order everywhere: orders, then offers, then riders.
package offers

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/notify"
	"github.com/shoonya0/tomatolive/internal/store/pg"
)

var (
	ErrNotOfferable   = errors.New("order is not READY and unassigned")
	ErrAlreadyOffered = errors.New("order already has a live offer")
	ErrNoCapacity     = errors.New("rider is offline or at capacity")
)

type Service struct {
	pool       *pgxpool.Pool
	ttlSeconds int
	Notify     notify.Notifier // announces assignments after commit
}

func NewService(pool *pgxpool.Pool, ttlSeconds int) *Service {
	return &Service{pool: pool, ttlSeconds: ttlSeconds, Notify: notify.Nop{}}
}

type Pending struct {
	OfferID string `json:"offer_id"`
	OrderID string `json:"order_id"`
}

// Offer reserves one unit of the rider's capacity and creates a PENDING offer for the
// order, all in one transaction. The partial unique index makes a second live offer for
// the same order impossible even if two dispatchers race.
func (s *Service) Offer(ctx context.Context, orderID, riderID string) (string, error) {
	id := uuid.NewString()
	err := pg.WithTx(ctx, s.pool, func(tx pg.Tx) error {
		var status string
		var rider *string
		err := tx.QueryRow(ctx, `SELECT status, rider_id FROM orders WHERE id=$1 FOR UPDATE`, orderID).Scan(&status, &rider)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && (status != "READY" || rider != nil)) {
			return ErrNotOfferable
		} else if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO offers(id, order_id, rider_id, status, expires_at)
			VALUES ($1,$2,$3,'PENDING', now() + make_interval(secs => $4))`, id, orderID, riderID, s.ttlSeconds); err != nil {
			if pg.IsUniqueViolation(err) {
				return ErrAlreadyOffered
			}
			if pg.IsForeignKeyViolation(err) {
				return ErrNoCapacity // rider id unknown to Postgres (stale Redis entry)
			}
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE riders SET reserved = reserved + 1
			WHERE id=$1 AND online AND reserved < capacity`, riderID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNoCapacity // rolls the offer insert back with it
		}
		return event(ctx, tx, orderID, "offered", map[string]string{"rider": riderID, "offer": id})
	})
	return id, err
}

// Accept assigns the order to the rider if the offer is still live by the DB clock.
// It uses clock_timestamp(), not now(): the tx may have waited on the order lock past the deadline.
// Repeating a successful accept by the same rider is a no-op success.
func (s *Service) Accept(ctx context.Context, riderID, offerID string) (string, error) {
	var orderID string
	err := s.pool.QueryRow(ctx, `SELECT order_id FROM offers WHERE id=$1 AND rider_id=$2`, offerID, riderID).Scan(&orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", httpx.NotFound("offer not found")
	} else if err != nil {
		return "", err
	}
	var lost error
	err = pg.WithTx(ctx, s.pool, func(tx pg.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM orders WHERE id=$1 FOR UPDATE`, orderID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE offers SET status='ACCEPTED'
			WHERE id=$1 AND rider_id=$2 AND status='PENDING' AND expires_at > clock_timestamp()`, offerID, riderID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var status string
			if err := tx.QueryRow(ctx, `SELECT status FROM offers WHERE id=$1`, offerID).Scan(&status); err != nil {
				return err
			}
			switch status {
			case "ACCEPTED", "COMPLETED":
				return nil // retry of a successful accept
			case "PENDING", "EXPIRED":
				lost = httpx.Conflict("OFFER_EXPIRED", "the offer expired before it was accepted")
			default:
				lost = httpx.Conflict("OFFER_NOT_AVAILABLE", "the offer is no longer available")
			}
			return nil
		}
		tag, err = tx.Exec(ctx, `UPDATE orders SET rider_id=$2, updated_at=now()
			WHERE id=$1 AND rider_id IS NULL AND status='READY'`, orderID, riderID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			// The order moved on (cancelled or assigned). Give the reservation back and keep that.
			if err := releaseOffer(ctx, tx, offerID, "CANCELLED", "ACCEPTED"); err != nil {
				return err
			}
			lost = httpx.Conflict("OFFER_NOT_AVAILABLE", "the order is no longer available")
			return nil
		}
		return event(ctx, tx, orderID, "assigned", map[string]string{"rider": riderID, "offer": offerID})
	})
	if err != nil {
		return "", err
	}
	if lost == nil {
		s.Notify.OrderChanged(ctx, orderID)
	}
	return orderID, lost
}

// Reject declines a live offer and gives the reservation back, in the tx whose UPDATE moved
// it out of PENDING. Same deadline rule as Accept; past it the sweeper owns the release.
// Repeating a successful reject is a no-op success. The sweeper then re-queues the order
// and PriorRiders puts this rider last.
func (s *Service) Reject(ctx context.Context, riderID, offerID string) (string, error) {
	var orderID string
	err := s.pool.QueryRow(ctx, `SELECT order_id FROM offers WHERE id=$1 AND rider_id=$2`, offerID, riderID).Scan(&orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", httpx.NotFound("offer not found")
	} else if err != nil {
		return "", err
	}
	var lost error
	err = pg.WithTx(ctx, s.pool, func(tx pg.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM orders WHERE id=$1 FOR UPDATE`, orderID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE offers SET status='REJECTED'
			WHERE id=$1 AND rider_id=$2 AND status='PENDING' AND expires_at > clock_timestamp()`, offerID, riderID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var status string
			if err := tx.QueryRow(ctx, `SELECT status FROM offers WHERE id=$1`, offerID).Scan(&status); err != nil {
				return err
			}
			switch status {
			case "REJECTED":
				return nil // retry of a successful reject
			case "PENDING", "EXPIRED":
				lost = httpx.Conflict("OFFER_EXPIRED", "the offer expired before it was rejected")
			default:
				lost = httpx.Conflict("OFFER_NOT_AVAILABLE", "the offer is no longer available")
			}
			return nil
		}
		if err := releaseRider(ctx, tx, riderID); err != nil {
			return err
		}
		return event(ctx, tx, orderID, "offer_rejected", map[string]string{"rider": riderID, "offer": offerID})
	})
	if err != nil {
		return "", err
	}
	return orderID, lost
}

// ListPending returns the rider's offers that can still be accepted right now.
func (s *Service) ListPending(ctx context.Context, riderID string) ([]Pending, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, order_id FROM offers
		WHERE rider_id=$1 AND status='PENDING' AND expires_at > now() ORDER BY created_at`, riderID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Pending, error) {
		var p Pending
		return p, r.Scan(&p.OfferID, &p.OrderID)
	})
	if out == nil {
		out = []Pending{}
	}
	return out, err
}

// PriorRiders lists riders who already let this order's offer expire or rejected it,
// least recently offered first.
func (s *Service) PriorRiders(ctx context.Context, orderID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT rider_id FROM offers
		WHERE order_id=$1 AND status IN ('EXPIRED','REJECTED')
		GROUP BY rider_id ORDER BY max(created_at), rider_id`, orderID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// ExpireDue expires every PENDING offer past its deadline and frees the reservation.
// Each offer is handled in its own tx, order lock first, so it cannot deadlock with accept.
func (s *Service) ExpireDue(ctx context.Context) (int, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, order_id FROM offers
		WHERE status='PENDING' AND expires_at <= now() ORDER BY order_id LIMIT 500`)
	if err != nil {
		return 0, err
	}
	type due struct{ id, orderID string }
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (due, error) {
		var d due
		return d, r.Scan(&d.id, &d.orderID)
	})
	if err != nil {
		return 0, err
	}
	n := 0
	var errs []error
	for _, d := range list {
		err := pg.WithTx(ctx, s.pool, func(tx pg.Tx) error {
			if _, err := tx.Exec(ctx, `SELECT 1 FROM orders WHERE id=$1 FOR UPDATE`, d.orderID); err != nil {
				return err
			}
			var riderID string
			err := tx.QueryRow(ctx, `UPDATE offers SET status='EXPIRED'
				WHERE id=$1 AND status='PENDING' AND expires_at <= now() RETURNING rider_id`, d.id).Scan(&riderID)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil // accepted, cancelled or expired by someone else meanwhile
			} else if err != nil {
				return err
			}
			if err := releaseRider(ctx, tx, riderID); err != nil {
				return err
			}
			n++
			return event(ctx, tx, d.orderID, "offer_expired", map[string]string{"rider": riderID, "offer": d.id})
		})
		if err != nil {
			errs = append(errs, err) // keep going: one bad row must not block the rest
		}
	}
	return n, errors.Join(errs...)
}

// CancelForOrder frees any live offer of a cancelled order. Call it inside the tx that
// holds the order lock. Safe to call twice.
func CancelForOrder(ctx context.Context, tx pg.Tx, orderID string) error {
	return releaseAll(ctx, tx, orderID, "CANCELLED", `('PENDING','ACCEPTED')`)
}

// Complete frees the rider's slot when the order is delivered. Safe to call twice.
func Complete(ctx context.Context, tx pg.Tx, orderID string) error {
	return releaseAll(ctx, tx, orderID, "COMPLETED", `('ACCEPTED')`)
}

func releaseAll(ctx context.Context, tx pg.Tx, orderID, to, from string) error {
	rows, err := tx.Query(ctx, `UPDATE offers SET status=$2 WHERE order_id=$1 AND status IN `+from+` RETURNING rider_id`, orderID, to)
	if err != nil {
		return err
	}
	riders, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, r := range riders {
		if err := releaseRider(ctx, tx, r); err != nil {
			return err
		}
	}
	return nil
}

func releaseOffer(ctx context.Context, tx pg.Tx, offerID, to, from string) error {
	var riderID string
	err := tx.QueryRow(ctx, `UPDATE offers SET status=$2 WHERE id=$1 AND status=$3 RETURNING rider_id`, offerID, to, from).Scan(&riderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	return releaseRider(ctx, tx, riderID)
}

func releaseRider(ctx context.Context, tx pg.Tx, riderID string) error {
	_, err := tx.Exec(ctx, `UPDATE riders SET reserved = reserved - 1 WHERE id=$1`, riderID)
	return err
}

func event(ctx context.Context, tx pg.Tx, orderID, typ string, data map[string]string) error {
	b, _ := json.Marshal(data)
	_, err := tx.Exec(ctx, `INSERT INTO order_events(order_id, type, data) VALUES ($1,$2,$3)`, orderID, typ, b)
	return err
}
