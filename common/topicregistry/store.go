package topicregistry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

const operationTimeout = 5 * time.Second
const senseColumns = `id::text,topic_id,sense_slug,display_label,category,definition,taxonomy_version,active,definition_version`

func (s Sense) definition() Definition {
	return Definition{TopicID: s.TopicID, SenseSlug: s.SenseSlug, DisplayLabel: s.DisplayLabel, Category: s.Category, Definition: s.Definition, TaxonomyVersion: s.TaxonomyVersion, Active: s.Active}
}

type rowScanner interface{ Scan(...any) error }

func scanSense(row rowScanner) (Sense, error) {
	var s Sense
	err := row.Scan(&s.ID, &s.TopicID, &s.SenseSlug, &s.DisplayLabel, &s.Category, &s.Definition, &s.TaxonomyVersion, &s.Active, &s.DefinitionVersion)
	return s, err
}

func storageError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return fmt.Errorf("topic registry: %w", ctx.Err())
	}
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	var state interface{ SQLState() string }
	if errors.As(err, &state) {
		switch state.SQLState() {
		case "42P01", "42703":
			return ErrUnavailable
		case "23503":
			return ErrNotFound
		}
	}
	return fmt.Errorf("topic registry storage: %w", err)
}

// Upsert requires expectedVersion=0 for creation or the current version for an
// update. An exact retry of the immediately preceding successful write returns
// its original ID/version. Earlier stale versions always conflict. Equal current
// payloads are no-ops. Human text is trimmed at its edges, never lowercased.
// Identity (topic ID + slug) is immutable; changing either identifies a new sense.
func (s *Store) Upsert(ctx context.Context, d Definition, expectedVersion int64) (Sense, error) {
	d, err := normalizeDefinition(d, expectedVersion)
	if err != nil {
		return Sense{}, err
	}
	if s == nil || s.db == nil {
		return Sense{}, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	// ON CONFLICT may wait for a concurrent creator. READ COMMITTED makes its
	// committed row visible to the following SELECT, even with a stronger pool default.
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return Sense{}, storageError(ctx, err)
	}
	defer tx.Rollback()
	if expectedVersion == 0 {
		_, err = tx.ExecContext(ctx, `INSERT INTO topic_senses(id,topic_id,sense_slug,display_label,category,definition,taxonomy_version,active) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(topic_id,sense_slug) DO NOTHING`, uuid.NewString(), d.TopicID, d.SenseSlug, d.DisplayLabel, d.Category, d.Definition, d.TaxonomyVersion, d.Active)
		if err != nil {
			return Sense{}, storageError(ctx, err)
		}
	}
	current, err := scanSense(tx.QueryRowContext(ctx, `SELECT `+senseColumns+` FROM topic_senses WHERE topic_id=$1 AND sense_slug=$2 FOR UPDATE`, d.TopicID, d.SenseSlug))
	if errors.Is(err, sql.ErrNoRows) {
		return Sense{}, ErrConflict
	}
	if err != nil {
		return Sense{}, storageError(ctx, err)
	}
	// Retry only the immediate successor. Equal content at a much later version
	// must not accidentally accept an obsolete expected version (the ABA case).
	retry := current.DefinitionVersion > 0 && expectedVersion == current.DefinitionVersion-1
	if current.definition() == d && (expectedVersion == current.DefinitionVersion || retry) {
		if err = tx.Commit(); err != nil {
			return Sense{}, storageError(ctx, err)
		}
		return current, nil
	}
	if expectedVersion != current.DefinitionVersion || expectedVersion == 0 || expectedVersion == math.MaxInt64 {
		return Sense{}, ErrConflict
	}
	updated, err := scanSense(tx.QueryRowContext(ctx, `UPDATE topic_senses SET display_label=$3,category=$4,definition=$5,taxonomy_version=$6,active=$7,definition_version=definition_version+1 WHERE id=$1 AND definition_version=$2 RETURNING `+senseColumns, current.ID, expectedVersion, d.DisplayLabel, d.Category, d.Definition, d.TaxonomyVersion, d.Active))
	if errors.Is(err, sql.ErrNoRows) {
		return Sense{}, ErrConflict
	}
	if err != nil {
		return Sense{}, storageError(ctx, err)
	}
	if err = tx.Commit(); err != nil {
		return Sense{}, storageError(ctx, err)
	}
	return updated, nil
}

// Get includes inactive senses for explicit management/export/diff by callers.
func (s *Store) Get(ctx context.Context, id string) (Sense, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return Sense{}, fmt.Errorf("%w: invalid sense ID", ErrInvalid)
	}
	if s == nil || s.db == nil {
		return Sense{}, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	sense, err := scanSense(s.db.QueryRowContext(ctx, `SELECT `+senseColumns+` FROM topic_senses WHERE id=$1`, parsed.String()))
	if err != nil {
		return Sense{}, storageError(ctx, err)
	}
	return sense, nil
}

// ListActive lists only explicitly requested topics, ordered by ID and slug.
// At most MaxTopicIDs input IDs and MaxListSenses rows are accepted. Overflow
// returns ErrLimit with no partial result; it is never silently truncated.
// Empty input is a non-nil empty result without querying an optional registry.
func (s *Store) ListActive(ctx context.Context, topicIDs []int64) ([]Sense, error) {
	if len(topicIDs) > MaxTopicIDs {
		return nil, fmt.Errorf("%w: too many topic IDs", ErrInvalid)
	}
	seen := make(map[int64]bool, len(topicIDs))
	ids := make([]int64, 0, len(topicIDs))
	for _, id := range topicIDs {
		if id <= 0 || id > math.MaxInt32 {
			return nil, fmt.Errorf("%w: invalid legacy topic ID", ErrInvalid)
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return []Sense{}, nil
	}
	if s == nil || s.db == nil {
		return nil, ErrUnavailable
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "$" + strconv.Itoa(i+1)
		args[i] = id
	}
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	rows, err := s.db.QueryContext(ctx, `SELECT `+senseColumns+` FROM topic_senses WHERE active AND topic_id IN (`+strings.Join(placeholders, ",")+`) ORDER BY topic_id,sense_slug LIMIT `+strconv.Itoa(MaxListSenses+1), args...)
	if err != nil {
		return nil, storageError(ctx, err)
	}
	defer rows.Close()
	out := make([]Sense, 0)
	for rows.Next() {
		sense, err := scanSense(rows)
		if err != nil {
			return nil, storageError(ctx, err)
		}
		if len(out) == MaxListSenses {
			return nil, ErrLimit
		}
		out = append(out, sense)
	}
	if err = rows.Err(); err != nil {
		return nil, storageError(ctx, err)
	}
	return out, nil
}
