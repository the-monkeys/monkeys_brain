package database

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/elastic/go-elasticsearch/v8"
	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
	"go.uber.org/zap"
)

func semanticFixtureSource() map[string]any {
	var source map[string]any
	_ = json.Unmarshal([]byte(`{"blog_id":"post1","is_draft":false,"tags":["Graph theory","go"],"blog":{"blocks":[{"type":"header","data":{"level":1,"text":"Authored graph title"}},{"type":"paragraph","data":{"text":"Original first paragraph"}},{"type":"paragraph","data":{"text":"Second paragraph matters"}},{"type":"future-custom-block","data":{"unknown":{"large":123456789,"keep":true}}}]}}`), &source)
	return source
}

const semanticFixtureSigningKey = "local-test-only-provenance-key-0001"

func signedSemanticFixture(p TopicSemanticProjection) TopicSemanticProjection {
	signed, err := topicsemantics.SignProjection("post1", p, []byte(semanticFixtureSigningKey))
	if err != nil {
		panic("invalid local semantic signing fixture")
	}
	return signed
}
func semanticProjection(revision string) TopicSemanticProjection {
	return signedSemanticFixture(TopicSemanticProjection{SourceRevision: revision, ModelID: "fixture-model-v1", RegistryRevision: "fixture-registry-v1", Senses: []TopicSense{{ID: "opaque-sense-1", Slug: "graph-theory", Label: "Graph theory", Category: "Mathematics", TopicID: 41, TopicLabel: "Graphs"}}})
}
func semanticStorage(t *testing.T, handler http.HandlerFunc) *elasticsearchStorage {
	t.Helper()
	t.Setenv(topicSemanticSigningEnv, semanticFixtureSigningKey)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/_field_caps") {
			w.Write([]byte(`{"fields":{"blog_id":{"keyword":{"aggregatable":true,"searchable":true}},"tags":{"keyword":{"aggregatable":true,"searchable":true}}}}`))
			return
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	client, err := elasticsearch.NewClient(elasticsearch.Config{Addresses: []string{server.URL}, DisableRetry: true})
	if err != nil {
		t.Fatal(err)
	}
	return &elasticsearchStorage{client: client, log: zap.NewNop().Sugar()}
}

func TestTopicSemanticListUsesMappedIDField(t *testing.T) {
	for _, field := range []string{"blog_id", "blog_id.keyword"} {
		for _, offset := range []int{0, 10000} {
			t.Run(fmt.Sprintf("%s/offset%d", field, offset), func(t *testing.T) {
				caps, searches, clears := 0, 0, 0
				es := scopeStorage(t, func(r *http.Request) (*http.Response, error) {
					switch {
					case strings.HasSuffix(r.URL.Path, "/_field_caps"):
						caps++
						return scopeResponse(200, fmt.Sprintf(`{"fields":{%q:{"keyword":{"aggregatable":true,"searchable":true}},"tags":{"keyword":{"aggregatable":true,"searchable":true}}}}`, field)), nil
					case r.Method == http.MethodDelete && r.URL.Path == "/_search/scroll":
						clears++
						return scopeResponse(200, `{"succeeded":true}`), nil
					case strings.HasSuffix(r.URL.Path, "/_search"):
						searches++
						var query map[string]any
						if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
							t.Fatal(err)
						}
						want := []any{map[string]any{field: "asc"}, map[string]any{"_doc": "asc"}}
						if !reflect.DeepEqual(query["sort"], want) {
							t.Errorf("sort=%v; want mapped keyword field %v", query["sort"], want)
							return scopeResponse(400, `{"error":"Fielddata is disabled on [blog_id]"}`), nil
						}
						if offset == 0 {
							body, _ := json.Marshal(map[string]any{"timed_out": false, "_shards": map[string]any{"failed": 0}, "hits": map[string]any{"total": 1, "hits": []any{map[string]any{"_id": "post1", "_seq_no": 7, "_primary_term": 3, "sort": []any{"post1", 0}, "_source": semanticFixtureSource()}}}})
							return scopeResponse(200, string(body)), nil
						}
						return scopeResponse(200, `{"timed_out":false,"_shards":{"failed":0},"_scroll_id":"own-empty-scroll","hits":{"total":0,"hits":[]}}`), nil
					default:
						t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
						return nil, nil
					}
				})
				rows, total, err := es.ListTopicSemanticSources(context.Background(), 1, offset)
				if err != nil || caps != 1 || searches != 1 {
					t.Fatalf("mapped list: caps=%d searches=%d err=%v", caps, searches, err)
				}
				if offset == 0 && (total != 1 || len(rows) != 1 || rows[0].ID != "post1" || !rows[0].PublicEligible) {
					t.Fatal("mapped list lost its eligible source")
				}
				if offset != 0 && (total != 0 || len(rows) != 0 || clears != 1) {
					t.Fatal("empty deep page was not completed and cleaned up")
				}
			})
		}
	}
	t.Run("mapping unavailable", func(t *testing.T) {
		es := scopeStorage(t, func(r *http.Request) (*http.Response, error) {
			if !strings.HasSuffix(r.URL.Path, "/_field_caps") {
				t.Error("searched without resolving a safe keyword field")
			}
			return scopeResponse(503, `{"error":"private upstream details"}`), nil
		})
		if _, _, err := es.ListTopicSemanticSources(context.Background(), 1, 0); !errors.Is(err, ErrTopicSemanticUnavailable) {
			t.Fatalf("mapping failure did not fail closed: %v", err)
		}
	})
}
func semanticGetResponse(w http.ResponseWriter, id string, source map[string]any) {
	_ = json.NewEncoder(w).Encode(map[string]any{"found": true, "_id": id, "_seq_no": 7, "_primary_term": 3, "_source": source})
}
func TestTopicSemanticRevisionAndMetadata(t *testing.T) {
	source := semanticFixtureSource()
	es := semanticStorage(t, func(w http.ResponseWriter, r *http.Request) { semanticGetResponse(w, "post1", source) })
	first, err := es.TopicSemanticSourceByID(context.Background(), "post1")
	if err != nil || !first.PublicEligible || len(first.RevisionSHA256) != 64 || len(first.ContentSHA256) != 64 || first.Title != "Authored graph title" || first.Summary != "Original first paragraph" || !reflect.DeepEqual(first.Tags, []string{"Graph theory", "go"}) {
		t.Fatalf("source contract: %+v %v", first, err)
	}
	source["topic_semantics"] = semanticProjection(first.RevisionSHA256)
	row := publicCatalogMetadata(source)
	if _, ok := row["topic_senses"]; !ok {
		t.Fatal("current projection missing")
	}
	if _, ok := row["topic_semantics"]; ok {
		t.Fatal("internal projection exposed")
	}
	source["ai_score"] = 0.1
	source["seo_description"] = "Unrelated metadata"
	source["like_count"] = 100
	same, err := es.TopicSemanticSourceByID(context.Background(), "post1")
	if err != nil || same.RevisionSHA256 != first.RevisionSHA256 || same.Projection == nil {
		t.Fatal("derived metadata changed source revision")
	}
	blocks := source["blog"].(map[string]any)["blocks"].([]any)
	blocks[2].(map[string]any)["data"].(map[string]any)["text"] = "Edited only the second paragraph"
	stale, err := es.TopicSemanticSourceByID(context.Background(), "post1")
	if err != nil || stale.RevisionSHA256 == first.RevisionSHA256 || stale.Projection != nil {
		t.Fatal("non-first paragraph edit did not invalidate projection")
	}
	if _, ok := publicCatalogMetadata(source)["topic_senses"]; ok {
		t.Fatal("stale sense labels exposed")
	}
	source["topic_semantics"] = semanticProjection(stale.RevisionSHA256)
	source["tags"] = []any{"go", "Graph theory"}
	reordered, err := es.TopicSemanticSourceByID(context.Background(), "post1")
	if err != nil || reordered.RevisionSHA256 == stale.RevisionSHA256 || reordered.Projection != nil {
		t.Fatal("exact tag order ignored by source fingerprint")
	}
	for _, field := range []string{"blog.blocks", "tags", "audience", "group_slug", "visibility", "group_visibility", "is_private", "is_draft", "is_archived", "is_scheduled", "is_nsfw", "content_rating", "unavailable", "topic_semantics"} {
		found := false
		for _, got := range withOptionalMetadataSource("blog_id") {
			found = found || got == field
		}
		if !found {
			t.Fatalf("partial metadata source missing fingerprint/eligibility field %s", field)
		}
	}
}

func TestTopicSemanticPrivacy(t *testing.T) {
	cases := map[string]func(map[string]any){
		"private":       func(s map[string]any) { s["is_private"] = true },
		"draft":         func(s map[string]any) { s["is_draft"] = true },
		"archived":      func(s map[string]any) { s["is_archived"] = true },
		"scheduled":     func(s map[string]any) { s["is_scheduled"] = true },
		"group only":    func(s map[string]any) { s["audience"] = "group_only" },
		"private group": func(s map[string]any) { s["group_visibility"] = "private" },
		"unlisted":      func(s map[string]any) { s["visibility"] = "unlisted" },
		"root nsfw":     func(s map[string]any) { s["is_nsfw"] = true },
		"nested rating": func(s map[string]any) { s["content_rating"] = map[string]any{"is_nsfw": true} },
		"rating unavailable": func(s map[string]any) {
			s["content_rating"] = map[string]any{"is_nsfw": false, "reason": "unavailable"}
		},
		"unavailable":    func(s map[string]any) { s["unavailable"] = true },
		"malformed flag": func(s map[string]any) { s["is_private"] = "false" },
		"future publish": func(s map[string]any) { s["published_time"] = "2999-01-01T00:00:00Z" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			s := semanticFixtureSource()
			es := semanticStorage(t, func(w http.ResponseWriter, r *http.Request) { semanticGetResponse(w, "post1", s) })
			original, err := es.TopicSemanticSourceByID(context.Background(), "post1")
			if err != nil {
				t.Fatal(err)
			}
			change(s)
			s["topic_semantics"] = semanticProjection(original.RevisionSHA256)
			got, err := es.TopicSemanticSourceByID(context.Background(), "post1")
			if err != nil || got.PublicEligible || got.Title != "" || got.Summary != "" || len(got.Tags) != 0 || got.Projection != nil {
				t.Fatalf("private source returned enrichment context: %+v %v", got, err)
			}
			if _, ok := publicCatalogMetadata(s)["topic_senses"]; ok {
				t.Fatal("private semantic labels exposed")
			}
		})
	}
}

func TestTopicSemanticCASPreservesDocument(t *testing.T) {
	original := semanticFixtureSource()
	before, _ := json.Marshal(original)
	var updates atomic.Int32
	es := semanticStorage(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/_doc/") {
			semanticGetResponse(w, "post1", original)
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/_update/post1") || r.Method != "POST" {
			t.Errorf("unexpected path: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(500)
			return
		}
		updates.Add(1)
		if r.URL.Query().Get("if_seq_no") != "7" || r.URL.Query().Get("if_primary_term") != "3" || r.URL.Query().Get("retry_on_conflict") != "" {
			t.Error("CAS tokens missing or unsafe retry enabled")
		}
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if len(body) != 1 || body["doc"] == nil {
			t.Error("CAS must contain only doc")
		}
		var doc map[string]json.RawMessage
		_ = json.Unmarshal(body["doc"], &doc)
		var authenticated TopicSemanticProjection
		if json.Unmarshal(doc["topic_semantics"], &authenticated) != nil || !topicsemantics.VerifyProjection("post1", authenticated, []byte(semanticFixtureSigningKey)) {
			t.Error("CAS did not persist server-authenticated projection")
		}
		if len(doc) != 1 || doc["topic_semantics"] == nil {
			t.Error("CAS rewrote authored fields")
		}
		w.Write([]byte(`{"result":"updated","_seq_no":8,"_primary_term":3}`))
	})
	source, err := es.TopicSemanticSourceByID(context.Background(), "post1")
	if err != nil {
		t.Fatal(err)
	}
	incoming := semanticProjection(source.RevisionSHA256)
	incoming.Signature = "client-injected-signature"
	if err = es.CompareAndSetTopicSemantics(context.Background(), source, incoming); err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(original)
	if string(before) != string(after) || updates.Load() != 1 {
		t.Fatal("semantic CAS mutated content or issued duplicate writes")
	}
	invalid := semanticProjection(strings.Repeat("b", 64))
	if err = es.CompareAndSetTopicSemantics(context.Background(), source, invalid); !errors.Is(err, ErrTopicSemanticInvalid) {
		t.Fatalf("mismatched source accepted: %v", err)
	}
	if updates.Load() != 1 {
		t.Fatal("invalid CAS reached storage")
	}
	for code, want := range map[int]error{409: ErrVersionConflict, 404: ErrTopicSemanticNotFound, 503: ErrTopicSemanticUnavailable} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			bad := semanticStorage(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(code)
				w.Write([]byte(`{"error":"must never be returned"}`))
			})
			err := bad.CompareAndSetTopicSemantics(context.Background(), source, semanticProjection(source.RevisionSHA256))
			if !errors.Is(err, want) || strings.Contains(err.Error(), "must never") {
				t.Fatalf("unsafe CAS error: %v", err)
			}
		})
	}
}

func TestTopicSemanticListRequestAndMalformedResponses(t *testing.T) {
	source := semanticFixtureSource()
	es := semanticStorage(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/_search") {
			t.Errorf("unexpected semantic list path: %s", r.URL.Path)
		}
		var query map[string]any
		if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
			t.Error(err)
		}
		if query["size"] != float64(2) || query["from"] != float64(4) || query["seq_no_primary_term"] != true || query["track_total_hits"] != true {
			t.Error("unbounded or unversioned list request")
		}
		sorts, _ := query["sort"].([]any)
		if len(sorts) != 2 || sorts[0].(map[string]any)["blog_id"] != "asc" || sorts[1].(map[string]any)["_doc"] != "asc" {
			t.Error("list order lacks stable ID and tie-break")
		}
		raw, _ := json.Marshal(query["query"])
		for _, field := range []string{"is_draft", "is_private", "is_archived", "is_scheduled", "audience", "is_nsfw", "content_rating.is_nsfw", "unavailable"} {
			if !strings.Contains(string(raw), field) {
				t.Errorf("missing public candidate filter %s", field)
			}
		}
		fields, _ := query["_source"].([]any)
		for _, field := range []string{"blog.blocks", "tags", "content_rating", "topic_semantics"} {
			found := false
			for _, got := range fields {
				found = found || got == field
			}
			if !found {
				t.Errorf("missing source field %s", field)
			}
		}
		b := semanticFixtureSource()
		b["blog_id"] = "post2"
		b["visibility"] = "private"
		_ = json.NewEncoder(w).Encode(map[string]any{"timed_out": false, "_shards": map[string]any{"failed": 0}, "hits": map[string]any{"total": map[string]any{"value": 6, "relation": "eq"}, "hits": []any{
			map[string]any{"_id": "post1", "_seq_no": 7, "_primary_term": 3, "sort": []any{"post1", 4}, "_source": source},
			map[string]any{"_id": "post2", "_seq_no": 0, "_primary_term": 1, "sort": []any{"post2", 5}, "_source": b},
		}}})
	})
	list, total, err := es.ListTopicSemanticSources(context.Background(), 2, 4)
	if err != nil || total != 6 || len(list) != 2 || !list[0].PublicEligible || list[1].PublicEligible || list[1].Title != "" {
		t.Fatalf("scoped list: %+v %d %v", list, total, err)
	}
	for _, args := range [][2]int{{0, 0}, {101, 0}, {1, -1}, {100, 100000}} {
		if _, _, err = es.ListTopicSemanticSources(context.Background(), args[0], args[1]); !errors.Is(err, ErrTopicSemanticInvalid) {
			t.Fatalf("invalid bounds accepted: %v", err)
		}
	}
	malformed := []string{
		`{}`,
		`{"timed_out":false,"_shards":{"failed":0},"hits":{"total":0,"hits":[]}} {}`,
		`{"timed_out":false,"_shards":{"failed":0},"hits":{"total":0}}`,
		`{"timed_out":false,"_shards":{"failed":0},"hits":{"total":null,"hits":[]}}`,
		`{"timed_out":true,"_shards":{"failed":0},"hits":{"total":0,"hits":[]}}`,
		`{"timed_out":false,"_shards":{"failed":1},"hits":{"total":0,"hits":[]}}`,
		`{"timed_out":false,"_shards":{"failed":0},"hits":{"total":{"value":0,"relation":"gte"},"hits":[]}}`,
		`{"timed_out":false,"_shards":{"failed":0},"hits":{"total":1,"hits":[{"_id":"post1","sort":["post1",1],"_source":{}}]}}`,
	}
	for _, body := range malformed {
		t.Run(body, func(t *testing.T) {
			bad := semanticStorage(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) })
			if _, _, err := bad.ListTopicSemanticSources(context.Background(), 1, 0); !errors.Is(err, ErrTopicSemanticUnavailable) {
				t.Fatalf("malformed/partial list became success: %v", err)
			}
		})
	}
}

func TestTopicSemanticInvalidProjectionNeverEmits(t *testing.T) {
	source := semanticFixtureSource()
	es := semanticStorage(t, func(w http.ResponseWriter, r *http.Request) { semanticGetResponse(w, "post1", source) })
	origin, err := es.TopicSemanticSourceByID(context.Background(), "post1")
	if err != nil {
		t.Fatal(err)
	}
	source["topic_semantics"] = semanticProjection(origin.RevisionSHA256)
	cases := map[string]func(*TopicSemanticProjection){
		"blank label":       func(p *TopicSemanticProjection) { p.Senses[0].Label = " " },
		"huge label":        func(p *TopicSemanticProjection) { p.Senses[0].Label = strings.Repeat("界", 161) },
		"invalid slug":      func(p *TopicSemanticProjection) { p.Senses[0].Slug = "Graph Theory" },
		"missing topic":     func(p *TopicSemanticProjection) { p.Senses[0].TopicID = 0 },
		"blank topic label": func(p *TopicSemanticProjection) { p.Senses[0].TopicLabel = "" },
		"duplicate sense":   func(p *TopicSemanticProjection) { p.Senses = append(p.Senses, p.Senses[0]) },
		"duplicate tuple": func(p *TopicSemanticProjection) {
			copy := p.Senses[0]
			copy.ID = "different-id"
			p.Senses = append(p.Senses, copy)
		},
		"unbounded assignments": func(p *TopicSemanticProjection) { p.Senses = make([]TopicSense, 33) },
		"blank registry":        func(p *TopicSemanticProjection) { p.RegistryRevision = "" },
		"blank model":           func(p *TopicSemanticProjection) { p.ModelID = "" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			p := semanticProjection(origin.RevisionSHA256)
			change(&p)
			source["topic_semantics"] = p
			if _, ok := publicCatalogMetadata(source)["topic_senses"]; ok {
				t.Fatal("invalid assignments emitted")
			}
			if err := es.CompareAndSetTopicSemantics(context.Background(), origin, p); !errors.Is(err, ErrTopicSemanticInvalid) {
				t.Fatalf("invalid projection accepted: %v", err)
			}
		})
	}
	delete(source, "topic_semantics")
	row := publicCatalogMetadata(source)
	if row["title"] != "Authored graph title" || row["first_paragraph"] != "Original first paragraph" {
		t.Fatal("legacy metadata changed without semantic projection")
	}
	if _, ok := row["topic_senses"]; ok {
		t.Fatal("legacy post acquired invented semantics")
	}
}

func TestTopicSemanticDeepPagesAndTransport(t *testing.T) {
	var pages, cleared atomic.Int32
	es := semanticStorage(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/semantic-transport-test" {
			w.Write([]byte(`{}`))
			return
		}
		if r.Method == http.MethodDelete && r.URL.Path == "/_search/scroll" {
			cleared.Add(1)
			w.Write([]byte(`{"succeeded":true}`))
			return
		}
		page := int(pages.Add(1)) - 1
		if page == 0 {
			var query map[string]any
			_ = json.NewDecoder(r.Body).Decode(&query)
			if query["from"] != float64(0) || query["size"] != float64(100) || r.URL.Query().Get("scroll") == "" {
				t.Error("deep offset grew the query or omitted snapshot")
			}
		} else if r.URL.Path != "/_search/scroll" {
			t.Errorf("deep page path: %s", r.URL.Path)
		}
		hits := []any{}
		for i := page * 100; i < min((page+1)*100, 10002); i++ {
			id := fmt.Sprintf("post%06d", i)
			source := semanticFixtureSource()
			source["blog_id"] = id
			hits = append(hits, map[string]any{"_id": id, "_seq_no": i, "_primary_term": 1, "sort": []any{id, i}, "_source": source})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"timed_out": false, "_shards": map[string]any{"failed": 0}, "_scroll_id": "fixture-semantic-scroll", "hits": map[string]any{"total": map[string]any{"value": 10002, "relation": "eq"}, "hits": hits}})
	})
	sources, total, err := es.ListTopicSemanticSources(context.Background(), 1, 10000)
	if err != nil || total != 10002 || len(sources) != 1 || sources[0].ID != "post010000" || pages.Load() != 101 || cleared.Load() != 1 {
		t.Fatalf("deep bounded pagination: total=%d rows=%d pages=%d cleanup=%d err=%v", total, len(sources), pages.Load(), cleared.Load(), err)
	}
	req, _ := http.NewRequest(http.MethodGet, "/semantic-transport-test", nil)
	res, err := es.TopicSemanticTransport().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
}

func TestTopicSemanticGetFailuresAndCancellation(t *testing.T) {
	for name, body := range map[string]string{
		"malformed":           "{",
		"no envelope":         `{}`,
		"missing concurrency": `{"found":true,"_id":"post1","_source":{"blog_id":"post1"}}`,
		"wrong identity":      `{"found":true,"_id":"different","_seq_no":0,"_primary_term":1,"_source":{"blog_id":"post1"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			es := semanticStorage(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) })
			if _, err := es.TopicSemanticSourceByID(context.Background(), "post1"); !errors.Is(err, ErrTopicSemanticUnavailable) {
				t.Fatalf("malformed get accepted: %v", err)
			}
		})
	}
	es := semanticStorage(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"error":"private upstream diagnostic"}`))
	})
	if _, err := es.TopicSemanticSourceByID(context.Background(), "post1"); !errors.Is(err, ErrTopicSemanticNotFound) || strings.Contains(err.Error(), "private upstream") {
		t.Fatalf("missing get: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := es.TopicSemanticSourceByID(ctx, "post1"); !errors.Is(err, context.Canceled) {
		t.Fatalf("caller cancellation lost: %v", err)
	}
}

func TestTopicSemanticUnknownBlockNumbersRemainRevisionBound(t *testing.T) {
	number := "9007199254740992"
	es := semanticStorage(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"found":true,"_id":"post1","_seq_no":7,"_primary_term":3,"_source":{"blog_id":"post1","is_draft":false,"tags":[],"blog":{"blocks":[{"type":"paragraph","data":{"text":"Same first paragraph"}},{"type":"custom-future-block","data":{"precise":` + number + `}}]}}}`))
	})
	first, err := es.TopicSemanticSourceByID(context.Background(), "post1")
	if err != nil {
		t.Fatal(err)
	}
	number = "9007199254740993"
	second, err := es.TopicSemanticSourceByID(context.Background(), "post1")
	if err != nil || first.RevisionSHA256 == second.RevisionSHA256 {
		t.Fatalf("full block number precision lost: %v", err)
	}
	var legacy map[string]any
	_ = json.Unmarshal([]byte(`{"blog_id":"post1","is_draft":false,"tags":[],"blog":{"blocks":[{"type":"paragraph","data":{"text":"Same first paragraph"}},{"type":"custom-future-block","data":{"precise":9007199254740993}}]}}`), &legacy)
	legacy["topic_semantics"] = semanticProjection(first.RevisionSHA256)
	if _, ok := publicCatalogMetadata(legacy)["topic_senses"]; ok {
		t.Fatal("lossy metadata decoder certified an ambiguous source fingerprint")
	}
}

func TestTopicSemanticPublicMetadataUsesSamePartialSource(t *testing.T) {
	source := semanticFixtureSource()
	es := semanticStorage(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/_doc/") {
			semanticGetResponse(w, "post1", source)
			return
		}
		var query map[string]any
		if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
			t.Error(err)
		}
		fields, ok := query["_source"].([]any)
		if !ok {
			t.Error("metadata query omitted partial source")
		}
		partial := map[string]any{}
		for _, raw := range fields {
			field, _ := raw.(string)
			if field == "blog.blocks" {
				partial["blog"] = map[string]any{"blocks": source["blog"].(map[string]any)["blocks"]}
				continue
			}
			if value, present := source[field]; present {
				partial[field] = value
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"timed_out": false, "_shards": map[string]any{"failed": 0}, "hits": map[string]any{"total": map[string]any{"value": 1, "relation": "eq"}, "hits": []any{map[string]any{"_source": partial}}}})
	})
	snapshot, err := es.TopicSemanticSourceByID(context.Background(), "post1")
	if err != nil {
		t.Fatal(err)
	}
	unsigned := semanticProjection(snapshot.RevisionSHA256)
	unsigned.Signature = ""
	source["topic_semantics"] = unsigned
	legacyRows, _, legacyErr := es.GetAllPublishedBlogsMetadata(context.Background(), 1, 0)
	if legacyErr != nil || len(legacyRows) != 1 || legacyRows[0]["title"] != "Authored graph title" {
		t.Fatal("unsigned legacy projection changed the public metadata contract")
	}
	if _, ok := legacyRows[0]["topic_senses"]; ok {
		t.Fatal("unsigned legacy projection was emitted through the real public metadata API")
	}
	source["topic_semantics"] = semanticProjection(snapshot.RevisionSHA256)
	rows, total, err := es.GetAllPublishedBlogsMetadata(context.Background(), 1, 0)
	if err != nil || total != 1 || len(rows) != 1 {
		t.Fatalf("metadata API failed: %v", err)
	}
	if _, ok := rows[0]["topic_senses"]; !ok {
		t.Fatal("partial source could not verify the current full-block fingerprint")
	}
	if _, ok := rows[0]["topic_semantics"]; ok {
		t.Fatal("internal projection escaped metadata API")
	}
	blocks := source["blog"].(map[string]any)["blocks"].([]any)
	blocks[2].(map[string]any)["data"].(map[string]any)["text"] = "Later paragraph edited while metadata is read"
	rows, _, err = es.GetAllPublishedBlogsMetadata(context.Background(), 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := rows[0]["topic_senses"]; ok {
		t.Fatal("metadata API emitted a stale derived label after a later paragraph edit")
	}
	if rows[0]["title"] != "Authored graph title" || rows[0]["first_paragraph"] != "Original first paragraph" {
		t.Fatal("semantic metadata changed authored metadata")
	}
}

func TestTopicSemanticCrossContractUnicodeAndSenseBounds(t *testing.T) {
	source := semanticFixtureSource()
	source["tags"] = []any{strings.Repeat("𠮷", 160)}
	es := semanticStorage(t, func(w http.ResponseWriter, r *http.Request) { semanticGetResponse(w, "post1", source) })
	snapshot, err := es.TopicSemanticSourceByID(context.Background(), "post1")
	if err != nil || !snapshot.PublicEligible || len(snapshot.Tags) != 1 || snapshot.Tags[0] != strings.Repeat("𠮷", 160) {
		t.Fatalf("160-character Unicode author tag rejected: %v", err)
	}
	projection := semanticProjection(snapshot.RevisionSHA256)
	base := projection.Senses[0]
	projection.Senses = []TopicSense{}
	for i := 0; i < 32; i++ {
		sense := base
		sense.ID = fmt.Sprintf("sense-%d", i)
		sense.Slug = fmt.Sprintf("meaning-%d", i)
		sense.TopicID = int64(41 + i)
		sense.TopicLabel = strings.Repeat("𠮷", 160)
		projection.Senses = append(projection.Senses, sense)
	}
	projection = signedSemanticFixture(projection)
	source["topic_semantics"] = projection
	senses, ok := publicCatalogMetadata(source)["topic_senses"].([]TopicSense)
	if !ok || len(senses) != 32 || senses[0].TopicLabel != strings.Repeat("𠮷", 160) {
		t.Fatal("32 assignments with 160-character Unicode topic labels must be emitted")
	}
	projection.Senses[0].TopicLabel = strings.Repeat("𠮷", 161)
	source["topic_semantics"] = projection
	if _, ok := publicCatalogMetadata(source)["topic_senses"]; ok {
		t.Fatal("161-character topic label emitted")
	}
	projection.Senses[0].TopicLabel = strings.Repeat("𠮷", 160)
	extra := base
	extra.ID = "sense-33"
	extra.Slug = "meaning-33"
	extra.TopicID = 99
	projection.Senses = append(projection.Senses, extra)
	source["topic_semantics"] = projection
	if _, ok := publicCatalogMetadata(source)["topic_senses"]; ok {
		t.Fatal("33 assignments emitted")
	}
	if err := es.CompareAndSetTopicSemantics(context.Background(), snapshot, projection); !errors.Is(err, ErrTopicSemanticInvalid) {
		t.Fatalf("33-assignment CAS was accepted: %v", err)
	}
}

func TestTopicSemanticProvenanceRejectsLegacyAndForgedRoots(t *testing.T) {
	source := semanticFixtureSource()
	es := semanticStorage(t, func(w http.ResponseWriter, r *http.Request) { semanticGetResponse(w, "post1", source) })
	snapshot, err := es.TopicSemanticSourceByID(context.Background(), "post1")
	if err != nil {
		t.Fatal(err)
	}
	signed := semanticProjection(snapshot.RevisionSHA256)
	cases := map[string]func(TopicSemanticProjection) TopicSemanticProjection{
		"unsigned legacy": func(p TopicSemanticProjection) TopicSemanticProjection { p.Signature = ""; return p },
		"forged signature": func(p TopicSemanticProjection) TopicSemanticProjection {
			p.Signature = "v1." + strings.Repeat("0", 64)
			return p
		},
		"tampered meaning": func(p TopicSemanticProjection) TopicSemanticProjection {
			p.Senses = append([]TopicSense{}, p.Senses...)
			p.Senses[0].Label = "Client forged meaning"
			return p
		},
		"wrong article": func(p TopicSemanticProjection) TopicSemanticProjection {
			signed, err := topicsemantics.SignProjection("post2", p, []byte(semanticFixtureSigningKey))
			if err != nil {
				t.Fatal(err)
			}
			return signed
		},
		"wrong key": func(p TopicSemanticProjection) TopicSemanticProjection {
			signed, err := topicsemantics.SignProjection("post1", p, []byte("different-local-only-signing-key-0002"))
			if err != nil {
				t.Fatal(err)
			}
			return signed
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			source["topic_semantics"] = change(signed)
			source["topic_senses"] = []any{"client-forged-root"}
			row := publicCatalogMetadata(source)
			if _, ok := row["topic_senses"]; ok {
				t.Fatal("untrusted legacy projection became public metadata")
			}
			if row["title"] != "Authored graph title" || row["first_paragraph"] != "Original first paragraph" {
				t.Fatal("discarding provenance changed legacy authored metadata")
			}
			read, err := es.TopicSemanticSourceByID(context.Background(), "post1")
			if err != nil || !read.PublicEligible || read.Projection != nil || read.ContentSHA256 != snapshot.ContentSHA256 {
				t.Fatalf("untrusted projection became a prior-result lease or changed content identity: %v", err)
			}
			dst := map[string]any{"topic_senses": []any{"previous-forged-root"}}
			addTopicSemanticMetadata(dst, source)
			if _, ok := dst["topic_senses"]; ok {
				t.Fatal("metadata helper retained an untrusted previous root")
			}
		})
	}
}

func TestTopicSemanticSigningKeyRotationAndMissingKey(t *testing.T) {
	source := semanticFixtureSource()
	var writes atomic.Int32
	var captured TopicSemanticProjection
	es := semanticStorage(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/_doc/") {
			semanticGetResponse(w, "post1", source)
			return
		}
		writes.Add(1)
		var body struct {
			Doc struct {
				Projection TopicSemanticProjection `json:"topic_semantics"`
			} `json:"doc"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("invalid CAS body")
		}
		captured = body.Doc.Projection
		if !topicsemantics.VerifyProjection("post1", captured, []byte(os.Getenv(topicSemanticSigningEnv))) {
			t.Error("CAS used an absent/cached/wrong signing key")
		}
		w.Write([]byte(`{"result":"updated"}`))
	})
	snapshot, err := es.TopicSemanticSourceByID(context.Background(), "post1")
	if err != nil {
		t.Fatal(err)
	}
	original := semanticProjection(snapshot.RevisionSHA256)
	source["topic_semantics"] = original
	if _, ok := publicCatalogMetadata(source)["topic_senses"]; !ok {
		t.Fatal("valid signature rejected")
	}
	for _, key := range []string{"", "too-short"} {
		t.Setenv(topicSemanticSigningEnv, key)
		if _, ok := publicCatalogMetadata(source)["topic_senses"]; ok {
			t.Fatal("missing/weak server key trusted stored data")
		}
		read, err := es.TopicSemanticSourceByID(context.Background(), "post1")
		if err != nil || read.Projection != nil {
			t.Fatal("missing key trusted a prior projection")
		}
		if err = es.CompareAndSetTopicSemantics(context.Background(), snapshot, original); !errors.Is(err, ErrTopicSemanticUnavailable) {
			t.Fatalf("missing/weak key allowed an unsigned write: %v", err)
		}
	}
	if writes.Load() != 0 {
		t.Fatal("unconfigured signing key reached the update API")
	}
	rotated := "rotated-local-test-only-signing-key-0002"
	t.Setenv(topicSemanticSigningEnv, rotated)
	if _, ok := publicCatalogMetadata(source)["topic_senses"]; ok {
		t.Fatal("rotated-out signature remained trusted")
	}
	read, err := es.TopicSemanticSourceByID(context.Background(), "post1")
	if err != nil || read.Projection != nil {
		t.Fatal("rotated-out prior projection remained trusted")
	}
	if err = es.CompareAndSetTopicSemantics(context.Background(), snapshot, original); err != nil {
		t.Fatal(err)
	}
	if writes.Load() != 1 || topicsemantics.VerifyProjection("post1", captured, []byte(semanticFixtureSigningKey)) {
		t.Fatal("rotation did not replace the old signature")
	}
	source["topic_semantics"] = captured
	if _, ok := publicCatalogMetadata(source)["topic_senses"]; !ok {
		t.Fatal("newly signed projection did not become readable")
	}
	t.Setenv(topicSemanticSigningEnv, semanticFixtureSigningKey)
	if _, ok := publicCatalogMetadata(source)["topic_senses"]; ok {
		t.Fatal("key change reused cached trust")
	}
}

func TestTopicSemanticListRequiresExplicitCompletion(t *testing.T) {
	cases := map[string]func(map[string]any){
		"missing timed_out":   func(e map[string]any) { delete(e, "timed_out") },
		"null timed_out":      func(e map[string]any) { e["timed_out"] = nil },
		"timed out":           func(e map[string]any) { e["timed_out"] = true },
		"malformed timed_out": func(e map[string]any) { e["timed_out"] = 0 },
		"missing shards":      func(e map[string]any) { delete(e, "_shards") },
		"null shards":         func(e map[string]any) { e["_shards"] = nil },
		"missing failed":      func(e map[string]any) { e["_shards"] = map[string]any{} },
		"null failed":         func(e map[string]any) { e["_shards"] = map[string]any{"failed": nil} },
		"negative failed":     func(e map[string]any) { e["_shards"] = map[string]any{"failed": -1} },
		"positive failed":     func(e map[string]any) { e["_shards"] = map[string]any{"failed": 1} },
		"malformed failed":    func(e map[string]any) { e["_shards"] = map[string]any{"failed": "0"} },
		"complete empty":      func(e map[string]any) {},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			envelope := map[string]any{"timed_out": false, "_shards": map[string]any{"failed": 0}, "hits": map[string]any{"total": 0, "hits": []any{}}}
			change(envelope)
			es := semanticStorage(t, func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode(envelope) })
			rows, total, err := es.ListTopicSemanticSources(context.Background(), 1, 0)
			if name == "complete empty" {
				if err != nil || total != 0 || rows == nil || len(rows) != 0 {
					t.Fatalf("explicit complete empty list rejected: %v", err)
				}
			} else if !errors.Is(err, ErrTopicSemanticUnavailable) || rows != nil {
				t.Fatalf("unconfirmed completion became a successful catalogue: %v", err)
			}
		})
	}
	t.Run("failed scroll is cleared", func(t *testing.T) {
		var cleared atomic.Int32
		es := semanticStorage(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodDelete {
				cleared.Add(1)
				w.Write([]byte(`{"succeeded":true}`))
				return
			}
			w.Write([]byte(`{"_scroll_id":"own-incomplete-scroll","timed_out":false,"_shards":{"failed":null},"hits":{"total":0,"hits":[]}}`))
		})
		if _, _, err := es.ListTopicSemanticSources(context.Background(), 1, 10000); !errors.Is(err, ErrTopicSemanticUnavailable) || cleared.Load() != 1 {
			t.Fatal("incomplete scroll was trusted or its context was not cleared")
		}
	})
}

func TestTopicSemanticUnsupportedAuthorPayloadSkipsOnlyThatSource(t *testing.T) {
	unsupported := map[string]func(map[string]any){
		"unsupported content": func(s map[string]any) { s["blog"] = map[string]any{"blocks": "legacy unsupported body"} },
		"bad authored tags":   func(s map[string]any) { s["tags"] = []any{17} },
		"oversized authored content": func(s map[string]any) {
			s["blog"] = map[string]any{"blocks": []any{map[string]any{"type": "paragraph", "data": map[string]any{"text": strings.Repeat("x", (2<<20)+1)}}}}
		},
		"unsupported full revision depth": func(s map[string]any) {
			var nested any = "leaf"
			for i := 0; i < 70; i++ {
				nested = map[string]any{"nested": nested}
			}
			s["blog"].(map[string]any)["blocks"].([]any)[3].(map[string]any)["data"] = nested
		},
	}
	for name, change := range unsupported {
		t.Run(name, func(t *testing.T) {
			bad := semanticFixtureSource()
			change(bad)
			good := semanticFixtureSource()
			good["blog_id"] = "post2"
			es := semanticStorage(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, "/_doc/") {
					semanticGetResponse(w, "post1", bad)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"timed_out": false, "_shards": map[string]any{"failed": 0}, "hits": map[string]any{"total": 2, "hits": []any{
					map[string]any{"_id": "post1", "_seq_no": 7, "_primary_term": 3, "sort": []any{"post1", 0}, "_source": bad},
					map[string]any{"_id": "post2", "_seq_no": 0, "_primary_term": 1, "sort": []any{"post2", 1}, "_source": good},
				}}})
			})
			rows, total, err := es.ListTopicSemanticSources(context.Background(), 2, 0)
			if err != nil || total != 2 || len(rows) != 2 || rows[0].ID != "post1" || rows[0].SeqNo != 7 || rows[0].PrimaryTerm != 3 || rows[0].PublicEligible || rows[0].Title != "" || rows[0].Summary != "" || len(rows[0].Tags) != 0 || rows[0].Projection != nil || !rows[1].PublicEligible || rows[1].Title != "Authored graph title" {
				t.Fatalf("unsupported source stalled or corrupted its healthy neighbour: %v", err)
			}
			single, err := es.TopicSemanticSourceByID(context.Background(), "post1")
			if err != nil || single.PublicEligible || single.ID != "post1" {
				t.Fatalf("unsupported individual source did not skip: %v", err)
			}
		})
	}
	for name, change := range map[string]func(map[string]any, map[string]any){
		"wrong identity":    func(hit, source map[string]any) { source["blog_id"] = "wrong" },
		"missing seq":       func(hit, source map[string]any) { delete(hit, "_seq_no") },
		"negative seq":      func(hit, source map[string]any) { hit["_seq_no"] = -1 },
		"null seq":          func(hit, source map[string]any) { hit["_seq_no"] = nil },
		"zero primary term": func(hit, source map[string]any) { hit["_primary_term"] = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			source := semanticFixtureSource()
			source["blog"] = nil
			hit := map[string]any{"_id": "post1", "_seq_no": 7, "_primary_term": 3, "sort": []any{"post1", 0}, "_source": source}
			change(hit, source)
			es := semanticStorage(t, func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{"timed_out": false, "_shards": map[string]any{"failed": 0}, "hits": map[string]any{"total": 1, "hits": []any{hit}}})
			})
			if _, _, err := es.ListTopicSemanticSources(context.Background(), 1, 0); !errors.Is(err, ErrTopicSemanticUnavailable) {
				t.Fatalf("integrity failure was masked as an unsupported-author skip: %v", err)
			}
		})
	}
}
