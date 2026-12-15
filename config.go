package pgkitx

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Configuration error definitions
var (
	ErrDatabaseURLRequired  = fmt.Errorf("DATABASE_URL environment variable is required")
	ErrInvalidDatabaseURL   = fmt.Errorf("failed to parse DATABASE_URL")
	ErrInvalidPort          = fmt.Errorf("invalid port number")
	ErrHostRequired         = fmt.Errorf("host is required in DATABASE_URL")
	ErrDatabaseNameRequired = fmt.Errorf("database name is required in URL")
	ErrPasswordRequired     = fmt.Errorf("password is required in DATABASE_URL")
)

// Config holds database connection configuration
type Config struct {
	Host            string        // Database host address
	Port            int           // Database port number
	Database        string        // Database name
	Username        string        // Database username
	Password        string        // Database password
	MaxConns        int32         // Maximum number of live connections
	MinConns        int32         // Minimum number of live connections
	MaxConnLifetime time.Duration // Maximum lifetime of a single connection
	MaxConnIdleTime time.Duration // Maximum idle time before connection closure
	ConnectTimeout  time.Duration // Timeout for establishing connections
	QueryTimeout    time.Duration // Not applied yet: put a deadline on the context passed to each query
	MaxRetries      int           // Maximum number of connection retry attempts
	RetryInterval   time.Duration // Duration between retry attempts
	SSLMode         string        // Empty (the URL had no sslmode) leaves it to pgx, whose default is prefer; use verify-full in production
}

// LoadConfigFromEnv builds a Config from the DATABASE_URL environment variable (postgres://user:password@host:port/dbname?sslmode=...).
// The URL must include a host, a database name and a password; the port defaults to 5432, and an IPv6 host goes in brackets. Pool settings
// get defaults you can change on the result. An sslmode in the URL is kept; without one the connection uses pgx's default, prefer, which uses TLS when the server offers it but
// does not check who it is talking to. Put sslmode=verify-full in the URL for anything that crosses a network you do not control.
func LoadConfigFromEnv() (*Config, error) {
	// Get database URL from environment
	dbConnString := os.Getenv("DATABASE_URL")
	if dbConnString == "" {
		return nil, ErrDatabaseURLRequired
	}

	// Parse database URL
	u, err := url.Parse(dbConnString)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidDatabaseURL, err)
	}

	// The host (an IPv6 address comes without its brackets) and the port, which is 5432 when the URL has none
	host := u.Hostname()
	if host == "" {
		return nil, ErrHostRequired
	}
	portInt := 5432
	if portStr := u.Port(); portStr != "" {
		portInt, err = strconv.Atoi(portStr)
		if err != nil || portInt < 1 || portInt > 65535 {
			return nil, fmt.Errorf("%w: %q", ErrInvalidPort, portStr)
		}
	}

	// Parse database name from URL path
	_, db, found := strings.Cut(u.Path, "/")
	if !found || db == "" {
		return nil, ErrDatabaseNameRequired
	}

	// Parse username and password, ensure password exists
	username := u.User.Username()
	password, hasPassword := u.User.Password()
	if !hasPassword {
		return nil, ErrPasswordRequired
	}

	// The sslmode is only what the URL says. Without one, pgx applies its own default (prefer), as it does everywhere else.
	sslMode := u.Query().Get("sslmode")

	// Create configuration with parsed values and reasonable defaults
	config := Config{
		Host:            host,
		Port:            portInt,
		Database:        db,
		Username:        username,
		Password:        password,
		MaxConns:        20,
		MinConns:        5,
		MaxConnLifetime: time.Minute * 60,
		MaxConnIdleTime: time.Minute * 5,
		ConnectTimeout:  time.Second * 30,
		QueryTimeout:    time.Second * 30,
		MaxRetries:      5,
		RetryInterval:   time.Second * 10,
		SSLMode:         sslMode,
	}

	return &config, nil
}

// ConnectionString returns the postgres:// address for c, with the username and password in it (so keep it out of logs). Anything that needs
// escaping is escaped, and an IPv6 host is put in brackets.
func (c *Config) ConnectionString() string {
	return c.url(true)
}

// url builds the postgres:// address. NewPool leaves the credentials out, so they are never in a string pgx may put in an error or a log.
func (c *Config) url(withCredentials bool) string {
	u := url.URL{
		Scheme: "postgres",
		Host:   net.JoinHostPort(c.Host, strconv.Itoa(c.Port)), // adds the brackets an IPv6 address needs
		Path:   "/" + c.Database,
	}
	if withCredentials {
		u.User = url.UserPassword(c.Username, c.Password)
	}
	if c.SSLMode != "" {
		u.RawQuery = url.Values{"sslmode": {c.SSLMode}}.Encode()
	}
	return u.String()
}
