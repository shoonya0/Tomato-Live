package invariants_test

import (
	"context"
	"testing"

	"github.com/shoonya0/tomatolive/internal/invariants"
	"github.com/shoonya0/tomatolive/internal/testutil"
	"github.com/stretchr/testify/require"
)

// Each case corrupts a fresh schema in one specific way and expects Check to name it.
// Where the schema itself forbids the corruption, the case drops that constraint first
// (the schema is private to the test), so the SQL check is shown to work on its own.
func TestCheckDetectsEachViolation(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name  string
		setup []string
	}{
		{"order with more than one live offer", []string{
			`DROP INDEX offers_one_live_per_order`,
			`INSERT INTO offers(id, order_id, rider_id, status, expires_at) VALUES
				('f1','o0','r0','PENDING', now() + interval '30 seconds'),
				('f2','o0','r0','PENDING', now() + interval '30 seconds')`,
			`UPDATE riders SET reserved=2 WHERE id='r0'`,
		}},
		{"rider reserved differs from live offers", []string{
			`UPDATE riders SET reserved=1 WHERE id='r0'`,
		}},
		{"rider over capacity", []string{
			`ALTER TABLE riders DROP CONSTRAINT reserved_within_capacity`,
			`INSERT INTO offers(id, order_id, rider_id, status, expires_at) VALUES
				('f1','o0','r0','PENDING', now() + interval '30 seconds'),
				('f2','o1','r0','PENDING', now() + interval '30 seconds'),
				('f3','o2','r0','PENDING', now() + interval '30 seconds')`,
			`UPDATE riders SET reserved=3 WHERE id='r0'`,
		}},
		{"rider carrying more undelivered orders than capacity", []string{
			`UPDATE riders SET capacity=1 WHERE id='r0'`,
			`UPDATE orders SET status='PICKED_UP', rider_id='r0' WHERE id IN ('o0','o1')`,
			`INSERT INTO offers(id, order_id, rider_id, status, expires_at) VALUES
				('f1','o0','r0','COMPLETED', now()), ('f2','o1','r0','COMPLETED', now())`,
		}},
		{"order assigned to a rider other than its accepted offer's", []string{
			`UPDATE orders SET status='PICKED_UP', rider_id='r1' WHERE id='o0'`,
			`INSERT INTO offers(id, order_id, rider_id, status, expires_at) VALUES ('f1','o0','r0','ACCEPTED', now())`,
			`UPDATE riders SET reserved=1 WHERE id='r0'`,
		}},
		{"order with a rider but no accepted offer", []string{
			`UPDATE orders SET status='PICKED_UP', rider_id='r0' WHERE id='o0'`,
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pool := testutil.NewDB(t)
			testutil.SeedRider(t, pool, "r0", 2)
			testutil.SeedRider(t, pool, "r1", 2)
			for _, o := range []string{"o0", "o1", "o2"} {
				testutil.SeedReadyOrder(t, pool, o)
			}
			require.NoError(t, invariants.Check(ctx, pool), "clean data must pass")
			for _, q := range c.setup {
				_, err := pool.Exec(ctx, q)
				require.NoError(t, err, q)
			}
			require.ErrorContains(t, invariants.Check(ctx, pool), c.name)
		})
	}
}
