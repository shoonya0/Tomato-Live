package support

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/shoonya0/tomatolive/internal/auth"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/orders"
)

// Register mounts POST /support/ask on a group that already authenticates.
// Any role may ask; access to a given order is checked in the service.
func Register(rg *gin.RouterGroup, svc *Service) {
	rg.POST("/support/ask", func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
		var req Request
		if err := c.ShouldBindJSON(&req); err != nil {
			httpx.Fail(c, httpx.Validation(err))
			return
		}
		p := auth.From(c)
		res, err := svc.Ask(c.Request.Context(), orders.Actor{ID: p.ID, Role: p.Role}, req)
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		c.JSON(http.StatusOK, res)
	})
}
