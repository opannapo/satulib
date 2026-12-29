package healthcheck

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNewHandler_AllUp(t *testing.T) {
	handler := NewHandler(Config{
		ServiceName: "SATUSEHAT Auth",
		ServiceKey:  "auth_url",
		Environment: "production",
		Version:     "1.0.0",
		Checks: []Check{
			{Name: "db", Critical: true, Fn: func(ctx context.Context) error { return nil }},
			{Name: "redis", Critical: false, Fn: func(ctx context.Context) error { return nil }},
		},
	})

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	handler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	var resp Response
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp.Status != StatusUp {
		t.Fatalf("expected status %q, got %q", StatusUp, resp.Status)
	}
	if len(resp.Checks) != 2 {
		t.Fatalf("expected 2 checks, got %d", len(resp.Checks))
	}
}

func TestNewHandler_NonCriticalFailureDegraded(t *testing.T) {
	handler := NewHandler(Config{
		ServiceName: "SATUSEHAT FHIR R4",
		ServiceKey:  "base_url",
		Checks: []Check{
			{Name: "db", Critical: true, Fn: func(ctx context.Context) error { return nil }},
			{Name: "cache", Critical: false, Fn: func(ctx context.Context) error { return errors.New("cache miss") }},
		},
	})

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	handler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200 for degraded, got %d", rec.Code)
	}

	var resp Response
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp.Status != StatusDegraded {
		t.Fatalf("expected status %q, got %q", StatusDegraded, resp.Status)
	}
}

func TestNewHandler_CriticalFailureDown(t *testing.T) {
	handler := NewHandler(Config{
		ServiceName: "SATUSEHAT Master Data",
		ServiceKey:  "masterdata",
		Checks: []Check{
			{Name: "db", Critical: true, Fn: func(ctx context.Context) error { return errors.New("connection refused") }},
		},
	})

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	handler(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected status 503 for down, got %d", rec.Code)
	}

	var resp Response
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp.Status != StatusDown {
		t.Fatalf("expected status %q, got %q", StatusDown, resp.Status)
	}
}

func TestNewHandler_SlowCheckDegraded(t *testing.T) {
	handler := NewHandler(Config{
		ServiceName:       "Slow Service",
		DegradedThreshold: 20 * time.Millisecond,
		Checks: []Check{
			{
				Name:     "slow-dep",
				Critical: true,
				Fn: func(ctx context.Context) error {
					time.Sleep(30 * time.Millisecond)
					return nil
				},
			},
		},
	})

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	handler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	var resp Response
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp.Status != StatusDegraded {
		t.Fatalf("expected status %q, got %q", StatusDegraded, resp.Status)
	}
}

func TestNewHandler_MethodNotAllowedAndHead(t *testing.T) {
	handler := NewHandler(Config{ServiceName: "Test"})

	postReq := httptest.NewRequest(http.MethodPost, "/health", nil)
	postRec := httptest.NewRecorder()
	handler(postRec, postReq)
	if postRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for POST, got %d", postRec.Code)
	}

	headReq := httptest.NewRequest(http.MethodHead, "/health", nil)
	headRec := httptest.NewRecorder()
	handler(headRec, headReq)
	if headRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for HEAD, got %d", headRec.Code)
	}
	if headRec.Body.Len() != 0 {
		t.Fatalf("expected empty body for HEAD, got %d bytes", headRec.Body.Len())
	}
}

func TestNewHandler_NilAndPanicCheck(t *testing.T) {
	handler := NewHandler(Config{
		ServiceName:  "Resilient Service",
		ExposeErrors: true,
		Checks: []Check{
			{Name: "nil-check", Critical: true, Fn: nil},
			{Name: "panic-check", Critical: false, Fn: func(ctx context.Context) error { panic("boom") }},
		},
	})

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	handler(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", rec.Code)
	}

	var resp Response
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp.Status != StatusDown {
		t.Fatalf("expected status %q, got %q", StatusDown, resp.Status)
	}
	if resp.Checks[0].Status != StatusDown || resp.Checks[0].Error == "" {
		t.Fatalf("expected nil-check to be down with error, got %+v", resp.Checks[0])
	}
	if resp.Checks[1].Status != StatusDown || resp.Checks[1].Error == "" {
		t.Fatalf("expected panic-check to be down with error, got %+v", resp.Checks[1])
	}
}

func TestNewHandler_TimeoutAndDecimalLatency(t *testing.T) {
	handler := NewHandler(Config{
		ServiceName: "Timeout Service",
		Timeout:     25 * time.Millisecond,
		Checks: []Check{
			{
				Name:     "fast",
				Critical: false,
				Fn: func(ctx context.Context) error {
					time.Sleep(100 * time.Microsecond)
					return nil
				},
			},
			{
				Name:     "hanging",
				Critical: true,
				Fn: func(ctx context.Context) error {
					time.Sleep(200 * time.Millisecond)
					return nil
				},
			},
		},
	})

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	handler(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", rec.Code)
	}

	var resp Response
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp.LatencyMs <= 0 {
		t.Fatalf("expected positive decimal latency_ms, got %v", resp.LatencyMs)
	}
	if resp.Checks[0].LatencyMs <= 0 || resp.Checks[0].LatencyMs >= 10 {
		t.Fatalf("expected sub-10ms positive decimal latency for fast check, got %v", resp.Checks[0].LatencyMs)
	}
	if resp.Checks[1].Status != StatusDown {
		t.Fatalf("expected hanging check to be down, got %+v", resp.Checks[1])
	}
	if resp.Checks[1].Error != hiddenErrorMessage {
		t.Fatalf("expected error %q when ExposeErrors is false, got %q", hiddenErrorMessage, resp.Checks[1].Error)
	}
}

func TestNewHandler_MaintenanceMode(t *testing.T) {
	called := false
	handler := NewHandler(Config{
		ServiceName: "Maintenance Service",
		ServiceKey:  "svc_d",
		Environment: "production",
		Maintenance: &MaintenanceConfig{
			Title:    "Scheduled Maintenance",
			Message:  "Scheduled maintenance: database migration",
			Severity: "info",
			StartAt:  "2026-12-28T22:00:00+07:00",
			EndAt:    "2026-12-29T01:00:00+07:00",
		},
		Checks: []Check{
			{
				Name:     "db",
				Critical: true,
				Fn: func(ctx context.Context) error {
					called = true
					return errors.New("should not run")
				},
			},
		},
	})

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	handler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for maintenance, got %d", rec.Code)
	}
	if called {
		t.Fatal("expected checks to be skipped during maintenance mode")
	}

	var resp Response
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp.Status != StatusMaintenance {
		t.Fatalf("expected status %q, got %q", StatusMaintenance, resp.Status)
	}
	if resp.Maintenance == nil || resp.Maintenance.Message != "Scheduled maintenance: database migration" {
		t.Fatalf("unexpected maintenance config: %+v", resp.Maintenance)
	}
}

func TestChecker_CacheTTL_CachesUpAndDown(t *testing.T) {
	var calls atomic.Int32
	var shouldFail atomic.Bool

	checker := NewChecker(Config{
		ServiceName: "Cached Service",
		CacheTTL:    80 * time.Millisecond,
		Checks: []Check{
			{
				Name:     "db",
				Critical: true,
				Fn: func(ctx context.Context) error {
					calls.Add(1)
					if shouldFail.Load() {
						return errors.New("db down")
					}
					return nil
				},
			},
		},
	})
	defer checker.Close()
	handler := checker.Handler()

	// First call populates cache (up).
	rec1 := httptest.NewRecorder()
	handler(rec1, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec1.Code)
	}

	// Second call within TTL uses cache.
	shouldFail.Store(true)
	rec2 := httptest.NewRecorder()
	handler(rec2, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected cached 200, got %d", rec2.Code)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 1 check execution within TTL, got %d", got)
	}

	// Wait for TTL expiry; next call re-executes and caches down status.
	time.Sleep(95 * time.Millisecond)
	rec3 := httptest.NewRecorder()
	handler(rec3, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec3.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 after TTL expiry, got %d", rec3.Code)
	}

	// Recovery within TTL should still serve cached 503.
	shouldFail.Store(false)
	rec4 := httptest.NewRecorder()
	handler(rec4, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec4.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected cached 503 for down status, got %d", rec4.Code)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("expected 2 total executions, got %d", got)
	}
}

func TestChecker_Singleflight_CoalescesAndIsolatesCancel(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})

	checker := NewChecker(Config{
		ServiceName:  "Singleflight Service",
		Singleflight: true,
		Timeout:      2 * time.Second,
		Checks: []Check{
			{
				Name:     "db",
				Critical: true,
				Fn: func(ctx context.Context) error {
					if calls.Add(1) == 1 {
						close(started)
					}
					select {
					case <-release:
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				},
			},
		},
	})
	defer checker.Close()
	handler := checker.Handler()

	// Caller 1 starts the flight and cancels its own request context.
	ctx1, cancel1 := context.WithCancel(context.Background())
	req1 := httptest.NewRequest(http.MethodGet, "/health", nil).WithContext(ctx1)
	rec1 := httptest.NewRecorder()
	done1 := make(chan struct{})
	go func() {
		defer close(done1)
		handler(rec1, req1)
	}()

	<-started

	// Launch concurrent callers joining the same flight.
	const waiters = 5
	recs := make([]*httptest.ResponseRecorder, waiters)
	var wg sync.WaitGroup
	for i := 0; i < waiters; i++ {
		wg.Add(1)
		recs[i] = httptest.NewRecorder()
		go func(rec *httptest.ResponseRecorder) {
			defer wg.Done()
			handler(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
		}(recs[i])
	}

	// Give waiters time to join inflight, then cancel caller 1.
	time.Sleep(15 * time.Millisecond)
	cancel1()
	<-done1
	if rec1.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected canceled caller 1 to receive 503, got %d", rec1.Code)
	}

	// Release shared check; all remaining callers must receive 200.
	close(release)
	wg.Wait()

	for i, rec := range recs {
		if rec.Code != http.StatusOK {
			t.Fatalf("waiter %d expected 200 despite caller 1 cancel, got %d", i, rec.Code)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 coalesced check call, got %d", got)
	}
}

func TestChecker_BackgroundInterval_ServesSnapshotAndStops(t *testing.T) {
	var calls atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	checker := NewChecker(Config{
		ServiceName:        "Background Service",
		BackgroundInterval: 30 * time.Millisecond,
		Context:            ctx,
		Checks: []Check{
			{
				Name:     "db",
				Critical: true,
				Fn: func(ctx context.Context) error {
					calls.Add(1)
					return nil
				},
			},
		},
	})
	handler := checker.Handler()

	// Multiple HTTP hits should not trigger extra dependency checks.
	for i := 0; i < 10; i++ {
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d expected 200, got %d", i, rec.Code)
		}
	}

	// Wait briefly for at least one periodic tick, then close cleanly.
	time.Sleep(45 * time.Millisecond)
	checker.Close()
	// Second Close call must be a safe no-op.
	checker.Close()

	afterClose := calls.Load()
	if afterClose < 2 || afterClose > 5 {
		t.Fatalf("expected background calls between 2 and 5, got %d", afterClose)
	}

	// Ensure no further checks run after Close().
	time.Sleep(60 * time.Millisecond)
	if got := calls.Load(); got != afterClose {
		t.Fatalf("expected no checks after Close(), before=%d after=%d", afterClose, got)
	}
}

func TestChecker_BackgroundInterval_MaintenanceSkipsGoroutine(t *testing.T) {
	var calls atomic.Int32
	checker := NewChecker(Config{
		ServiceName:        "Maintenance BG",
		BackgroundInterval: 20 * time.Millisecond,
		Maintenance:        &MaintenanceConfig{Title: "Planned"},
		Checks: []Check{
			{
				Name:     "db",
				Critical: true,
				Fn: func(ctx context.Context) error {
					calls.Add(1)
					return nil
				},
			},
		},
	})
	defer checker.Close()

	time.Sleep(50 * time.Millisecond)
	if got := calls.Load(); got != 0 {
		t.Fatalf("expected 0 background calls during maintenance, got %d", got)
	}

	rec := httptest.NewRecorder()
	checker.Handler()(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for maintenance, got %d", rec.Code)
	}
}

func TestChecker_BackgroundInterval_CloseBeforeFirstCheck(t *testing.T) {
	started := make(chan struct{})
	checker := NewChecker(Config{
		ServiceName:        "Slow Startup BG",
		BackgroundInterval: 100 * time.Millisecond,
		Timeout:            2 * time.Second,
		Checks: []Check{
			{
				Name:     "db",
				Critical: true,
				Fn: func(ctx context.Context) error {
					close(started)
					<-ctx.Done()
					return ctx.Err()
				},
			},
		},
	})

	<-started
	// Even though the check respects ctx.Done(), it returns a snapshot on exit.
	// Closing must unblock promptly without deadlock.
	checker.Close()
}
