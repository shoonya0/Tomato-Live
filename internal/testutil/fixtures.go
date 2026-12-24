package testutil

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func exec(t testing.TB, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func SeedUser(t testing.TB, pool *pgxpool.Pool, id, role string) {
	exec(t, pool, `INSERT INTO users(id, role) VALUES ($1,$2) ON CONFLICT DO NOTHING`, id, role)
}

func SeedRestaurant(t testing.TB, pool *pgxpool.Pool, id string, autoAccept bool) {
	SeedUser(t, pool, id, "restaurant")
	exec(t, pool, `INSERT INTO restaurants(id, lat, lng, auto_accept) VALUES ($1, 35.0, 139.0, $2)`, id, autoAccept)
}

func SeedRider(t testing.TB, pool *pgxpool.Pool, id string, capacity int) {
	SeedUser(t, pool, id, "rider")
	exec(t, pool, `INSERT INTO riders(id, capacity) VALUES ($1,$2)`, id, capacity)
}

// SeedReadyOrder inserts a READY order with its customer and restaurant.
func SeedReadyOrder(t testing.TB, pool *pgxpool.Pool, id string) {
	SeedUser(t, pool, "cust-"+id, "customer")
	SeedRestaurant(t, pool, "rest-"+id, false)
	exec(t, pool, `INSERT INTO orders(id, customer_id, restaurant_id, status, total, paid, drop_lat, drop_lng)
		VALUES ($1,$2,$3,'READY',1000,true,35.01,139.01)`, id, "cust-"+id, "rest-"+id)
}

// SeedOrder inserts an order with the given status/paid flag; riderID may be "".
// Customer is "cust-<id>", restaurant "rest-<id>" (auto_accept off).
func SeedOrder(t testing.TB, pool *pgxpool.Pool, id, status string, paid bool, riderID string) {
	SeedUser(t, pool, "cust-"+id, "customer")
	SeedRestaurant(t, pool, "rest-"+id, false)
	var rider any
	if riderID != "" {
		rider = riderID
	}
	exec(t, pool, `INSERT INTO orders(id, customer_id, restaurant_id, rider_id, status, total, paid, drop_lat, drop_lng)
		VALUES ($1,$2,$3,$4,$5,1000,$6,35.01,139.01)`, id, "cust-"+id, "rest-"+id, rider, status, paid)
}

// SeedEvent inserts an order_events row that happened `ago` in the past.
func SeedEvent(t testing.TB, pool *pgxpool.Pool, orderID, typ, data string, ago time.Duration) {
	exec(t, pool, `INSERT INTO order_events(order_id, type, data, at)
		VALUES ($1,$2,$3::jsonb, now() - make_interval(secs => $4))`, orderID, typ, data, ago.Seconds())
}
