// topic-senses is an operator-only, offline-by-default definition management CLI.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/the-monkeys/the_monkeys/common/topicregistry"
	"github.com/the-monkeys/the_monkeys/common/topicvectors"
	"github.com/the-monkeys/the_monkeys/config"
)

type registrySession interface {
	Preflight(context.Context, topicregistry.Definition, int64) error
	Apply(context.Context, topicregistry.Definition, int64) (topicregistry.Sense, error)
	Close() error
}
type dependencies struct {
	loadConfig   func() (*config.Config, error)
	openRegistry func(*config.Config) (registrySession, error)
	openManifest func(string) (io.ReadCloser, error)
}
type manifestEntry struct {
	Definition      topicregistry.Definition `json:"definition"`
	ExpectedVersion int64                    `json:"expected_version"`
}
type options struct {
	manifest         string
	apply, mapping   bool
	shards, replicas int
}

func parseOptions(args []string) (options, error) {
	var o options
	flags := flag.NewFlagSet("topic-senses", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&o.manifest, "manifest", "-", "JSON manifest file, or - for stdin")
	flags.BoolVar(&o.apply, "apply", false, "apply exactly one definition")
	flags.BoolVar(&o.mapping, "mapping", false, "print configured mapping only")
	flags.IntVar(&o.shards, "shards", 1, "mapping shards")
	flags.IntVar(&o.replicas, "replicas", 1, "mapping replicas")
	if err := flags.Parse(args); err != nil {
		return o, err
	}
	if flags.NArg() != 0 || o.manifest == "" || o.apply && o.mapping || o.mapping && o.manifest != "-" {
		return o, errors.New("invalid flags")
	}
	badMappingFlag := false
	flags.Visit(func(f *flag.Flag) {
		if !o.mapping && (f.Name == "shards" || f.Name == "replicas") {
			badMappingFlag = true
		}
	})
	if badMappingFlag {
		return o, errors.New("mapping flags require mapping mode")
	}
	return o, nil
}
func run(ctx context.Context, args []string, input io.Reader, output, diagnostics io.Writer, deps dependencies) int {
	o, err := parseOptions(args)
	if errors.Is(err, flag.ErrHelp) {
		_, err = fmt.Fprintln(output, "topic-senses [--manifest file|-] [--apply]\ntopic-senses --mapping [--shards 1] [--replicas 1]\nDefault: offline dry run. Apply accepts exactly one definition.")
		if err != nil {
			return 1
		}
		return 0
	}
	fail := func(code int, message string) int {
		_, _ = fmt.Fprintln(diagnostics, "topic-senses: "+message)
		return code
	}
	if err != nil {
		return fail(2, "invalid arguments")
	}
	if err := ctx.Err(); err != nil {
		return fail(1, "operation canceled")
	}
	if o.mapping {
		cfg, err := deps.loadConfig()
		if err != nil || cfg == nil {
			return fail(1, "configuration unavailable")
		}
		semantics := cfg.TopicSemantics
		// Never print a create mapping targeting the article alias or its known physical family.
		if semantics.Index == "the_monkeys_blogs" || strings.HasPrefix(semantics.Index, "the_monkeys_blogs_") {
			return fail(2, "mapping requires a dedicated topic definition index")
		}
		index, err := topicvectors.New(semantics.Index, semantics.ModelID, semantics.Dimensions, mappingOnlyDoer{})
		if err != nil {
			return fail(2, "mapping requires configured index, model ID and dimensions")
		}
		body, err := index.Mapping(o.shards, o.replicas)
		if err != nil {
			return fail(2, "invalid mapping bounds")
		}
		if _, err = fmt.Fprintln(output, string(body)); err != nil {
			return fail(1, "output unavailable")
		}
		return 0
	}
	reader := input
	if o.manifest != "-" {
		file, err := deps.openManifest(o.manifest)
		if err != nil {
			return fail(1, "manifest unavailable")
		}
		defer file.Close()
		reader = file
	}
	entries, err := readManifest(reader)
	if err != nil {
		return fail(2, "invalid manifest")
	}
	if !o.apply {
		plan := struct {
			Mode            string          `json:"mode"`
			DatabaseChecked bool            `json:"database_checked"`
			Definitions     []manifestEntry `json:"definitions"`
		}{"dry-run", false, entries}
		encoder := json.NewEncoder(output)
		encoder.SetIndent("", "  ")
		if encoder.Encode(plan) != nil {
			return fail(1, "output unavailable")
		}
		return 0
	}
	if len(entries) != 1 {
		return fail(2, "apply requires exactly one definition; multiple definitions are plan-only")
	}
	cfg, err := deps.loadConfig()
	if err != nil || cfg == nil {
		return fail(1, "configuration unavailable")
	}
	session, err := deps.openRegistry(cfg)
	if err != nil || session == nil {
		return fail(1, "registry unavailable")
	}
	defer session.Close()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	entry := entries[0]
	if err = session.Preflight(ctx, entry.Definition, entry.ExpectedVersion); err != nil {
		if errors.Is(err, topicregistry.ErrConflict) {
			return fail(1, "definition version conflict")
		}
		if errors.Is(err, topicregistry.ErrNotFound) {
			return fail(1, "legacy topic not found")
		}
		return fail(1, "registry preflight failed")
	}
	applied, err := session.Apply(ctx, entry.Definition, entry.ExpectedVersion)
	if err != nil {
		if errors.Is(err, topicregistry.ErrConflict) {
			return fail(1, "definition version conflict")
		}
		return fail(1, "registry apply failed")
	}
	receipt := struct {
		Mode    string `json:"mode"`
		SenseID string `json:"sense_id"`
		TopicID int64  `json:"topic_id"`
		Slug    string `json:"sense_slug"`
		Version int64  `json:"definition_version"`
	}{"applied", applied.ID, applied.TopicID, applied.SenseSlug, applied.DefinitionVersion}
	if json.NewEncoder(output).Encode(receipt) != nil {
		return fail(1, "committed; output unavailable; inspect registry before retry")
	}
	return 0
}

// Mapping needs a non-nil Doer for validation, but must never perform HTTP.
type mappingOnlyDoer struct{}

func (mappingOnlyDoer) Do(*http.Request) (*http.Response, error) {
	return nil, topicvectors.ErrUnavailable
}

func loadRootConfig() (*config.Config, error) {
	// Installed images contain binaries, not a source checkout. This explicit
	// mode uses the same environment loader as the application; the default
	// developer command still discovers and loads the repository root .env.
	if mode := os.Getenv("TOPIC_SENSES_CONFIG_MODE"); mode != "" {
		if mode != "environment" {
			return nil, errors.New("invalid topic-senses configuration mode")
		}
		return config.GetConfig()
	}
	current, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	root := current
	for {
		if info, err := os.Stat(filepath.Join(root, "go.mod")); err == nil && !info.IsDir() {
			if _, err = os.Stat(filepath.Join(root, "config", "config.go")); err == nil {
				break
			}
		}
		parent := filepath.Dir(root)
		if parent == root {
			return nil, errors.New("repository root not found")
		}
		root = parent
	}
	// The shared loader loads root .env. This short-lived CLI has no concurrent
	// work and does not configure a logger or print the returned configuration.
	if err = os.Chdir(root); err != nil {
		return nil, err
	}
	defer os.Chdir(current)
	return config.GetConfig()
}
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	code := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr, dependencies{
		loadConfig: loadRootConfig, openRegistry: openSQLRegistry,
		openManifest: func(path string) (io.ReadCloser, error) { return os.Open(path) },
	})
	os.Exit(code)
}
