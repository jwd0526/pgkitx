# Changelog

## [Unreleased]

## [0.2.0] - 2026-12-15

### Changed (breaking)
- A `DATABASE_URL` without `sslmode` no longer becomes `sslmode=disable`. Nothing is set, so pgx's own default, `prefer`, applies, and the
  `ENVIRONMENT` variable is no longer read. If you relied on the old behavior, add `?sslmode=disable` to the URL. The README recommends
  `sslmode=verify-full` for anything that crosses a network you do not control.

### Fixed
- `NewPool` stops waiting between attempts when its context is cancelled or its deadline passes. It used to sleep through the whole interval,
  up to 50 seconds with the defaults, so a SIGTERM during startup could outlast a Kubernetes grace period. The error matches both
  `ErrConnectionFailed` and the context's error.
- `Config.ConnectionString()` escapes the username, password and database name. A password such as `p@ss:w/rd`, which `LoadConfigFromEnv`
  stores decoded, used to produce an address that could not be parsed.
- IPv6 hosts connect (`postgres://user:pw@[::1]:5432/db`). They used to be built into the address without brackets.
- A negative `MaxRetries` returned a nil pool and a nil error. It now counts as zero retries.
- The error from `NewPool` wraps the last connection error with `%w`, so `errors.Is` and `errors.As` can reach it.

### Added
- The port in `DATABASE_URL` is optional and defaults to 5432.
- `ErrHostRequired`, for a URL with no host. Ports outside 1 to 65535 return `ErrInvalidPort`.

### Known issues (documented, not changed)
- `Config.QueryTimeout` has a default but is not applied to queries.
- Only `sslmode` is read from `DATABASE_URL`; other parameters in it are ignored.
- Retries apply only when the pool is created.

## [0.1.1] - 2026-12-15

### Added
- MIT license.
- Tests for the configuration, the counters, the retry loop, query and health-check counting, and that the password never appears in errors or
  logs. They run against a real Postgres (`PGKITX_TEST_DATABASE_URL`).
- CI on GitHub Actions: Go 1.23 and the newest Go, against Postgres 14 and 17, with the race detector.
- Package documentation and runnable examples on pkg.go.dev.

### Changed
- The minimum Go version is 1.23 (it was 1.26.3). That is what pgx v5.7.5 and the other dependencies need.
- The README is rewritten: install, a quickstart, how the package differs from pgxpool, configuration, and known limits. The Docker and
  Kubernetes sections and examples copied from another project are gone.
- The code is formatted with gofmt.

### Known issues (documented, not changed)
- `Config.QueryTimeout` has a default but is not applied to queries.
- `DATABASE_URL` must include a port, and an IPv6 literal host does not connect.
- Retries apply only when the pool is created.
