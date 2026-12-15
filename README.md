# pgkitx

[![CI](https://github.com/jwd0526/pgkitx/actions/workflows/ci.yml/badge.svg)](https://github.com/jwd0526/pgkitx/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/jwd0526/pgkitx.svg)](https://pkg.go.dev/github.com/jwd0526/pgkitx)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

A small layer on top of [pgxpool](https://pkg.go.dev/github.com/jackc/pgx/v5/pgxpool): a pool that waits for the database to come up, configuration
from `DATABASE_URL`, counters for connections and queries, and a health check you can serve as JSON.

```sh
go get github.com/jwd0526/pgkitx
```

Needs Go 1.23 or newer and a PostgreSQL server. Version 0.x: the API may still change.

## Quickstart

```go
package main

import (
	"context"
	"log"

	"github.com/jwd0526/pgkitx"
)

func main() {
	ctx := context.Background()
	cfg, err := pgkitx.LoadConfigFromEnv() // DATABASE_URL=postgres://user:pass@localhost:5432/mydb?sslmode=verify-full
	if err != nil {
		log.Fatal(err)
	}
	pool, err := pgkitx.NewPool(ctx, cfg) // waits and retries if the database is not up yet
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()

	var n int
	if err := pool.QueryRow(ctx, "SELECT 1").Scan(&n); err != nil {
		log.Fatal(err)
	}
}
```

## Why not just use pgxpool?

You may not need this. pgkitx embeds a `*pgxpool.Pool`, so everything pgxpool does is still there: `Begin`, `Acquire`, `SendBatch`, `CopyFrom`, its
`HealthCheckPeriod` checks on idle connections, and `Stat()`. What pgkitx adds is four small things:

1. **It waits for the database at startup.** `pgxpool.New` returns at once and connects in the background, so a database that is not up yet shows
   up as an error on your first query. pgkitx pings, and on failure waits and tries again (and stops waiting when your context ends), so a
   service started before its database does not have to be restarted by hand.
2. **Configuration from `DATABASE_URL`**, with pool settings that have defaults you can change.
3. **Counters** for connections, queries, failed queries and time spent, in the process and with no dependencies.
4. **A health check** that pings, runs `SELECT 1`, and returns a struct with the pool's numbers that marshals to JSON.

The startup wait, with pgxpool alone and with pgkitx:

```go
// pgxpool alone
func connectPgxpool(ctx context.Context) *pgxpool.Pool {
	pool, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	for attempt := 1; ; attempt++ {
		err = pool.Ping(ctx)
		if err == nil {
			return pool
		}
		if attempt == 6 {
			log.Fatalf("database not reachable after %d attempts: %v", attempt, err)
		}
		log.Printf("attempt %d failed: %v; retrying", attempt, err)
		time.Sleep(10 * time.Second)
	}
}
```

```go
// pgkitx
func connectPgkitx(ctx context.Context) *pgkitx.Pool {
	cfg, err := pgkitx.LoadConfigFromEnv() // MaxRetries 5, RetryInterval 10s by default
	if err != nil {
		log.Fatal(err)
	}
	pool, err := pgkitx.NewPool(ctx, cfg)
	if err != nil {
		log.Fatal(err)
	}
	return pool
}
```

What it does not do: retry individual queries (only the connection is retried), replace tracing, or replace a metrics library. If you already use
OpenTelemetry or Prometheus, a pgx [`QueryTracer`](https://pkg.go.dev/github.com/jackc/pgx/v5#QueryTracer) is the better place for query metrics.

## Configuration

`LoadConfigFromEnv` reads `DATABASE_URL`:

```
postgres://user:password@host:port/dbname?sslmode=require
```

The URL needs a host, a password and a database name. The port defaults to 5432, and an IPv6 host goes in brackets (`[::1]`). Special characters
in the password must be URL-encoded (`p@ss` is `p%40ss`). Credentials are never put into the connection string pgx parses, so they do not appear
in its errors; the tests check that neither the returned errors nor the log lines contain the password.

**TLS.** pgkitx reads `sslmode` from the URL and passes it on. If the URL has none, nothing is set and pgx's own default applies, which is
`prefer`: TLS when the server offers it, plain text when it does not, and no check of who the server is. For anything that crosses a network you
do not control, put `sslmode=verify-full` in the URL. Only `sslmode` is read from the URL; pgx also reads the standard `PG*` environment variables
as defaults, so a private CA goes in `PGSSLROOTCERT`.

Everything else is a field on `Config`, changed after loading:

| Field | Default | |
|---|---|---|
| `MaxConns` | 20 | most connections the pool holds |
| `MinConns` | 5 | connections kept open |
| `MaxConnLifetime` | 60m | a connection is replaced after this long |
| `MaxConnIdleTime` | 5m | an idle connection is closed after this long |
| `ConnectTimeout` | 30s | for each new connection |
| `MaxRetries` | 5 | retries after the first attempt, so 6 attempts in all (below 0 counts as 0) |
| `RetryInterval` | 10s | wait between attempts |
| `QueryTimeout` | 30s | **not applied yet**: put a deadline on the context you pass to each query |

You can also fill in a `Config` yourself instead of reading the environment. `ConnectionString()` gives the address back, with the password in it
and everything escaped, so keep it out of logs.

**Startup and shutdown.** `NewPool` stops waiting between attempts as soon as the context you pass is cancelled or its deadline passes, so a
`SIGTERM` during startup does not sit out the retry interval. The error matches both `pgkitx.ErrConnectionFailed` and the context's error, and wraps
the last connection error, so `errors.Is` and `errors.As` work on it:

```go
func connectUntilStopped(cfg *pgkitx.Config) (*pgkitx.Pool, error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool, err := pgkitx.NewPool(ctx, cfg)
	if errors.Is(err, context.Canceled) {
		return nil, errors.New("stopped while waiting for the database")
	}
	return pool, err
}
```

## Health check

```go
func healthHandler(pool *pgkitx.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		status := pool.HealthCheck(r.Context())
		w.Header().Set("Content-Type", "application/json")
		if !status.Healthy {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		json.NewEncoder(w).Encode(status)
	}
}
```

`HealthCheck` gives up after 5 seconds. The result carries `healthy`, `response_time`, an `error` message when unhealthy, and the pool's
numbers (acquired, idle and total connections, acquire counts and times). `IsHealthy` is the same check as a bool.

## Metrics

```go
m := pool.GetMetrics() // a snapshot; safe to call from any goroutine
log.Printf("queries=%d failed=%d total time=%v connections=%d failed=%d",
	m.TotalQueries, m.FailedQueries, time.Duration(m.QueryDuration), m.TotalConnections, m.FailedConnections)
```

Counted: connection attempts and failures, `Query`, `QueryRow` and `Exec` (count, failures, time), and health checks. Things to know:

- Only those three methods are counted. Calls through the embedded pool (`Begin`, `SendBatch`, `CopyFrom`) are not.
- `QueryRow` failures are not counted, because pgx reports them at `Scan`. For `Query`, the time is until the rows are returned, not read.
- Health checks run their own `SELECT 1` and do not count as your queries.

## Known limits

- Retries apply when the pool is created, not to individual queries.
- `Config.QueryTimeout` is not applied yet.
- Only `sslmode` is read from `DATABASE_URL`; other parameters in it (`application_name`, `sslrootcert`, ...) are ignored. Use the `PG*`
  environment variables for those.
- Retry messages go to the standard `log` package. `log.SetOutput` redirects them.

## Tests

```sh
docker run -d --rm -p 5432:5432 -e POSTGRES_PASSWORD=pgkitx-test postgres:17-alpine
export PGKITX_TEST_DATABASE_URL='postgres://postgres:pgkitx-test@localhost:5432/postgres?sslmode=disable'
go test -race ./...
```

The tests only run `SELECT`s, so any Postgres you can reach will do. Without `PGKITX_TEST_DATABASE_URL` the tests that need a server are skipped;
set `PGKITX_REQUIRE_DB=1` to make that a failure, as CI does. CI runs Go 1.23 and the newest Go against Postgres 14 and 17.

## License

[MIT](LICENSE)
