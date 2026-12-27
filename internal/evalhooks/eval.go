// Package evalhooks holds the test hooks the graders use. Off unless EVAL_ENABLED=true.
package evalhooks

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shoonya0/tomatolive/internal/auth"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/riders"
	"github.com/shoonya0/tomatolive/internal/store/pg"
)

type req struct {
	Riders        int `json:"riders" binding:"gte=0,lte=2000"`
	Restaurants   int `json:"restaurants" binding:"gte=0,lte=2000"`
	Customers     int `json:"customers" binding:"gte=0,lte=2000"`
	RiderCapacity int `json:"rider_capacity" binding:"gte=0,lte=10"`
	Near          *struct {
		Lat float64 `json:"lat" binding:"gte=-85,lte=85"`
		Lng float64 `json:"lng" binding:"gte=-180,lte=180"`
	} `json:"near" binding:"required"`
}

type actor struct {
	ID       string `json:"id"`
	Token    string `json:"token"`
	Capacity *int   `json:"capacity,omitempty"`
}

// Register mounts POST /eval/actors. When disabled the route answers 404.
func Register(rg *gin.RouterGroup, pool *pgxpool.Pool, loc *riders.Locations, secret string, enabled bool) {
	rg.POST("/eval/actors", func(c *gin.Context) {
		if !enabled {
			httpx.Fail(c, httpx.NotFound("not found"))
			return
		}
		var r req
		if err := c.ShouldBindJSON(&r); err != nil {
			httpx.Fail(c, httpx.Validation(err))
			return
		}
		if r.RiderCapacity == 0 {
			r.RiderCapacity = 2
		}
		riders, rests, custs := []actor{}, []actor{}, []actor{}
		var admin actor
		err := pg.WithTx(c.Request.Context(), pool, func(tx pg.Tx) error {
			ctx := c.Request.Context()
			mk := func(prefix, role string) (actor, error) {
				id := prefix + "-" + uuid.NewString()[:18]
				tok, err := auth.Issue(secret, id, role, 24*time.Hour)
				if err != nil {
					return actor{}, err
				}
				_, err = tx.Exec(ctx, `INSERT INTO users(id, role) VALUES ($1,$2)`, id, role)
				return actor{ID: id, Token: tok}, err
			}
			var err error
			if admin, err = mk("admin", auth.RoleAdmin); err != nil {
				return err
			}
			for i := 0; i < r.Customers; i++ {
				a, err := mk("cust", auth.RoleCustomer)
				if err != nil {
					return err
				}
				custs = append(custs, a)
			}
			for i := 0; i < r.Restaurants; i++ {
				a, err := mk("rest", auth.RoleRestaurant)
				if err != nil {
					return err
				}
				// within ~500 m of the point; auto_accept stays off so the grader drives acceptance
				if _, err := tx.Exec(ctx, `INSERT INTO restaurants(id, lat, lng) VALUES ($1,$2,$3)`, a.ID, jitter(r.Near.Lat, 90), jitter(r.Near.Lng, 180)); err != nil {
					return err
				}
				rests = append(rests, a)
			}
			for i := 0; i < r.Riders; i++ {
				a, err := mk("rider", auth.RoleRider)
				if err != nil {
					return err
				}
				capacity := r.RiderCapacity
				a.Capacity = &capacity
				if _, err := tx.Exec(ctx, `INSERT INTO riders(id, capacity) VALUES ($1,$2)`, a.ID, capacity); err != nil {
					return err
				}
				riders = append(riders, a)
			}
			// Place riders in the location store so they are dispatchable before their first ping.
			// Inside the tx: if Redis fails, nothing is committed and a retry starts clean.
			now := loc.Now(ctx)
			for _, a := range riders {
				if _, err := loc.Update(ctx, a.ID, jitter(r.Near.Lat, 85), jitter(r.Near.Lng, 180), now); err != nil {
					return fmt.Errorf("eval rider location: %w", err)
				}
			}
			return nil
		})
		if err != nil {
			for _, a := range riders { // commit failed after placement: drop the ghost entries (best effort)
				_ = loc.Remove(context.WithoutCancel(c.Request.Context()), a.ID)
			}
			httpx.Fail(c, fmt.Errorf("eval actors: %w", err))
			return
		}
		c.JSON(http.StatusOK, gin.H{"riders": riders, "restaurants": rests, "customers": custs, "admin": admin})
	})
}

func jitter(v, limit float64) float64 {
	return math.Max(-limit, math.Min(limit, v+(rand.Float64()-0.5)*0.009))
}
