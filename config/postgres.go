package config

import (
	"database/sql"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	_ "github.com/lib/pq"
)

var errDB = errors.New("invalid database configuration")

// PostgresDSN never logs credentials. TLS is required unless an operator chooses
// another supported mode explicitly (disable is useful for the local fixture).
func PostgresDSN(db Database, sslMode, app string) (string, error) {
	if strings.TrimSpace(db.DBHost) == "" || db.DBPort < 1 || db.DBPort > 65535 || db.DBName == "" || db.DBUsername == "" {
		return "", errDB
	}
	if sslMode == "" {
		sslMode = "require"
	}
	switch sslMode {
	case "disable", "require", "verify-ca", "verify-full":
	default:
		return "", errDB
	}
	endpoint := url.URL{Scheme: "postgres", Host: net.JoinHostPort(db.DBHost, strconv.Itoa(db.DBPort)), Path: "/" + db.DBName, User: url.UserPassword(db.DBUsername, db.DBPassword)}
	query := url.Values{"sslmode": []string{sslMode}, "connect_timeout": []string{"5"}, "application_name": []string{app}}
	endpoint.RawQuery = query.Encode()
	return endpoint.String(), nil
}

// Use a small separate pool so background sync cannot starve public reads.
func OpenOrbiterDB(cfg *Config) (*sql.DB, error) {
	mode := cfg.TopicSemantics.DBSSLMode
	if mode == "" && !cfg.TopicSemantics.Enabled {
		mode = "disable"
	}
	dsn, err := PostgresDSN(cfg.Postgresql.PrimaryDB, mode, "monkeys-orbiter")
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(2)
	db.SetConnMaxLifetime(5 * time.Minute)
	return db, nil
}
