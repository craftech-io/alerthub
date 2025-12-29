package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"alerthub/internal/config"
	"alerthub/internal/httpapi"
	"alerthub/internal/store"
)

func main() {
	cfg := config.FromEnv()

	ctx := context.Background()
	log.Printf("connecting to database")
	pool, err := store.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Printf("database connection error: %v", err)
		os.Exit(1)
	}
	log.Printf("database connection established")
	defer pool.Close()

	mux := http.NewServeMux()
	httpapi.RegisterRoutes(mux, cfg, pool)

	srv := &http.Server{
		Addr:         ":" + cfg.Port,
		Handler:      mux,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Second,
	}

	log.Printf("alerthub listening on :%s", cfg.Port)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Println("server error:", err)
		os.Exit(1)
	}
}
