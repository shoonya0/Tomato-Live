package signature

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const secret = "whsec_aiopen_r2_test"

var now = time.Unix(1_700_000_000, 0)

func sign(t int64, body string) string {
	m := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(m, "%d.%s", t, body)
	return fmt.Sprintf("t=%d,v1=%s", t, hex.EncodeToString(m.Sum(nil)))
}

func TestVerify(t *testing.T) {
	body := `{"id":"evt_1"}`
	ok := sign(now.Unix(), body)
	cases := map[string]struct {
		hdr  string
		body string
		err  bool
	}{
		"valid":           {ok, body, false},
		"forged body":     {ok, `{"id":"evt_2"}`, true},
		"wrong secret":    {"t=1700000000,v1=" + hex.EncodeToString(make([]byte, 32)), body, true},
		"stale":           {sign(now.Unix()-301, body), body, true},
		"future":          {sign(now.Unix()+301, body), body, true},
		"edge ok":         {sign(now.Unix()-300, body), body, false},
		"empty":           {"", body, true},
		"no v1":           {"t=1700000000", body, true},
		"no t":            {"v1=abcd", body, true},
		"bad t":           {"t=abc,v1=abcd", body, true},
		"bad hex":         {"t=1700000000,v1=zz", body, true},
		"extra v1 secret": {ok + ",v1=00", body, false}, // any matching v1 passes
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := Verify(secret, c.hdr, []byte(c.body), now)
			if c.err {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}
