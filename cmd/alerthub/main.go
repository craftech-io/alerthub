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
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	cfg := config.FromEnv()
	migrationDir := os.Getenv("MIGRATIONS_DIR")
	if migrationDir == "" {
		migrationDir = "/app/migrations"
	}

	ctx := context.Background()
	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		log.Printf("running migrations from %s", migrationDir)
		if err := applyMigrationsWithRetry(ctx, cfg.DatabaseURL, migrationDir); err != nil {
			log.Printf("migration error: %v", err)
			os.Exit(1)
		}
		log.Printf("migrations applied successfully")
		return
	}

	log.Printf("connecting to database")
	pool, err := connectWithRetry(ctx, cfg.DatabaseURL)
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

func connectWithRetry(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	maxWait := durationFromEnv("DB_CONNECT_MAX_WAIT", 90*time.Second)
	retryEvery := durationFromEnv("DB_CONNECT_RETRY_INTERVAL", 3*time.Second)
	if retryEvery <= 0 {
		retryEvery = 3 * time.Second
	}

	start := time.Now()
	var lastErr error
	for {
		pool, err := store.Connect(ctx, databaseURL)
		if err == nil {
			return pool, nil
		}
		lastErr = err

		elapsed := time.Since(start)
		if elapsed >= maxWait {
			return nil, lastErr
		}

		log.Printf("database not ready yet, retrying in %s (elapsed %s/%s): %v", retryEvery, elapsed.Truncate(time.Second), maxWait, err)
		time.Sleep(retryEvery)
	}
}

func durationFromEnv(name string, fallback time.Duration) time.Duration {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		log.Printf("invalid %s=%q, using default %s", name, raw, fallback)
		return fallback
	}
	return d
}

func applyMigrationsWithRetry(ctx context.Context, databaseURL, migrationDir string) error {
	maxWait := durationFromEnv("DB_MIGRATE_MAX_WAIT", 120*time.Second)
	retryEvery := durationFromEnv("DB_MIGRATE_RETRY_INTERVAL", 5*time.Second)
	if retryEvery <= 0 {
		retryEvery = 5 * time.Second
	}

	start := time.Now()
	var lastErr error
	for {
		pool, err := store.Connect(ctx, databaseURL)
		if err == nil {
			err = store.ApplyMigrations(ctx, pool, migrationDir)
			pool.Close()
		}
		if err == nil {
			return nil
		}
		lastErr = err

		elapsed := time.Since(start)
		if elapsed >= maxWait {
			return lastErr
		}

		log.Printf("migration not ready yet, retrying in %s (elapsed %s/%s): %v", retryEvery, elapsed.Truncate(time.Second), maxWait, err)
		time.Sleep(retryEvery)
	}
}
