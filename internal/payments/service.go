// Package payments handles the signed payment webhook.
package payments

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/money"
	"github.com/shoonya0/tomatolive/internal/notify"
	"github.com/shoonya0/tomatolive/internal/store/pg"
)

type Service struct {
	pool   *pgxpool.Pool
	Notify notify.Notifier // announces changes after commit
}

func NewService(pool *pgxpool.Pool) *Service { return &Service{pool: pool, Notify: notify.Nop{}} }

// Apply records a successful payment once per event id. It returns applied=false for a
// duplicate event (no side effects). An unknown order or an amount that differs from the
// order total is rejected and not recorded. If the restaurant has auto_accept on and the
// order is still PLACED, the same transaction moves it to ACCEPTED.
func (s *Service) Apply(ctx context.Context, eventID, orderID string, amount money.Amount) (bool, error) {
	applied := false
	err := pg.WithTx(ctx, s.pool, func(tx pg.Tx) error {
		var total int64
		var status string
		var auto bool
		err := tx.QueryRow(ctx, `SELECT o.total, o.status, r.auto_accept FROM orders o
			JOIN restaurants r ON r.id=o.restaurant_id WHERE o.id=$1 FOR UPDATE OF o`, orderID).Scan(&total, &status, &auto)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound("order not found")
		} else if err != nil {
			return err
		}
		if int64(amount) != total {
			return httpx.Unprocessable("AMOUNT_MISMATCH", "amount does not match the order total")
		}
		tag, err := tx.Exec(ctx, `INSERT INTO payment_events(id, order_id, amount) VALUES ($1,$2,$3)
			ON CONFLICT (id) DO NOTHING`, eventID, orderID, total)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return nil // duplicate delivery
		}
		applied = true
		if _, err := tx.Exec(ctx, `UPDATE orders SET paid=true, updated_at=now() WHERE id=$1`, orderID); err != nil {
			return err
		}
		if !auto {
			return nil
		}
		tag, err = tx.Exec(ctx, `UPDATE orders SET status='ACCEPTED', updated_at=now() WHERE id=$1 AND status='PLACED'`, orderID)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		data, _ := json.Marshal(map[string]string{"from": "PLACED", "to": "ACCEPTED", "actor": "system"})
		_, err = tx.Exec(ctx, `INSERT INTO order_events(order_id, type, data) VALUES ($1,'status',$2)`, orderID, data)
		return err
	})
	if applied && err == nil {
		s.Notify.OrderChanged(ctx, orderID)
	}
	return applied && err == nil, err
}
