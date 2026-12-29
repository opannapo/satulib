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
	Name     string
	Critical bool
	Fn       CheckFunc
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
	ServiceName        string
	ServiceKey         string
	Environment        string
	Version            string
	DegradedThreshold  time.Duration
	Timeout            time.Duration
	ExposeErrors       bool
	Maintenance        *MaintenanceConfig
	Checks             []Check
	CacheTTL           time.Duration
	Singleflight       bool
	BackgroundInterval time.Duration
	Context            context.Context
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

type snapshot struct {
	statusCode int
	resp       Response
}

type flightCall struct {
	done chan struct{}
	snap snapshot
}

// Checker manages health check execution, optional TTL caching, stdlib
// singleflight deduplication, and optional periodic background checks.
type Checker struct {
	cfg Config

	mu        sync.Mutex
	hasSnap   bool
	cachedAt  time.Time
	snap      snapshot
	inflight  *flightCall
	bgStarted bool

	ctx       context.Context
	cancel    context.CancelFunc
	readyOnce sync.Once
	readyCh   chan struct{}
	bgDone    chan struct{}
	closeOnce sync.Once
}

// NewChecker creates a Checker configured by cfg. If BackgroundInterval > 0 and
// Maintenance is nil, a background goroutine is started immediately and runs the
// first check asynchronously. Call Close or cancel Config.Context to stop it.
func NewChecker(cfg Config) *Checker {
	if cfg.DegradedThreshold <= 0 {
		cfg.DegradedThreshold = defaultDegradedThreshold
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultTimeout
	}

	parentCtx := cfg.Context
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(parentCtx)

	c := &Checker{
		cfg:     cfg,
		ctx:     ctx,
		cancel:  cancel,
		readyCh: make(chan struct{}),
		bgDone:  make(chan struct{}),
	}

	if cfg.Maintenance == nil && cfg.BackgroundInterval > 0 {
		c.bgStarted = true
		go c.backgroundLoop()
	}

	return c
}

// Close stops the background check goroutine (if running) and waits for it to
// exit. It is safe to call multiple times.
func (c *Checker) Close() {
	c.closeOnce.Do(func() {
		c.cancel()
		if c.bgStarted {
			<-c.bgDone
		}
	})
}

func (c *Checker) backgroundLoop() {
	defer close(c.bgDone)
	defer c.readyOnce.Do(func() { close(c.readyCh) })

	runOnce := func() {
		ctx, cancel := context.WithTimeout(c.ctx, c.cfg.Timeout)
		snap := c.evaluate(ctx)
		cancel()
		c.storeSnapshot(snap)
		c.readyOnce.Do(func() { close(c.readyCh) })
	}

	runOnce()

	ticker := time.NewTicker(c.cfg.BackgroundInterval)
	defer ticker.Stop()

	for {
		select {
		case <-c.ctx.Done():
			return
		case <-ticker.C:
			runOnce()
		}
	}
}

func (c *Checker) storeSnapshot(snap snapshot) {
	c.mu.Lock()
	c.snap = snap
	c.cachedAt = time.Now()
	c.hasSnap = true
	c.mu.Unlock()
}

func (c *Checker) evaluate(ctx context.Context) snapshot {
	start := time.Now()
	results := runChecks(ctx, c.cfg.Checks, c.cfg.ExposeErrors)
	totalLatency := time.Since(start)

	overallStatus := evaluateStatus(c.cfg.Checks, results, totalLatency, c.cfg.DegradedThreshold)
	statusCode := http.StatusOK
	if overallStatus == StatusDown {
		statusCode = http.StatusServiceUnavailable
	}

	return snapshot{
		statusCode: statusCode,
		resp: Response{
			ServiceName: c.cfg.ServiceName,
			ServiceKey:  c.cfg.ServiceKey,
			Environment: c.cfg.Environment,
			Version:     c.cfg.Version,
			Status:      overallStatus,
			Timestamp:   time.Now().UTC().Format(time.RFC3339),
			LatencyMs:   durationMs(totalLatency),
			Checks:      results,
		},
	}
}

func (c *Checker) runFlight() *flightCall {
	c.mu.Lock()
	if c.inflight != nil {
		call := c.inflight
		c.mu.Unlock()
		return call
	}

	call := &flightCall{done: make(chan struct{})}
	c.inflight = call
	c.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), c.cfg.Timeout)
		snap := c.evaluate(ctx)
		cancel()

		if c.cfg.CacheTTL > 0 || c.cfg.BackgroundInterval > 0 {
			c.storeSnapshot(snap)
		}

		c.mu.Lock()
		call.snap = snap
		c.inflight = nil
		c.mu.Unlock()
		close(call.done)
	}()

	return call
}

func (c *Checker) canceledSnapshot(err error) snapshot {
	errMsg := hiddenErrorMessage
	if c.cfg.ExposeErrors && err != nil {
		errMsg = err.Error()
	}
	var checks []CheckResult
	if len(c.cfg.Checks) > 0 {
		checks = make([]CheckResult, len(c.cfg.Checks))
		for i, chk := range c.cfg.Checks {
			checks[i] = CheckResult{
				Name:   chk.Name,
				Status: StatusDown,
				Error:  errMsg,
			}
		}
	}
	return snapshot{
		statusCode: http.StatusServiceUnavailable,
		resp: Response{
			ServiceName: c.cfg.ServiceName,
			ServiceKey:  c.cfg.ServiceKey,
			Environment: c.cfg.Environment,
			Version:     c.cfg.Version,
			Status:      StatusDown,
			Timestamp:   time.Now().UTC().Format(time.RFC3339),
			LatencyMs:   0,
			Checks:      checks,
		},
	}
}

// Handler returns an http.HandlerFunc that serves health check responses using
// this Checker's configuration and state.
func (c *Checker) Handler() http.HandlerFunc {
	useSingleflight := c.cfg.Singleflight || c.cfg.CacheTTL > 0

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}

		if c.cfg.Maintenance != nil {
			start := time.Now()
			resp := Response{
				ServiceName: c.cfg.ServiceName,
				ServiceKey:  c.cfg.ServiceKey,
				Environment: c.cfg.Environment,
				Version:     c.cfg.Version,
				Status:      StatusMaintenance,
				Maintenance: c.cfg.Maintenance,
				Timestamp:   time.Now().UTC().Format(time.RFC3339),
				LatencyMs:   durationMs(time.Since(start)),
			}
			writeResponse(w, r, http.StatusOK, resp)
			return
		}

		// Background mode without CacheTTL always serves the latest snapshot,
		// waiting for the first check if it has not completed yet.
		if c.cfg.BackgroundInterval > 0 && c.cfg.CacheTTL <= 0 {
			c.mu.Lock()
			if c.hasSnap {
				snap := c.snap
				c.mu.Unlock()
				writeResponse(w, r, snap.statusCode, snap.resp)
				return
			}
			c.mu.Unlock()

			select {
			case <-c.readyCh:
				c.mu.Lock()
				hasSnap := c.hasSnap
				snap := c.snap
				c.mu.Unlock()
				if hasSnap {
					writeResponse(w, r, snap.statusCode, snap.resp)
					return
				}
				snap = c.canceledSnapshot(c.ctx.Err())
				writeResponse(w, r, snap.statusCode, snap.resp)
				return
			case <-r.Context().Done():
				snap := c.canceledSnapshot(r.Context().Err())
				writeResponse(w, r, snap.statusCode, snap.resp)
				return
			}
		}

		if c.cfg.CacheTTL > 0 {
			c.mu.Lock()
			if c.hasSnap && time.Since(c.cachedAt) < c.cfg.CacheTTL {
				snap := c.snap
				c.mu.Unlock()
				writeResponse(w, r, snap.statusCode, snap.resp)
				return
			}
			c.mu.Unlock()
		}

		if useSingleflight {
			call := c.runFlight()
			select {
			case <-call.done:
				writeResponse(w, r, call.snap.statusCode, call.snap.resp)
				return
			case <-r.Context().Done():
				snap := c.canceledSnapshot(r.Context().Err())
				writeResponse(w, r, snap.statusCode, snap.resp)
				return
			}
		}

		ctx, cancel := context.WithTimeout(r.Context(), c.cfg.Timeout)
		defer cancel()
		snap := c.evaluate(ctx)
		writeResponse(w, r, snap.statusCode, snap.resp)
	}
}

func writeResponse(w http.ResponseWriter, r *http.Request, statusCode int, resp Response) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(statusCode)
	if r.Method == http.MethodHead {
		return
	}
	_ = json.NewEncoder(w).Encode(resp)
}

// NewHandler returns an http.HandlerFunc that executes configured health checks
// concurrently and responds with a JSON health status payload.
func NewHandler(cfg Config) http.HandlerFunc {
	return NewChecker(cfg).Handler()
}

func durationMs(d time.Duration) float64 {
	return float64(d) / float64(time.Millisecond)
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
				res := CheckResult{
					Name:      c.Name,
					Status:    StatusDown,
					LatencyMs: durationMs(time.Since(chkStart)),
				}
				if exposeErrors {
					res.Error = "check function is nil"
				} else {
					res.Error = hiddenErrorMessage
				}
				out <- res
				return
			}

			defer func() {
				if r := recover(); r != nil {
					res := CheckResult{
						Name:      c.Name,
						Status:    StatusDown,
						LatencyMs: durationMs(time.Since(chkStart)),
					}
					if exposeErrors {
						res.Error = fmt.Sprintf("panic: %v", r)
					} else {
						res.Error = hiddenErrorMessage
					}
					out <- res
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
				if exposeErrors {
					res.Error = err.Error()
				} else {
					res.Error = hiddenErrorMessage
				}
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
			res := CheckResult{
				Name:      checks[i].Name,
				Status:    StatusDown,
				LatencyMs: 0,
			}
			if exposeErrors {
				res.Error = ctx.Err().Error()
			} else {
				res.Error = hiddenErrorMessage
			}
			results[i] = res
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
