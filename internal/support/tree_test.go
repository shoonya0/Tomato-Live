package support

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTreeIsConsistent(t *testing.T) {
	seen := map[string]bool{}
	for _, n := range tree {
		require.False(t, seen[n.ID], "duplicate id %s", n.ID)
		seen[n.ID] = true
	}
	reach := map[string]bool{}
	var walk func(id string)
	walk = func(id string) {
		if reach[id] {
			return
		}
		reach[id] = true
		n, ok := Lookup(id)
		require.True(t, ok, "option %s does not resolve", id)
		for _, o := range n.Options {
			walk(o)
		}
	}
	walk("root")
	for id := range seen {
		assert.True(t, reach[id], "%s unreachable from root", id)
	}
}

func TestRoute(t *testing.T) {
	cases := map[string]string{
		"Where is my order?":                 "where",
		"where's my food":                    "where",
		"Where is my order???":               "where",
		"Why is it late?":                    "why_late",
		"why is my order delayed":            "why_late",
		"Why is my delivery taking so long?": "why_late",
		"I want to cancel my order":          "cancel",
		"can I get a refund":                 "refund",
		"was my payment received":            "payment",
		"have I paid":                        "payment",
		"talk to a human":                    "human",
		"help":                               "root",
		"hello":                              "root",
		"order":                              "root",
		"Where is Paris?":                    "",
		"why is the sky blue?":               "",
		"write a poem about refunds":         "",
		"why was Napoleon late to Waterloo":  "",
		"":                                   "",
		"   ":                                "",
		"What is the capital of France":      "",
		// #39: food/meal/package and long/slow alone are not about an order
		"how long does food last in the fridge": "",
		"where is the best food in Tokyo":       "",
		"slow cooker meal recipes":              "",
		"how long does a package take to ship":  "",
		"food is taking too long":               "why_late",
		"my meal is slow":                       "why_late",
		"where is my package":                   "where",
		"how long until my food arrives":        "why_late",
		"the delivery is so slow":               "why_late",
	}
	for q, want := range cases {
		got, ok := Route(q)
		if want == "" {
			assert.False(t, ok, "%q should not route, got %s", q, got)
			continue
		}
		assert.True(t, ok, "%q should route", q)
		assert.Equal(t, want, got, q)
	}
}
