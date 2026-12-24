package support

import (
	"context"
	"sort"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/shoonya0/tomatolive/internal/auth"
	"github.com/shoonya0/tomatolive/internal/httpx"
)

const summaryCap = 5000

type WorstOrder struct {
	OrderID        string `json:"order_id"`
	Status         string `json:"status"`
	Reason         string `json:"reason,omitempty"`
	Stage          string `json:"stage"`
	OverrunSeconds int    `json:"overrun_seconds"`
}

type Summary struct {
	WindowMinutes int            `json:"window_minutes"`
	OrdersChecked int            `json:"orders_checked"`
	Delayed       int            `json:"delayed"`
	Reasons       map[string]int `json:"reasons"`
	Unclassified  int            `json:"unclassified"`
	Truncated     bool           `json:"truncated"`
	Worst         []WorstOrder   `json:"worst"`
}

// DelaySummary classifies orders created in the window plus every order still
// active (oldest first, so under the cap the stuck ones are kept) and counts delays by reason.
func (t *Tools) DelaySummary(ctx context.Context, minutes int) (*Summary, error) {
	rows, err := t.pool.Query(ctx, factsSQL+`
 WHERE o.created_at > now() - make_interval(mins => $1) OR o.status NOT IN ('DELIVERED','CANCELLED')
 ORDER BY (o.status IN ('DELIVERED','CANCELLED')),
   CASE WHEN o.status NOT IN ('DELIVERED','CANCELLED') THEN o.created_at END ASC, o.created_at DESC
 LIMIT $2`, minutes, summaryCap+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	s := &Summary{WindowMinutes: minutes, Worst: []WorstOrder{}, Reasons: map[string]int{
		ReasonPayment: 0, ReasonPrep: 0, ReasonNoRider: 0, ReasonTimeouts: 0, ReasonRiderSlow: 0}}
	for rows.Next() {
		id, f, err := scanFacts(rows)
		if err != nil {
			return nil, err
		}
		if s.OrdersChecked == summaryCap {
			s.Truncated = true
			break
		}
		s.OrdersChecked++
		d := Classify(f, t.TH)
		if !d.Late {
			continue
		}
		s.Delayed++
		if d.Reason == "" {
			s.Unclassified++
		} else {
			s.Reasons[d.Reason]++
		}
		s.Worst = append(s.Worst, WorstOrder{id, f.Status, d.Reason, d.Stage, d.OverrunSeconds})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(s.Worst, func(i, j int) bool { return s.Worst[i].OverrunSeconds > s.Worst[j].OverrunSeconds })
	if len(s.Worst) > 20 {
		s.Worst = s.Worst[:20]
	}
	return s, nil
}

// RegisterAdmin mounts GET /admin/delays (admin only).
func RegisterAdmin(rg *gin.RouterGroup, svc *Service) {
	rg.GET("/admin/delays", auth.RequireRole(auth.RoleAdmin), func(c *gin.Context) {
		minutes := 60
		if q := c.Query("minutes"); q != "" {
			m, err := strconv.Atoi(q)
			if err != nil || m < 1 || m > 1440 {
				httpx.Fail(c, httpx.BadRequest("VALIDATION_ERROR", "minutes must be 1-1440"))
				return
			}
			minutes = m
		}
		s, err := svc.Tools.DelaySummary(c.Request.Context(), minutes)
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		c.JSON(200, s)
	})
}
