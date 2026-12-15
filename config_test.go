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

func TestSSLModeDefaultsFollowTheEnvironment(t *testing.T) {
	for environment, want := range map[string]string{
		"": "disable", "dev": "disable", "development": "disable", "DEV": "disable", "Development": "disable",
		"staging": "prefer", "production": "prefer", "prod": "prefer",
	} {
		cfg, err := load(t, "postgres://u:p@localhost:5432/db", environment)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.SSLMode != want {
			t.Errorf("ENVIRONMENT=%q: sslmode %q, want %q", environment, cfg.SSLMode, want)
		}
	}
}

func TestAnSSLModeInTheURLBeatsTheEnvironment(t *testing.T) {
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

// The port is required today: there is no default of 5432. This pins that, so changing it is a decision and not an accident.
func TestAURLWithoutAPortIsRejected(t *testing.T) {
	if cfg, err := load(t, "postgres://u:p@localhost/db", ""); err == nil {
		t.Errorf("accepted a URL with no port: %+v", cfg)
	}
}

func TestConnectionStringHasTheCredentials(t *testing.T) {
	cfg := &Config{Username: "app", Password: "s3cret", Host: "db", Port: 5432, Database: "orders", SSLMode: "disable"}
	if got, want := cfg.ConnectionString(), "postgres://app:s3cret@db:5432/orders?sslmode=disable"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestErrorsNameTheirCause(t *testing.T) {
	_, err := load(t, "postgres://u:p%zz@localhost:5432/db", "")
	if err == nil || !strings.Contains(err.Error(), "failed to parse DATABASE_URL") {
		t.Errorf("error %v does not say what failed", err)
	}
}
