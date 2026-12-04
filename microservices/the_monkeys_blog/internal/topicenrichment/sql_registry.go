package topicenrichment

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lib/pq"
	"github.com/the-monkeys/the_monkeys/common/topicregistry"
	"github.com/the-monkeys/the_monkeys/config"
)

var ErrSourceInput = errors.New("article context cannot be classified")

type SQLRegistry struct {
	db     *sql.DB
	senses *topicregistry.Store
}

// OpenSQLRegistry is lazy: reads share this small pool with the optional worker
// even when inference is disabled. It performs no migration or network I/O.
func OpenSQLRegistry(cfg *config.Config) (*SQLRegistry, error) {
	if cfg == nil {
		return nil, ErrInvalid
	}
	dsn, err := PostgresDSN(cfg.Postgresql.PrimaryDB, cfg.TopicSemantics.DBSSLMode)
	if err != nil {
		return nil, err
	}
	pool, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, ErrRuntimeUnavailable
	}
	pool.SetMaxOpenConns(2)
	pool.SetMaxIdleConns(2)
	pool.SetConnMaxLifetime(5 * time.Minute)
	return &SQLRegistry{db: pool, senses: topicregistry.NewStore(pool)}, nil
}

func (r *SQLRegistry) Close() error { return r.db.Close() }

func NewSQLRegistry(db *sql.DB) (*SQLRegistry, error) {
	if db == nil {
		return nil, ErrInvalid
	}
	return &SQLRegistry{db: db, senses: topicregistry.NewStore(db)}, nil
}
func (r *SQLRegistry) Resolve(ctx context.Context, tags []string) ([]ResolvedSense, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(tags) == 0 {
		return nil, nil
	}
	if len(tags) > 64 {
		return nil, ErrSourceInput
	}
	requested := map[string]map[string]bool{}
	for _, tag := range tags {
		if !utf8.ValidString(tag) || len(tag) > 640 || strings.TrimSpace(tag) == "" {
			return nil, ErrSourceInput
		}
		for _, char := range tag {
			if unicode.IsControl(char) {
				return nil, ErrSourceInput
			}
		}
		key := strings.ToLower(strings.TrimSpace(tag))
		if requested[key] == nil {
			requested[key] = map[string]bool{}
		}
		requested[key][tag] = true
	}
	normalized := make([]string, 0, len(requested))
	for key := range requested {
		normalized = append(normalized, key)
	}
	sort.Strings(normalized)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	rows, err := r.db.QueryContext(ctx, `SELECT id, description FROM topics WHERE lower(btrim(description)) = ANY($1) ORDER BY id`, pq.Array(normalized))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, topicregistry.ErrUnavailable
	}
	type record struct {
		id    int64
		label string
	}
	byName := map[string][]record{}
	seen := map[int64]bool{}
	for rows.Next() {
		var id int64
		var label string
		if err = rows.Scan(&id, &label); err != nil {
			rows.Close()
			return nil, topicregistry.ErrUnavailable
		}
		key := strings.ToLower(strings.TrimSpace(label))
		if id <= 0 || seen[id] || requested[key] == nil {
			rows.Close()
			return nil, ErrInvalid
		}
		seen[id] = true
		byName[key] = append(byName[key], record{id, label})
		if len(seen) > topicregistry.MaxTopicIDs {
			rows.Close()
			return nil, topicregistry.ErrLimit
		}
	}
	readErr := rows.Err()
	closeErr := rows.Close()
	if readErr != nil || closeErr != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, topicregistry.ErrUnavailable
	}
	labels := map[int64]string{}
	ids := []int64{}
	for key, records := range byName {
		exact := false
		counts := map[string]int{}
		for _, row := range records {
			counts[row.label]++
		}
		for _, row := range records {
			if requested[key][row.label] {
				exact = true
				// Legacy duplicate rows do not identify which topic the author
				// intended. Keep the original tag; abstain from derived meaning.
				if counts[row.label] != 1 {
					continue
				}
				labels[row.id] = row.label
				ids = append(ids, row.id)
			}
		}
		if exact {
			continue
		}
		// A non-exact alias must be unambiguous on both sides. The public assignment
		// carries the exact authored spelling, never a replacement registry label.
		if len(records) == 1 && len(requested[key]) == 1 {
			for original := range requested[key] {
				labels[records[0].id] = original
				ids = append(ids, records[0].id)
			}
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	senses, err := r.senses.ListActive(ctx, ids)
	if err != nil {
		return nil, err
	}
	result := make([]ResolvedSense, 0, len(senses))
	for _, sense := range senses {
		label, ok := labels[sense.TopicID]
		if !ok {
			return nil, ErrInvalid
		}
		result = append(result, ResolvedSense{Sense: sense, TopicLabel: label})
	}
	return result, nil
}
