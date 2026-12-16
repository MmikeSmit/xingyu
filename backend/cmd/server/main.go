package main

import (
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"shier-cdk/internal/api"
	"shier-cdk/internal/config"
	"shier-cdk/internal/crypto"
	"shier-cdk/internal/engine"
	"shier-cdk/internal/security"
	"shier-cdk/internal/store"
)

func main() {
	cfg := config.Load()

	vault, err := crypto.NewEphemeralVault(cfg.VaultAESKeyHex)
	if err != nil {
		log.Fatalf("[FATAL] Failed to initialize AES-256-GCM ephemeral vault: %v", err)
	}

	db, err := store.InitDB(cfg, vault)
	if err != nil {
		log.Fatalf("[FATAL] Failed to initialize database: %v", err)
	}

	state := store.NewStateStore(cfg.RedisAddr, cfg.RedisPassword)
	breaker := security.NewDeclineCircuitBreaker(cfg, state)
	turnstile := security.NewTurnstileVerifier(cfg, state)
	pipeline := engine.NewFulfillmentPipeline(cfg, db, state, vault, breaker)

	deps := &api.ServerDeps{
		Cfg:       cfg,
		DB:        db,
		State:     state,
		Vault:     vault,
		Breaker:   breaker,
		Turnstile: turnstile,
		Pipeline:  pipeline,
	}

	router := api.BuildRouter(deps)
	bindHost := strings.TrimSpace(os.Getenv("BIND_HOST"))
	if bindHost == "" {
		bindHost = "127.0.0.1"
	}
	listenAddr := bindHost + ":" + cfg.Port
	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      90 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 16,
	}
	log.Printf("[SERVER] Hardened CDK Redemption & Unified Ops Server listening on http://%s", listenAddr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("[FATAL] Server exited: %v", err)
	}
}
