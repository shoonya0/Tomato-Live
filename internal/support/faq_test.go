package support

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFAQSectionsParse(t *testing.T) {
	require.GreaterOrEqual(t, len(faqSections), 8)
	for _, n := range tree {
		if n.Kind == FAQ {
			_, ok := faqByID(n.FAQ)
			assert.True(t, ok, "node %s points at missing FAQ section %q", n.ID, n.FAQ)
		}
	}
}

func TestSearchFAQ(t *testing.T) {
	cases := map[string]string{
		"how do refunds work": "refund",
		"what happens if the restaurant accepts and I want to cancel": "cancel",
		"how many seconds does a rider have to accept an offer":       "delivery",
		"who delivers the food":              "rider",
		"how do I follow the rider on a map": "",
		"what is the capital of France":      "",
		"write a poem about tomatoes":        "",
		"":                                   "",
		"?!":                                 "",
	}
	for q, want := range cases {
		s, ok := SearchFAQ(q)
		if want == "" {
			assert.False(t, ok, "%q should be refused, got %s", q, s.ID)
			continue
		}
		require.True(t, ok, q)
		assert.Equal(t, want, s.ID, q)
	}
}
