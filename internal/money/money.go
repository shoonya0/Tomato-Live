// Package money stores amounts as int64 minor units (2 decimals) and reads/writes
// them as plain JSON numbers, with no floating point involved.
package money

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

type Amount int64

var (
	errBad = errors.New("amount must be a plain non-negative number with at most 9 integer digits and 2 decimals")
	plain  = regexp.MustCompile(`^\d{1,9}(\.\d{1,2})?$`)
)

// UnmarshalJSON accepts only plain decimals (number or string): no exponents,
// fractions, signs or padding. The bounds keep quantity*price sums inside int64.
func (a *Amount) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if !plain.MatchString(s) {
		return errBad
	}
	whole, frac, _ := strings.Cut(s, ".")
	for len(frac) < 2 {
		frac += "0"
	}
	n, err := strconv.ParseInt(whole+frac, 10, 64)
	if err != nil {
		return errBad
	}
	*a = Amount(n)
	return nil
}

func (a Amount) MarshalJSON() ([]byte, error) {
	s := fmt.Sprintf("%d.%02d", int64(a)/100, int64(a)%100)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	return []byte(s), nil
}

var _ json.Marshaler = Amount(0)
