# [ID] satulib

Kumpulan common Go library standar untuk digunakan di seluruh microservice.

## Prinsip Desain
- **Clean & Minimal Dependencies:** Setiap library di dalam `lib/` diupayakan hanya menggunakan Go standard library (tanpa dependency pihak ketiga) agar tetap ringan dan tidak mengunci service pada driver tertentu.
- **Modular:** Setiap package berdiri sendiri di bawah direktori `lib/<nama-lib>` dan memiliki dokumentasi serta unit test masing-masing.

## Daftar Library

| Library | Deskripsi | Dokumentasi | Contoh |
|---|---|---|---|
| `healthcheck` | Endpoint `/health` standar dengan dukungan `up`, `degraded`, `down`, dan `maintenance` | [lib/healthcheck/README.md](lib/healthcheck/README.md) | [example/healthcheck](example/healthcheck) |

## Cara Install

Setiap library berdiri sebagai Go module independen:

```bash
go get github.com/opannapo/satulib/lib/healthcheck@latest
go mod tidy
# atau download module secara eksplisit
go mod download github.com/opannapo/satulib/lib/healthcheck
```

## Menjalankan Semua Unit Test

```bash
make test
# atau jalankan manual per module
for mod in lib/*/go.mod; do (cd "$(dirname "$mod")" && go test -v -race ./...); done
```

---

<hr style="border: 4px solid currentColor;" />

# [EN] satulib

A collection of standard common Go libraries for microservices.

## Design Principles
- **Clean & Minimal Dependencies:** Each library under `lib/` aims to use only the Go standard library (zero third-party dependencies) to stay lightweight and avoid locking services into specific drivers.
- **Modular:** Each package lives independently under `lib/<lib-name>` with its own documentation and unit tests.

## Available Libraries

| Library | Description | Documentation | Examples |
|---|---|---|---|
| `healthcheck` | Standard `/health` endpoint supporting `up`, `degraded`, `down`, and `maintenance` | [lib/healthcheck/README.md](lib/healthcheck/README.md) | [example/healthcheck](example/healthcheck) |

## Installation

Each library is an independent Go module:

```bash
go get github.com/opannapo/satulib/lib/healthcheck@latest
go mod tidy
# or explicitly download the module
go mod download github.com/opannapo/satulib/lib/healthcheck
```

## Running All Unit Tests

```bash
make test
# or run manually per module
for mod in lib/*/go.mod; do (cd "$(dirname "$mod")" && go test -v -race ./...); done
```
