// Package pgkitx wraps a [pgxpool.Pool] (github.com/jackc/pgx/v5) with the parts most services write themselves: a pool that waits for the
// database to come up, a configuration read from DATABASE_URL, counters for connections and queries, and a health check that is ready to
// serve as JSON.
//
// It does not replace pgxpool. [Pool] embeds a *pgxpool.Pool, so every pgxpool method is still there (Begin, Acquire, SendBatch, CopyFrom
// and the rest), and the pool's own idle-connection health checks and Stat() keep working underneath.
//
// # Connect
//
// [LoadConfigFromEnv] reads DATABASE_URL, which needs a host, a database name and a password (the port defaults to 5432), and fills in pool
// settings. Change any of them on the returned [Config] before calling [NewPool]. NewPool connects and pings, and on failure waits
// [Config.RetryInterval] and tries again, up to [Config.MaxRetries] times, so a service started before its database does not have to be
// restarted by hand. It stops waiting when its context is cancelled, and the error then matches both [ErrConnectionFailed] and the context's.
//
// # TLS
//
// The sslmode in DATABASE_URL is passed on. Without one, pgx's default applies, which is prefer: TLS if the server offers it, with no check
// of the server's identity. Use sslmode=verify-full for connections that cross a network you do not control.
//
// # Count and check
//
// Query, QueryRow and Exec on a [Pool] are counted, with the time they took and whether they failed, and [Pool.GetMetrics] returns a
// snapshot. Calls made through the embedded pgxpool (Begin, SendBatch and so on) are not counted. [Pool.HealthCheck] pings the database,
// runs SELECT 1, and returns a [HealthStatus] with the pool's numbers that marshals to JSON.
//
// # Limits
//
// Retries apply when the pool is created, not to individual queries. Config.QueryTimeout is not applied yet, so put a deadline on the
// context you pass to each query. Only sslmode is read from DATABASE_URL; use the PG* environment variables for other pgx settings.
package pgkitx
