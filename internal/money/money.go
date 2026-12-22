// Package money stores amounts as int64 minor units (2 decimals) and reads/writes
// them as plain JSON numbers, with no floating point involved.
package money

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
)

type Amount int64

var errBad = errors.New("amount must be a non-negative number with at most 2 decimals")

func (a *Amount) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	r, ok := new(big.Rat).SetString(s)
	if !ok || r.Sign() < 0 {
		return errBad
	}
	r.Mul(r, big.NewRat(100, 1))
	if !r.IsInt() || !r.Num().IsInt64() {
		return errBad
	}
	*a = Amount(r.Num().Int64())
	return nil
}

func (a Amount) MarshalJSON() ([]byte, error) {
	s := fmt.Sprintf("%d.%02d", int64(a)/100, int64(a)%100)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	return []byte(s), nil
}

var _ json.Marshaler = Amount(0)
