package localembeddings

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/the-monkeys/the_monkeys/common/topicvectors"
)

type vectorReplayDoer func(*http.Request) (*http.Response, error)

func (f vectorReplayDoer) Do(r *http.Request) (*http.Response, error) { return f(r) }

func TestNativeAdapterParsesActualDisposableCLIResults(t *testing.T) {
	if os.Getenv("MONKEYS_REPLAY_LOCAL_VECTOR_RESULTS") != "1" {
		t.Skip("explicit captured local CLI result opt-in required")
	}
	artifacts := filepath.Join("..", "..", "local", "semantic-topic-model-20261130", "artifacts")
	var fixture struct {
		Alias, Backing, Model string
		Documents             []struct {
			ID         string
			Definition topicvectors.Definition
		}
		Queries []struct {
			Name, ExpectedFirst string
			Vector              []float64
			Allowed             []string
		}
	}
	raw, err := os.ReadFile(filepath.Join(artifacts, "disposable-vector-fixture.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(artifacts, "disposable-es")
	var report struct {
		Passed     bool
		Cleanup    bool `json:"cleanup_index_removed"`
		Operations []struct {
			Step         string
			ResponseFile string `json:"response_file"`
		} `json:"operations"`
	}
	raw, err = os.ReadFile(filepath.Join(root, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	if json.Unmarshal(raw, &report) != nil || !report.Passed || !report.Cleanup {
		t.Fatal("actual CLI run was not successful and cleaned up")
	}
	mapping, err := os.ReadFile(filepath.Join(root, "actual-mapping.json"))
	if err != nil {
		t.Fatal(err)
	}
	response := func(status int, raw []byte) *http.Response {
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(string(raw)))}
	}
	mappingDoer := vectorReplayDoer(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.URL.Path != "/"+fixture.Alias+"/_mapping" {
			t.Fatal("unexpected mapping request")
		}
		return response(200, mapping), nil
	})
	index, _ := topicvectors.New(fixture.Alias, fixture.Model, 384, mappingDoer)
	if err = index.Validate(context.Background()); err != nil {
		t.Fatalf("actual ES mapping rejected by native adapter: %v", err)
	}
	wrong, _ := topicvectors.New(fixture.Alias, fixture.Model+"+wrong", 384, mappingDoer)
	if err = wrong.Validate(context.Background()); !errors.Is(err, topicvectors.ErrMapping) {
		t.Fatal("wrong model mapping accepted")
	}
	wrong, _ = topicvectors.New(fixture.Alias, fixture.Model, 383, mappingDoer)
	if err = wrong.Validate(context.Background()); !errors.Is(err, topicvectors.ErrMapping) {
		t.Fatal("wrong dimension mapping accepted")
	}
	for _, query := range fixture.Queries {
		raw, err := os.ReadFile(filepath.Join(root, query.Name+".response.json"))
		if err != nil {
			t.Fatal(err)
		}
		queryDoer := vectorReplayDoer(func(r *http.Request) (*http.Response, error) {
			if r.Method != http.MethodPost || r.URL.Path != "/"+fixture.Alias+"/_search" {
				t.Fatal("unexpected native search request")
			}
			return response(200, raw), nil
		})
		index, _ = topicvectors.New(fixture.Alias, fixture.Model, 384, queryDoer)
		k := 2
		if query.Name == "allowed_id_filter" {
			k = 1
		}
		hits, err := index.Nearest(context.Background(), 41, query.Allowed, query.Vector, k)
		if err != nil || len(hits) == 0 {
			t.Fatalf("%s actual ES response rejected: %v", query.Name, err)
		}
		if topicvectors.DocumentID(hits[0].Definition, fixture.Model) != query.ExpectedFirst {
			t.Fatalf("%s unexpected native first hit", query.Name)
		}
	}
	var actualDocument []byte
	for _, op := range report.Operations {
		if op.Step == "get" {
			actualDocument, err = os.ReadFile(filepath.Join(root, op.ResponseFile))
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(actualDocument) == 0 {
		t.Fatal("actual replay GET evidence missing")
	}
	calls := 0
	replayDoer := vectorReplayDoer(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			if r.Method != http.MethodPut || r.URL.Query().Get("require_alias") != "true" || r.URL.Query().Get("refresh") != "wait_for" {
				t.Fatal("native put lost write-alias/refresh guard")
			}
			return response(409, []byte("{}")), nil
		}
		if calls != 2 || r.Method != http.MethodGet {
			t.Fatal("unexpected retry/mutation after conflict")
		}
		return response(200, actualDocument), nil
	})
	index, _ = topicvectors.New(fixture.Alias, fixture.Model, 384, replayDoer)
	if err = index.Put(context.Background(), fixture.Documents[0].Definition); err != nil || calls != 2 {
		t.Fatalf("native immutable replay rejected actual document: %v", err)
	}
	calls = 0
	denied := vectorReplayDoer(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != http.MethodPut || r.URL.Query().Get("require_alias") != "true" {
			t.Fatal("unguarded write")
		}
		return response(404, []byte("{}")), nil
	})
	index, _ = topicvectors.New(fixture.Alias, fixture.Model, 384, denied)
	if err = index.Put(context.Background(), fixture.Documents[0].Definition); !errors.Is(err, topicvectors.ErrUnavailable) || calls != 1 {
		t.Fatalf("native put retried/created a missing alias: %v calls=%d", err, calls)
	}
}
