package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/opannapo/statulib/lib/healthcheck"
)

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvBool(key string, fallback bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}

func main() {
	port := getEnv("PORT", "8084")
	maintenanceMode := getEnvBool("MAINTENANCE_MODE", true)

	var maintenance *healthcheck.MaintenanceConfig
	if maintenanceMode {
		maintenance = &healthcheck.MaintenanceConfig{
			Title:    getEnv("MAINTENANCE_TITLE", "Scheduled Maintenance: Service D"),
			Message:  getEnv("MAINTENANCE_MESSAGE", "Scheduled maintenance: database migration in progress"),
			Severity: getEnv("MAINTENANCE_SEVERITY", "info"),
			StartAt:  getEnv("MAINTENANCE_START_AT", "2026-12-28T22:00:00+07:00"),
			EndAt:    getEnv("MAINTENANCE_END_AT", "2026-12-29T01:00:00+07:00"),
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/health", healthcheck.NewHandler(healthcheck.Config{
		ServiceName:       "ServiceD",
		ServiceKey:        "serviced_url",
		Environment:       "production",
		Version:           "1.0.0",
		DegradedThreshold: 5 * time.Second,
		Timeout:           10 * time.Second,
		Maintenance:       maintenance,
		Checks: []healthcheck.Check{
			{
				Name:     "self",
				Critical: true,
				Fn: healthcheck.General(func(ctx context.Context) error {
					return nil
				}),
			},
		},
	}))

	log.Printf("serviced listening on :%s (maintenance=%v)", port, maintenanceMode)
	if err := http.ListenAndServe(":"+port, mux); err != nil {
		log.Fatal(err)
	}
}
