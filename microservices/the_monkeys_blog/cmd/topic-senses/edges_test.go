package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strings"
	"testing"

	"github.com/the-monkeys/the_monkeys/config"
)

func TestArgumentsAndMappingVersionCannotEnableUnexpectedOperations(t *testing.T) {
	for _, args := range [][]string{{"--dsn", "SECRET"}, {"--mapping-version", "2"}, {"extra"}, {"--replicas", "1"}, {"--mapping", "--manifest", "file.json"}, {"--apply", "--mapping"}} {
		var out, diagnostics bytes.Buffer
		code := run(context.Background(), args, strings.NewReader(manifest(1)), &out, &diagnostics, offlineDeps(t))
		if code == 0 || out.Len() != 0 || strings.Contains(diagnostics.String(), "SECRET") {
			t.Fatalf("unsafe flags: code=%d diagnostics=%s", code, &diagnostics)
		}
	}
}
func TestMappingRequiresDedicatedConfiguredIndexAndValidBounds(t *testing.T) {
	for _, tc := range []struct {
		index, model string
		dims         int
		args         []string
	}{
		{"", "", 0, []string{"--mapping"}},
		{"the_monkeys_blogs", "pinned", 2, []string{"--mapping"}},
		{"the_monkeys_blogs_v3", "pinned", 2, []string{"--mapping"}},
		{"the_monkeys_blogs_", "pinned", 2, []string{"--mapping"}},
		{"topic-senses-v1", "pinned", 2, []string{"--mapping", "--shards", "0"}},
		{"topic-senses-v1", "pinned", 2, []string{"--mapping", "--replicas", "4"}},
	} {
		deps := offlineDeps(t)
		deps.loadConfig = func() (*config.Config, error) {
			cfg := &config.Config{}
			cfg.TopicSemantics.Index = tc.index
			cfg.TopicSemantics.ModelID = tc.model
			cfg.TopicSemantics.Dimensions = tc.dims
			return cfg, nil
		}
		var out, diagnostics bytes.Buffer
		if code := run(context.Background(), tc.args, strings.NewReader("not read"), &out, &diagnostics, deps); code == 0 || out.Len() != 0 {
			t.Fatalf("accepted invalid mapping: %d", code)
		}
	}
}
func TestManifestFileDryRunDoesNotLoadConfiguration(t *testing.T) {
	deps := offlineDeps(t)
	opened := 0
	deps.openManifest = func(path string) (io.ReadCloser, error) {
		opened++
		if path != "review.json" {
			t.Fatal("wrong manifest path")
		}
		return io.NopCloser(strings.NewReader(manifest(1))), nil
	}
	var out, diagnostics bytes.Buffer
	if code := run(context.Background(), []string{"--manifest", "review.json"}, strings.NewReader("not used"), &out, &diagnostics, deps); code != 0 || opened != 1 {
		t.Fatalf("file dryrun %d %s", code, &diagnostics)
	}
	var plan map[string]any
	if json.Unmarshal(out.Bytes(), &plan) != nil || plan["database_checked"] != false {
		t.Fatal("offline plan claimed live DB checks")
	}
}
func TestConfigurationAndConnectionErrorsNeverPrintCredentials(t *testing.T) {
	for _, stage := range []string{"configuration", "connection"} {
		deps := offlineDeps(t)
		deps.loadConfig = func() (*config.Config, error) {
			if stage == "configuration" {
				return nil, errors.New("SECRET credentials")
			}
			return &config.Config{}, nil
		}
		deps.openRegistry = func(*config.Config) (registrySession, error) { return nil, errors.New("SECRET DSN") }
		var out, diagnostics bytes.Buffer
		if code := run(context.Background(), []string{"--apply"}, strings.NewReader(manifest(1)), &out, &diagnostics, deps); code == 0 || out.Len() != 0 || strings.Contains(diagnostics.String(), "SECRET") {
			t.Fatalf("leaked connection/configuration failure %d", code)
		}
	}
}
func TestDatabaseURLPreservesCredentialsAndDefaultConnectionDeadline(t *testing.T) {
	database := config.Database{DBHost: "127.0.0.1", DBPort: 5432, DBName: "monkeys", DBUsername: "operator@name", DBPassword: "test-only@:/value"}
	dsn, err := databaseURL(database, "")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatal("invalid DSN URL")
	}
	password, _ := parsed.User.Password()
	if parsed.User.Username() != database.DBUsername || password != database.DBPassword || parsed.Query().Get("connect_timeout") != "5" || parsed.Query().Get("sslmode") != "require" {
		t.Fatal("DSN lost escaping or secure defaults")
	}
}
func TestManifestCountAndVersionOverflowFailOffline(t *testing.T) {
	for _, input := range []string{manifest(maxDefinitions + 1), strings.Replace(manifest(1), `"expected_version":0`, `"expected_version":9223372036854775808`, 1)} {
		var out, diagnostics bytes.Buffer
		if code := run(context.Background(), nil, strings.NewReader(input), &out, &diagnostics, offlineDeps(t)); code == 0 || out.Len() != 0 {
			t.Fatal("accepted oversized plan/version")
		}
	}
}
