package main

import (
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/alicebob/miniredis/v2"
)

// Lightweight Redis 7 RESP TCP server for Windows local development (supports EXPIRE NX, AUTH, LPUSH/LTRIM, TTLs)
// because official winget Redis on Windows is stuck at ancient 3.0.504 (2016) which lacks Redis 7 EXPIRE NX.
func main() {
	addr := os.Getenv("LOCAL_REDIS_ADDR")
	if addr == "" {
		addr = "127.0.0.1:16379"
	}
	pass := os.Getenv("REDIS_PASSWORD")

	srv := miniredis.NewMiniRedis()
	if pass != "" {
		srv.RequireAuth(pass)
	}
	if err := srv.StartAddr(addr); err != nil {
		log.Fatalf("[REDIS] Failed to bind %s: %v", addr, err)
	}
	defer srv.Close()

	// Advance internal clock in real wall-clock time so key TTL expirations fire identically to production Redis 7
	go func() {
		ticker := time.NewTicker(1 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			srv.FastForward(1 * time.Second)
		}
	}()

	log.Printf("[REDIS] Local Redis 7 RESP server listening on %s (auth=%v)", srv.Addr(), pass != "")
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
}
