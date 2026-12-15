package pgkitx

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Pool error definitions
var (
	ErrNilConfig        = fmt.Errorf("config cannot be nil")
	ErrPoolConfigParse  = fmt.Errorf("unable to parse pool config")
	ErrConnectionFailed = fmt.Errorf("failed to create connection pool")
)

// Pool wraps pgxpool.Pool with additional functionality
type Pool struct {
	*pgxpool.Pool
	config  *Config
	metrics *Metrics
}

// poolConfig is what NewPool hands to pgxpool: parsed from an address without credentials (so they cannot end up in a pgx error or log
// line), then given the credentials and the pool settings directly on the struct.
func (c *Config) poolConfig() (*pgxpool.Config, error) {
	pgxConfig, err := pgxpool.ParseConfig(c.url(false))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrPoolConfigParse, err)
	}
	pgxConfig.ConnConfig.User = c.Username
	pgxConfig.ConnConfig.Password = c.Password
	pgxConfig.MaxConns = c.MaxConns
	pgxConfig.MinConns = c.MinConns
	pgxConfig.MaxConnLifetime = c.MaxConnLifetime
	pgxConfig.MaxConnIdleTime = c.MaxConnIdleTime
	pgxConfig.ConnConfig.ConnectTimeout = c.ConnectTimeout
	return pgxConfig, nil
}

// connect makes one attempt: a new pgxpool, then a ping, because pgxpool itself connects in the background and would report a database
// that is down only on the first query.
func connect(ctx context.Context, config *pgxpool.Config) (*pgxpool.Pool, error) {
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// cancelled is the error for a NewPool whose context ended before the database answered. It matches ErrConnectionFailed and the
// context's own error (context.Canceled or context.DeadlineExceeded) with errors.Is, and says what the last attempt failed with.
func cancelled(ctx context.Context, attempts int, lastErr error) error {
	return fmt.Errorf("%w after %d attempts: %w (last error: %v)", ErrConnectionFailed, attempts, ctx.Err(), lastErr)
}

// NewPool creates a new database connection pool, connecting and pinging the database. If that fails it waits Config.RetryInterval and
// tries again, up to Config.MaxRetries more times. It stops waiting as soon as ctx is cancelled or its deadline passes, and the error then
// matches both ErrConnectionFailed and the context's error.
func NewPool(ctx context.Context, config *Config) (*Pool, error) {
	// Validate config is not nil
	if config == nil {
		return nil, ErrNilConfig
	}

	pgxConfig, err := config.poolConfig()
	if err != nil {
		return nil, err
	}

	// Initialize metrics before attempting connection
	metrics := NewMetrics()

	// Create pool with retry logic. A negative MaxRetries is treated as none: the first attempt is always made.
	retries := max(config.MaxRetries, 0)
	var pool *pgxpool.Pool
	for attempt := 0; ; attempt++ {
		metrics.IncrementConnections()
		var lastErr error
		pool, lastErr = connect(ctx, pgxConfig)
		if lastErr == nil {
			break
		}
		metrics.IncrementFailedConnections()
		if attempt >= retries { // the last attempt: no waiting after it
			return nil, fmt.Errorf("%w after %d attempts: %w", ErrConnectionFailed, retries+1, lastErr)
		}
		if ctx.Err() != nil {
			return nil, cancelled(ctx, attempt+1, lastErr)
		}
		log.Printf("Connection attempt %d failed. Retrying in %v...\n", attempt+1, config.RetryInterval)

		// Wait for the next attempt, but not past the caller's context: a SIGTERM during startup must not sit out the whole interval.
		wait := time.NewTimer(config.RetryInterval)
		select {
		case <-ctx.Done():
			wait.Stop()
			return nil, cancelled(ctx, attempt+1, lastErr)
		case <-wait.C:
		}
	}

	customPool := &Pool{
		Pool:    pool,    // Embed the pgxpool.Pool
		config:  config,  // Store the config
		metrics: metrics, // Initialize pool metrics
	}

	// Update active connections count
	customPool.updateActiveConnections()

	return customPool, nil
}

// Close gracefully closes the connection pool
func (p *Pool) Close() {
	// Close the underlying pgxpool
	log.Println("Closing connection pool...")
	p.Pool.Close()
	log.Println("Successfully closed connection pool.")
}

// Stats returns connection pool statistics
func (p *Pool) Stats() *pgxpool.Stat {
	return p.Stat()
}

// GetMetrics returns a copy of the current metrics
func (p *Pool) GetMetrics() Metrics {
	return p.metrics.GetMetrics()
}

// updateActiveConnections updates the active connections metric from pool stats
func (p *Pool) updateActiveConnections() {
	stats := p.Stat()
	p.metrics.SetActiveConnections(int64(stats.AcquiredConns()))
}

// Query wraps pgxpool.Pool.Query with metrics tracking
func (p *Pool) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	start := time.Now()
	p.metrics.IncrementQueries()

	rows, err := p.Pool.Query(ctx, sql, args...)
	duration := time.Since(start)
	p.metrics.AddQueryDuration(duration)

	if err != nil {
		p.metrics.IncrementFailedQueries()
		return nil, err
	}

	return rows, nil
}

// QueryRow wraps pgxpool.Pool.QueryRow with metrics tracking
func (p *Pool) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	start := time.Now()
	p.metrics.IncrementQueries()

	row := p.Pool.QueryRow(ctx, sql, args...)
	duration := time.Since(start)
	p.metrics.AddQueryDuration(duration)

	// Note: pgx.Row doesn't return errors until Scan() is called
	// We can't track failures here, but we track the query attempt
	return row
}

// Exec wraps pgxpool.Pool.Exec with metrics tracking
func (p *Pool) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	start := time.Now()
	p.metrics.IncrementQueries()

	tag, err := p.Pool.Exec(ctx, sql, args...)
	duration := time.Since(start)
	p.metrics.AddQueryDuration(duration)

	if err != nil {
		p.metrics.IncrementFailedQueries()
		return tag, err
	}

	return tag, nil
}
