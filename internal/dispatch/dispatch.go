// Package dispatch turns READY orders into offers. A READY transition queues a job in
// the same tx; workers lease jobs with FOR UPDATE SKIP LOCKED, pick the nearest free
// riders from Redis (a hint) and let internal/offers decide in Postgres.
package dispatch

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shoonya0/tomatolive/internal/offers"
	"github.com/shoonya0/tomatolive/internal/riders"
)

type Options struct {
	RadiusM    float64 // search radius around the restaurant (default 10 km)
	Candidates int     // nearest riders to consider (default 20)
	Batch      int     // jobs claimed per tick (default 20)
	Workers    int     // concurrent job handlers (default 8)
	MaxErrors  int     // failed attempts before a job is POISON (default 10)
}

type Dispatcher struct {
	pool *pgxpool.Pool
	loc  *riders.Locations
	off  *offers.Service
	o    Options
}

func New(pool *pgxpool.Pool, loc *riders.Locations, off *offers.Service, o Options) *Dispatcher {
	if o.RadiusM == 0 {
		o.RadiusM = 10000
	}
	if o.Candidates == 0 {
		o.Candidates = 20
	}
	if o.Batch == 0 {
		o.Batch = 20
	}
	if o.Workers == 0 {
		o.Workers = 8
	}
	if o.MaxErrors == 0 {
		o.MaxErrors = 10
	}
	return &Dispatcher{pool: pool, loc: loc, off: off, o: o}
}

type job struct {
	id       int64
	orderID  string
	attempts int
}

// RunOnce leases up to Batch due jobs and handles them. A lease pushes run_at 10 s out,
// so a worker that dies mid-job leaves it to be retried after the lease.
func (d *Dispatcher) RunOnce(ctx context.Context) (int, error) {
	rows, err := d.pool.Query(ctx, `UPDATE dispatch_jobs SET run_at = now() + interval '10 seconds'
		WHERE id IN (SELECT id FROM dispatch_jobs WHERE state='QUEUED' AND run_at <= now()
			ORDER BY run_at LIMIT $1 FOR UPDATE SKIP LOCKED)
		RETURNING id, order_id, attempts`, d.o.Batch)
	if err != nil {
		return 0, err
	}
	jobs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (job, error) {
		var j job
		return j, r.Scan(&j.id, &j.orderID, &j.attempts)
	})
	if err != nil {
		return 0, err
	}
	sem := make(chan struct{}, d.o.Workers)
	var wg sync.WaitGroup
	for _, j := range jobs {
		sem <- struct{}{}
		wg.Add(1)
		go func(j job) {
			defer func() { <-sem; wg.Done() }()
			res, err := d.handle(ctx, j)
			d.finish(ctx, j, res, err)
		}(j)
	}
	wg.Wait()
	return len(jobs), nil
}

type outcome int

const (
	done outcome = iota
	noRider
)

func (d *Dispatcher) handle(ctx context.Context, j job) (outcome, error) {
	var status string
	var rider *string
	var lat, lng float64
	err := d.pool.QueryRow(ctx, `SELECT o.status, o.rider_id, r.lat, r.lng FROM orders o
		JOIN restaurants r ON r.id=o.restaurant_id WHERE o.id=$1`, j.orderID).Scan(&status, &rider, &lat, &lng)
	if err != nil {
		return done, err
	}
	if status != "READY" || rider != nil {
		return done, nil
	}
	var live bool
	if err := d.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM offers WHERE order_id=$1 AND status IN ('PENDING','ACCEPTED'))`,
		j.orderID).Scan(&live); err != nil || live {
		return done, err
	}
	cands, err := d.freeCandidates(ctx, lat, lng)
	if err != nil {
		return done, err
	}
	prior, err := d.off.PriorRiders(ctx, j.orderID)
	if err != nil {
		return done, err
	}
	for _, id := range order(cands, prior) {
		switch _, err := d.off.Offer(ctx, j.orderID, id); {
		case err == nil, errors.Is(err, offers.ErrAlreadyOffered), errors.Is(err, offers.ErrNotOfferable):
			return done, nil
		case errors.Is(err, offers.ErrNoCapacity):
		default:
			return done, err
		}
	}
	return noRider, nil
}

// freeCandidates returns up to Candidates riders, nearest first, that Postgres says are
// online with a free slot. Redis only ranks by distance; if the nearest window is all
// full it widens, so a free rider further out is never starved.
func (d *Dispatcher) freeCandidates(ctx context.Context, lat, lng float64) ([]riders.Candidate, error) {
	for k := 50; ; k *= 4 {
		cands, err := d.loc.Nearest(ctx, lat, lng, d.o.RadiusM, k)
		if err != nil {
			return nil, err
		}
		ids := make([]string, len(cands))
		for i, c := range cands {
			ids[i] = c.ID
		}
		rows, err := d.pool.Query(ctx, `SELECT id FROM riders WHERE id = ANY($1) AND online AND reserved < capacity`, ids)
		if err != nil {
			return nil, err
		}
		free, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, err
		}
		ok := make(map[string]bool, len(free))
		for _, id := range free {
			ok[id] = true
		}
		var out []riders.Candidate
		for _, c := range cands {
			if ok[c.ID] && len(out) < d.o.Candidates {
				out = append(out, c)
			}
		}
		if len(out) > 0 || len(cands) < k || k >= 3200 {
			return out, nil
		}
	}
}

// order keeps distance order, but riders who already let this order time out go last,
// least recently offered first, so one unresponsive rider cannot capture the order.
func order(cands []riders.Candidate, prior []string) []string {
	inPrior := make(map[string]bool, len(prior))
	for _, p := range prior {
		inPrior[p] = true
	}
	near := make(map[string]bool, len(cands))
	var out []string
	for _, c := range cands {
		near[c.ID] = true
		if !inPrior[c.ID] {
			out = append(out, c.ID)
		}
	}
	for _, p := range prior {
		if near[p] {
			out = append(out, p)
		}
	}
	return out
}

func (d *Dispatcher) finish(ctx context.Context, j job, res outcome, err error) {
	if err != nil && ctx.Err() != nil {
		return // shutting down: the lease expires and the job is retried
	}
	switch {
	case err != nil:
		// attempts only count real failures. POISON stays visible to ops; its run_at holds
		// Sweep off for 60 s so a poisoned order is retried slowly, not every second.
		_, _ = d.pool.Exec(ctx, `UPDATE dispatch_jobs SET attempts = attempts + 1, last_error = $2,
			state = CASE WHEN attempts + 1 >= $3 THEN 'POISON' ELSE state END,
			run_at = now() + CASE WHEN attempts + 1 >= $3 THEN interval '60 seconds'
				ELSE make_interval(secs => 1 + random() * 4) END
			WHERE id=$1 AND state='QUEUED'`, j.id, err.Error(), d.o.MaxErrors)
	case res == noRider:
		// Jittered backoff so many waiting orders do not retry on the same tick.
		_, _ = d.pool.Exec(ctx, `UPDATE dispatch_jobs SET run_at = now() + make_interval(secs => 2 + random() * 3) WHERE id=$1 AND state='QUEUED'`, j.id)
		_, _ = d.pool.Exec(ctx, `INSERT INTO order_events(order_id, type)
			SELECT $1, 'no_rider_available' WHERE NOT EXISTS (SELECT 1 FROM order_events
				WHERE order_id=$1 AND type='no_rider_available' AND at > now() - interval '60 seconds')`, j.orderID)
	default:
		_, _ = d.pool.Exec(ctx, `UPDATE dispatch_jobs SET state='DONE' WHERE id=$1 AND state='QUEUED'`, j.id)
	}
}

// Sweep expires overdue offers and re-queues READY orders that have no live offer and no
// queued job (an expired offer, or a job lost to a crash).
func (d *Dispatcher) Sweep(ctx context.Context) error {
	_, expErr := d.off.ExpireDue(ctx) // a partial failure must not skip the requeue below
	_, err := d.pool.Exec(ctx, `INSERT INTO dispatch_jobs(order_id)
		SELECT o.id FROM orders o WHERE o.status='READY' AND o.rider_id IS NULL
		AND NOT EXISTS (SELECT 1 FROM offers f WHERE f.order_id=o.id AND f.status IN ('PENDING','ACCEPTED'))
		AND NOT EXISTS (SELECT 1 FROM dispatch_jobs j WHERE j.order_id=o.id AND j.state='QUEUED')
		AND NOT EXISTS (SELECT 1 FROM dispatch_jobs j WHERE j.order_id=o.id AND j.state='POISON' AND j.run_at > now())
		ON CONFLICT DO NOTHING`)
	return errors.Join(expErr, err)
}

// Run drains the queue every 250 ms and sweeps every second until ctx ends.
func (d *Dispatcher) Run(ctx context.Context, onErr func(error)) {
	work := time.NewTicker(250 * time.Millisecond)
	sweep := time.NewTicker(time.Second)
	defer work.Stop()
	defer sweep.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-work.C:
			if _, err := d.RunOnce(ctx); err != nil && ctx.Err() == nil {
				onErr(err)
			}
		case <-sweep.C:
			if err := d.Sweep(ctx); err != nil && ctx.Err() == nil {
				onErr(err)
			}
		}
	}
}
