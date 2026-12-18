package blogsearch

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elastic/go-elasticsearch/v8"
	"go.uber.org/zap"
)

// Project only the clauses whose behavior matters for paging and snippets.
type matchProjection struct {
	Query     string
	Fields    []string
	Fuzziness string
}

type queryProjection struct {
	Size        int
	Sort        []map[string]string
	SearchAfter json.RawMessage `json:"search_after"`
	Highlight   struct {
		Fields map[string]json.RawMessage
		Query  struct {
			Match matchProjection `json:"multi_match"`
		} `json:"highlight_query"`
	}
	Query struct {
		Bool struct {
			Must []struct {
				Score struct {
					Query struct {
						Match matchProjection `json:"multi_match"`
					}
					Functions []struct {
						Gauss struct {
							Published struct{ Origin string } `json:"published_time"`
						}
					}
				} `json:"function_score"`
			}
			MustNot []struct {
				Bool struct {
					Must []struct {
						Range struct {
							Published struct{ GT time.Time } `json:"published_time"`
						}
					}
				}
			} `json:"must_not"`
		}
	}
}

const currentCaps = `{"fields":{"blog_id":{"keyword":{"aggregatable":true,"searchable":true}}}}`

func testClient(t *testing.T, caps, response string, check func(queryProjection)) *Client {
	t.Helper()
	es, err := elasticsearch.NewClient(elasticsearch.Config{
		Addresses: []string{"http://offline.invalid"}, DisableRetry: true,
		Transport: editorialTransport(func(req *http.Request) (*http.Response, error) {
			body := response
			switch req.URL.Path {
			case "/" + BlogIndexAlias + "/_field_caps":
				if fields := req.URL.Query().Get("fields"); fields != "blog_id,blog_id.keyword" {
					t.Errorf("unexpected field metadata request: %s", fields)
				}
				body = caps
			case "/" + BlogIndexAlias + "/_search":
				var q queryProjection
				if err := json.NewDecoder(req.Body).Decode(&q); err != nil {
					return nil, err
				}
				if check != nil {
					check(q)
				}
			default:
				t.Errorf("unexpected Elasticsearch path: %s", req.URL.Path)
			}
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"X-Elastic-Product": {"Elasticsearch"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	return &Client{es: es, log: zap.NewNop().Sugar()}
}

func queryFor(t *testing.T, opts SearchOpts) queryProjection {
	t.Helper()
	var query queryProjection
	c := testClient(t, currentCaps, `{"hits":{"hits":[]}}`, func(q queryProjection) { query = q })
	if _, err := c.Search(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if len(query.Query.Bool.Must) != 1 {
		t.Fatalf("missing ranking clause: %+v", query)
	}
	return query
}

func TestHighlightsDoNotRepeatFuzzyAutocompleteExpansion(t *testing.T) {
	q := queryFor(t, SearchOpts{Query: "kubernets", Limit: 20})
	match := q.Highlight.Query.Match
	if !slices.Equal(match.Fields, []string{"title", "summary", "body"}) || match.Query != "kubernets" || match.Fuzziness != "" {
		t.Fatalf("unexpected highlight expansion: %+v", match)
	}
	if q.Query.Bool.Must[0].Score.Query.Match.Fuzziness != "AUTO:4,7" {
		t.Fatal("typo tolerance was removed from result retrieval")
	}
}

func TestSearchCursorKeepsRecencyOriginSeparateFromVisibilityTime(t *testing.T) {
	cursor := base64.RawURLEncoding.EncodeToString([]byte(`{"after":[7.5,"last-article"],"as_of":"2020-01-01T00:00:00Z"}`))
	q := queryFor(t, SearchOpts{Query: "yoga", Limit: 5, Cursor: cursor})
	functions := q.Query.Bool.Must[0].Score.Functions
	if len(functions) == 0 || functions[0].Gauss.Published.Origin != "2020-01-01T00:00:00Z" {
		t.Fatalf("ranking time moved between pages: %+v", functions)
	}
	if string(q.SearchAfter) != `[7.5,"last-article"]` {
		t.Fatalf("sort position changed: %s", q.SearchAfter)
	}
	for _, clause := range q.Query.Bool.MustNot {
		for _, filter := range clause.Bool.Must {
			if gt := filter.Range.Published.GT; !gt.IsZero() {
				if age := time.Since(gt); age < -time.Second || age > time.Minute {
					t.Fatalf("cursor controls publication visibility: %s", gt)
				}
				return
			}
		}
	}
	t.Fatal("scheduled-publication visibility filter missing")
}

func TestSearchKeepsReadingExistingSortCursors(t *testing.T) {
	cursor := base64.RawURLEncoding.EncodeToString([]byte(`[7.5,"legacy-article"]`))
	q := queryFor(t, SearchOpts{Query: "yoga", Limit: 5, Cursor: cursor})
	if string(q.SearchAfter) != `[7.5,"legacy-article"]` {
		t.Fatalf("legacy continuation lost: %s", q.SearchAfter)
	}
}

func TestOldCursorSkipsRescoredBoundaryWithoutChangingTotal(t *testing.T) {
	cursor := base64.RawURLEncoding.EncodeToString([]byte(`[8.0,"first"]`))
	const response = `{"hits":{"total":{"value":3},"hits":[{"_id":"first","sort":[7.5,"first"]},{"_id":"second","sort":[6,"second"]},{"_id":"third","sort":[5,"third"]}]}}`
	client := testClient(t, currentCaps, response, func(q queryProjection) {
		if q.Size != 3 {
			t.Errorf("expected one spare hit and one lookahead, got %d", q.Size)
		}
	})
	page, err := client.Search(context.Background(), SearchOpts{Query: "yoga", Limit: 1, Cursor: cursor})
	if err != nil || len(page.Hits) != 1 || page.Hits[0].BlogID != "second" || page.Total != 3 || page.NextCursor == "" {
		t.Fatalf("rescored page: %+v, err=%v", page, err)
	}
}

const twoHits = `{"hits":{"hits":[{"_id":"first","sort":[7.5,"first"]},{"_id":"second","sort":[6,"second"]}]}}`

func TestSearchPagination(t *testing.T) {
	for _, tc := range []struct{ name, caps, field string }{
		{"current", currentCaps, "blog_id"},
		{"legacy", `{"fields":{"blog_id":{"text":{"aggregatable":false}},"blog_id.keyword":{"keyword":{"aggregatable":true,"searchable":true}}}}`, "blog_id.keyword"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t, tc.caps, twoHits, func(q queryProjection) {
				if q.Size != 3 || len(q.Sort) != 2 || q.Sort[0]["_score"] != "desc" || q.Sort[1][tc.field] != "asc" {
					t.Errorf("size=%d sort=%v", q.Size, q.Sort)
				}
			})
			unbound := base64.RawURLEncoding.EncodeToString([]byte(`{"after":[9,"prior"],"as_of":"2020-01-01T00:00:00Z"}`))
			res, err := c.Search(context.Background(), SearchOpts{Query: " Grafana ", Limit: 1, Cursor: unbound})
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Hits) != 1 || res.Hits[0].BlogID != "first" || res.NextCursor == "" {
				t.Fatalf("lookahead leaked or continuation missing: %+v", res)
			}
			q := queryFor(t, SearchOpts{Query: "grafana", Cursor: res.NextCursor, Limit: 1})
			functions := q.Query.Bool.Must[0].Score.Functions
			if len(functions) == 0 || functions[0].Gauss.Published.Origin != "2020-01-01T00:00:00Z" {
				t.Fatalf("new cursor lost ranking origin: %+v", functions)
			}
			if string(q.SearchAfter) != `[7.5,"first"]` {
				t.Fatalf("skipped lookahead: %s", q.SearchAfter)
			}
			if _, err := c.Search(context.Background(), SearchOpts{Query: "python", Limit: 1, Cursor: res.NextCursor}); err == nil {
				t.Fatal("accepted continuation for a different query")
			}
		})
	}
}

func TestFinalPageHasNoContinuation(t *testing.T) {
	for _, limit := range []int{2, 3} {
		c := testClient(t, currentCaps, twoHits, nil)
		result, err := c.Search(context.Background(), SearchOpts{Query: "test", Limit: limit})
		if err != nil || len(result.Hits) != 2 || result.NextCursor != "" {
			t.Fatalf("limit=%d result=%+v err=%v", limit, result, err)
		}
	}
}

func TestUnusableMappingDoesNotIssueSearch(t *testing.T) {
	for _, caps := range []string{`{"fields":{"blog_id":{"text":{"aggregatable":true}}}}`, `{"fields":{"blog_id":{"keyword":{"aggregatable":true,"non_aggregatable_indices":["old"]}}}}`, `invalid`} {
		c := testClient(t, caps, twoHits, func(queryProjection) { t.Error("searched with unusable mapping") })
		if _, err := c.Search(context.Background(), SearchOpts{Query: "test", Limit: 1}); err == nil {
			t.Errorf("accepted mapping %s", caps)
		}
	}
}

func TestInvalidContinuationDoesNotSilentlyTruncate(t *testing.T) {
	for _, response := range []string{
		`{"hits":{"hits":[{"_id":"first"},{"_id":"second"}]}}`,
		strings.Replace(twoHits, "first\"]", strings.Repeat("x", 2049)+"\"]", 1),
	} {
		c := testClient(t, currentCaps, response, nil)
		if _, err := c.Search(context.Background(), SearchOpts{Query: "test", Limit: 1}); err == nil {
			t.Error("lost continuation without an error")
		}
	}
}

func TestSearchRejectsIncompleteContinuationBeforeElasticsearch(t *testing.T) {
	c := testClient(t, currentCaps, twoHits, func(queryProjection) { t.Error("searched with invalid cursor") })
	for _, raw := range []string{
		`{"after":[7.5,"last-article"]}`,
		`{"after":[],"as_of":"2020-01-01T00:00:00Z"}`,
		`{"after":[7.5,"last-article"],"as_of":"invalid"}`,
		`[]`,
		`null`,
	} {
		t.Run(raw, func(t *testing.T) {
			cursor := base64.RawURLEncoding.EncodeToString([]byte(raw))
			if _, err := c.Search(context.Background(), SearchOpts{Query: "yoga", Limit: 5, Cursor: cursor}); err == nil {
				t.Fatal("incomplete cursor accepted")
			}
		})
	}
	if _, err := c.Search(context.Background(), SearchOpts{Query: "yoga", Limit: 5, Cursor: strings.Repeat("x", 2049)}); err == nil {
		t.Fatal("unbounded cursor accepted")
	}
}
