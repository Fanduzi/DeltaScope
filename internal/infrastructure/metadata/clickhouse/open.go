// Package clickhousemeta implements read-only metadata-aware audit adapters over ClickHouse.
package clickhousemeta

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
)

// DefaultPort is the standard ClickHouse native TCP protocol port.
const DefaultPort = 9000

// DefaultConnectTimeout is the default timeout for initial metadata connection.
const DefaultConnectTimeout = 5 * time.Second

// ConnectionConfig describes one ClickHouse metadata connection.
type ConnectionConfig struct {
	Host           string
	Port           int
	Socket         string
	Database       string
	User           string
	Password       string
	TLSMode        string         // "disabled" (default) or "enabled"
	CACert         *x509.CertPool // pre-parsed CA pool; only used when TLSMode == "enabled"
	ConnectTimeout time.Duration
}

func (c ConnectionConfig) connectTimeout() time.Duration {
	if c.ConnectTimeout <= 0 {
		return DefaultConnectTimeout
	}
	return c.ConnectTimeout
}

// Address reports the TCP host:port address for the connection.
func (c ConnectionConfig) Address() string {
	host := strings.TrimSpace(c.Host)
	if host == "" {
		host = "127.0.0.1"
	}
	port := c.Port
	if port == 0 {
		port = DefaultPort
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

// DatabaseName reports the configured database or ClickHouse's "default".
func (c ConnectionConfig) DatabaseName() string {
	if strings.TrimSpace(c.Database) == "" {
		return "default"
	}
	return strings.TrimSpace(c.Database)
}

func (c ConnectionConfig) userName() string {
	if strings.TrimSpace(c.User) == "" {
		return "default"
	}
	return strings.TrimSpace(c.User)
}

func (c ConnectionConfig) tlsConfig() (*tls.Config, error) {
	mode := strings.ToLower(strings.TrimSpace(c.TLSMode))
	if mode == "" || mode == "disabled" {
		return nil, nil
	}
	if mode != "enabled" {
		return nil, fmt.Errorf("unsupported tls_mode %q", c.TLSMode)
	}
	host := strings.TrimSpace(c.Host)
	if host == "" {
		host = "127.0.0.1"
	}
	return &tls.Config{
		ServerName:         host,
		RootCAs:            c.CACert,
		InsecureSkipVerify: false,
		MinVersion:         tls.VersionTLS12,
	}, nil
}

// OpenDBContext opens a native-TCP ClickHouse *sql.DB pool for read-only metadata queries.
func OpenDBContext(ctx context.Context, config ConnectionConfig) (*sql.DB, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(config.Socket) != "" {
		return nil, fmt.Errorf("clickhouse metadata connection does not support unix sockets")
	}

	tlsCfg, err := config.tlsConfig()
	if err != nil {
		return nil, err
	}

	timeout := config.connectTimeout()
	opts := &clickhouse.Options{
		Addr: []string{config.Address()},
		Auth: clickhouse.Auth{
			Database: config.DatabaseName(),
			Username: config.userName(),
			Password: config.Password,
		},
		Protocol:    clickhouse.Native,
		DialTimeout: timeout,
		TLS:         tlsCfg,
	}

	db := clickhouse.OpenDB(opts)
	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(5 * time.Minute)
	db.SetConnMaxIdleTime(1 * time.Minute)

	timeoutCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := db.PingContext(timeoutCtx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping clickhouse metadata connection: %w", err)
	}
	return db, nil
}

// OpenDB opens a ClickHouse *sql.DB pool using a background context.
func OpenDB(config ConnectionConfig) (*sql.DB, error) {
	return OpenDBContext(context.Background(), config)
}
