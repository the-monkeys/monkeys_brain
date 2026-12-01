package main

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"strings"

	_ "github.com/lib/pq"
	"github.com/the-monkeys/the_monkeys/common/topicregistry"
	"github.com/the-monkeys/the_monkeys/config"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_blog/internal/topicenrichment"
)

type sqlRegistry struct{ db *sql.DB }

func databaseURL(db config.Database, mode string) (string, error) {
	if mode == "disable" {
		host := strings.Trim(db.DBHost, "[]")
		ip := net.ParseIP(host)
		if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return "", errors.New("plaintext DB requires loopback")
		}
	}
	return topicenrichment.PostgresDSN(db, mode)
}
func openSQLRegistry(cfg *config.Config) (registrySession, error) {
	dsn, err := databaseURL(cfg.Postgresql.PrimaryDB, cfg.TopicSemantics.DBSSLMode)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	return &sqlRegistry{db: db}, nil
}
func (s *sqlRegistry) Preflight(ctx context.Context, d topicregistry.Definition, expected int64) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM topics WHERE id=$1)", d.TopicID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return topicregistry.ErrNotFound
	}
	var version int64
	current := topicregistry.Definition{TopicID: d.TopicID, SenseSlug: d.SenseSlug}
	err = tx.QueryRowContext(ctx, "SELECT definition_version,display_label,category,definition,taxonomy_version,active FROM topic_senses WHERE topic_id=$1 AND sense_slug=$2", d.TopicID, d.SenseSlug).Scan(&version, &current.DisplayLabel, &current.Category, &current.Definition, &current.TaxonomyVersion, &current.Active)
	if errors.Is(err, sql.ErrNoRows) {
		if expected != 0 {
			return topicregistry.ErrConflict
		}
	} else if err != nil {
		return err
	} else {
		// A lost success receipt may leave the caller one version behind.
		// Admit only the registry's exact immediate-successor retry contract;
		// older requests (including ABA-equal payloads) remain conflicts.
		// Upsert still checks the actual row/version under its own write lock.
		retry := version > 0 && expected == version-1 && current == d
		if version <= 0 || version != expected && !retry {
			return topicregistry.ErrConflict
		}
	}
	return tx.Commit()
}
func (s *sqlRegistry) Apply(ctx context.Context, d topicregistry.Definition, expected int64) (topicregistry.Sense, error) {
	// Exactly one item is permitted by run. The registry owns the write transaction
	// and repeats its CAS validation; concurrent changes after preflight fail closed.
	return topicregistry.NewStore(s.db).Upsert(ctx, d, expected)
}
func (s *sqlRegistry) Close() error { return s.db.Close() }
