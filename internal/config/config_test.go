package config_test

import (
	"testing"

	"github.com/shoonya0/tomatolive/internal/config"
	"github.com/stretchr/testify/require"
)

func TestDefaults(t *testing.T) {
	t.Setenv("JWT_SECRET", "s")
	c, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, ":8080", c.Addr)
	require.Equal(t, 30, c.OfferTTLSeconds)
	require.Equal(t, 60, c.RiderOfflineSeconds)
	require.False(t, c.EvalEnabled)
	require.Equal(t, "whsec_aiopen_r2_test", c.WebhookSecret)
}

func TestJWTSecretRequired(t *testing.T) {
	t.Setenv("JWT_SECRET", "")
	_, err := config.Load()
	require.Error(t, err)
}

func TestOverrides(t *testing.T) {
	t.Setenv("JWT_SECRET", "s")
	t.Setenv("EVAL_ENABLED", "true")
	t.Setenv("OFFER_TTL_SECONDS", "5")
	c, err := config.Load()
	require.NoError(t, err)
	require.True(t, c.EvalEnabled)
	require.Equal(t, 5, c.OfferTTLSeconds)
}

func TestRateLimitConfig(t *testing.T) {
	t.Setenv("JWT_SECRET", "s")
	t.Setenv("RATE_PER_SEC", "0.5")
	c, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, 0.5, c.RatePerSec)

	t.Setenv("RATE_PER_SEC", "0")
	_, err = config.Load()
	require.Error(t, err, "a zero rate would disable the limiter")
}

func TestIPLimitDefaultsAllowOneSharedAddress(t *testing.T) {
	t.Setenv("JWT_SECRET", "s")
	c, err := config.Load()
	require.NoError(t, err)
	require.GreaterOrEqual(t, c.IPPerSec, 1000.0, "100 simulated riders share one IP")

	t.Setenv("RATE_IP_PER_SEC", "0")
	_, err = config.Load()
	require.Error(t, err)
}
