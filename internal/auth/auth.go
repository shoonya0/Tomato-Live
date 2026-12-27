// Package auth issues and verifies HS256 JWTs and enforces roles.
package auth

import (
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/shoonya0/tomatolive/internal/httpx"
)

const (
	RoleCustomer   = "customer"
	RoleRestaurant = "restaurant"
	RoleRider      = "rider"
	RoleAdmin      = "admin"
)

type Principal struct {
	ID   string
	Role string
	Exp  time.Time // when the token expires; long-lived streams must end then
}

const ctxKey = "principal"

func Issue(secret, id, role string, ttl time.Duration) (string, error) {
	claims := jwt.MapClaims{"sub": id, "role": role, "exp": time.Now().Add(ttl).Unix()}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
}

// TrackScope is the scope of a stream token for one order.
func TrackScope(orderID string) string { return "track:" + orderID }

// IssueScoped makes a short-lived token that is only good for one scope (for example one
// order's tracking stream), so a URL that carries it does not leak the session. sessionExp
// is when the caller's real session ends; a stream opened with it stops then.
func IssueScoped(secret, id, role, scope string, ttl time.Duration, sessionExp time.Time) (string, error) {
	claims := jwt.MapClaims{"sub": id, "role": role, "scope": scope, "sexp": sessionExp.Unix(), "exp": time.Now().Add(ttl).Unix()}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
}

// parse verifies a session token. A scoped token is not a session and is refused here.
func parse(secret, token string) (*Principal, error) {
	return parseScope(secret, token, "")
}

// parseScope verifies a token. wantScope "" means a session token; otherwise the token must
// carry exactly that scope.
func parseScope(secret, token, wantScope string) (*Principal, error) {
	claims := jwt.MapClaims{}
	_, err := jwt.ParseWithClaims(token, claims, func(*jwt.Token) (any, error) { return []byte(secret), nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired())
	if err != nil {
		return nil, err
	}
	scope, _ := claims["scope"].(string)
	if scope != wantScope {
		return nil, jwt.ErrTokenInvalidClaims
	}
	id, _ := claims["sub"].(string)
	role, _ := claims["role"].(string)
	if id == "" || role == "" {
		return nil, jwt.ErrTokenInvalidClaims
	}
	exp, err := claims.GetExpirationTime() // present: WithExpirationRequired
	if err != nil || exp == nil {
		return nil, jwt.ErrTokenInvalidClaims
	}
	if wantScope != "" { // the stream ends with the session, not with this short token
		sexp, ok := claims["sexp"].(float64)
		if !ok {
			return nil, jwt.ErrTokenInvalidClaims
		}
		return &Principal{ID: id, Role: role, Exp: time.Unix(int64(sexp), 0)}, nil
	}
	return &Principal{ID: id, Role: role, Exp: exp.Time}, nil
}

// Authenticate verifies the bearer token. allowQuery also accepts ?token=
// (only for the SSE route, since EventSource cannot set headers).
func Authenticate(secret string, allowQuery bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		tok := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
		fromQuery := false
		if tok == "" && allowQuery {
			tok, fromQuery = c.Query("token"), true
		}
		p, err := parse(secret, tok)
		if err != nil && fromQuery && c.Param("id") != "" { // a stream token scoped to this order
			p, err = parseScope(secret, tok, TrackScope(c.Param("id")))
		}
		if tok == "" || err != nil {
			httpx.Fail(c, httpx.Unauthorized("missing or invalid token"))
			return
		}
		c.Set(ctxKey, p)
		c.Next()
	}
}

func RequireRole(roles ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		p := From(c)
		for _, r := range roles {
			if p != nil && p.Role == r {
				c.Next()
				return
			}
		}
		httpx.Fail(c, httpx.Forbidden("role not allowed"))
	}
}

// From returns the authenticated principal (nil if none).
func From(c *gin.Context) *Principal {
	v, _ := c.Get(ctxKey)
	p, _ := v.(*Principal)
	return p
}
