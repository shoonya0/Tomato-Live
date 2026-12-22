package orders

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/shoonya0/tomatolive/internal/auth"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/money"
)

type createReq struct {
	RestaurantID string `json:"restaurant_id" binding:"required"`
	Items        []struct {
		Quantity int          `json:"quantity" binding:"min=1,max=1000"`
		Price    money.Amount `json:"price"`
	} `json:"items" binding:"omitempty,max=100,dive"`
	Total    *money.Amount `json:"total"`
	Delivery *struct {
		Lat float64 `json:"lat"`
		Lng float64 `json:"lng"`
	} `json:"delivery"`
	Lat *float64 `json:"lat"`
	Lng *float64 `json:"lng"`
}

// Register mounts the order routes on a group that already authenticates.
func Register(rg *gin.RouterGroup, svc *Service) {
	h := &handler{svc: svc}
	rg.POST("/orders", auth.RequireRole(auth.RoleCustomer), h.create)
	rg.GET("/orders/:id", h.get)
	rg.POST("/orders/:id/status", h.status)
}

type handler struct{ svc *Service }

func (h *handler) create(c *gin.Context) {
	key := c.GetHeader("Idempotency-Key")
	if key == "" || len(key) > 200 {
		httpx.Fail(c, httpx.BadRequest("IDEMPOTENCY_KEY_REQUIRED", "Idempotency-Key header is required (max 200 chars)"))
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			httpx.Fail(c, httpx.TooLarge("request body exceeds 1 MiB"))
		} else {
			httpx.Fail(c, httpx.BadRequest("VALIDATION_ERROR", "cannot read body"))
		}
		return
	}
	var req createReq
	if err := bindJSON(raw, &req); err != nil {
		httpx.Fail(c, httpx.Validation(err))
		return
	}
	in, err := req.toInput()
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	sum := sha256.Sum256(raw)
	o, status, err := h.svc.Create(c.Request.Context(), auth.From(c).ID, key, hex.EncodeToString(sum[:]), in)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	c.JSON(status, o)
}

func (r *createReq) toInput() (CreateInput, error) {
	in := CreateInput{RestaurantID: r.RestaurantID}
	switch {
	case r.Total != nil:
		in.Total = *r.Total
	case len(r.Items) > 0:
		for _, it := range r.Items {
			in.Total += money.Amount(it.Quantity) * it.Price
		}
	default:
		return in, httpx.BadRequest("VALIDATION_ERROR", "total or items is required")
	}
	lat, lng := r.Lat, r.Lng
	if r.Delivery != nil {
		lat, lng = &r.Delivery.Lat, &r.Delivery.Lng
	}
	if lat != nil || lng != nil {
		if lat == nil || lng == nil || *lat < -90 || *lat > 90 || *lng < -180 || *lng > 180 {
			return in, httpx.BadRequest("VALIDATION_ERROR", "invalid delivery coordinates")
		}
		in.DropLat, in.DropLng = lat, lng
	}
	return in, nil
}

func (h *handler) get(c *gin.Context) {
	p := auth.From(c)
	o, err := h.svc.Get(c.Request.Context(), c.Param("id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	if !CanView(o, Actor{ID: p.ID, Role: p.Role}) {
		httpx.Fail(c, httpx.NotFound("order not found")) // do not reveal other users' orders
		return
	}
	c.JSON(http.StatusOK, o)
}

func (h *handler) status(c *gin.Context) {
	var req struct {
		Status string `json:"status" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Validation(err))
		return
	}
	p := auth.From(c)
	o, err := h.svc.Transition(c.Request.Context(), c.Param("id"), req.Status, Actor{ID: p.ID, Role: p.Role})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, o)
}
