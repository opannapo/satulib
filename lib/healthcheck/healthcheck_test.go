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

func TestNewHandler_OnStatusChange(t *testing.T) {
	type transition struct {
		prev Status
		curr Status
	}

	var (
		criticalErr atomic.Bool
		nonCritErr  atomic.Bool
		events      []transition
	)

	handler := NewHandler(Config{
		ServiceName: "Listener Service",
		Checks: []Check{
			{
				Name:     "db",
				Critical: true,
				Fn: func(ctx context.Context) error {
					if criticalErr.Load() {
						return errors.New("db down")
					}
					return nil
				},
			},
			{
				Name:     "cache",
				Critical: false,
				Fn: func(ctx context.Context) error {
					if nonCritErr.Load() {
						return errors.New("cache down")
					}
					return nil
				},
			},
		},
		OnStatusChange: func(prev, curr Status, resp Response) {
			events = append(events, transition{prev: prev, curr: curr})
			if resp.Status != curr {
				t.Errorf("expected resp.Status %q, got %q", curr, resp.Status)
			}
		},
	})

	call := func() {
		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		rec := httptest.NewRecorder()
		handler(rec, req)
	}

	// First check (up): must not fire listener.
	call()
	// Repeated up: must not fire listener.
	call()
	if len(events) != 0 {
		t.Fatalf("expected 0 transitions initially, got %+v", events)
	}

	// up -> degraded
	nonCritErr.Store(true)
	call()
	// degraded -> down
	criticalErr.Store(true)
	call()
	// repeated down: must not fire listener
	call()
	// down -> up
	criticalErr.Store(false)
	nonCritErr.Store(false)
	call()

	expected := []transition{
		{prev: StatusUp, curr: StatusDegraded},
		{prev: StatusDegraded, curr: StatusDown},
		{prev: StatusDown, curr: StatusUp},
	}
	if len(events) != len(expected) {
		t.Fatalf("expected %d transitions, got %d: %+v", len(expected), len(events), events)
	}
	for i := range expected {
		if events[i] != expected[i] {
			t.Fatalf("transition[%d]: expected %+v, got %+v", i, expected[i], events[i])
		}
	}
}

func TestNewHandler_OnStatusChange_PanicAndClone(t *testing.T) {
	var down atomic.Bool
	handler := NewHandler(Config{
		ServiceName: "Clone Service",
		Checks: []Check{
			{
				Name:     "db",
				Critical: true,
				Fn: func(ctx context.Context) error {
					if down.Load() {
						return errors.New("boom")
					}
					return nil
				},
			},
		},
		OnStatusChange: func(prev, curr Status, resp Response) {
			if len(resp.Checks) > 0 {
				resp.Checks[0].Name = "mutated"
				resp.Checks[0].Status = "corrupted"
			}
			panic("listener panic")
		},
	})

	// Initial check (no listener call).
	handler(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/health", nil))

	// Transition up -> down triggers mutation + panic.
	down.Store(true)
	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodGet, "/health", nil))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 despite listener panic, got %d", rec.Code)
	}
	var resp Response
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if len(resp.Checks) != 1 || resp.Checks[0].Name != "db" || resp.Checks[0].Status != StatusDown {
		t.Fatalf("response was mutated by listener: %+v", resp.Checks)
	}
}

func TestNewHandler_OnStatusChange_Concurrent(t *testing.T) {
	var down atomic.Bool
	var calls atomic.Int64

	handler := NewHandler(Config{
		ServiceName: "Concurrent Service",
		Checks: []Check{
			{
				Name:     "db",
				Critical: true,
				Fn: func(ctx context.Context) error {
					if down.Load() {
						return errors.New("down")
					}
					return nil
				},
			},
		},
		OnStatusChange: func(prev, curr Status, resp Response) {
			calls.Add(1)
		},
	})

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if i%2 == 0 {
				down.Store(true)
			} else {
				down.Store(false)
			}
			rec := httptest.NewRecorder()
			handler(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
		}(i)
	}
	wg.Wait()
}
