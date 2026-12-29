# [ID] satulib / healthcheck

Common Go library untuk endpoint `/health` di seluruh microservice. Dirancang ringan, aman untuk concurrency, dan selaras dengan standar status monitoring (`up`, `degraded`, `down`, `maintenance`).

---

## Prinsip Desain: Zero Third-Party Dependencies

Library ini (`lib/healthcheck`) **wajib bersih dan tidak memiliki dependency ke library pihak ketiga (third-party)** — hanya menggunakan Go standard library.

- **Mengapa Redis, MongoDB, Qdrant, dll. menggunakan `General`?**
  Go tidak memiliki standard interface resmi untuk Redis, MongoDB, atau NoSQL/vector DB lainnya. Setiap driver (`go-redis`, `mongo-driver`, `qdrant`, dll.) memiliki tipe client dan method sendiri. Jika library ini menyediakan `RedisCheck(client)` atau `MongoCheck(client)` yang terikat pada driver tertentu, maka `satulib` harus meng-import driver tersebut sebagai dependency. Dengan `General(func(ctx context.Context) error { ... })`, masing-masing service bebas memakai driver dan versi apa saja tanpa membebani common library.
- **Mengapa SQL punya helper spesifik (`PostgresCheck`, `MySQLCheck`, `StarRocksCheck`)?**
  Go memiliki standard library `database/sql`, sehingga semua driver SQL (PostgreSQL, MySQL, StarRocks, SQLite) menghasilkan `*sql.DB` yang mengimplementasikan interface `SQLPinger` (`PingContext(ctx context.Context) error`). Karena itu helper SQL bisa dibuat tanpa meng-import driver eksternal apa pun.

---

## Fitur Utama

- **Concurrent Execution:** Semua dependency check dijalankan paralel dengan `sync.WaitGroup` dan `context.WithTimeout`.
- **Panic & Nil Safe:** `Check.Fn == nil` dan panic di dalam check otomatis ditangani (`recover()`) dan dilaporkan sebagai `down` tanpa menjatuhkan service.
- **Timeout Safe:** Check yang hang dan tidak menghormati `ctx.Done()` tidak akan memblokir handler melewati `Timeout`.
- **Decimal Latency:** `latency_ms` bertipe `float64` sehingga durasi sub-milidetik tetap terbaca akurat.
- **Error Protection:** `ExposeErrors` default `false` — error mentah diganti dengan `"error details hidden by configuration"` agar tidak membocorkan IP, port, atau nama database internal.
- **Maintenance Mode:** Mendukung `Maintenance *MaintenanceConfig` (default `nil`) untuk melaporkan status `maintenance` beserta detail jadwal tanpa menjalankan dependency check.
- **Cache, Singleflight & Background Check:** Mendukung `CacheTTL`, `Singleflight` (stdlib-only, tanpa dependency eksternal), `BackgroundInterval`, `Context`, serta `NewChecker` dengan `Close()` untuk mencegah probe storm ke dependency. Semua status termasuk `down` dan `degraded` di-cache selama `CacheTTL`, dan check bersama dijalankan dengan `context.Background()` + `Timeout` agar pembatalan satu caller tidak memengaruhi caller lain.

---

## Evaluasi Status & HTTP Code

| Kondisi | `status` | HTTP Status Code |
|---|---|---|
| `Config.Maintenance != nil` | `maintenance` | `200 OK` |
| Semua check `up` dan `latency < DegradedThreshold` | `up` | `200 OK` |
| Ada check non-critical (`Critical: false`) yang `down`, atau `latency >= DegradedThreshold` | `degraded` | `200 OK` |
| Ada check critical (`Critical: true`) yang `down` | `down` | `503 Service Unavailable` |

Default:
- `DegradedThreshold`: `5s`
- `Timeout`: `10s`
- `ExposeErrors`: `false`
- `Maintenance`: `nil`

---

## Daftar Check Helper

| Helper | Kegunaan |
|---|---|
| `PostgresCheck(db SQLPinger)` | Ping `*sql.DB` PostgreSQL |
| `MySQLCheck(db SQLPinger)` | Ping `*sql.DB` MySQL |
| `StarRocksCheck(db SQLPinger)` | Ping `*sql.DB` StarRocks |
| `HTTPCheck(HTTPConfig)` | Request HTTP (`GET`/`POST`/`HEAD`), dianggap `up` jika status `2xx` |
| `TCPCheck(addr string)` | Dial TCP ke `host:port` |
| `General(CheckFunc)` | Custom check bebas (Redis, MongoDB, Qdrant, dll.) |

---

## Instalasi

```bash
go get github.com/opannapo/statulib/lib/healthcheck@latest
go mod tidy
# atau untuk download dependency secara eksplisit
go mod download github.com/opannapo/statulib/lib/healthcheck
```

---

## Penggunaan Dasar

```go
package main

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"time"

	"github.com/opannapo/statulib/lib/healthcheck"
)

func main() {
	var db *sql.DB // inisialisasi *sql.DB Anda

	mux := http.NewServeMux()
	mux.HandleFunc("/health", healthcheck.NewHandler(healthcheck.Config{
		ServiceName:       "My Service",
		ServiceKey:        "my_service",
		Environment:       "production",
		Version:           "1.0.0",
		DegradedThreshold: 5 * time.Second,
		Timeout:           10 * time.Second,
		ExposeErrors:      false, // default false; set true hanya untuk dev/internal
		Checks: []healthcheck.Check{
			{
				Name:     "postgres",
				Critical: true,
				Fn:       healthcheck.PostgresCheck(db),
			},
			{
				Name:     "redis",
				Critical: false,
				Fn: healthcheck.General(func(ctx context.Context) error {
					// panggil client redis yang dipakai service Anda
					return nil
				}),
			},
			{
				Name:     "external-api",
				Critical: false,
				Fn: healthcheck.HTTPCheck(healthcheck.HTTPConfig{
					Method: healthcheck.HTTPMethodGET,
					URL:    "https://www.google.com",
				}),
			},
		},
	}))

	log.Fatal(http.ListenAndServe(":8080", mux))
}
```

---

## Penggunaan Maintenance Mode

Set `Maintenance` pada `Config` (default `nil` jika tidak sedang maintenance). Contoh membaca dari environment variable:

```go
var maintenance *healthcheck.MaintenanceConfig
if os.Getenv("MAINTENANCE_MODE") == "true" {
	maintenance = &healthcheck.MaintenanceConfig{
		Title:    "Scheduled Maintenance: Service D",
		Message:  "Scheduled maintenance: database migration in progress",
		Severity: "info",
		StartAt:  "2026-12-28T22:00:00+07:00",
		EndAt:    "2026-12-29T01:00:00+07:00",
	}
}
```

---

## Contoh Service & Response JSON

Di folder `example/healthcheck/` tersedia 4 contoh service:

1. **`servicea`** (`:8081`) — Redis (`General`), Typesense (`HTTPCheck`), MongoDB (`General`), `ExposeErrors: false`:
   ```json
   {
     "service_name": "Service A",
     "service_key": "servicea_url",
     "environment": "production",
     "version": "1.0.0",
     "status": "down",
     "timestamp": "2026-12-28T16:45:13Z",
     "latency_ms": 405.8082,
     "checks": [
       {
         "name": "redis",
         "status": "down",
         "latency_ms": 405.712215,
         "error": "error details hidden by configuration"
       },
       {
         "name": "typesense",
         "status": "up",
         "latency_ms": 2.546703
       },
       {
         "name": "mongodb",
         "status": "up",
         "latency_ms": 0.50218
       }
     ]
   }
   ```

2. **`serviceb`** (`:8082`) — Multiple PostgreSQL (`PostgresCheck`) & Qdrant (`HTTPCheck`):
   ```json
   {
     "service_name": "Service B",
     "service_key": "serviceb",
     "environment": "production",
     "version": "1.0.0",
     "status": "up",
     "timestamp": "2026-12-28T16:45:36Z",
     "latency_ms": 4.926178,
     "checks": [
       { "name": "postgres-livewell", "status": "up", "latency_ms": 4.511525 },
       { "name": "postgres-pst", "status": "up", "latency_ms": 4.833711 },
       { "name": "qdrant", "status": "up", "latency_ms": 2.149845 }
     ]
   }
   ```

3. **`servicec`** (`:8083`) — StarRocks (`StarRocksCheck`), External HTTP (`HTTPCheck`), Redis (`TCPCheck`), `ExposeErrors: true`:
   ```json
   {
     "service_name": "Service C",
     "service_key": "servicec",
     "environment": "production",
     "version": "1.0.0",
     "status": "down",
     "timestamp": "2026-12-28T16:45:52Z",
     "latency_ms": 404.696857,
     "checks": [
       {
         "name": "starrocks-sne",
         "status": "down",
         "latency_ms": 4.206602,
         "error": "starrocks ping: Error 5501 (3F000): Unknown database 'sne'"
       },
       {
         "name": "google",
         "status": "up",
         "latency_ms": 147.265842
       },
       {
         "name": "redis",
         "status": "down",
         "latency_ms": 404.618205,
         "error": "dial tcp 127.0.0.1:6379: connect: connection refused"
       }
     ]
   }
   ```

4. **`serviced`** (`:8084`) — Maintenance Mode dari environment variable:
   ```json
   {
     "service_name": "Service D",
     "service_key": "serviced_url",
     "environment": "production",
     "version": "1.0.0",
     "status": "maintenance",
     "maintenance": {
       "title": "Scheduled Maintenance: Service D",
       "message": "Scheduled maintenance: database migration in progress",
       "severity": "info",
       "start_at": "2026-12-28T22:00:00+07:00",
       "end_at": "2026-12-29T01:00:00+07:00"
     },
     "timestamp": "2026-12-28T16:38:50Z",
     "latency_ms": 0.002782
   }
   ```

---

## Menjalankan Unit Test

```bash
cd lib
go test -v -race ./...
```

<hr style="border: 4px solid currentColor;" />

# [EN] satulib / healthcheck

Common Go library for `/health` endpoints across microservices. Designed to be lightweight, concurrency-safe, and aligned with standard status monitoring (`up`, `degraded`, `down`, `maintenance`).

---

## Design Principle: Zero Third-Party Dependencies

This library (`lib/healthcheck`) **must remain clean with zero third-party dependencies** — using only the Go standard library.

- **Why do Redis, MongoDB, Qdrant, etc. use `General`?**
  Go has no official standard interface for Redis, MongoDB, or other NoSQL/vector databases. Each driver (`go-redis`, `mongo-driver`, `qdrant`, etc.) defines its own client types and methods. Providing a driver-specific `RedisCheck(client)` or `MongoCheck(client)` would force `satulib` to import those external drivers as dependencies. Using `General(func(ctx context.Context) error { ... })` allows each service to use any driver and version freely without bloating the common library.
- **Why does SQL have dedicated helpers (`PostgresCheck`, `MySQLCheck`, `StarRocksCheck`)?**
  Go provides `database/sql` in the standard library, so all SQL drivers (PostgreSQL, MySQL, StarRocks, SQLite) produce a `*sql.DB` that implements the `SQLPinger` interface (`PingContext(ctx context.Context) error`). This allows dedicated SQL helpers without importing any external driver.

---

## Key Features

- **Concurrent Execution:** All dependency checks run in parallel using `sync.WaitGroup` and `context.WithTimeout`.
- **Panic & Nil Safe:** `Check.Fn == nil` and panics inside checks are automatically recovered and reported as `down` without crashing the service.
- **Timeout Safe:** Hanging checks that ignore `ctx.Done()` will not block the handler past `Timeout`.
- **Decimal Latency:** `latency_ms` is a `float64` so sub-millisecond durations remain accurate.
- **Error Protection:** `ExposeErrors` defaults to `false` — raw errors are replaced with `"error details hidden by configuration"` to prevent leaking internal IPs, ports, or database names.
- **Maintenance Mode:** Supports `Maintenance *MaintenanceConfig` (default `nil`) to report `maintenance` status with schedule details without running dependency checks.
- **Cache, Singleflight & Background Check:** Supports `CacheTTL`, `Singleflight` (stdlib-only, zero third-party dependencies), `BackgroundInterval`, `Context`, and `NewChecker` with `Close()` to prevent probe storms against dependencies. All statuses including `down` and `degraded` are cached for `CacheTTL`, and shared checks run with `context.Background()` + `Timeout` so one caller canceling does not affect other coalesced callers.

---

## Status Evaluation & HTTP Codes

| Condition | `status` | HTTP Status Code |
|---|---|---|
| `Config.Maintenance != nil` | `maintenance` | `200 OK` |
| All checks `up` and `latency < DegradedThreshold` | `up` | `200 OK` |
| Any non-critical (`Critical: false`) check `down`, or `latency >= DegradedThreshold` | `degraded` | `200 OK` |
| Any critical (`Critical: true`) check `down` | `down` | `503 Service Unavailable` |

Defaults:
- `DegradedThreshold`: `5s`
- `Timeout`: `10s`
- `ExposeErrors`: `false`
- `Maintenance`: `nil`

---

## Available Check Helpers

| Helper | Purpose |
|---|---|
| `PostgresCheck(db SQLPinger)` | Ping PostgreSQL `*sql.DB` |
| `MySQLCheck(db SQLPinger)` | Ping MySQL `*sql.DB` |
| `StarRocksCheck(db SQLPinger)` | Ping StarRocks `*sql.DB` |
| `HTTPCheck(HTTPConfig)` | HTTP request (`GET`/`POST`/`HEAD`), `up` on `2xx` |
| `TCPCheck(addr string)` | TCP dial to `host:port` |
| `General(CheckFunc)` | Custom check (Redis, MongoDB, Qdrant, etc.) |

---

## Installation

```bash
go get github.com/opannapo/statulib/lib/healthcheck@latest
go mod tidy
# or explicitly download the module
go mod download github.com/opannapo/statulib/lib/healthcheck
```

---

## Basic Usage

```go
package main

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"time"

	"github.com/opannapo/statulib/lib/healthcheck"
)

func main() {
	var db *sql.DB // initialize your *sql.DB

	mux := http.NewServeMux()
	mux.HandleFunc("/health", healthcheck.NewHandler(healthcheck.Config{
		ServiceName:       "My Service",
		ServiceKey:        "my_service",
		Environment:       "production",
		Version:           "1.0.0",
		DegradedThreshold: 5 * time.Second,
		Timeout:           10 * time.Second,
		ExposeErrors:      false, // default false; set true only for dev/internal
		Checks: []healthcheck.Check{
			{
				Name:     "postgres",
				Critical: true,
				Fn:       healthcheck.PostgresCheck(db),
			},
			{
				Name:     "redis",
				Critical: false,
				Fn: healthcheck.General(func(ctx context.Context) error {
					// call your service's redis client
					return nil
				}),
			},
			{
				Name:     "external-api",
				Critical: false,
				Fn: healthcheck.HTTPCheck(healthcheck.HTTPConfig{
					Method: healthcheck.HTTPMethodGET,
					URL:    "https://www.google.com",
				}),
			},
		},
	}))

	log.Fatal(http.ListenAndServe(":8080", mux))
}
```

---

## Maintenance Mode Usage

Set `Maintenance` on `Config` (defaults to `nil` when not in maintenance). Example reading from environment variables:

```go
var maintenance *healthcheck.MaintenanceConfig
if os.Getenv("MAINTENANCE_MODE") == "true" {
	maintenance = &healthcheck.MaintenanceConfig{
		Title:    "Scheduled Maintenance: Service D",
		Message:  "Scheduled maintenance: database migration in progress",
		Severity: "info",
		StartAt:  "2026-12-28T22:00:00+07:00",
		EndAt:    "2026-12-29T01:00:00+07:00",
	}
}
```

---

## Example Services & Sample JSON Responses

Four example services are available under `example/healthcheck/`:

1. **`servicea`** (`:8081`) — Redis (`General`), Typesense (`HTTPCheck`), MongoDB (`General`), `ExposeErrors: false`
2. **`serviceb`** (`:8082`) — Multiple PostgreSQL (`PostgresCheck`) & Qdrant (`HTTPCheck`)
3. **`servicec`** (`:8083`) — StarRocks (`StarRocksCheck`), External HTTP (`HTTPCheck`), Redis (`TCPCheck`), `ExposeErrors: true`
4. **`serviced`** (`:8084`) — Maintenance Mode configured from environment variables

---

## Running Unit Tests

```bash
cd lib
go test -v -race ./...
```
