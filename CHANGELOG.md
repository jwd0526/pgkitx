# Changelog

## [Unreleased]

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
