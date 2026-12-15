package pgkitx

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func load(t *testing.T, rawURL, environment string) (*Config, error) {
	t.Helper()
	t.Setenv("DATABASE_URL", rawURL)
	t.Setenv("ENVIRONMENT", environment)
	return LoadConfigFromEnv()
}

func TestLoadConfigFromEnvReadsTheURLAndFillsInDefaults(t *testing.T) {
	cfg, err := load(t, "postgres://app:s3cret@db.internal:6432/orders?sslmode=require", "")
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Host: "db.internal", Port: 6432, Database: "orders", Username: "app", Password: "s3cret", SSLMode: "require",
		MaxConns: 20, MinConns: 5, MaxConnLifetime: time.Hour, MaxConnIdleTime: 5 * time.Minute,
		ConnectTimeout: 30 * time.Second, QueryTimeout: 30 * time.Second, MaxRetries: 5, RetryInterval: 10 * time.Second,
	}
	if *cfg != want {
		t.Errorf("got  %+v\nwant %+v", *cfg, want)
	}
}

func TestPasswordsAreDecodedFromTheURL(t *testing.T) {
	cfg, err := load(t, "postgres://app:p%40ss%3Aw%2Frd@localhost:5432/db", "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Password != "p@ss:w/rd" {
		t.Errorf("password %q, want the decoded p@ss:w/rd", cfg.Password)
	}
}

// TLS is not switched off behind the caller's back: with no sslmode in the URL none is set, whatever ENVIRONMENT says, and pgx's default applies.
func TestWithoutAnSSLModeNoneIsSet(t *testing.T) {
	for _, environment := range []string{"", "dev", "development", "DEV", "staging", "production"} {
		cfg, err := load(t, "postgres://u:p@localhost:5432/db", environment)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.SSLMode != "" {
			t.Errorf("ENVIRONMENT=%q: sslmode %q, want none", environment, cfg.SSLMode)
		}
		if strings.Contains(cfg.url(false), "sslmode") || strings.Contains(cfg.ConnectionString(), "sslmode") {
			t.Errorf("ENVIRONMENT=%q: the address names an sslmode: %s", environment, cfg.url(false))
		}
	}
}

func TestAnSSLModeInTheURLIsKept(t *testing.T) {
	cfg, err := load(t, "postgres://u:p@localhost:5432/db?sslmode=verify-full", "development")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SSLMode != "verify-full" {
		t.Errorf("sslmode %q", cfg.SSLMode)
	}
}

func TestLoadConfigFromEnvRejectsWhatItCannotUse(t *testing.T) {
	for name, tc := range map[string]struct {
		url  string
		want error
	}{
		"nothing set":       {"", ErrDatabaseURLRequired},
		"unparseable":       {"postgres://u:p%zz@localhost:5432/db", ErrInvalidDatabaseURL},
		"a letter as port":  {"postgres://u:p@localhost:abc/db", ErrInvalidDatabaseURL},
		"no database":       {"postgres://u:p@localhost:5432", ErrDatabaseNameRequired},
		"an empty database": {"postgres://u:p@localhost:5432/", ErrDatabaseNameRequired},
		"no password":       {"postgres://u@localhost:5432/db", ErrPasswordRequired},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := load(t, tc.url, "")
			if !errors.Is(err, tc.want) || cfg != nil {
				t.Errorf("got %+v, %v; want %v", cfg, err, tc.want)
			}
		})
	}
}

func TestThePortDefaultsTo5432(t *testing.T) {
	for rawURL, wantHost := range map[string]string{
		"postgres://u:p@localhost/db":        "localhost",
		"postgres://u:p@localhost:/db":       "localhost", // a colon and nothing after it
		"postgres://u:p@10.0.0.7/db":         "10.0.0.7",
		"postgres://u:p@[::1]/db":            "::1",
		"postgres://u:p@db.internal:5432/db": "db.internal",
	} {
		cfg, err := load(t, rawURL, "")
		if err != nil {
			t.Errorf("%s: %v", rawURL, err)
			continue
		}
		if cfg.Port != 5432 || cfg.Host != wantHost {
			t.Errorf("%s: host %q port %d, want %q 5432", rawURL, cfg.Host, cfg.Port, wantHost)
		}
	}
}

func TestAnIPv6HostAndPortAreSplitCorrectly(t *testing.T) {
	cfg, err := load(t, "postgres://u:p@[2001:db8::5]:6432/db", "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "2001:db8::5" || cfg.Port != 6432 {
		t.Errorf("host %q port %d", cfg.Host, cfg.Port)
	}
}

func TestAMissingHostOrAnImpossiblePortIsRejected(t *testing.T) {
	for name, tc := range map[string]struct {
		url  string
		want error
	}{
		"no host":          {"postgres://u:p@/db", ErrHostRequired},
		"only a port":      {"postgres://u:p@:5432/db", ErrHostRequired},
		"port zero":        {"postgres://u:p@localhost:0/db", ErrInvalidPort},
		"port too large":   {"postgres://u:p@localhost:65536/db", ErrInvalidPort},
		"port way too big": {"postgres://u:p@localhost:99999999999999999999/db", ErrInvalidPort},
	} {
		t.Run(name, func(t *testing.T) {
			if cfg, err := load(t, tc.url, ""); !errors.Is(err, tc.want) || cfg != nil {
				t.Errorf("got %+v, %v; want %v", cfg, err, tc.want)
			}
		})
	}
}

func TestConnectionStringHasTheCredentials(t *testing.T) {
	cfg := &Config{Username: "app", Password: "s3cret", Host: "db", Port: 5432, Database: "orders", SSLMode: "disable"}
	if got, want := cfg.ConnectionString(), "postgres://app:s3cret@db:5432/orders?sslmode=disable"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// A password is stored decoded, so building the address has to encode it again. This is the round trip a real URL takes.
func TestConnectionStringEscapesWhatNeedsEscaping(t *testing.T) {
	original := &Config{Username: "a b@c", Password: "p@ss:w/rd?#%", Host: "db.internal", Port: 6432, Database: "my db", SSLMode: "require"}
	cfg, err := load(t, original.ConnectionString(), "")
	if err != nil {
		t.Fatalf("%q does not load: %v", original.ConnectionString(), err)
	}
	if cfg.Username != original.Username || cfg.Password != original.Password || cfg.Host != original.Host || cfg.Port != original.Port ||
		cfg.Database != original.Database || cfg.SSLMode != original.SSLMode {
		t.Errorf("round trip changed it:\n got  %+v\n want %+v", cfg, original)
	}
}

func TestAnIPv6HostIsPutInBrackets(t *testing.T) {
	cfg := &Config{Username: "app", Password: "pw", Host: "::1", Port: 5432, Database: "db", SSLMode: "disable"}
	if got, want := cfg.url(false), "postgres://[::1]:5432/db?sslmode=disable"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got, want := cfg.ConnectionString(), "postgres://app:pw@[::1]:5432/db?sslmode=disable"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	pgxConfig, err := cfg.poolConfig()
	if err != nil {
		t.Fatal(err)
	}
	if pgxConfig.ConnConfig.Host != "::1" || pgxConfig.ConnConfig.Port != 5432 {
		t.Errorf("pgx will connect to %q port %d, want ::1 port 5432", pgxConfig.ConnConfig.Host, pgxConfig.ConnConfig.Port)
	}
	if pgxConfig.ConnConfig.User != "app" || pgxConfig.ConnConfig.Password != "pw" {
		t.Error("the credentials are not on the pgx config")
	}
}

func TestThePoolsAddressHasNoCredentials(t *testing.T) {
	cfg := &Config{Username: "app", Password: "hunter2", Host: "db", Port: 5432, Database: "orders", SSLMode: "disable"}
	if addr := cfg.url(false); strings.Contains(addr, "hunter2") || strings.Contains(addr, "app@") {
		t.Errorf("the address pgx parses carries credentials: %s", addr)
	}
}

func TestErrorsNameTheirCause(t *testing.T) {
	_, err := load(t, "postgres://u:p%zz@localhost:5432/db", "")
	if err == nil || !strings.Contains(err.Error(), "failed to parse DATABASE_URL") {
		t.Errorf("error %v does not say what failed", err)
	}
}
