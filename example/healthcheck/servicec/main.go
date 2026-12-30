package main

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"os"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/opannapo/statulib/lib/healthcheck"
	"github.com/redis/go-redis/v9"
)

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	port := getEnv("PORT", "8083")
	starrocksDSN := getEnv("STARROCKS_DSN", "root@tcp(localhost:9030)/sne?timeout=5s")
	httpCheckURL := getEnv("HTTP_CHECK_URL", "https://www.google.com")

	srDB, err := sql.Open("mysql", starrocksDSN)
	if err != nil {
		log.Fatalf("open starrocks: %v", err)
	}
	defer func() { _ = srDB.Close() }()

	redisAddr := getEnv("REDIS_ADDR", "localhost:6379")
	rdb := redis.NewClient(&redis.Options{
		Addr: redisAddr,
	})
	defer func() { _ = rdb.Close() }()

	mux := http.NewServeMux()
	mux.HandleFunc("/health", healthcheck.NewHandler(healthcheck.Config{
		ServiceName:       "Service C",
		ServiceKey:        "servicec",
		Environment:       "production",
		Version:           "1.0.0",
		DegradedThreshold: 5 * time.Second,
		Timeout:           10 * time.Second,
		ExposeErrors:      true,
		Checks: []healthcheck.Check{
			{
				Name:         "starrocks-sne",
				Critical:     true,
				ErrorMessage: "starrocks analytics database unavailable",
				Fn:           healthcheck.StarRocksCheck(srDB),
			},
			{
				Name:     "s-google",
				Critical: false,
				Fn: healthcheck.HTTPCheck(healthcheck.HTTPConfig{
					Method: healthcheck.HTTPMethodGET,
					URL:    httpCheckURL,
				}),
			},
			{
				Name:     "redis",
				Critical: true,
				Fn: healthcheck.General(func(ctx context.Context) error {
					return rdb.Ping(ctx).Err()
				}),
			},
		},
	}))

	log.Printf("servicec-service listening on :%s", port)
	if err := http.ListenAndServe(":"+port, mux); err != nil {
		log.Fatal(err)
	}
}
