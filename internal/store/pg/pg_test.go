package pg_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/shoonya0/tomatolive/internal/store/pg"
	"github.com/shoonya0/tomatolive/internal/testutil"
	"github.com/stretchr/testify/require"
)

func TestMigrateIsIdempotent(t *testing.T) {
	pool := testutil.NewDB(t)
	require.NoError(t, pg.Migrate(context.Background(), pool))
}

func TestWithTxRollsBackOnError(t *testing.T) {
	ctx := context.Background()
	pool := testutil.NewDB(t)
	err := pg.WithTx(ctx, pool, func(tx pg.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO users(id, role) VALUES ('u1','customer')`)
		require.NoError(t, e)
		return context.Canceled
	})
	require.ErrorIs(t, err, context.Canceled)
	var n int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&n))
	require.Equal(t, 0, n)
}

func TestSchemaRejectsSecondLiveOfferForOrder(t *testing.T) {
	ctx := context.Background()
	pool := testutil.NewDB(t)
	testutil.SeedReadyOrder(t, pool, "o1")
	testutil.SeedRider(t, pool, "r1", 2)
	_, err := pool.Exec(ctx, `INSERT INTO offers(id,order_id,rider_id,status,expires_at) VALUES ('f1','o1','r1','PENDING',now())`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO offers(id,order_id,rider_id,status,expires_at) VALUES ('f2','o1','r1','PENDING',now())`)
	require.True(t, pg.IsUniqueViolation(err), "got %v", err)
}

func TestSchemaRejectsReservedOverCapacity(t *testing.T) {
	ctx := context.Background()
	pool := testutil.NewDB(t)
	testutil.SeedRider(t, pool, "r1", 2)
	_, err := pool.Exec(ctx, `UPDATE riders SET reserved = 3 WHERE id = 'r1'`)
	var pe *pgconn.PgError
	require.ErrorAs(t, err, &pe)
	require.True(t, pg.IsCheckViolation(err))
}
