package main

import (
	"log"

	"github.com/gin-gonic/gin"
	"github.com/shoonya0/tomatolive/internal/config"
	"github.com/shoonya0/tomatolive/internal/httpx"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	r := gin.New()
	r.Use(gin.Recovery(), httpx.RequestID(), httpx.ErrorHandler())
	r.GET("/healthz", func(c *gin.Context) { c.JSON(200, gin.H{"status": "ok"}) })
	log.Fatal(r.Run(cfg.Addr))
}
