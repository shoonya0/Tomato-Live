package money_test

import (
	"encoding/json"
	"testing"

	"github.com/shoonya0/tomatolive/internal/money"
	"github.com/stretchr/testify/require"
)

func TestUnmarshalAcceptsNumbersAndStrings(t *testing.T) {
	cases := map[string]int64{`500`: 50000, `25.5`: 2550, `"12.34"`: 1234, `0`: 0, `0.05`: 5}
	for in, want := range cases {
		var a money.Amount
		require.NoError(t, json.Unmarshal([]byte(in), &a), in)
		require.Equal(t, money.Amount(want), a, in)
	}
}

func TestUnmarshalRejectsBad(t *testing.T) {
	for _, in := range []string{`-1`, `1.234`, `"abc"`, `null1`, `true`, `1e30`, `1e2`, `1/4`, `1e999999`, `1234567890`, `5.`, `.5`} {
		var a money.Amount
		require.Error(t, json.Unmarshal([]byte(in), &a), in)
	}
}

func TestMarshalTrimsZeros(t *testing.T) {
	for in, want := range map[money.Amount]string{50000: `500`, 2550: `25.5`, 1234: `12.34`, 5: `0.05`, 0: `0`} {
		b, err := json.Marshal(in)
		require.NoError(t, err)
		require.Equal(t, want, string(b))
	}
}
