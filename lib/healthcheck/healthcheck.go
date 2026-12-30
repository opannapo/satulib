package healthcheck

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// Status represents the health state of a service or dependency check.
type Status string

const (
	StatusUp          Status = "up"
	StatusDegraded    Status = "degraded"
	StatusDown        Status = "down"
	StatusMaintenance Status = "maintenance"

	defaultDegradedThreshold = 5 * time.Second
	defaultTimeout           = 10 * time.Second
	hiddenErrorMessage       = "error details hidden by configuration"
)

// CheckFunc is a function that verifies the health of a single dependency.
type CheckFunc func(ctx context.Context) error

// Check defines a named dependency check.
type Check struct {
	Name         string
	Critical     bool
	ErrorMessage string
	Fn           CheckFunc
}

// MaintenanceConfig defines planned maintenance details returned when a service is in maintenance mode.
type MaintenanceConfig struct {
	Title    string `json:"title,omitempty"`
	Message  string `json:"message,omitempty"`
	Severity string `json:"severity,omitempty"`
	StartAt  string `json:"start_at,omitempty"`
	EndAt    string `json:"end_at,omitempty"`
}

// Config configures the healthcheck HTTP handler.
type Config struct {
	ServiceName       string
	ServiceKey        string
	Environment       string
	Version           string
	DegradedThreshold time.Duration
	Timeout           time.Duration
	ExposeErrors      bool
	Maintenance       *MaintenanceConfig
	Checks            []Check
}

// CheckResult represents the outcome of an individual dependency check.
type CheckResult struct {
	Name      string  `json:"name"`
	Status    Status  `json:"status"`
	LatencyMs float64 `json:"latency_ms"`
	Error     string  `json:"error,omitempty"`
}

// Response is the JSON payload returned by the healthcheck endpoint.
type Response struct {
	ServiceName string             `json:"service_name"`
	ServiceKey  string             `json:"service_key,omitempty"`
	Environment string             `json:"environment,omitempty"`
	Version     string             `json:"version,omitempty"`
	Status      Status             `json:"status"`
	Maintenance *MaintenanceConfig `json:"maintenance,omitempty"`
	Timestamp   string             `json:"timestamp"`
	LatencyMs   float64            `json:"latency_ms"`
	Checks      []CheckResult      `json:"checks,omitempty"`
}

// NewHandler returns an http.HandlerFunc that executes configured health checks
// concurrently and responds with a JSON health status payload.
func NewHandler(cfg Config) http.HandlerFunc {
	if cfg.DegradedThreshold <= 0 {
		cfg.DegradedThreshold = defaultDegradedThreshold
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultTimeout
	}

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}

		start := time.Now()
		if cfg.Maintenance != nil {
			resp := Response{
				ServiceName: cfg.ServiceName,
				ServiceKey:  cfg.ServiceKey,
				Environment: cfg.Environment,
				Version:     cfg.Version,
				Status:      StatusMaintenance,
				Maintenance: cfg.Maintenance,
				Timestamp:   time.Now().UTC().Format(time.RFC3339),
				LatencyMs:   durationMs(time.Since(start)),
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusOK)
			if r.Method == http.MethodHead {
				return
			}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), cfg.Timeout)
		defer cancel()

		results := runChecks(ctx, cfg.Checks, cfg.ExposeErrors)
		totalLatency := time.Since(start)

		overallStatus := evaluateStatus(cfg.Checks, results, totalLatency, cfg.DegradedThreshold)
		statusCode := http.StatusOK
		if overallStatus == StatusDown {
			statusCode = http.StatusServiceUnavailable
		}

		resp := Response{
			ServiceName: cfg.ServiceName,
			ServiceKey:  cfg.ServiceKey,
			Environment: cfg.Environment,
			Version:     cfg.Version,
			Status:      overallStatus,
			Timestamp:   time.Now().UTC().Format(time.RFC3339),
			LatencyMs:   durationMs(totalLatency),
			Checks:      results,
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(statusCode)
		if r.Method == http.MethodHead {
			return
		}
		_ = json.NewEncoder(w).Encode(resp)
	}
}

func durationMs(d time.Duration) float64 {
	return float64(d) / float64(time.Millisecond)
}

func resolveCheckError(customMsg, rawMsg string, exposeErrors bool) string {
	if customMsg != "" {
		return customMsg
	}
	if exposeErrors {
		return rawMsg
	}
	return hiddenErrorMessage
}

func runChecks(ctx context.Context, checks []Check, exposeErrors bool) []CheckResult {
	if len(checks) == 0 {
		return nil
	}

	channels := make([]chan CheckResult, len(checks))
	var wg sync.WaitGroup
	wg.Add(len(checks))

	for i, chk := range checks {
		ch := make(chan CheckResult, 1)
		channels[i] = ch
		go func(c Check, out chan<- CheckResult) {
			defer wg.Done()
			chkStart := time.Now()

			if c.Fn == nil {
				out <- CheckResult{
					Name:      c.Name,
					Status:    StatusDown,
					LatencyMs: durationMs(time.Since(chkStart)),
					Error:     resolveCheckError(c.ErrorMessage, "check function is nil", exposeErrors),
				}
				return
			}

			defer func() {
				if r := recover(); r != nil {
					out <- CheckResult{
						Name:      c.Name,
						Status:    StatusDown,
						LatencyMs: durationMs(time.Since(chkStart)),
						Error:     resolveCheckError(c.ErrorMessage, fmt.Sprintf("panic: %v", r), exposeErrors),
					}
				}
			}()

			err := c.Fn(ctx)
			elapsed := time.Since(chkStart)

			res := CheckResult{
				Name:      c.Name,
				Status:    StatusUp,
				LatencyMs: durationMs(elapsed),
			}
			if err != nil {
				res.Status = StatusDown
				res.Error = resolveCheckError(c.ErrorMessage, err.Error(), exposeErrors)
			}
			out <- res
		}(chk, ch)
	}

	results := make([]CheckResult, len(checks))
	for i, ch := range channels {
		select {
		case res := <-ch:
			results[i] = res
		case <-ctx.Done():
			results[i] = CheckResult{
				Name:      checks[i].Name,
				Status:    StatusDown,
				LatencyMs: 0,
				Error:     resolveCheckError(checks[i].ErrorMessage, ctx.Err().Error(), exposeErrors),
			}
		}
	}

	return results
}

func evaluateStatus(checks []Check, results []CheckResult, totalLatency, degradedThreshold time.Duration) Status {
	hasNonCriticalFailure := false
	for i, res := range results {
		if res.Status == StatusDown {
			if checks[i].Critical {
				return StatusDown
			}
			hasNonCriticalFailure = true
		}
	}

	if hasNonCriticalFailure || totalLatency >= degradedThreshold {
		return StatusDegraded
	}
	return StatusUp
}
