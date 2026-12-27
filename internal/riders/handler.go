package riders

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/shoonya0/tomatolive/internal/auth"
	"github.com/shoonya0/tomatolive/internal/httpx"
)

// Redis GEO only accepts latitudes within about +-85.05, so we validate to +-85.
type pingReq struct {
	Lat *float64 `json:"lat" binding:"required,gte=-85,lte=85"`
	Lng *float64 `json:"lng" binding:"required,gte=-180,lte=180"`
}

// Register mounts rider routes; rg must already require authentication.
func Register(rg *gin.RouterGroup, svc *Service) {
	rg.POST("/riders/:id/location", auth.RequireRole(auth.RoleRider), func(c *gin.Context) {
		if auth.From(c).ID != c.Param("id") {
			httpx.Fail(c, httpx.Forbidden("riders can only update their own location"))
			return
		}
		var r pingReq
		if err := c.ShouldBindJSON(&r); err != nil {
			httpx.Fail(c, httpx.Validation(err))
			return
		}
		if err := svc.Ping(c.Request.Context(), c.Param("id"), *r.Lat, *r.Lng, svc.Now(c.Request.Context())); err != nil {
			httpx.Fail(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	})
}
