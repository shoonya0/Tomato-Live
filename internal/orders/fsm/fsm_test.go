package fsm_test

import (
	"testing"

	"github.com/shoonya0/tomatolive/internal/orders/fsm"
	"github.com/stretchr/testify/require"
)

func TestAllowed(t *testing.T) {
	cases := []struct {
		from, to, role string
		ok             bool
	}{
		{"PLACED", "ACCEPTED", "restaurant", true},
		{"PLACED", "ACCEPTED", "system", true},
		{"PLACED", "ACCEPTED", "customer", false},
		{"PLACED", "ACCEPTED", "rider", false},
		{"ACCEPTED", "READY", "restaurant", true},
		{"ACCEPTED", "READY", "rider", false},
		{"READY", "PICKED_UP", "rider", true},
		{"READY", "PICKED_UP", "restaurant", false},
		{"PICKED_UP", "DELIVERED", "rider", true},
		{"PICKED_UP", "DELIVERED", "customer", false},
		// skipping and going backwards
		{"PLACED", "READY", "restaurant", false},
		{"ACCEPTED", "PICKED_UP", "admin", false}, // no skipping, even for admin
		{"READY", "ACCEPTED", "admin", false},
		{"DELIVERED", "PICKED_UP", "admin", false},
		// cancellation
		{"PLACED", "CANCELLED", "customer", true},
		{"ACCEPTED", "CANCELLED", "customer", false},
		{"ACCEPTED", "CANCELLED", "restaurant", true},
		{"READY", "CANCELLED", "restaurant", true},
		{"READY", "CANCELLED", "admin", true},
		{"READY", "CANCELLED", "rider", false},
		{"PICKED_UP", "CANCELLED", "admin", false},
		{"DELIVERED", "CANCELLED", "admin", false},
		{"CANCELLED", "ACCEPTED", "admin", false},
	}
	for _, c := range cases {
		require.Equal(t, c.ok, fsm.Allowed(c.from, c.to, c.role), "%s->%s by %s", c.from, c.to, c.role)
	}
}

func TestUnknownStatusRejected(t *testing.T) {
	require.False(t, fsm.Allowed("PLACED", "TELEPORTED", "admin"))
	require.False(t, fsm.Valid("TELEPORTED"))
	require.True(t, fsm.Valid("READY"))
}
