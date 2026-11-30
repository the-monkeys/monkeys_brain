package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/the-monkeys/the_monkeys/common/topicregistry"
	"github.com/the-monkeys/the_monkeys/config"
)

func validDefinition() topicregistry.Definition {
	return topicregistry.Definition{TopicID: 17, SenseSlug: "ai-language-model", DisplayLabel: "AI language models", Category: "Technology", Definition: "Technical architecture, hosting and evaluation of language models.", TaxonomyVersion: "v1", Active: true}
}
func manifest(n int) string {
	definitions := make([]map[string]any, n)
	for i := range definitions {
		d := validDefinition()
		d.TopicID += int64(i)
		definitions[i] = map[string]any{"definition": d, "expected_version": 0}
	}
	raw, _ := json.Marshal(map[string]any{"definitions": definitions})
	return string(raw)
}

type fakeRegistry struct {
	preflights, applies, closes int
	err                         error
	definition                  topicregistry.Definition
	version                     int64
}

func (f *fakeRegistry) Preflight(_ context.Context, d topicregistry.Definition, v int64) error {
	f.preflights++
	return f.err
}
func (f *fakeRegistry) Apply(_ context.Context, d topicregistry.Definition, v int64) (topicregistry.Sense, error) {
	f.applies++
	f.definition = d
	f.version = v
	return topicregistry.Sense{ID: "immutable-id", TopicID: d.TopicID, SenseSlug: d.SenseSlug, DefinitionVersion: v + 1}, nil
}
func (f *fakeRegistry) Close() error { f.closes++; return nil }
func offlineDeps(t *testing.T) dependencies {
	t.Helper()
	return dependencies{
		loadConfig:   func() (*config.Config, error) { t.Fatal("offline command loaded configuration"); return nil, nil },
		openRegistry: func(*config.Config) (registrySession, error) { t.Fatal("offline command opened DB"); return nil, nil },
		openManifest: func(string) (io.ReadCloser, error) { t.Fatal("unexpected file access"); return nil, nil },
	}
}
func TestDefaultDryRunValidatesEntireManifestWithoutConfigOrDatabase(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run(context.Background(), nil, strings.NewReader(manifest(2)), &out, &errOut, offlineDeps(t))
	if code != 0 || errOut.Len() != 0 {
		t.Fatalf("code=%d err=%s", code, &errOut)
	}
	var plan struct {
		Mode            string
		DatabaseChecked bool
		Definitions     []manifestEntry
	}
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Mode != "dry-run" || plan.DatabaseChecked || len(plan.Definitions) != 2 {
		t.Fatalf("bad offline plan %s", &out)
	}
}
func TestApplyRejectsMultipleDefinitionsBeforeConfigOrDB(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"--apply"}, strings.NewReader(manifest(2)), &out, &errOut, offlineDeps(t)); code == 0 || out.Len() != 0 {
		t.Fatalf("batch apply accepted %d %s", code, &out)
	}
}
func TestManifestRejectsUnknownDuplicateTrailingNullAndBounds(t *testing.T) {
	good := manifest(1)
	cases := map[string]string{
		"unknown":              strings.TrimSuffix(good, "}") + `,"password":"SECRET"}`,
		"duplicate-root":       `{"definitions":[],"definitions":[]}`,
		"duplicate-row":        strings.Replace(good, `"expected_version":0`, `"expected_version":0,"expected_version":0`, 1),
		"duplicate-definition": strings.Replace(good, `"topic_id":17`, `"topic_id":17,"topic_id":18`, 1),
		"unknown-definition":   strings.Replace(good, `"topic_id":17`, `"topic_id":17,"extra":true`, 1),
		"trailing":             good + " {}",
		"null-active":          strings.Replace(good, `"active":true`, `"active":null`, 1),
		"missing-active":       strings.Replace(good, `,"active":true`, "", 1),
		"null-version":         strings.Replace(good, `"expected_version":0`, `"expected_version":null`, 1),
		"negative-version":     strings.Replace(good, `"expected_version":0`, `"expected_version":-1`, 1),
		"fractional-version":   strings.Replace(good, `"expected_version":0`, `"expected_version":0.5`, 1),
		"invalid-topic":        strings.Replace(good, `"topic_id":17`, `"topic_id":0`, 1),
		"definition-bytes":     strings.Replace(good, "Technical architecture, hosting and evaluation of language models.", strings.Repeat("界", 1366), 1),
		"wrong-case":           strings.Replace(good, `"definitions"`, `"Definitions"`, 1),
		"oversize":             strings.Repeat(" ", maxManifestBytes+1),
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			if code := run(context.Background(), nil, strings.NewReader(input), &out, &errOut, offlineDeps(t)); code == 0 || out.Len() != 0 || strings.Contains(errOut.String(), "SECRET") {
				t.Fatalf("accepted/leaked malformed manifest: %d %s %s", code, &out, &errOut)
			}
		})
	}
}
func TestManifestRejectsDuplicateIdentitiesAndInvalidLaterItemBeforePlan(t *testing.T) {
	raw := manifest(2)
	raw = strings.Replace(raw, `"topic_id":18`, `"topic_id":17`, 1)
	for _, input := range []string{raw, strings.Replace(manifest(2), `"topic_id":18`, `"topic_id":-1`, 1)} {
		var out, errOut bytes.Buffer
		if code := run(context.Background(), nil, strings.NewReader(input), &out, &errOut, offlineDeps(t)); code == 0 || out.Len() != 0 {
			t.Fatalf("partial validation: %d %s", code, &out)
		}
	}
}
func TestApplyPreflightsThenUsesSingleRegistryCASAndPreservesIdentity(t *testing.T) {
	registry := &fakeRegistry{}
	deps := offlineDeps(t)
	deps.loadConfig = func() (*config.Config, error) { return &config.Config{}, nil }
	deps.openRegistry = func(*config.Config) (registrySession, error) { return registry, nil }
	input := strings.Replace(manifest(1), `"expected_version":0`, `"expected_version":2`, 1)
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"--apply"}, strings.NewReader(input), &out, &errOut, deps)
	if code != 0 || registry.preflights != 1 || registry.applies != 1 || registry.closes != 1 || registry.version != 2 || registry.definition != validDefinition() {
		t.Fatalf("apply altered contract: %d %+v %s", code, registry, &errOut)
	}
	if !strings.Contains(out.String(), "immutable-id") || !strings.Contains(out.String(), "3") {
		t.Fatalf("missing committed identity/version: %s", &out)
	}
}
func TestPreflightConflictPreventsWriteAndSanitizesErrors(t *testing.T) {
	registry := &fakeRegistry{err: errors.New("SECRET database credentials")}
	deps := offlineDeps(t)
	deps.loadConfig = func() (*config.Config, error) { return &config.Config{}, nil }
	deps.openRegistry = func(*config.Config) (registrySession, error) { return registry, nil }
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"--apply"}, strings.NewReader(manifest(1)), &out, &errOut, deps); code == 0 || registry.applies != 0 || registry.closes != 1 || strings.Contains(errOut.String(), "SECRET") {
		t.Fatalf("failed preflight wrote/leaked: %d %+v %s", code, registry, &errOut)
	}
}
func TestMappingOnlyHasPinnedMetadataAndNoDBOrManifestCalls(t *testing.T) {
	deps := offlineDeps(t)
	deps.loadConfig = func() (*config.Config, error) {
		cfg := &config.Config{}
		cfg.TopicSemantics.Index = "topic-senses-v1"
		cfg.TopicSemantics.ModelID = "pinned-model"
		cfg.TopicSemantics.Dimensions = 384
		return cfg, nil
	}
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"--mapping"}, strings.NewReader("not read"), &out, &errOut, deps)
	if code != 0 {
		t.Fatalf("%d %s", code, &errOut)
	}
	var mapping struct {
		Mappings struct {
			Meta struct {
				Model   string `json:"model_id"`
				Dims    int    `json:"dimensions"`
				Version int    `json:"mapping_version"`
			} `json:"_meta"`
		}
	}
	if err := json.Unmarshal(out.Bytes(), &mapping); err != nil {
		t.Fatal(err)
	}
	if mapping.Mappings.Meta.Model != "pinned-model" || mapping.Mappings.Meta.Dims != 384 || mapping.Mappings.Meta.Version != 1 {
		t.Fatalf("mapping pin/version lost: %s", &out)
	}
	out.Reset()
	errOut.Reset()
	if code = run(context.Background(), []string{"--mapping", "--apply"}, strings.NewReader(""), &out, &errOut, offlineDeps(t)); code == 0 {
		t.Fatal("mapping allowed write flag")
	}
}
func TestDatabaseURLDefaultsToRequireAndExplicitLocalDisable(t *testing.T) {
	db := config.Database{DBHost: "127.0.0.1", DBPort: 5432, DBName: "monkeys", DBUsername: "operator", DBPassword: "SECRET@:/quoted"}
	dsn, err := databaseURL(db, "")
	if err != nil || !strings.Contains(dsn, "sslmode=require") || strings.Contains(dsn, "SECRET@:/quoted") {
		t.Fatalf("unsafe DSN: %v", err)
	}
	if _, err = databaseURL(db, "disable"); err != nil {
		t.Fatal(err)
	}
	db.DBHost = "production.example"
	if _, err = databaseURL(db, "disable"); err == nil {
		t.Fatal("disabled TLS on non-loopback DB")
	}
	for _, mode := range []string{"prefer", "allow", "invalid"} {
		if _, err = databaseURL(db, mode); err == nil {
			t.Fatalf("unsupported SSL mode %s", mode)
		}
	}
}
func TestSQLPreflightChecksTopicAndExactCurrentVersionWithoutWriting(t *testing.T) {
	for _, tc := range []struct {
		name              string
		exists            bool
		current, expected int64
		wantErr           bool
	}{
		{"create", true, 0, 0, false}, {"update", true, 2, 2, false}, {"lost-create-receipt", true, 1, 0, false}, {"lost-update-receipt", true, 3, 2, false}, {"stale-older", true, 3, 1, true}, {"missing-topic", false, 0, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT EXISTS").WithArgs(int64(17)).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(tc.exists))
			if tc.exists {
				q := mock.ExpectQuery("SELECT definition_version").WithArgs(int64(17), "ai-language-model")
				if tc.current == 0 {
					q.WillReturnError(sql.ErrNoRows)
				} else {
					q.WillReturnRows(preflightDefinitionRows(tc.current, validDefinition()))
				}
			}
			if tc.wantErr {
				mock.ExpectRollback()
			} else {
				mock.ExpectCommit()
			}
			session := &sqlRegistry{db: db}
			err = session.Preflight(context.Background(), validDefinition(), tc.expected)
			if (err != nil) != tc.wantErr {
				t.Fatalf("wrong preflight: %v", err)
			}
			if err = mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
