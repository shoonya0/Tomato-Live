package main

import (
	"context"
	"log"

	"github.com/gin-gonic/gin"
	"github.com/shoonya0/tomatolive/internal/auth"
	"github.com/shoonya0/tomatolive/internal/config"
	"github.com/shoonya0/tomatolive/internal/evalhooks"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/orders"
	"github.com/shoonya0/tomatolive/internal/payments"
	"github.com/shoonya0/tomatolive/internal/store/pg"
)

func main() {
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
	r.Use(gin.Recovery(), httpx.RequestID(), httpx.ErrorHandler())
	r.NoRoute(func(c *gin.Context) { httpx.Fail(c, httpx.NotFound("route not found")) })
	r.GET("/healthz", func(c *gin.Context) { c.JSON(200, gin.H{"status": "ok"}) })

	api := r.Group("/api")
	evalhooks.Register(api, pool, cfg.JWTSecret, cfg.EvalEnabled)
	orders.Register(api.Group("", auth.Authenticate(cfg.JWTSecret, false)), orders.NewService(pool))
	payments.Register(api, payments.NewService(pool), cfg.WebhookSecret)

	log.Fatal(r.Run(cfg.Addr))
}
