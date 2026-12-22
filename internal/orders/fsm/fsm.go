// Package fsm is the pure order state machine: which role may move which status to which.
package fsm

const (
	Placed    = "PLACED"
	Accepted  = "ACCEPTED"
	Ready     = "READY"
	PickedUp  = "PICKED_UP"
	Delivered = "DELIVERED"
	Cancelled = "CANCELLED"

	// RoleSystem is the internal actor (payment auto-accept).
	RoleSystem = "system"
)

var transitions = map[string]map[string][]string{
	Placed: {
		Accepted:  {"restaurant", "admin", RoleSystem},
		Cancelled: {"customer", "restaurant", "admin"},
	},
	Accepted: {
		Ready:     {"restaurant", "admin"},
		Cancelled: {"restaurant", "admin"},
	},
	Ready: {
		PickedUp:  {"rider", "admin"},
		Cancelled: {"restaurant", "admin"},
	},
	PickedUp: {
		Delivered: {"rider", "admin"},
	},
}

func Valid(status string) bool {
	switch status {
	case Placed, Accepted, Ready, PickedUp, Delivered, Cancelled:
		return true
	}
	return false
}

// Allowed reports whether role may move an order from one status to another.
func Allowed(from, to, role string) bool {
	for _, r := range transitions[from][to] {
		if r == role {
			return true
		}
	}
	return false
}
