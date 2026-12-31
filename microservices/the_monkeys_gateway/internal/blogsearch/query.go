package blogsearch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/the-monkeys/the_monkeys/common/audience"
)

var errInvalidCursor = errors.New("invalid cursor")

// SearchOpts captures the validated, server-side-bounded inputs the
// caller wants to query. The HTTP handler is responsible for clamping
// raw user input into this struct.
type SearchOpts struct {
	Query        string
	Limit        int
	Cursor       string // opaque continuation; existing sort-vector cursors remain readable
	CardSnippets bool   // only highlight the title and summary on result cards
}

// Hit is a slim projection of an ES document plus its highlight snippets.
// We deliberately do not echo the entire `_source` because the legacy
// `blog.blocks[]` payload is large and irrelevant to a result-list view.
type Hit struct {
	BlogID            string                 `json:"blog_id"`
	Title             string                 `json:"title,omitempty"`
	Summary           string                 `json:"summary,omitempty"`
	FirstImage        string                 `json:"first_image,omitempty"`
	Slug              string                 `json:"slug,omitempty"`
	CanonicalSlug     string                 `json:"canonical_slug,omitempty"`
	AuthorUsername    string                 `json:"author_username,omitempty"`
	AuthorDisplayName string                 `json:"author_display_name,omitempty"`
	OwnerAccountID    string                 `json:"owner_account_id,omitempty"`
	PublishedTime     string                 `json:"published_time,omitempty"`
	LikeCount         int                    `json:"like_count"`
	ViewCount         int                    `json:"view_count"`
	Tags              []string               `json:"tags,omitempty"`
	Highlight         map[string][]string    `json:"highlight,omitempty"`
	Score             float64                `json:"score"`
	Extra             map[string]interface{} `json:"-"` // reserved
}

// SearchResult is the gateway-facing response shape.
type SearchResult struct {
	Hits       []Hit  `json:"hits"`
	NextCursor string `json:"next_cursor,omitempty"`
	Took       int64  `json:"took_ms"`
	Total      int64  `json:"total"`
}

// Search executes the v2 ranked query against the alias.
//
// Query shape (high-level):
//
//   - multi_match with best_fields + AND operator across
//     title^4, summary^2, body, tags.text^2, author_*.text^1.5.
//   - function_score wrapping the multi_match to bias by recency
//     (gauss decay on published_time, scale = 90d) and popularity
//     (log1p like_count). Recency has the larger weight because stale
//     "viral" posts shouldn't permanently dominate.
//   - filter: is_draft=false AND is_archived=false. is_scheduled
//     posts in the future are also excluded.
//   - search_after cursor pagination using [_score, blog_id]. We never
//     accept `from` > 0 — deep pagination at the gateway is a
//     well-known DoS vector against ES.
//
// All bytes returned to the caller come from controlled fields. We do
// not echo the raw `_source` blob, only the projected subset, so a
// future schema field cannot accidentally leak through search results.
func (c *Client) Search(ctx context.Context, opts SearchOpts) (*SearchResult, error) {
	if !c.Available() {
		return nil, errSearchUnavailable
	}

	page, err := opts.page()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, searchHTTPTimeout)
	defer cancel()
	return c.search(ctx, opts, page)
}

// The HTTP handler validates the page before consulting Redis.
func (c *Client) search(ctx context.Context, opts SearchOpts, page searchCursor) (*SearchResult, error) {
	// Share concurrent probes only. A later miss must observe alias rollbacks.
	idField, err := c.mapping.do(ctx, BlogIndexAlias, c.blogIDSortField)
	if err != nil {
		return nil, err
	}
	body, err := buildSearchBody(opts, page, idField)
	if err != nil {
		return nil, fmt.Errorf("blogsearch: build query: %w", err)
	}

	includes := []string{
		"blog_id", "title", "summary", "slug", "canonical_slug",
		"author_username", "author_display_name", "owner_account_id",
		"published_time", "like_count", "view_count", "tags",
	}
	if opts.CardSnippets {
		includes = append(includes, "first_image", "blog.blocks.type", "blog.blocks.data.file.url")
	}
	res, err := c.es.Search(
		c.es.Search.WithContext(ctx),
		c.es.Search.WithIndex(BlogIndexAlias),
		c.es.Search.WithBody(bytes.NewReader(body)),
		c.es.Search.WithSourceIncludes(includes...),
	)
	if err != nil {
		return nil, fmt.Errorf("blogsearch: es search: %w", err)
	}
	defer c.closeResponse(res.Body)

	if res.IsError() {
		// Read a bounded slice of the error body — never echo it to the
		// client (could leak index names / cluster details).
		b, err := io.ReadAll(io.LimitReader(res.Body, 4096))
		if err != nil {
			return nil, fmt.Errorf("blogsearch: read ES error: %w", err)
		}
		c.log.Warnw("blogsearch: es returned error", "status", res.Status(), "body", string(b))
		return nil, fmt.Errorf("blogsearch: es error %s", res.Status())
	}

	return decodeSearch(res.Body, opts.Limit, &page)
}

// SuggestOpts is the validated input for autocomplete.
type SuggestOpts struct {
	Query string
	Limit int
}

// Suggest serves the autocomplete dropdown. It runs a much cheaper
// match query against `title.autocomplete` only and returns at most
// `Limit` items. No highlighting (we re-bold on the client) and no
// scoring tweaks — recency / popularity bias only matters once a user
// commits to a real search.
func (c *Client) Suggest(ctx context.Context, opts SuggestOpts) (*SearchResult, error) {
	if !c.Available() {
		return nil, errSearchUnavailable
	}

	body, err := buildSuggestBody(opts)
	if err != nil {
		return nil, fmt.Errorf("blogsearch: build suggest: %w", err)
	}

	res, err := c.es.Search(
		c.es.Search.WithContext(ctx),
		c.es.Search.WithIndex(BlogIndexAlias),
		c.es.Search.WithBody(bytes.NewReader(body)),
		c.es.Search.WithSourceIncludes(
			"blog_id", "title", "slug", "canonical_slug", "author_username", "published_time",
		),
	)
	if err != nil {
		return nil, fmt.Errorf("blogsearch: es suggest: %w", err)
	}
	defer c.closeResponse(res.Body)

	if res.IsError() {
		b, err := io.ReadAll(io.LimitReader(res.Body, 4096))
		if err != nil {
			return nil, fmt.Errorf("blogsearch: read ES error: %w", err)
		}
		c.log.Warnw("blogsearch: suggest es error", "status", res.Status(), "body", string(b))
		return nil, fmt.Errorf("blogsearch: es error %s", res.Status())
	}

	return decodeSearch(res.Body, opts.Limit, nil)
}

// buildSearchBody marshals the full v2 query body. Constructing the
// JSON via map[string]interface{} (instead of string templates) keeps
// us safe from injection: user input only ever enters the tree as a
// concrete JSON string value, never as raw bytes.
func buildSearchBody(opts SearchOpts, page searchCursor, idField string) ([]byte, error) {
	q := strings.TrimSpace(opts.Query)
	now := time.Now().UTC().Truncate(time.Second)
	multiMatch := map[string]interface{}{
		"multi_match": map[string]interface{}{
			"query": q,
			"type":  "best_fields",
			"fields": []string{
				"title^4",
				"title.autocomplete^2",
				"summary^2",
				"body",
				"tags.text^2",
				"author_username.text^1.5",
				"author_display_name^1.5",
			},
			"operator":    "and",
			"fuzziness":   "AUTO:4,7",
			"tie_breaker": 0.3,
		},
	}

	functionScore := map[string]interface{}{
		"function_score": map[string]interface{}{
			"query": multiMatch,
			"functions": []map[string]interface{}{
				{
					"gauss": map[string]interface{}{
						"published_time": map[string]interface{}{
							"origin": page.AsOf.Format(time.RFC3339),
							"scale":  "90d",
							"decay":  0.5,
						},
					},
					"weight": 1.5,
				},
				{
					"field_value_factor": map[string]interface{}{
						"field":    "like_count",
						"modifier": "log1p",
						"missing":  0,
					},
					"weight": 0.5,
				},
			},
			"score_mode": "sum",
			"boost_mode": "multiply",
		},
	}

	// Hard filters use must_not on the positive boolean instead of
	// term=false. The legacy v2 docs don't carry is_archived/is_draft
	// at all for most rows, and a term filter on a missing field
	// excludes the doc — which would silently zero out search results
	// during the v2→v3 cut-over. must_not on the positive value
	// treats "missing" as "not set", which matches our intent.
	mustNot := []map[string]interface{}{
		{"term": map[string]interface{}{"is_draft": true}},
		{"term": map[string]interface{}{"is_archived": true}},
		// Scheduled posts whose publish time hasn't arrived yet.
		{
			"bool": map[string]interface{}{
				"must": []map[string]interface{}{
					{"term": map[string]interface{}{"is_scheduled": true}},
					{"range": map[string]interface{}{
						"published_time": map[string]interface{}{"gt": now.Format(time.RFC3339)},
					}},
				},
			},
		},
	}
	mustNot = audience.AppendPublicListMustNot(mustNot)

	// Body matches still rank. Only clients that render body excerpts need
	// Elasticsearch to load and highlight the full text for every hit.
	snippets := map[string]any{
		"title":   map[string]any{"number_of_fragments": 0},
		"summary": map[string]any{"number_of_fragments": 1, "fragment_size": 160},
	}
	fields := []string{"title", "summary"}
	if !opts.CardSnippets {
		snippets["body"] = map[string]any{"number_of_fragments": 1, "fragment_size": 200}
		fields = append(fields, "body")
	}

	body := map[string]interface{}{
		"size":             opts.Limit + 1, // One lookahead hit distinguishes a full final page.
		"track_total_hits": false,          // we paginate via cursor; count is irrelevant
		"query": map[string]interface{}{
			"bool": map[string]interface{}{
				"must":     []interface{}{functionScore},
				"must_not": mustNot,
			},
		},
		"sort": []interface{}{
			map[string]interface{}{"_score": "desc"},
			map[string]interface{}{idField: "asc"},
		},
		"highlight": map[string]interface{}{
			"pre_tags":  []string{"<mark>"},
			"post_tags": []string{"</mark>"},
			"fields":    snippets,
			"encoder":   "html",
			// Rank with fuzzy matching, but extract literal snippets without
			// repeating fuzzy expansions across autocomplete and author fields.
			"highlight_query": map[string]interface{}{
				"multi_match": map[string]interface{}{
					"query":    q,
					"fields":   fields,
					"operator": "and",
				},
			},
		},
	}

	if len(page.After) > 0 {
		// A changed score can move the last item across the boundary.
		body["size"] = opts.Limit + 2
		body["search_after"] = page.After
	}

	return json.Marshal(body)
}

func buildSuggestBody(opts SuggestOpts) ([]byte, error) {
	q := strings.TrimSpace(opts.Query)
	if q == "" || opts.Limit < 1 || opts.Limit > suggestLimitMax {
		return nil, errors.New("invalid suggestion query or limit")
	}

	body := map[string]interface{}{
		"size":             opts.Limit,
		"track_total_hits": false,
		"query": map[string]interface{}{
			"bool": map[string]interface{}{
				"must": []map[string]interface{}{
					{
						"match": map[string]interface{}{
							"title.autocomplete": map[string]interface{}{
								"query":    q,
								"operator": "and",
							},
						},
					},
				},
				"filter": []map[string]interface{}{},
				// must_not on the positive value treats missing fields
				// as "not set" — see the equivalent comment in
				// buildSearchBody.
				"must_not": []map[string]interface{}{
					{"term": map[string]interface{}{"is_draft": true}},
					{"term": map[string]interface{}{"is_archived": true}},
					audience.PublicListMustNot(),
				},
			},
		},
		"sort": []interface{}{
			map[string]interface{}{"_score": "desc"},
			map[string]interface{}{"published_time": map[string]interface{}{
				"order": "desc", "unmapped_type": "date",
			}},
		},
	}
	return json.Marshal(body)
}

// decodeSearch turns the raw ES response into a typed SearchResult.
// Defensive: every field is type-asserted with a fall-back so a
// schema drift on a single field does not break the entire response.
func decodeSearch(r io.Reader, limit int, page *searchCursor) (*SearchResult, error) {
	var raw struct {
		TimedOut bool  `json:"timed_out"`
		Took     int64 `json:"took"`
		Shards   struct {
			Failed int `json:"failed"`
		} `json:"_shards"`
		Hits struct {
			Total struct {
				Value int64 `json:"value"`
			} `json:"total"`
			Hits []struct {
				ID        string                 `json:"_id"`
				Score     float64                `json:"_score"`
				Source    map[string]interface{} `json:"_source"`
				Sort      []interface{}          `json:"sort"`
				Highlight map[string][]string    `json:"highlight"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return nil, fmt.Errorf("blogsearch: decode: %w", err)
	}

	if raw.TimedOut {
		return nil, fmt.Errorf("blogsearch: ES search: %w", context.DeadlineExceeded)
	}
	if raw.Shards.Failed > 0 {
		return nil, errSearchUnavailable
	}
	hits := raw.Hits.Hits
	// Legacy cursors have no ranking timestamp. Keep the original total
	// and one lookahead result even if the boundary item moved.
	if page != nil && len(page.After) == 2 {
		for i, hit := range hits {
			if asString(hit.Source["blog_id"], hit.ID) == page.After[1] {
				hits = append(hits[:i], hits[i+1:]...)
				break
			}
		}
	}
	out := &SearchResult{
		Took:  raw.Took,
		Total: raw.Hits.Total.Value,
		Hits:  make([]Hit, 0, min(limit, len(hits))),
	}
	if len(hits) > limit {
		hits = hits[:limit]
		if page != nil {
			page.After = hits[limit-1].Sort
			cursor, err := page.encode()
			if err != nil {
				return nil, fmt.Errorf("blogsearch: encode continuation: %w", err)
			}
			out.NextCursor = cursor
		}
	}

	for _, h := range hits {
		hit := Hit{
			BlogID:            asString(h.Source["blog_id"], h.ID),
			Title:             asString(h.Source["title"], ""),
			Summary:           asString(h.Source["summary"], ""),
			Slug:              asString(h.Source["slug"], ""),
			CanonicalSlug:     asString(h.Source["canonical_slug"], ""),
			AuthorUsername:    asString(h.Source["author_username"], ""),
			AuthorDisplayName: asString(h.Source["author_display_name"], ""),
			OwnerAccountID:    asString(h.Source["owner_account_id"], ""),
			PublishedTime:     asString(h.Source["published_time"], ""),
			LikeCount:         asInt(h.Source["like_count"]),
			ViewCount:         asInt(h.Source["view_count"]),
			Tags:              asStringSlice(h.Source["tags"]),
			Highlight:         h.Highlight,
			Score:             h.Score,
		}
		hit.FirstImage = searchImage(h.Source, hit.BlogID)
		out.Hits = append(out.Hits, hit)
	}
	return out, nil
}

// Continue reading the original sort arrays and pre-binding ranked tokens.
// Every new page binds the rank origin and position to the normalized query.
type searchCursor struct {
	After     []any     `json:"after"`
	AsOf      time.Time `json:"as_of"`
	QueryHash string    `json:"query_hash"`
}

const maxCursorLen = 2048

func (page searchCursor) validSort() bool {
	if len(page.After) != 2 {
		return false
	}
	_, validScore := page.After[0].(float64)
	id, _ := page.After[1].(string)
	return validScore && strings.TrimSpace(id) != ""
}

func (page searchCursor) encode() (string, error) {
	if !page.validSort() {
		return "", errors.New("missing or invalid ES sort position")
	}
	b, err := json.Marshal(page)
	if err != nil {
		return "", err
	}
	if base64.RawURLEncoding.EncodedLen(len(b)) > maxCursorLen {
		return "", errors.New("continuation too long")
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (opts SearchOpts) page() (searchCursor, error) {
	var page searchCursor
	q := strings.TrimSpace(opts.Query)
	if q == "" || opts.Limit < 1 || opts.Limit > searchLimitMax {
		return page, errors.New("invalid search query or limit")
	}
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ToLower(q))))
	if opts.Cursor != "" {
		if len(opts.Cursor) > maxCursorLen || strings.ContainsAny(opts.Cursor, "\r\n") {
			return page, errInvalidCursor
		}
		b, err := base64.RawURLEncoding.Strict().DecodeString(opts.Cursor)
		if err != nil {
			return page, errInvalidCursor
		}
		b = bytes.TrimSpace(b)
		if len(b) > 0 && b[0] == '[' {
			err = json.Unmarshal(b, &page.After)
		} else {
			err = json.Unmarshal(b, &page)
			if page.AsOf.IsZero() || (page.QueryHash != "" && page.QueryHash != hash) {
				return page, errInvalidCursor
			}
		}
		if err != nil || !page.validSort() {
			return page, errInvalidCursor
		}
	}
	if page.AsOf.IsZero() {
		page.AsOf = time.Now().UTC().Truncate(time.Second)
	}
	page.QueryHash = hash
	return page, nil
}

// Only expose the article's own storage path. The existing media route
// enforces access and serves both current uploads and legacy v1 files.
func searchImage(source map[string]any, id string) string {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\%?#") {
		return ""
	}
	preview := func(value any) string {
		raw, _ := value.(string)
		if raw == "" || len(raw) > 4096 {
			return ""
		}
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "" && u.Scheme != "http" && u.Scheme != "https") {
			return ""
		}
		path := strings.Replace(u.Path, "/api/v1/files/post/", "/api/v2/storage/posts/", 1)
		prefix := "/api/v2/storage/posts/" + id + "/"
		file, ok := strings.CutPrefix(path, prefix)
		if !ok || file == "" || file == "." || file == ".." || strings.ContainsAny(file, "/\\%") {
			return ""
		}
		return prefix + url.PathEscape(file)
	}
	if image := preview(source["first_image"]); image != "" {
		return image
	}
	blog, _ := source["blog"].(map[string]any)
	blocks, _ := blog["blocks"].([]any)
	for _, item := range blocks {
		block, _ := item.(map[string]any)
		if block["type"] != "image" {
			continue
		}
		data, _ := block["data"].(map[string]any)
		file, _ := data["file"].(map[string]any)
		if image := preview(file["url"]); image != "" {
			return image
		}
	}
	return ""
}

func asString(v interface{}, def string) string {
	if s, ok := v.(string); ok {
		return s
	}
	return def
}

func asInt(v interface{}) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	}
	return 0
}

func asStringSlice(v interface{}) []string {
	arr, ok := v.([]interface{})
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
