// Package topicregistry stores explicit topic meanings without changing legacy
// topics, their followers, or author-created General topics. It performs no
// authorization: only trusted taxonomy management code should call Upsert.
package topicregistry

import (
	"database/sql"
	"errors"
)

var (
	ErrInvalid     = errors.New("invalid topic sense")
	ErrConflict    = errors.New("topic sense definition version conflict")
	ErrNotFound    = errors.New("topic sense or legacy topic not found")
	ErrUnavailable = errors.New("topic sense registry unavailable")
	ErrLimit       = errors.New("topic sense result limit exceeded; request fewer topics")
)

const (
	MaxTopicIDs   = 1000
	MaxListSenses = 2000
)

// Definition identifies a sense by the immutable (TopicID, SenseSlug) pair.
// Human-facing text supports Unicode and multiple words. TaxonomyVersion is an
// external taxonomy release token, distinct from the per-row DefinitionVersion.
// Active=false explicitly retires a sense; it never deletes the legacy topic.
type Definition struct {
	TopicID         int64  `json:"topic_id"`
	SenseSlug       string `json:"sense_slug"`
	DisplayLabel    string `json:"display_label"`
	Category        string `json:"category"`
	Definition      string `json:"definition"`
	TaxonomyVersion string `json:"taxonomy_version"`
	Active          bool   `json:"active"`
}

// Sense IDs are opaque UUIDs and survive label, definition and activity changes.
// The fields are flat so Definition remains the meaning text in both Go and JSON.
type Sense struct {
	ID                string `json:"id"`
	TopicID           int64  `json:"topic_id"`
	SenseSlug         string `json:"sense_slug"`
	DisplayLabel      string `json:"display_label"`
	Category          string `json:"category"`
	Definition        string `json:"definition"`
	TaxonomyVersion   string `json:"taxonomy_version"`
	Active            bool   `json:"active"`
	DefinitionVersion int64  `json:"definition_version"`
}

// Store uses the caller's database/sql pool. It never opens or closes a pool,
// loads configuration, migrates a database, or creates legacy topics.
type Store struct{ db *sql.DB }

func NewStore(db *sql.DB) *Store { return &Store{db: db} }
