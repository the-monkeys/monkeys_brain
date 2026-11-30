package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/the-monkeys/the_monkeys/common/topicregistry"
	"github.com/the-monkeys/the_monkeys/config"
)

func preflightDefinitionRows(version int64, d topicregistry.Definition) *sqlmock.Rows {
	return sqlmock.NewRows([]string{"definition_version", "display_label", "category", "definition", "taxonomy_version", "active"}).
		AddRow(version, d.DisplayLabel, d.Category, d.Definition, d.TaxonomyVersion, d.Active)
}
func storedSenseRows(id string, version int64, d topicregistry.Definition) *sqlmock.Rows {
	return sqlmock.NewRows([]string{"id", "topic_id", "sense_slug", "display_label", "category", "definition", "taxonomy_version", "active", "definition_version"}).
		AddRow(id, d.TopicID, d.SenseSlug, d.DisplayLabel, d.Category, d.Definition, d.TaxonomyVersion, d.Active, version)
}
func expectCurrentPreflight(mock sqlmock.Sqlmock, version int64, d topicregistry.Definition, commit bool) {
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT EXISTS").WithArgs(d.TopicID).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery("SELECT definition_version").WithArgs(d.TopicID, d.SenseSlug).WillReturnRows(preflightDefinitionRows(version, d))
	if commit {
		mock.ExpectCommit()
	} else {
		mock.ExpectRollback()
	}
}
func TestLostSuccessReceiptRetryReturnsOriginalRegistryIdentityAndVersion(t *testing.T) {
	for _, tc := range []struct {
		name              string
		expected, current int64
	}{
		{"lost-create", 0, 1}, {"lost-update", 2, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := validDefinition()
			id := "4888f4d5-162f-4b9c-965d-aab34366d9cb"
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			expectCurrentPreflight(mock, tc.current, d, true)
			mock.ExpectBegin()
			if tc.expected == 0 {
				mock.ExpectExec("INSERT INTO topic_senses").WithArgs(sqlmock.AnyArg(), d.TopicID, d.SenseSlug, d.DisplayLabel, d.Category, d.Definition, d.TaxonomyVersion, d.Active).WillReturnResult(sqlmock.NewResult(0, 0))
			}
			mock.ExpectQuery("SELECT id::text,topic_id").WithArgs(d.TopicID, d.SenseSlug).WillReturnRows(storedSenseRows(id, tc.current, d))
			// No UPDATE is expected: the real Store.Upsert must return its prior success.
			mock.ExpectCommit()
			mock.ExpectClose()
			deps := offlineDeps(t)
			deps.loadConfig = func() (*config.Config, error) { return &config.Config{}, nil }
			deps.openRegistry = func(*config.Config) (registrySession, error) { return &sqlRegistry{db: db}, nil }
			input, _ := json.Marshal(map[string]any{"definitions": []manifestEntry{{Definition: d, ExpectedVersion: tc.expected}}})
			var output, diagnostics bytes.Buffer
			code := run(context.Background(), []string{"--apply"}, bytes.NewReader(input), &output, &diagnostics, deps)
			if code != 0 {
				t.Fatalf("receipt retry failed: %d %s", code, &diagnostics)
			}
			var receipt struct {
				ID      string `json:"sense_id"`
				Version int64  `json:"definition_version"`
			}
			if json.Unmarshal(output.Bytes(), &receipt) != nil || receipt.ID != id || receipt.Version != tc.current {
				t.Fatalf("retry changed identity/version: %s", &output)
			}
			if err = mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestImmediateSuccessorRetryRequiresEveryPayloadFieldToMatch(t *testing.T) {
	for _, field := range []string{"display_label", "category", "definition", "taxonomy_version", "active"} {
		t.Run(field, func(t *testing.T) {
			wanted := validDefinition()
			current := wanted
			switch field {
			case "display_label":
				current.DisplayLabel = "Other label"
			case "category":
				current.Category = "Other category"
			case "definition":
				current.Definition = "Other definition"
			case "taxonomy_version":
				current.TaxonomyVersion = "v2"
			case "active":
				current.Active = false
			}
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			expectCurrentPreflight(mock, 3, current, false)
			err = (&sqlRegistry{db: db}).Preflight(context.Background(), wanted, 2)
			if !errors.Is(err, topicregistry.ErrConflict) {
				t.Fatalf("accepted unequal %s: %v", field, err)
			}
			if err = mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestOlderEquivalentRetryStillConflictsButCurrentVersionMayChangePayload(t *testing.T) {
	for _, tc := range []struct {
		name              string
		expected, current int64
		different, allow  bool
	}{
		{"older-equivalent", 1, 3, false, false},
		{"older-create", 0, 2, false, false},
		{"future-version", 4, 3, false, false},
		{"current-update", 3, 3, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wanted := validDefinition()
			current := wanted
			if tc.different {
				current.DisplayLabel = "Previous label"
			}
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			expectCurrentPreflight(mock, tc.current, current, tc.allow)
			err = (&sqlRegistry{db: db}).Preflight(context.Background(), wanted, tc.expected)
			if tc.allow && err != nil || !tc.allow && !errors.Is(err, topicregistry.ErrConflict) {
				t.Fatalf("wrong preflight: %v", err)
			}
			if err = mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestRetryPreflightStillDelegatesConcurrentVersionAndPayloadChecksToStore(t *testing.T) {
	for _, tc := range []struct {
		name      string
		version   int64
		different bool
	}{
		{"version-advanced-again", 4, false}, {"payload-changed", 3, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wanted := validDefinition()
			latest := wanted
			if tc.different {
				latest.DisplayLabel = "Concurrent edit"
			}
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			expectCurrentPreflight(mock, 3, wanted, true)
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT id::text,topic_id").WithArgs(wanted.TopicID, wanted.SenseSlug).WillReturnRows(storedSenseRows("4888f4d5-162f-4b9c-965d-aab34366d9cb", tc.version, latest))
			mock.ExpectRollback()
			mock.ExpectClose()
			deps := offlineDeps(t)
			deps.loadConfig = func() (*config.Config, error) { return &config.Config{}, nil }
			deps.openRegistry = func(*config.Config) (registrySession, error) { return &sqlRegistry{db: db}, nil }
			input, _ := json.Marshal(map[string]any{"definitions": []manifestEntry{{Definition: wanted, ExpectedVersion: 2}}})
			var output, diagnostics bytes.Buffer
			code := run(context.Background(), []string{"--apply"}, bytes.NewReader(input), &output, &diagnostics, deps)
			if code == 0 || output.Len() != 0 || !strings.Contains(diagnostics.String(), "version conflict") {
				t.Fatalf("store CAS bypass: %d %s", code, &diagnostics)
			}
			if err = mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
