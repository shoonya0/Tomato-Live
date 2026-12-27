package offers

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/shoonya0/tomatolive/internal/auth"
	"github.com/shoonya0/tomatolive/internal/httpx"
)

// Register mounts the rider offer routes on a group that already authenticates.
// A rider may only touch their own offers.
func Register(rg *gin.RouterGroup, svc *Service) {
	own := func(c *gin.Context) bool {
		if p := auth.From(c); p != nil && p.Role == auth.RoleRider && p.ID == c.Param("id") {
			return true
		}
		httpx.Fail(c, httpx.Forbidden("not your offers"))
		return false
	}
	rg.GET("/riders/:id/offers", func(c *gin.Context) {
		if !own(c) {
			return
		}
		list, err := svc.ListPending(c.Request.Context(), c.Param("id"))
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"offers": list})
	})
	rg.POST("/riders/:id/offers/:offerId/accept", func(c *gin.Context) {
		if !own(c) {
			return
		}
		orderID, err := svc.Accept(c.Request.Context(), c.Param("id"), c.Param("offerId"))
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"offer_id": c.Param("offerId"), "order_id": orderID, "status": "ACCEPTED"})
	})
	rg.POST("/riders/:id/offers/:offerId/reject", func(c *gin.Context) {
		if !own(c) {
			return
		}
		orderID, err := svc.Reject(c.Request.Context(), c.Param("id"), c.Param("offerId"))
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"offer_id": c.Param("offerId"), "order_id": orderID, "status": "REJECTED"})
	})
}
