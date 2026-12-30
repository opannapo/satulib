package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/opannapo/statulib/lib/healthcheck"
	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	port := getEnv("PORT", "8081")
	redisAddr := getEnv("REDIS_ADDR", "localhost:6379")
	typesenseURL := getEnv("TYPESENSE_URL", "http://localhost:8108/health")
	mongoURI := getEnv("MONGO_URI", "mongodb://opannapo:opannapo@localhost:27017/?authSource=admin&ext.name=localhost-docker")

	rdb := redis.NewClient(&redis.Options{
		Addr: redisAddr,
	})
	defer func() { _ = rdb.Close() }()

	mongoCtx, mongoCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer mongoCancel()
	mongoClient, err := mongo.Connect(mongoCtx, options.Client().ApplyURI(mongoURI))
	if err != nil {
		log.Fatalf("failed to create mongo client: %v", err)
	}
	defer func() { _ = mongoClient.Disconnect(context.Background()) }()

	mux := http.NewServeMux()
	mux.HandleFunc("/health", healthcheck.NewHandler(healthcheck.Config{
		ServiceName:       "Service A",
		ServiceKey:        "servicea_url",
		Environment:       "production",
		Version:           "1.0.0",
		DegradedThreshold: 5 * time.Second,
		Timeout:           10 * time.Second,
		Checks: []healthcheck.Check{
			{
				Name:         "redis",
				Critical:     true,
				ErrorMessage: "redis cache unavailable",
				Fn: healthcheck.General(func(ctx context.Context) error {
					return rdb.Ping(ctx).Err()
				}),
			},
			{
				Name:     "typesense",
				Critical: false,
				Fn: healthcheck.HTTPCheck(healthcheck.HTTPConfig{
					Method: healthcheck.HTTPMethodGET,
					URL:    typesenseURL,
				}),
			},
			{
				Name:     "mongodb",
				Critical: true,
				Fn: healthcheck.General(func(ctx context.Context) error {
					return mongoClient.Ping(ctx, nil)
				}),
			},
		},
	}))

	log.Printf("servicea listening on :%s", port)
	if err := http.ListenAndServe(":"+port, mux); err != nil {
		log.Fatal(err)
	}
}
