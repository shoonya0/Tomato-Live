package testutil

import (
	"context"
	"testing"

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
