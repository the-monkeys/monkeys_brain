package topicenrichment_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/the-monkeys/the_monkeys/common/topicregistry"
	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
	"github.com/the-monkeys/the_monkeys/common/topicvectors"
	"github.com/the-monkeys/the_monkeys/config"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_blog/internal/database"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_blog/internal/topicenrichment"
	"go.uber.org/zap"
)

// Explicitly opt-in. The harness owns fresh containers; this test refuses non-
// loopback origins, existing article indices and a non-fixture database/cluster.
func TestEnabledWorkerWithContainerModel(t *testing.T) {
	path := os.Getenv("MONKEYS_MODEL_CONTAINER_FIXTURE")
	if path == "" {
		t.Skip("requires an explicitly created disposable container fixture")
	}
	var fixture struct{ ESURL, ModelURL, PGDSN, ModelID string }
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &fixture) != nil {
		t.Fatal("invalid disposable fixture")
	}
	for _, origin := range []string{fixture.ESURL, fixture.ModelURL} {
		u, err := url.Parse(origin)
		if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.Path != "" || u.User != nil {
			t.Fatal("fixture must use explicit loopback origins")
		}
	}
	pg, err := url.Parse(fixture.PGDSN)
	if err != nil || pg.Scheme != "postgres" || pg.Hostname() != "127.0.0.1" || pg.Path != "/monkeys_semantic_container_test" || pg.User == nil {
		t.Fatal("fixture database is not scoped")
	}
	client := &http.Client{Timeout: 10 * time.Second}
	request := func(method, path string, body []byte) (int, []byte) {
		t.Helper()
		req, err := http.NewRequest(method, fixture.ESURL+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		if err != nil {
			t.Fatalf("fixture Elasticsearch unavailable: %T: %v", err, err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, data
	}
	status, raw := request("GET", "/", nil)
	var cluster struct {
		Name string `json:"cluster_name"`
	}
	if status != 200 || json.Unmarshal(raw, &cluster) != nil || !strings.HasPrefix(cluster.Name, "monkeys-model-verify-") {
		t.Fatal("Elasticsearch cluster is not a disposable model fixture")
	}
	if status, _ := request("HEAD", "/the_monkeys_blogs", nil); status != 404 {
		t.Fatal("refusing an existing article index")
	}
	db, err := sql.Open("postgres", fixture.PGDSN)
	if err != nil {
		t.Fatal("fixture database unavailable")
	}
	defer db.Close()
	var existing sql.NullString
	if db.QueryRow("SELECT to_regclass('public.topics')::text").Scan(&existing) != nil || existing.Valid {
		t.Fatal("refusing a database with existing topics")
	}
	if _, err := db.Exec("CREATE TABLE topics(id INTEGER PRIMARY KEY, description TEXT NOT NULL, category TEXT NOT NULL); INSERT INTO topics VALUES(1,'model','General')"); err != nil {
		t.Fatal(err)
	}
	migration, err := os.ReadFile("../../../../schema/000026_topic_senses.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(migration)); err != nil {
		t.Fatal(err)
	}
	registry := topicregistry.NewStore(db)
	for _, definition := range []topicregistry.Definition{
		{TopicID: 1, SenseSlug: "neural-models", DisplayLabel: "Neural network models", Category: "Technology", Definition: "A neural network model learns from training data using machine learning.", TaxonomyVersion: "container-test-v1", Active: true},
		{TopicID: 1, SenseSlug: "fashion-models", DisplayLabel: "Fashion models", Category: "Fashion", Definition: "A fashion model walks on the runway wearing designer clothing.", TaxonomyVersion: "container-test-v1", Active: true},
	} {
		if _, err := registry.Upsert(context.Background(), definition, 0); err != nil {
			t.Fatal(err)
		}
	}
	// Scope vector requests to this fixture's actual ES storage transport.
	storage, err := database.NewElasticsearchClient(fixture.ESURL, "", "", zap.NewNop().Sugar())
	if err != nil {
		t.Fatal(err)
	}
	source := storage.(database.TopicSemanticStorage)
	index, err := topicvectors.New("monkeys-container-definitions", fixture.ModelID, 384, source.TopicSemanticTransport())
	if err != nil || index.Create(context.Background(), 1, 0) != nil {
		t.Fatal("fixture definition index creation failed")
	}
	if status, _ := request("PUT", "/the_monkeys_blogs", []byte(`{"mappings":{"properties":{"blog_id":{"type":"keyword"},"is_draft":{"type":"boolean"}}}}`)); status != 200 {
		t.Fatal("fixture article index creation failed")
	}
	articles := map[string]map[string]any{}
	for _, item := range []struct {
		id, title, summary string
		private            bool
	}{
		{"container-ai", "Training neural network models", "A neural network model learns from training data using machine learning.", false},
		{"container-fashion", "Fashion models on the runway", "A fashion model walks on the runway wearing designer clothing.", false},
		{"container-unclear", "Unspecified model", "No further context is available.", false},
		{"container-private", "Private model notes", "Private authored text must remain untouched.", true},
		{"container-restricted", "Restricted model notes", "Restricted authored text must remain untouched.", false},
	} {
		article := map[string]any{"blog_id": item.id, "is_draft": false, "is_private": item.private, "is_nsfw": false, "audience": "public", "tags": []string{"model"}, "owner_account_id": "elena-martinez", "blog": map[string]any{"blocks": []any{map[string]any{"type": "header", "data": map[string]any{"text": item.title, "level": 1}}, map[string]any{"type": "paragraph", "data": map[string]any{"text": item.summary}}, map[string]any{"type": "future-custom-block", "data": map[string]any{"keep": true}}}}}
		data, _ := json.Marshal(article)
		// Normalize fixtures exactly as the JSON storage adapter will read them.
		if json.Unmarshal(data, &article) != nil {
			t.Fatal("fixture normalization failed")
		}
		articles[item.id] = article
		if status, _ := request("PUT", "/the_monkeys_blogs/_doc/"+item.id+"?refresh=wait_for", data); status != 201 {
			t.Fatal("fixture article creation failed")
		}
	}
	public := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/api/v2/blog/")
		if id == "container-restricted" || articles[id] == nil {
			w.WriteHeader(403)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(articles[id])
	}))
	defer public.Close()
	password, _ := pg.User.Password()
	port, _ := strconv.Atoi(pg.Port())
	key := "synthetic-container-integration-signing-key-not-for-production"
	t.Setenv("TOPIC_SEMANTICS_SIGNING_KEY", key)
	cfg := &config.Config{Postgresql: config.Postgresql{PrimaryDB: config.Database{DBHost: pg.Hostname(), DBPort: port, DBName: "monkeys_semantic_container_test", DBUsername: pg.User.Username(), DBPassword: password}}, TopicSemantics: config.TopicSemantics{Enabled: true, PublicAPIURL: public.URL + "/api/v2", EmbeddingBaseURL: fixture.ModelURL, SigningKey: key, DBSSLMode: "disable", Index: "monkeys-container-definitions", InferenceEndpoint: "monkeys-topic-minilm-v1", ModelID: fixture.ModelID, Dimensions: 384, MinSimilarity: .35, MinMargin: .08, IntervalSeconds: 30, BatchSize: 25}}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	stop, err := topicenrichment.Start(ctx, cfg, source, zap.NewNop().Sugar())
	if err != nil {
		t.Fatal("enabled worker start failed")
	}
	defer stop()
	for {
		ai, err := source.TopicSemanticSourceByID(ctx, "container-ai")
		fashion, fashionErr := source.TopicSemanticSourceByID(ctx, "container-fashion")
		unclear, unclearErr := source.TopicSemanticSourceByID(ctx, "container-unclear")
		if err == nil && fashionErr == nil && unclearErr == nil && ai.Projection != nil && fashion.Projection != nil && unclear.Projection != nil {
			if len(ai.Projection.Senses) != 1 || ai.Projection.Senses[0].Slug != "neural-models" || len(fashion.Projection.Senses) != 1 || fashion.Projection.Senses[0].Slug != "fashion-models" || len(unclear.Projection.Senses) != 0 {
				t.Fatal("clear meanings/abstention did not match")
			}
			if !topicsemantics.VerifyProjection(ai.ID, *ai.Projection, []byte(key)) {
				t.Fatal("projection signature invalid")
			}
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("enabled worker did not produce expected projections")
		case <-time.After(time.Second):
		}
	}
	stop()
	for id, original := range articles {
		status, raw := request("GET", "/the_monkeys_blogs/_doc/"+id, nil)
		var result struct {
			Source map[string]any `json:"_source"`
		}
		if status != 200 || json.Unmarshal(raw, &result) != nil {
			t.Fatal("fixture readback failed")
		}
		if id == "container-private" || id == "container-restricted" {
			if _, exists := result.Source["topic_semantics"]; exists {
				t.Fatal("restricted/private source classified")
			}
		}
		delete(result.Source, "topic_semantics")
		if !reflect.DeepEqual(result.Source, original) {
			t.Fatal("authored content, tags or ownership changed")
		}
	}
	var label, category string
	if db.QueryRow("SELECT description,category FROM topics WHERE id=1").Scan(&label, &category) != nil || label != "model" || category != "General" {
		t.Fatal("legacy topic changed")
	}
	t.Log("enabled worker: real PostgreSQL, Elasticsearch and container model; two clear meanings, abstention, signed projections and source preservation verified; public gateway is a fixture")
}
