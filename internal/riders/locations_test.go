package riders_test

import (
	"context"
	"testing"
	"time"

	"github.com/shoonya0/tomatolive/internal/riders"
	"github.com/shoonya0/tomatolive/internal/testutil"
	"github.com/stretchr/testify/require"
)

func newLoc(t *testing.T) *riders.Locations {
	rdb, prefix := testutil.NewRedis(t)
	return riders.NewLocations(rdb, prefix)
}

func TestUpdateThenNearestOrderedByDistance(t *testing.T) {
	ctx := context.Background()
	l := newLoc(t)
	now := time.Now()
	for id, lat := range map[string]float64{"far": 35.03, "near": 35.001, "mid": 35.01} {
		_, err := l.Update(ctx, id, lat, 139, now)
		require.NoError(t, err)
	}
	got, err := l.Nearest(ctx, 35, 139, 5000, 10)
	require.NoError(t, err)
	require.Len(t, got, 3)
	require.Equal(t, []string{"near", "mid", "far"}, []string{got[0].ID, got[1].ID, got[2].ID})
	require.Less(t, got[0].DistM, got[1].DistM)

	got, _ = l.Nearest(ctx, 35, 139, 5000, 2)
	require.Len(t, got, 2)
	got, _ = l.Nearest(ctx, 35, 139, 500, 10) // radius excludes mid and far
	require.Len(t, got, 1)
}

func TestUpdateReportsFirstPingOnly(t *testing.T) {
	ctx := context.Background()
	l := newLoc(t)
	first, err := l.Update(ctx, "r1", 35, 139, time.Now())
	require.NoError(t, err)
	require.True(t, first)
	first, err = l.Update(ctx, "r1", 35.001, 139, time.Now())
	require.NoError(t, err)
	require.False(t, first)
}

func TestLastReturnsLatestPosition(t *testing.T) {
	ctx := context.Background()
	l := newLoc(t)
	_, ok, _ := l.Last(ctx, "r1")
	require.False(t, ok)
	_, _ = l.Update(ctx, "r1", 35, 139, time.Now())
	_, _ = l.Update(ctx, "r1", 35.5, 139.5, time.Now())
	p, ok, err := l.Last(ctx, "r1")
	require.NoError(t, err)
	require.True(t, ok)
	require.InDelta(t, 35.5, p.Lat, 1e-4)
	require.InDelta(t, 139.5, p.Lng, 1e-4)
}

func TestSweepRemovesSilentRidersOnly(t *testing.T) {
	ctx := context.Background()
	l := newLoc(t)
	now := time.Now()
	_, _ = l.Update(ctx, "stale", 35, 139, now.Add(-61*time.Second))
	_, _ = l.Update(ctx, "fresh", 35, 139, now.Add(-10*time.Second))
	gone, err := l.Sweep(ctx, 60*time.Second, now)
	require.NoError(t, err)
	require.Equal(t, []string{"stale"}, gone)
	got, _ := l.Nearest(ctx, 35, 139, 1000, 10)
	require.Len(t, got, 1)
	require.Equal(t, "fresh", got[0].ID)
	_, ok, _ := l.Last(ctx, "stale")
	require.False(t, ok)
	// swept twice: nothing more to remove
	gone, _ = l.Sweep(ctx, 60*time.Second, now)
	require.Empty(t, gone)
}

func TestPingAfterSweepIsFirstAgain(t *testing.T) {
	ctx := context.Background()
	l := newLoc(t)
	now := time.Now()
	_, _ = l.Update(ctx, "r1", 35, 139, now.Add(-120*time.Second))
	_, _ = l.Sweep(ctx, 60*time.Second, now)
	first, _ := l.Update(ctx, "r1", 35, 139, now)
	require.True(t, first)
}
