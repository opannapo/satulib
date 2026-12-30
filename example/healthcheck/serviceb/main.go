package main

import (
	"database/sql"
	"log"
	"net/http"
	"os"
	"time"

	_ "github.com/lib/pq"
	"github.com/opannapo/statulib/lib/healthcheck"
)

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	port := getEnv("PORT", "8082")
	pg1DSN := getEnv("PG1_DSN", "postgres://opannapo:opannapo@localhost:5432/livewell?sslmode=disable")
	pg2DSN := getEnv("PG2_DSN", "postgres://opannapo:opannapo@localhost:5432/pst?sslmode=disable")
	qdrantURL := getEnv("QDRANT_URL", "http://localhost:6333/readyz")

	pg1, err := sql.Open("postgres", pg1DSN)
	if err != nil {
		log.Fatalf("open pg1: %v", err)
	}
	defer func() { _ = pg1.Close() }()

	pg2, err := sql.Open("postgres", pg2DSN)
	if err != nil {
		log.Fatalf("open pg2: %v", err)
	}
	defer func() { _ = pg2.Close() }()

	mux := http.NewServeMux()
	mux.HandleFunc("/health", healthcheck.NewHandler(healthcheck.Config{
		ServiceName:       "Service B",
		ServiceKey:        "serviceb",
		Environment:       "production",
		Version:           "1.0.0",
		DegradedThreshold: 5 * time.Second,
		Timeout:           10 * time.Second,
		Checks: []healthcheck.Check{
			{
				Name:         "postgres-livewell",
				Critical:     true,
				ErrorMessage: "primary livewell database unreachable",
				Fn:           healthcheck.PostgresCheck(pg1),
			},
			{
				Name:     "postgres-pst",
				Critical: true,
				Fn:       healthcheck.PostgresCheck(pg2),
			},
			{
				Name:     "qdrant",
				Critical: false,
				Fn: healthcheck.HTTPCheck(healthcheck.HTTPConfig{
					Method: healthcheck.HTTPMethodGET,
					URL:    qdrantURL,
				}),
			},
		},
	}))

	log.Printf("serviceb listening on :%s", port)
	if err := http.ListenAndServe(":"+port, mux); err != nil {
		log.Fatal(err)
	}
}
