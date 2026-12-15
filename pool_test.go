package pgkitx

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func ctx(t *testing.T) context.Context {
	t.Helper()
	c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return c
}

// ---- no database needed: what happens when there is nothing to connect to

// What each sslmode means to pgx. The package must not turn TLS off for a caller who did not ask for that.
func TestTLSIsTriedUnlessTheURLSaysOtherwise(t *testing.T) {
	for _, tc := range []struct {
		sslmode           string
		wantTLS           bool
		wantPlainFallback bool
	}{
		{"", true, true},         // no sslmode: pgx's default, prefer
		{"prefer", true, true},   // TLS if the server has it
		{"require", true, false}, // TLS or nothing
		{"disable", false, false},
	} {
		cfg := &Config{Username: "u", Password: "p", Host: "db", Port: 5432, Database: "d", SSLMode: tc.sslmode, MaxConns: 1}
		pgxConfig, err := cfg.poolConfig()
		if err != nil {
			t.Fatalf("sslmode %q: %v", tc.sslmode, err)
		}
		gotTLS := pgxConfig.ConnConfig.TLSConfig != nil
		fallsBack := len(pgxConfig.ConnConfig.Fallbacks) > 0 && pgxConfig.ConnConfig.Fallbacks[0].TLSConfig == nil
		if gotTLS != tc.wantTLS || fallsBack != tc.wantPlainFallback {
			t.Errorf("sslmode %q: TLS=%v plain fallback=%v, want TLS=%v plain fallback=%v", tc.sslmode, gotTLS, fallsBack, tc.wantTLS, tc.wantPlainFallback)
		}
	}
}

func TestNewPoolWithoutAConfigIsAnError(t *testing.T) {
	if pool, err := NewPool(ctx(t), nil); !errors.Is(err, ErrNilConfig) || pool != nil {
		t.Errorf("got %v, %v", pool, err)
	}
}

func TestAnEmptyConfigIsAnErrorNotAPanic(t *testing.T) {
	if pool, err := NewPool(ctx(t), &Config{}); err == nil || pool != nil {
		t.Errorf("an empty Config gave %v, %v", pool, err)
	}
}

func TestNewPoolGivesUpAfterMaxRetriesAndSaysHowManyTries(t *testing.T) {
	logs := captureLog(t)
	cfg := testConfig(t, fmt.Sprintf("postgres://app:pw@127.0.0.1:%d/db?sslmode=disable", closedPort(t)))
	cfg.MaxRetries, cfg.RetryInterval = 2, 40*time.Millisecond

	start := time.Now()
	pool, err := NewPool(ctx(t), cfg)
	elapsed := time.Since(start)

	if pool != nil || !errors.Is(err, ErrConnectionFailed) {
		t.Fatalf("got %v, %v; want ErrConnectionFailed", pool, err)
	}
	if !strings.Contains(err.Error(), "after 3 attempts") {
		t.Errorf("error %q should say it tried 3 times (the first, then 2 retries)", err)
	}
	if elapsed < 2*cfg.RetryInterval {
		t.Errorf("gave up after %v: it should wait %v between the 3 attempts", elapsed, cfg.RetryInterval)
	}
	if n := strings.Count(logs.String(), "Connection attempt"); n != 2 {
		t.Errorf("%d retry messages logged, want 2 (none after the last attempt):\n%s", n, logs)
	}
}

func TestWithNoRetriesItTriesOnceAndDoesNotWait(t *testing.T) {
	cfg := testConfig(t, fmt.Sprintf("postgres://app:pw@127.0.0.1:%d/db?sslmode=disable", closedPort(t)))
	cfg.MaxRetries, cfg.RetryInterval = 0, time.Hour

	start := time.Now()
	_, err := NewPool(ctx(t), cfg)
	if !errors.Is(err, ErrConnectionFailed) || !strings.Contains(err.Error(), "after 1 attempts") {
		t.Errorf("got %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Error("it slept before giving up with MaxRetries = 0")
	}
}

// SIGTERM during startup: a service that is waiting for its database must stop waiting as soon as it is told to, not after the interval.
func TestCancellingTheContextStopsTheWaitBetweenAttempts(t *testing.T) {
	logs := captureLog(t)
	cfg := testConfig(t, fmt.Sprintf("postgres://app:pw@127.0.0.1:%d/db?sslmode=disable", closedPort(t)))
	cfg.MaxRetries, cfg.RetryInterval = 5, 10*time.Second // a minute of waiting, if it were allowed

	c, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	start := time.Now()
	pool, err := NewPool(c, cfg)

	if pool != nil || !errors.Is(err, ErrConnectionFailed) || !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, %v; want ErrConnectionFailed wrapping context.Canceled", pool, err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("took %v to notice the cancellation; the interval is 10s", elapsed)
	}
	if !strings.Contains(err.Error(), "last error") {
		t.Errorf("error %q does not say what the last attempt failed with", err)
	}
	if n := strings.Count(logs.String(), "Connection attempt"); n != 1 {
		t.Errorf("%d retry messages, want the one before the wait that was cut short:\n%s", n, logs)
	}
}

func TestAContextDeadlineStopsItToo(t *testing.T) {
	captureLog(t)
	cfg := testConfig(t, fmt.Sprintf("postgres://app:pw@127.0.0.1:%d/db?sslmode=disable", closedPort(t)))
	cfg.MaxRetries, cfg.RetryInterval = 5, 10*time.Second

	c, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := NewPool(c, cfg)
	if !errors.Is(err, ErrConnectionFailed) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v; want ErrConnectionFailed wrapping context.DeadlineExceeded", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Error("the deadline was not honoured")
	}
}

func TestAContextThatIsAlreadyCancelledReturnsAtOnce(t *testing.T) {
	logs := captureLog(t)
	cfg := testConfig(t, fmt.Sprintf("postgres://app:pw@127.0.0.1:%d/db?sslmode=disable", closedPort(t)))
	cfg.MaxRetries, cfg.RetryInterval = 5, 10*time.Second

	c, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	_, err := NewPool(c, cfg)
	if !errors.Is(err, context.Canceled) || time.Since(start) > 3*time.Second {
		t.Errorf("got %v after %v", err, time.Since(start))
	}
	if strings.Contains(logs.String(), "Retrying") {
		t.Errorf("it announced a retry it was not going to make:\n%s", logs)
	}
}

// The last connection error is wrapped, not flattened, so a caller can look at it.
func TestTheUnderlyingConnectionErrorCanBeInspected(t *testing.T) {
	captureLog(t)
	cfg := testConfig(t, fmt.Sprintf("postgres://app:pw@127.0.0.1:%d/db?sslmode=disable", closedPort(t)))
	_, err := NewPool(ctx(t), cfg)
	var connectErr *pgconn.ConnectError
	if !errors.As(err, &connectErr) {
		t.Errorf("no *pgconn.ConnectError in the chain: %v", err)
	}
}

func TestANegativeMaxRetriesStillMakesOneAttempt(t *testing.T) {
	captureLog(t)
	cfg := testConfig(t, fmt.Sprintf("postgres://app:pw@127.0.0.1:%d/db?sslmode=disable", closedPort(t)))
	cfg.MaxRetries = -3
	pool, err := NewPool(ctx(t), cfg)
	if pool != nil || !errors.Is(err, ErrConnectionFailed) || !strings.Contains(err.Error(), "after 1 attempts") {
		t.Errorf("got %v, %v; a nil pool with a nil error would crash the caller later", pool, err)
	}
}

func TestANegativeMaxRetriesStillConnects(t *testing.T) {
	cfg := testConfig(t, testDatabaseURL(t))
	cfg.MaxRetries = -1
	pool, err := NewPool(ctx(t), cfg)
	if err != nil || pool == nil {
		t.Fatalf("got %v, %v", pool, err)
	}
	pool.Close()
}

func TestThePasswordNeverAppearsInErrorsOrLogs(t *testing.T) {
	const password = "hunter2-do-not-leak"
	logs := captureLog(t)
	cfg := testConfig(t, fmt.Sprintf("postgres://app:%s@127.0.0.1:%d/db?sslmode=disable", password, closedPort(t)))
	cfg.MaxRetries, cfg.RetryInterval = 2, 10*time.Millisecond

	_, err := NewPool(ctx(t), cfg)
	if err == nil {
		t.Fatal("connected to a closed port")
	}
	if strings.Contains(err.Error(), password) || strings.Contains(logs.String(), password) {
		t.Errorf("the password leaked.\nerror: %v\nlogs: %s", err, logs)
	}
}

// ---- against a real Postgres (PGKITX_TEST_DATABASE_URL)

func newTestPool(t *testing.T) *Pool {
	t.Helper()
	pool, err := NewPool(ctx(t), testConfig(t, testDatabaseURL(t)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestNewPoolConnectsAndAppliesTheConfig(t *testing.T) {
	cfg := testConfig(t, testDatabaseURL(t))
	cfg.MaxConns, cfg.MinConns = 3, 1
	pool, err := NewPool(ctx(t), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	var one int
	if err := pool.QueryRow(ctx(t), "SELECT 1").Scan(&one); err != nil || one != 1 {
		t.Fatalf("SELECT 1: %d, %v", one, err)
	}
	if got := pool.Stats().MaxConns(); got != 3 {
		t.Errorf("MaxConns %d, want the configured 3", got)
	}
	if m := pool.GetMetrics(); m.TotalConnections != 1 || m.FailedConnections != 0 {
		t.Errorf("connection metrics %+v: want one attempt, none failed", m)
	}
}

func TestQueryExecAndQueryRowAreCounted(t *testing.T) {
	pool := newTestPool(t)

	tag, err := pool.Exec(ctx(t), "SELECT 1")
	if err != nil || tag.String() != "SELECT 1" {
		t.Fatalf("Exec: %v, %v", tag, err)
	}
	var n int
	if err := pool.QueryRow(ctx(t), "SELECT $1::int", 42).Scan(&n); err != nil || n != 42 {
		t.Fatalf("QueryRow: %d, %v", n, err)
	}
	rows, err := pool.Query(ctx(t), "SELECT generate_series(1, 3)")
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		total += v
	}
	rows.Close()
	if total != 6 {
		t.Errorf("sum of rows %d, want 6", total)
	}

	m := pool.GetMetrics()
	if m.TotalQueries != 3 || m.FailedQueries != 0 {
		t.Errorf("metrics %+v: want 3 queries, none failed", m)
	}
	if m.QueryDuration <= 0 {
		t.Error("no query time was recorded")
	}
}

func TestAFailingExecCountsAsAFailedQuery(t *testing.T) {
	pool := newTestPool(t)
	if _, err := pool.Exec(ctx(t), "SELECT 1/0"); err == nil {
		t.Fatal("division by zero did not fail")
	}
	if m := pool.GetMetrics(); m.TotalQueries != 1 || m.FailedQueries != 1 {
		t.Errorf("metrics %+v: want 1 query, 1 failed", m)
	}
}

func TestAQueryThatCannotBePlannedCountsAsFailed(t *testing.T) {
	pool := newTestPool(t)
	if rows, err := pool.Query(ctx(t), "SELECT * FROM pgkitx_no_such_table"); err == nil {
		rows.Close()
		t.Fatal("a missing table did not fail")
	}
	if m := pool.GetMetrics(); m.TotalQueries != 1 || m.FailedQueries != 1 {
		t.Errorf("metrics %+v: want 1 query, 1 failed", m)
	}
}

func TestHealthCheckReportsAHealthyDatabase(t *testing.T) {
	pool := newTestPool(t)
	status := pool.HealthCheck(ctx(t))
	if !status.Healthy || status.Error != "" {
		t.Fatalf("status %+v", status)
	}
	if status.ResponseTime <= 0 || status.Stats == nil || status.Stats.MaxConns != 4 {
		t.Errorf("response time %v, stats %+v: want a time and the pool's numbers", status.ResponseTime, status.Stats)
	}
	if !pool.IsHealthy(ctx(t)) {
		t.Error("IsHealthy disagrees")
	}
	if m := pool.GetMetrics(); m.HealthChecks != 2 || m.FailedHealthChecks != 0 || m.LastHealthCheck == 0 {
		t.Errorf("metrics %+v: want 2 checks, none failed, and a time", m)
	}
	// the health check's own SELECT 1 is not a query of the caller's
	if q := pool.GetMetrics().TotalQueries; q != 0 {
		t.Errorf("health checks were counted as %d queries", q)
	}
}

func TestHealthCheckReportsAClosedPoolAsUnhealthy(t *testing.T) {
	pool := newTestPool(t)
	pool.Pool.Close() // the pgxpool underneath, so the cleanup's Close is not the first
	status := pool.HealthCheck(ctx(t))
	if status.Healthy || !strings.HasPrefix(status.Error, "ping failed") {
		t.Errorf("status %+v: a closed pool is not healthy", status)
	}
	if pool.IsHealthy(ctx(t)) {
		t.Error("IsHealthy says a closed pool is fine")
	}
	if m := pool.GetMetrics(); m.FailedHealthChecks != 2 {
		t.Errorf("failed health checks %d, want 2", m.FailedHealthChecks)
	}
}

func TestNewPoolConnectsThroughAnIPv6Address(t *testing.T) {
	real := testConfig(t, testDatabaseURL(t))
	probe, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skipf("no IPv6 loopback on this machine: %v", err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	probe.Close()
	listenAndForward(t, "[::1]", port, net.JoinHostPort(real.Host, strconv.Itoa(real.Port)))

	cfg := testConfig(t, testDatabaseURL(t))
	cfg.Host, cfg.Port = "::1", port
	pool, err := NewPool(ctx(t), cfg)
	if err != nil {
		t.Fatalf("an IPv6 host did not connect: %v", err)
	}
	defer pool.Close()
	if !pool.IsHealthy(ctx(t)) {
		t.Error("connected, but not healthy")
	}
}

// Leaving sslmode out must still connect to a server that has no TLS (prefer falls back), as it does with any pgx program.
func TestAURLWithoutAnSSLModeStillConnects(t *testing.T) {
	u, err := url.Parse(testDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Del("sslmode")
	u.RawQuery = q.Encode()

	cfg := testConfig(t, u.String())
	if cfg.SSLMode != "" {
		t.Fatalf("sslmode %q, want none", cfg.SSLMode)
	}
	pool, err := NewPool(ctx(t), cfg)
	if err != nil {
		t.Fatalf("no sslmode did not connect: %v", err)
	}
	pool.Close()
}

func TestAWrongPasswordFailsWithoutRevealingIt(t *testing.T) {
	const wrong = "not-the-password-xyz"
	cfg := testConfig(t, testDatabaseURL(t))
	cfg.Password = wrong
	logs := captureLog(t)

	pool, err := NewPool(ctx(t), cfg)
	if err == nil {
		pool.Close()
		t.Fatal("connected with a wrong password (is the test database set to trust everyone?)")
	}
	if !errors.Is(err, ErrConnectionFailed) {
		t.Errorf("got %v", err)
	}
	if strings.Contains(err.Error(), wrong) || strings.Contains(logs.String(), wrong) {
		t.Errorf("the password leaked.\nerror: %v\nlogs: %s", err, logs)
	}
}

// The reason to use the package: start the app before the database is ready, and it waits instead of dying.
func TestNewPoolWaitsForADatabaseThatIsNotUpYet(t *testing.T) {
	real := testConfig(t, testDatabaseURL(t))
	cfg := testConfig(t, testDatabaseURL(t))
	port := closedPort(t)
	cfg.Host, cfg.Port = "127.0.0.1", port
	cfg.MaxRetries, cfg.RetryInterval = 100, 50*time.Millisecond
	logs := captureLog(t)

	type result struct {
		pool *Pool
		err  error
	}
	done := make(chan result, 1)
	go func() {
		pool, err := NewPool(ctx(t), cfg)
		done <- result{pool, err}
	}()

	time.Sleep(400 * time.Millisecond) // several attempts are refused...
	select {
	case r := <-done:
		t.Fatalf("returned while nothing was listening: %v, %v", r.pool, r.err)
	default:
	}
	listenAndForward(t, "127.0.0.1", port, net.JoinHostPort(real.Host, strconv.Itoa(real.Port))) // ...then "the database comes up"

	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("never connected: %v\n%s", r.err, logs)
		}
		defer r.pool.Close()
		m := r.pool.GetMetrics()
		if m.FailedConnections < 2 || m.TotalConnections != m.FailedConnections+1 {
			t.Errorf("metrics %+v: want at least 2 refused attempts and then one that worked", m)
		}
		if !r.pool.IsHealthy(ctx(t)) {
			t.Error("connected, but not healthy")
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("still waiting after the database came up\n%s", logs)
	}
}
