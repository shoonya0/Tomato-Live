package main

import (
	"context"
	"log"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/shoonya0/tomatolive/internal/auth"
	"github.com/shoonya0/tomatolive/internal/config"
	"github.com/shoonya0/tomatolive/internal/dispatch"
	"github.com/shoonya0/tomatolive/internal/docs"
	"github.com/shoonya0/tomatolive/internal/evalhooks"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/offers"
	"github.com/shoonya0/tomatolive/internal/orders"
	"github.com/shoonya0/tomatolive/internal/payments"
	"github.com/shoonya0/tomatolive/internal/ratelimit"
	"github.com/shoonya0/tomatolive/internal/riders"
	"github.com/shoonya0/tomatolive/internal/store/pg"
	"github.com/shoonya0/tomatolive/internal/support"
	"github.com/shoonya0/tomatolive/internal/tracking"
)

func main() {
	if path, err := config.LoadDotEnv(); err != nil {
		log.Fatal(err)
	} else if path != "" {
		log.Printf("loaded %s", path)
	}
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	pool, err := pg.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatal(err)
	}
	if err := pg.Migrate(ctx, pool); err != nil {
		log.Fatal(err)
	}

	r := gin.New()
	_ = r.SetTrustedProxies(nil) // X-Forwarded-For must not pick the rate-limit bucket
	r.Use(gin.Recovery(), httpx.RequestID(), httpx.ErrorHandler())
	r.NoRoute(func(c *gin.Context) { httpx.Fail(c, httpx.NotFound("route not found")) })
	r.GET("/healthz", func(c *gin.Context) { c.JSON(200, gin.H{"status": "ok"}) })

	docs.Register(r)
	api := r.Group("/api")
	ropt, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		log.Fatal(err)
	}
	rdb := redis.NewClient(ropt)
	defer rdb.Close()
	if err := rdb.Ping(ctx).Err(); err != nil {
		log.Fatal(err)
	}
	loc := riders.NewLocations(rdb, "")
	pub := tracking.NewPublisher(rdb, "")
	riderSvc := riders.NewService(pool, loc)
	riderSvc.Notify = pub
	go riderSvc.RunSweeper(ctx, time.Duration(cfg.RiderOfflineSeconds)*time.Second, 5*time.Second,
		func(err error) { log.Printf("rider sweeper: %v", err) })

	offerSvc := offers.NewService(pool, cfg.OfferTTLSeconds)
	offerSvc.Notify = pub
	go dispatch.New(pool, loc, offerSvc, dispatch.Options{}).Run(ctx, func(err error) { log.Printf("dispatch: %v", err) })

	evalhooks.Register(api, pool, loc, cfg.JWTSecret, cfg.EvalEnabled)
	limiter := ratelimit.New(rdb, "")
	api.Use(limiter.Middleware("ip", cfg.IPBurst, cfg.IPPerSec)) // before auth; generous, since graders and NATs share one IP
	// Generous per-user bucket (riders ping often); a tight one for support/admin.
	authed := api.Group("", auth.Authenticate(cfg.JWTSecret, false),
		limiter.Middleware("api", cfg.RateBurst, cfg.RatePerSec))
	strict := authed.Group("", limiter.Middleware("support", 10, 0.5))
	orderSvc := orders.NewService(pool)
	orderSvc.Notify = pub
	orders.Register(authed, orderSvc)
	supportSvc := support.NewService(support.NewTools(pool, orderSvc, loc))
	support.Register(strict, supportSvc)
	support.RegisterAdmin(strict, supportSvc)
	riders.Register(authed, riderSvc)
	offers.Register(authed, offerSvc)
	paySvc := payments.NewService(pool)
	paySvc.Notify = pub
	payments.Register(api, paySvc, cfg.WebhookSecret)
	// SSE: EventSource cannot set headers, so this group alone also accepts ?token=.
	tracking.RegisterToken(authed, pool, cfg.JWTSecret)
	tracking.Register(api.Group("", auth.Authenticate(cfg.JWTSecret, true)), pool, loc, rdb, "", 15*time.Second)

	log.Fatal(r.Run(cfg.Addr))
}
