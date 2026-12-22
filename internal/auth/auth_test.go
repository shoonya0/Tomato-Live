package auth_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/shoonya0/tomatolive/internal/auth"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/stretchr/testify/require"
)

const secret = "test-secret"

func router(allowQuery bool, roles ...string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(httpx.RequestID(), httpx.ErrorHandler())
	g := r.Group("/", auth.Authenticate(secret, allowQuery))
	if len(roles) > 0 {
		g.Use(auth.RequireRole(roles...))
	}
	g.GET("/me", func(c *gin.Context) {
		p := auth.From(c)
		c.JSON(200, gin.H{"id": p.ID, "role": p.Role})
	})
	return r
}

func do(r *gin.Engine, target, bearer string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestValidTokenSetsPrincipal(t *testing.T) {
	tok, err := auth.Issue(secret, "c1", "customer", time.Hour)
	require.NoError(t, err)
	w := do(router(false), "/me", tok)
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"id":"c1"`)
}

func TestMissingWrongSecretExpiredAndAlgNoneAre401(t *testing.T) {
	expired, _ := auth.Issue(secret, "c1", "customer", -time.Minute)
	wrong, _ := auth.Issue("other", "c1", "customer", time.Hour)
	none, _ := jwt.NewWithClaims(jwt.SigningMethodNone, jwt.MapClaims{"sub": "c1", "role": "admin"}).SignedString(jwt.UnsafeAllowNoneSignatureType)
	for name, tok := range map[string]string{"missing": "", "expired": expired, "wrong": wrong, "none": none, "garbage": "abc"} {
		w := do(router(false), "/me", tok)
		require.Equal(t, 401, w.Code, name)
		require.Contains(t, w.Body.String(), `"UNAUTHORIZED"`, name)
	}
}

func TestRoleMismatchIs403(t *testing.T) {
	tok, _ := auth.Issue(secret, "c1", "customer", time.Hour)
	require.Equal(t, 403, do(router(false, "admin"), "/me", tok).Code)
	require.Equal(t, 200, do(router(false, "admin", "customer"), "/me", tok).Code)
}

func TestQueryTokenOnlyWhenAllowed(t *testing.T) {
	tok, _ := auth.Issue(secret, "c1", "customer", time.Hour)
	require.Equal(t, 401, do(router(false), "/me?token="+tok, "").Code)
	require.Equal(t, 200, do(router(true), "/me?token="+tok, "").Code)
}
