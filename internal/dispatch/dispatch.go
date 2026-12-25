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
	"github.com/shoonya0/tomatolive/internal/geo"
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
	var b trip
	err := d.pool.QueryRow(ctx, `SELECT o.status, o.rider_id, r.lat, r.lng, o.drop_lat, o.drop_lng FROM orders o
		JOIN restaurants r ON r.id=o.restaurant_id WHERE o.id=$1`, j.orderID).Scan(&status, &rider, &b.pLat, &b.pLng, &b.dLat, &b.dLng)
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
	cands, err := d.freeCandidates(ctx, b)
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

// freeCandidates returns up to Candidates riders, best first, that Postgres says are
// online with a free slot. Redis only finds nearby riders; if the nearest window is all
// full it widens, so a free rider further out is never starved. Ranking (see rank.go)
// favours riders who can pool this order when demand outruns supply.
func (d *Dispatcher) freeCandidates(ctx context.Context, b trip) ([]riders.Candidate, error) {
	surge := d.surge(ctx, b) // a failed snapshot counts as calm
	radius := d.o.RadiusM
	for {
		all, err := d.freeWithin(ctx, b, radius)
		if err != nil {
			return nil, err
		}
		if len(all) == 0 && surge && radius < surgeRadiusM {
			radius = surgeRadiusM // surge: one wider retry
			continue
		}
		out := rank(all, b, surge)
		if len(out) > d.o.Candidates {
			out = out[:d.o.Candidates]
		}
		return out, nil
	}
}

const (
	surgeRadiusM = 15000
	surgeBoxDeg  = 0.03 // ~3 km bounding box, a superset of the 3-ring, keeps the demand scan local
)

// freeWithin lists free riders near b's pickup with what each is already carrying.
func (d *Dispatcher) freeWithin(ctx context.Context, b trip, radius float64) ([]cand, error) {
	for k := 50; ; k *= 4 {
		near, err := d.loc.Nearest(ctx, b.pLat, b.pLng, radius, k)
		if err != nil {
			return nil, err
		}
		ids := make([]string, len(near))
		dist := make(map[string]float64, len(near))
		for i, c := range near {
			ids[i] = c.ID
			dist[c.ID] = c.DistM
		}
		rows, err := d.pool.Query(ctx, `SELECT r.id, r.reserved, h.status, h.plat, h.plng, h.drop_lat, h.drop_lng
			FROM riders r LEFT JOIN LATERAL (
				SELECT o.status, q.lat plat, q.lng plng, o.drop_lat, o.drop_lng
				FROM offers f JOIN orders o ON o.id=f.order_id JOIN restaurants q ON q.id=o.restaurant_id
				WHERE f.rider_id=r.id AND f.status='ACCEPTED' AND o.status NOT IN ('DELIVERED','CANCELLED') ORDER BY f.created_at LIMIT 1) h ON true
			WHERE r.id = ANY($1) AND r.online AND r.reserved < r.capacity`, ids)
		if err != nil {
			return nil, err
		}
		free, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (cand, error) {
			var c cand
			var st *string
			var t trip
			var pl, pn, dl, dn *float64
			if err := r.Scan(&c.ID, &c.reserved, &st, &pl, &pn, &dl, &dn); err != nil {
				return c, err
			}
			c.DistM = dist[c.ID]
			if st != nil {
				t = trip{*pl, *pn, *dl, *dn}
				c.held = &held{status: *st, trip: t}
			}
			return c, nil
		})
		if err != nil {
			return nil, err
		}
		if len(free) > 0 || len(near) < k || k >= 3200 {
			return free, nil
		}
	}
}

// surge compares unassigned READY orders near b (a pending offer may still expire, so it
// counts; otherwise demand shrinks mid-batch as jobs get offered) with free riders nearby, over the hex
// k-ring, computed on demand from Postgres (no counters to drift).
func (d *Dispatcher) surge(ctx context.Context, b trip) bool {
	rows, err := d.pool.Query(ctx, `SELECT r.lat, r.lng FROM orders o JOIN restaurants r ON r.id=o.restaurant_id
		WHERE o.status='READY' AND o.rider_id IS NULL
		AND r.lat BETWEEN $1 AND $2 AND r.lng BETWEEN $3 AND $4
		LIMIT 500`, b.pLat-surgeBoxDeg, b.pLat+surgeBoxDeg, b.pLng-surgeBoxDeg, b.pLng+surgeBoxDeg)
	if err != nil {
		return false
	}
	pts, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) ([2]float64, error) {
		var p [2]float64
		return p, r.Scan(&p[0], &p[1])
	})
	if err != nil {
		return false
	}
	here := geo.CellOf(b.pLat, b.pLng)
	demand := 0
	for _, p := range pts {
		if geo.CellDistance(here, geo.CellOf(p[0], p[1])) <= surgeRings {
			demand++
		}
	}
	if demand < surgeMinDemand {
		return false
	}
	ids, err := d.nearbyIDs(ctx, b)
	if err != nil {
		return false
	}
	var slots int
	if err := d.pool.QueryRow(ctx, `SELECT COALESCE(SUM(capacity-reserved),0) FROM riders WHERE online AND reserved < capacity
		AND id = ANY($1)`, ids).Scan(&slots); err != nil {
		return false
	}
	return isSurge(demand, slots)
}

func (d *Dispatcher) nearbyIDs(ctx context.Context, b trip) ([]string, error) {
	near, err := d.loc.Nearest(ctx, b.pLat, b.pLng, surgeSupplyM, 200)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(near))
	for i, c := range near {
		ids[i] = c.ID
	}
	return ids, nil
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
