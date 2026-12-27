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

func parse(secret, token string) (*Principal, error) {
	claims := jwt.MapClaims{}
	_, err := jwt.ParseWithClaims(token, claims, func(*jwt.Token) (any, error) { return []byte(secret), nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired())
	if err != nil {
		return nil, err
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
	return &Principal{ID: id, Role: role, Exp: exp.Time}, nil
}

// Authenticate verifies the bearer token. allowQuery also accepts ?token=
// (only for the SSE route, since EventSource cannot set headers).
func Authenticate(secret string, allowQuery bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		tok := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
		if tok == "" && allowQuery {
			tok = c.Query("token")
		}
		p, err := parse(secret, tok)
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
