package pgkitx

import (
	"bytes"
	"io"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const (
	testDatabaseEnv = "PGKITX_TEST_DATABASE_URL" // a Postgres the tests may connect to; they only run SELECTs and never write
	requireDBEnv    = "PGKITX_REQUIRE_DB"        // set in CI: a missing database is then a failure, not a skip
)

// testDatabaseURL returns the Postgres the integration tests use. Without one they are skipped, unless PGKITX_REQUIRE_DB is set, so
// CI cannot go green by quietly running nothing.
func testDatabaseURL(t *testing.T) string {
	t.Helper()
	if url := os.Getenv(testDatabaseEnv); url != "" {
		return url
	}
	if os.Getenv(requireDBEnv) != "" {
		t.Fatalf("%s is not set, but %s says the database tests must run", testDatabaseEnv, requireDBEnv)
	}
	t.Skipf("set %s (for example postgres://postgres:pw@localhost:5432/postgres?sslmode=disable) to run the tests that need Postgres", testDatabaseEnv)
	return ""
}

// testConfig is a Config parsed from rawURL the way a real program would, with a small pool and no retries unless the test asks.
func testConfig(t *testing.T, rawURL string) *Config {
	t.Helper()
	t.Setenv("DATABASE_URL", rawURL)
	cfg, err := LoadConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns, cfg.MinConns, cfg.MaxRetries = 4, 0, 0
	return cfg
}

// closedPort is a loopback port nothing is listening on, so connecting to it is refused at once.
func closedPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	return port
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// captureLog collects what the package writes to the standard logger for the rest of the test. Tests that use it must not run in parallel.
func captureLog(t *testing.T) *lockedBuffer {
	t.Helper()
	out := &lockedBuffer{}
	previous := log.Writer()
	log.SetOutput(out)
	t.Cleanup(func() { log.SetOutput(previous) })
	return out
}

// listenAndForward starts accepting on a loopback port and passes each connection to target, as a database coming up would.
func listenAndForward(t *testing.T, host string, port int, target string) {
	t.Helper()
	l, err := net.Listen("tcp", net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			client, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer client.Close()
				upstream, err := net.Dial("tcp", target)
				if err != nil {
					return
				}
				defer upstream.Close()
				go io.Copy(upstream, client)
				io.Copy(client, upstream)
			}()
		}
	}()
}
