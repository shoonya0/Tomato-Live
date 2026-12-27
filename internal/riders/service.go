package riders

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/notify"
)

type Service struct {
	pool   *pgxpool.Pool
	loc    *Locations
	Notify notify.Notifier // announces moves to order watchers
}

func NewService(pool *pgxpool.Pool, loc *Locations) *Service {
	return &Service{pool: pool, loc: loc, Notify: notify.Nop{}}
}

// Ping stores a location. Postgres is touched only on a rider's first ping after being
// offline, so steady-state pings cost one Redis round trip and no SQL.
func (s *Service) Ping(ctx context.Context, id string, lat, lng float64, at time.Time) error {
	first, err := s.loc.Update(ctx, id, lat, lng, at)
	if err != nil {
		return err
	}
	if !first {
		s.Notify.RiderMoved(ctx, id, lat, lng)
		return nil
	}
	tag, err := s.pool.Exec(ctx, `UPDATE riders SET online=true WHERE id=$1`, id)
	if err != nil || tag.RowsAffected() == 0 {
		// Untrack so the rider's next ping counts as a first ping and retries the SQL.
		_ = s.loc.Remove(context.WithoutCancel(ctx), id) // a disconnected client must not skip this
		if err != nil {
			return err
		}
		return httpx.NotFound("rider not found")
	}
	s.Notify.RiderMoved(ctx, id, lat, lng)
	return nil
}

// SweepOnce takes riders silent for longer than maxSilence offline and returns how many.
func (s *Service) SweepOnce(ctx context.Context, maxSilence time.Duration, now time.Time) (int, error) {
	gone, err := s.loc.Sweep(ctx, maxSilence, now)
	if e := s.MarkOffline(ctx, gone); e != nil && err == nil {
		err = e
	}
	return len(gone), err
}

// Now is the presence clock (Redis time); the ping handler stamps pings with it.
func (s *Service) Now(ctx context.Context) time.Time { return s.loc.Now(ctx) }

// MarkOffline sets the swept riders offline, then puts back any that pinged in the
// meantime: Redis presence is the truth, and that ping was already counted as a first ping.
func (s *Service) MarkOffline(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	if _, err := s.pool.Exec(ctx, `UPDATE riders SET online=false WHERE id = ANY($1)`, ids); err != nil {
		return err
	}
	var errs []error
	for _, id := range ids { // one failure must not leave the other riders stuck offline
		_, present, err := s.loc.Last(ctx, id)
		if err != nil {
			present = true // unknown: online is harmless, Redis stays the presence source
		}
		if present {
			if _, e := s.pool.Exec(ctx, `UPDATE riders SET online=true WHERE id=$1`, id); e != nil {
				errs = append(errs, e)
			}
		}
	}
	return errors.Join(errs...)
}

// RunSweeper calls SweepOnce every interval until ctx ends.
func (s *Service) RunSweeper(ctx context.Context, maxSilence, interval time.Duration, onErr func(error)) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if _, err := s.SweepOnce(ctx, maxSilence, s.loc.Now(ctx)); err != nil && onErr != nil {
				onErr(err)
			}
		}
	}
}
