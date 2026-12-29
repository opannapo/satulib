package healthcheck

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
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

func TestNewLivenessHandler(t *testing.T) {
	called := false
	handler := NewLivenessHandler(Config{
		ServiceName: "Liveness Service",
		ServiceKey:  "live_svc",
		Environment: "production",
		Version:     "1.2.3",
		Maintenance: &MaintenanceConfig{Title: "Planned Maintenance"},
		Checks: []Check{
			{
				Name:     "db",
				Critical: true,
				Fn: func(ctx context.Context) error {
					called = true
					return errors.New("db down")
				},
			},
		},
	})

	// POST -> 405
	postRec := httptest.NewRecorder()
	handler(postRec, httptest.NewRequest(http.MethodPost, "/livez", nil))
	if postRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for POST, got %d", postRec.Code)
	}

	// HEAD -> 200 empty body
	headRec := httptest.NewRecorder()
	handler(headRec, httptest.NewRequest(http.MethodHead, "/livez", nil))
	if headRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for HEAD, got %d", headRec.Code)
	}
	if headRec.Body.Len() != 0 {
		t.Fatalf("expected empty body for HEAD, got %d bytes", headRec.Body.Len())
	}

	// GET -> 200 up even with failing critical check and maintenance mode
	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodGet, "/livez", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /livez, got %d", rec.Code)
	}
	if called {
		t.Fatal("expected /livez to skip all dependency checks")
	}

	var resp Response
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp.Status != StatusUp {
		t.Fatalf("expected status %q, got %q", StatusUp, resp.Status)
	}
	if len(resp.Checks) != 0 {
		t.Fatalf("expected no checks in /livez response, got %+v", resp.Checks)
	}
	if resp.Maintenance != nil {
		t.Fatalf("expected nil maintenance in /livez response, got %+v", resp.Maintenance)
	}
}

func TestNewReadinessHandler(t *testing.T) {
	handlerDown := NewReadinessHandler(Config{
		ServiceName: "Readiness Service",
		Checks: []Check{
			{
				Name:     "db",
				Critical: true,
				Fn:       func(ctx context.Context) error { return errors.New("down") },
			},
		},
	})

	recDown := httptest.NewRecorder()
	handlerDown(recDown, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if recDown.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when critical check fails, got %d", recDown.Code)
	}

	handlerUp := NewReadinessHandler(Config{
		ServiceName: "Readiness Service",
		Checks: []Check{
			{
				Name:     "db",
				Critical: true,
				Fn:       func(ctx context.Context) error { return nil },
			},
		},
	})

	recUp := httptest.NewRecorder()
	handlerUp(recUp, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if recUp.Code != http.StatusOK {
		t.Fatalf("expected 200 when checks pass, got %d", recUp.Code)
	}
}
