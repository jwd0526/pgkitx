package pgkitx_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/jwd0526/pgkitx"
)

// Connect using DATABASE_URL, waiting for the database if it is not up yet.
func ExampleNewPool() {
	ctx := context.Background()

	cfg, err := pgkitx.LoadConfigFromEnv() // DATABASE_URL=postgres://user:pass@host:5432/dbname
	if err != nil {
		log.Fatal(err)
	}
	pool, err := pgkitx.NewPool(ctx, cfg)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()

	var now time.Time
	if err := pool.QueryRow(ctx, "SELECT now()").Scan(&now); err != nil {
		log.Fatal(err)
	}
	fmt.Println(now)
}

// Every setting can be changed after loading. Here the service waits up to a minute for the database.
func ExampleLoadConfigFromEnv() {
	cfg, err := pgkitx.LoadConfigFromEnv()
	if err != nil {
		log.Fatal(err)
	}
	cfg.MaxConns = 10
	cfg.MaxRetries = 12
	cfg.RetryInterval = 5 * time.Second

	pool, err := pgkitx.NewPool(context.Background(), cfg)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
}

// A health endpoint that reports the database and the pool's numbers as JSON.
func ExamplePool_HealthCheck() {
	var pool *pgkitx.Pool // from NewPool

	http.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		status := pool.HealthCheck(r.Context())
		w.Header().Set("Content-Type", "application/json")
		if !status.Healthy {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		json.NewEncoder(w).Encode(status)
	})
}

// Counters for connections, queries and health checks, ready to hand to a metrics library or a log line.
func ExamplePool_GetMetrics() {
	var pool *pgkitx.Pool // from NewPool

	m := pool.GetMetrics()
	fmt.Printf("queries=%d failed=%d avg=%v\n", m.TotalQueries, m.FailedQueries,
		time.Duration(m.QueryDuration/max(m.TotalQueries, 1)))
}
